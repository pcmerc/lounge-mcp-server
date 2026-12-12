package chat

// Pictures bots can use: shared in a conversation, or kept in My documents
// and collections, with the same rules as documents (ingest.go):
//
//   - The kinds admins allow (Document types): photos (JPG, PNG, GIF, WebP),
//     scanner pictures (TIFF, BMP, stored as PNG), iPhone photos (HEIC,
//     converted to JPEG when the server has a converter; off unless allowed).
//   - Local by default: a picture goes to a model on a cloud service only
//     when whoever added it marked it "OK for cloud models" (and admins allow
//     marks). That covers the picture itself, its description and its text.
//   - Each picture gets, when the server can make them, the text in it (by
//     the document readers: OCR) and a short description (by a vision model
//     in Document readers). Both are made with local models only, unless the
//     picture is OK for cloud models. Bots search them and read them; bots
//     that can see look at the picture itself (image_view).

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mcpserver/internal/llm"
	"mcpserver/internal/media"
)

const (
	recConvImg      = "convimg" // conversation/id → ImageRef with AddedBy (for the tools)
	localOnlyPhoto  = "\x00local"
	pictureTextMax  = 1500 // characters of a picture's text in the prompt
	pictureReadTime = 3 * time.Minute
)

// pictureKind: photos, scanner or heic, by the file's first bytes.
func pictureKind(data []byte) string {
	switch media.SniffConvertible(data) {
	case media.FormatTIFF, media.FormatBMP:
		return "scanner"
	case media.FormatHEIC:
		return "heic"
	}
	return "photos"
}

// CheckPicture: a picture of a kind admins allow, and not too big.
func (s *Service) CheckPicture(name string, data []byte) error {
	key := pictureKind(data)
	for _, t := range s.IngestTypes() {
		if t.Key != key {
			continue
		}
		if !t.On {
			if key == "heic" {
				return inputErr("%s: %v", name, media.ErrNoConverter)
			}
			return inputErr("%s: %s aren't accepted on this server", name, strings.ToLower(t.Label[:1])+t.Label[1:])
		}
		if len(data) > t.MaxMB<<20 {
			return inputErr("%s: pictures of this kind can be up to %d MB here", name, t.MaxMB)
		}
		return nil
	}
	return nil
}

// HEICReady: HEIC photos can come in (allowed, and a converter is there).
func (s *Service) HEICReady() bool { return s.pictureKindOn("heic") && media.HEICConverter() != "" }

// IsPicture: the file is a picture (by its contents), not a document.
func IsPicture(data []byte) bool {
	if media.SniffConvertible(data) != "" {
		return true
	}
	ext, err := media.SniffPicture(data)
	return err == nil && ext != "mp4" && ext != "webm"
}

// ---------------------------------------------------------------- shared in a conversation

func convImgScope(convID string) string { return "convimg:" + convID }

// NoteConvImage records a picture shared in a conversation (who shared it,
// whether it's OK for cloud models), then reads its text and describes it
// in the background.
func (s *Service) NoteConvImage(ctx context.Context, convID string, ref ImageRef, by string, cloud bool) error {
	rec := convImage{ImageRef: ref, AddedBy: by, AddedAt: time.Now().UTC()}
	if err := s.recPut(ctx, recConvImg, convID+"/"+ref.ID, jsonString(rec)); err != nil {
		return err
	}
	if cloud {
		if err := s.setDocCloud(ctx, convImgScope(convID), ref.ID, true); err != nil {
			return err
		}
	}
	go s.readConvPicture(convID, ref, cloud)
	return nil
}

type convImage struct {
	ImageRef
	AddedBy string    `json:"added_by"`
	AddedAt time.Time `json:"added_at"`
}

// SetConvImageCloud: the person who shared a picture (or an admin) marks it
// OK, or not, for cloud models.
func (s *Service) SetConvImageCloud(ctx context.Context, u *User, convID, id string, on bool) error {
	v, ok := s.recGet(recConvImg, convID+"/"+id)
	if !ok {
		return ErrNotFound
	}
	var rec convImage
	if jsonUnmarshal(v, &rec) != nil {
		return ErrNotFound
	}
	if !u.IsAdmin && rec.AddedBy != u.ID {
		return inputErr("only the person who shared it (or an admin) can change that")
	}
	return s.setDocCloud(ctx, convImgScope(convID), id, on)
}

// ConvImageCloud: which of a conversation's pictures are OK for cloud models.
func (s *Service) ConvImageCloud(convID string) map[string]bool {
	out := map[string]bool{}
	for k := range s.recEntries(recConvImg, convID+"/") {
		id := strings.TrimPrefix(k, convID+"/")
		if s.docMarked(convImgScope(convID), id) {
			out[id] = true
		}
	}
	return out
}

func (s *Service) forgetConvImages(ctx context.Context, convID string) {
	for k := range s.recEntries(recConvImg, convID+"/") {
		_ = s.recDel(ctx, recDocCloud, docCloudKey(convImgScope(convID), strings.TrimPrefix(k, convID+"/")))
	}
	_ = s.recDelPrefix(ctx, recConvImg, convID+"/")
}

// photoOK: a shared picture may go to this bot's model.
func (s *Service) photoOK(convID, id string, b Bot) bool {
	return !s.botMayUseCloud(b) || s.DocCloudOK(convImgScope(convID), id)
}

// readConvPicture reads a shared picture's text and describes it, when the
// server has readers for that.
func (s *Service) readConvPicture(convID string, ref ImageRef, cloud bool) {
	if s.media == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), pictureReadTime)
	defer cancel()
	if !cloud {
		ctx = withLocalOnly(ctx)
	}
	src, ext, err := s.media.PicturePath(convID, ref.ID)
	if err != nil || ext == "mp4" || ext == "webm" {
		return
	}
	if text := s.pictureText(ctx, src, ext); text != "" {
		_ = s.media.SavePictureText(convID, ref.ID, text)
	}
	if s.media.Description(convID, ref.ID) == "" {
		if jpg, err := s.media.VisionJPEG(convID, ref.ID); err == nil {
			if d, err := s.describeWithReaders(ctx, jpg); err == nil && d != "" {
				_ = s.media.SaveDescription(convID, ref.ID, d)
			}
		}
	}
}

// pictureText: the text in a picture, read by the document readers (OCR),
// "" when there's none or no reader.
func (s *Service) pictureText(ctx context.Context, src, ext string) string {
	if !s.DocReadersOn() {
		return ""
	}
	data, err := readSmall(src, media.MaxUpload)
	if err != nil {
		return ""
	}
	r, _, err := s.readDocument(ctx, "picture."+ext, data)
	if err != nil {
		return ""
	}
	t := strings.TrimSpace(r.Text)
	if len([]rune(t)) < 3 {
		return ""
	}
	return truncate(t, 20000)
}

// describeWithReaders: a short description by the first vision model in
// Document readers that may see it (local only, unless ctx allows cloud).
func (s *Service) describeWithReaders(ctx context.Context, jpg []byte) (string, error) {
	for _, r := range s.docReaders() {
		if r.Off || r.Kind != "vision" {
			continue
		}
		if s.cloudBackend(r.Backend) && (localOnly(ctx) || !s.FeatureOn(FeatureDocReaderCloud)) {
			continue
		}
		cm, ok := s.chatModel(r.Backend)
		if !ok {
			continue
		}
		temp := 0.2
		dctx, cancel := context.WithTimeout(ctx, describeTimeout)
		resp, err := cm.Chat(dctx, llm.ChatRequest{Model: r.Model, Temperature: &temp, MaxTokens: 300, Messages: []llm.ChatMessage{
			{Role: llm.RoleSystem, Content: describeSystemMsg},
			{Role: llm.RoleUser, Content: describeAsk, Images: []llm.Image{{MIME: "image/jpeg", Data: jpg}}},
		}})
		cancel()
		if err == nil && !resp.ImagesDropped && strings.TrimSpace(resp.Content) != "" {
			return truncate(strings.TrimSpace(resp.Content), 1200), nil
		}
	}
	return "", errors.New("no vision model to describe it")
}

// photoNote: what a bot reads in place of a shared picture.
func photoNote(desc, text string) string {
	switch {
	case desc == localOnlyPhoto:
		return "[shared a photo, for models on the organization's own network only: you can't see it]"
	case desc != "" && text != "":
		return "[shared a photo: " + desc + " Text in it: " + truncate(text, pictureTextMax) + "]"
	case desc != "":
		return "[shared a photo: " + desc + "]"
	case text != "":
		return "[shared a photo. Text in it: " + truncate(text, pictureTextMax) + "]"
	}
	return "[shared a photo]"
}

// ---------------------------------------------------------------- My documents and collections

// addPicture stores a picture in My documents or a collection: cleaned
// (converted, metadata removed), its text read and a description made when
// the server can. scope is the media scope.
func (s *Service) addPicture(ctx context.Context, scope, name string, data []byte, cloud bool) (DocRef, error) {
	if s.media == nil {
		return DocRef{}, inputErr("pictures need the server's media folder (-media-dir)")
	}
	if err := s.CheckPicture(name, data); err != nil {
		return DocRef{}, err
	}
	clean, ext, w, h, err := media.CleanPicture(data)
	if err != nil {
		return DocRef{}, inputErr("%s: %v", name, err)
	}
	if !cloud {
		ctx = withLocalOnly(ctx)
	}
	id, err := s.media.SaveDoc(scope, ext, clean, "")
	if err != nil {
		return DocRef{}, err
	}
	src, _, err := s.media.DocPath(scope, id)
	if err != nil {
		return DocRef{}, err
	}
	rctx, cancel := context.WithTimeout(ctx, pictureReadTime)
	defer cancel()
	text := s.pictureText(rctx, src, ext)
	desc := ""
	if jpg, err := media.VisionJPEGFile(src, ext); err == nil {
		desc, _ = s.describeWithReaders(rctx, jpg)
	}
	if desc != "" {
		_ = media.SaveFileNote(src, ".desc.txt", desc)
	}
	full := strings.TrimSpace(strings.Join([]string{nonEmpty("Description: ", desc), nonEmpty("Text in it:\n", text)}, "\n\n"))
	if full != "" {
		_ = media.SaveFileNote(src, ".txt", full) // its "text", as documents have: searched and read
	}
	base := strings.TrimSuffix(name, filepath.Ext(name))
	if base == "" {
		base = "picture"
	}
	return DocRef{ID: id, Name: base + "." + ext, Kind: ext, Bytes: len(clean), Chars: len([]rune(full)), Image: true, Width: w, Height: h}, nil
}

func readSmall(path string, max int64) ([]byte, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Size() > max {
		return nil, errors.New("too big")
	}
	return os.ReadFile(path)
}

func nonEmpty(prefix, s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return prefix + s
}

func pictureSummary(d DocRef) string {
	return fmt.Sprintf("picture %d×%d", d.Width, d.Height)
}
