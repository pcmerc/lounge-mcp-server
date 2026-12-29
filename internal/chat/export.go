package chat

// "Download my data": everything the Lounge keeps about a person, as a zip.
//
//   README.txt              what's in it
//   profile.json            account and profile (no password, keys or codes)
//   saved.json              saved messages
//   bots.json               bots they made (keys of providers aren't in bots)
//   schedules.json          scheduled posts they set up
//   conversations/<name>/   for each conversation they're in:
//       messages.json       every message, with reactions, polls and replies
//       transcript.md       the same, readable
//       files/              its pictures, videos and documents
//
// Messages in end-to-end encrypted chats are only ciphertext here: the
// server can't read them either.

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
)

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s string) string {
	s = strings.Trim(slugRe.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > 40 {
		s = s[:40]
	}
	if s == "" {
		s = "chat"
	}
	return s
}

// Export writes a person's data to w as a zip.
func (s *Service) Export(ctx context.Context, userID string, w io.Writer) error {
	u, err := s.store.GetUser(ctx, userID)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(w)
	defer zw.Close()
	put := func(name string, v any) error {
		f, err := zw.Create(name)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(f)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	}
	text := func(name, body string) error {
		f, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = io.WriteString(f, body)
		return err
	}
	now := time.Now().UTC()
	if err := text("README.txt", fmt.Sprintf(`Your data from the Lounge, exported %s for %s (%s).

profile.json      your account and profile (no password, keys or sign-in codes)
saved.json        messages you saved
bots.json         bots you made
schedules.json    scheduled posts you set up
memory.md         your memory: what bots know about you (memory.json has
                  it all, with suggestions waiting for you)
conversations/    each conversation you're in: messages.json (everything,
                  with reactions, polls and replies), transcript.md (readable)
                  and files/ (its pictures, videos and documents)

Messages in end-to-end encrypted chats are included only as ciphertext:
the server can't read them, and neither can this file.
`, now.Format(time.RFC1123), u.Label(), u.ID)); err != nil {
		return err
	}
	profile := map[string]any{"id": u.ID, "display_name": u.DisplayName, "profile": u.Profile, "is_admin": u.IsAdmin,
		"email": u.Email, "email_verified": u.EmailVerified, "created_at": u.CreatedAt, "updated_at": u.UpdatedAt}
	if k, ok := s.E2EKeyOf(u.ID); ok {
		profile["encryption_public_key"] = k.Public
	}
	if err := put("profile.json", profile); err != nil {
		return err
	}
	if err := put("saved.json", s.Saved(u.ID)); err != nil {
		return err
	}
	if mem := s.UserMemoryOf(u.ID); len(mem.Items)+len(mem.Pending)+len(mem.Projects) > 0 {
		if err := put("memory.json", mem); err != nil {
			return err
		}
		if err := text("memory.md", mem.Markdown(u.Label())); err != nil {
			return err
		}
	}
	var mine []Bot
	if bots, err := s.store.ListBots(ctx); err == nil {
		for _, b := range bots {
			if b.Owner == u.ID {
				mine = append(mine, b)
			}
		}
	}
	if err := put("bots.json", mine); err != nil {
		return err
	}
	var scheds []Schedule
	for _, sc := range s.Schedules("") {
		if sc.CreatedBy == u.ID {
			scheds = append(scheds, sc)
		}
	}
	if err := put("schedules.json", scheds); err != nil {
		return err
	}

	convs, err := s.store.ListConversations(ctx, ConversationFilter{ParticipantKind: KindUser, ParticipantID: u.ID, Limit: 100000})
	if err != nil {
		return err
	}
	sort.Slice(convs, func(i, j int) bool { return convs[i].CreatedAt.Before(convs[j].CreatedAt) })
	used := map[string]bool{}
	for _, c := range convs {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := c.Title
		if c.Kind == ConvDirect {
			var others []string
			for _, p := range c.Participants {
				if !(p.Kind == KindUser && p.ID == u.ID) {
					others = append(others, p.Label())
				}
			}
			name = "direct with " + strings.Join(others, " and ")
		}
		if cc, ok := s.ConsoleChatOf(c.ID); ok && c.Kind == ConvConsole {
			name = "console " + orStr(cc.Title, "chat")
		}
		dir := "conversations/" + slug(name) + "-" + c.ID[:8]
		for used[dir] {
			dir += "x"
		}
		used[dir] = true
		msgs, err := s.allMessages(ctx, c.ID)
		if err != nil {
			return err
		}
		if err := put(dir+"/messages.json", map[string]any{"conversation": c, "encrypted": s.EncryptedConversation(c.ID), "messages": msgs}); err != nil {
			return err
		}
		if err := text(dir+"/transcript.md", transcript(c, name, msgs)); err != nil {
			return err
		}
		if err := s.exportFiles(zw, dir, c.ID, msgs); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) allMessages(ctx context.Context, convID string) ([]Message, error) {
	var all []Message
	after := int64(0)
	for {
		page, err := s.store.ListMessages(ctx, convID, MessageQuery{AfterSeq: after, Limit: 500, IncludeTools: true})
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		for i := range page {
			page[i].Vector = nil
		}
		all = append(all, page...)
		after = page[len(page)-1].Seq
		if len(page) < 500 {
			break
		}
	}
	return all, nil
}

func transcript(c Conversation, name string, msgs []Message) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "# %s\n\n", name)
	for _, m := range msgs {
		if m.Kind == MsgToolCall || m.Kind == MsgToolResult {
			continue
		}
		when := m.CreatedAt.Format("2006-01-02 15:04")
		if m.Kind == MsgEvent {
			fmt.Fprintf(&sb, "*%s — %s*\n\n", when, m.Content)
			continue
		}
		fmt.Fprintf(&sb, "**%s** (%s)", labelOf(m), when)
		if r, ok := ReplyOf(m); ok {
			fmt.Fprintf(&sb, " replying to %s: \"%s\"", r.AuthorName, r.Excerpt)
		}
		sb.WriteString("\n\n")
		if IsEncrypted(m) {
			sb.WriteString("(end-to-end encrypted)\n\n")
			continue
		}
		if p, ok := PollOf(m); ok {
			fmt.Fprintf(&sb, "Poll: %s\n", p.Question)
			for _, o := range p.Options {
				fmt.Fprintf(&sb, "- %s: %d\n", o.Text, len(o.Votes))
			}
			sb.WriteString("\n")
			continue
		}
		sb.WriteString(m.Content + "\n")
		for _, r := range ImagesOf(m) {
			fmt.Fprintf(&sb, "\n[picture: files/%s]\n", r.ID)
		}
		for _, d := range DocsOf(m) {
			fmt.Fprintf(&sb, "\n[document: files/%s]\n", exportName(d.ID, d.Name))
		}
		for _, f := range FilesOf(m) {
			fmt.Fprintf(&sb, "\n[file: files/%s]\n", exportName(f.ID, f.Name))
		}
		for _, r := range ReactionsOf(m) {
			fmt.Fprintf(&sb, "\n%s %d", r.Emoji, len(r.Users))
		}
		sb.WriteString("\n\n")
	}
	return sb.String()
}

func (s *Service) exportFiles(zw *zip.Writer, dir, convID string, msgs []Message) error {
	if s.media == nil {
		return nil
	}
	copyFile := func(src, name string) error {
		f, err := os.Open(src)
		if err != nil {
			return nil // gone: skip
		}
		defer f.Close()
		w, err := zw.CreateHeader(&zip.FileHeader{Name: dir + "/files/" + name, Method: zip.Store})
		if err != nil {
			return err
		}
		_, err = io.Copy(w, f)
		return err
	}
	seen := map[string]bool{}
	for _, m := range msgs {
		for _, r := range ImagesOf(m) {
			if src, ext, err := s.media.PicturePath(convID, r.ID); err == nil && !seen[r.ID] {
				seen[r.ID] = true
				if err := copyFile(src, r.ID+"."+ext); err != nil {
					return err
				}
			}
		}
		for _, d := range DocsOf(m) {
			if src, _, err := s.media.DocPath(convID, d.ID); err == nil && !seen[d.ID] {
				seen[d.ID] = true
				if err := copyFile(src, exportName(d.ID, d.Name)); err != nil {
					return err
				}
			}
		}
		for _, f := range FilesOf(m) {
			if src, _, err := s.media.FilePath(convID, f.ID); err == nil && !seen[f.ID] {
				seen[f.ID] = true
				if err := copyFile(src, exportName(f.ID, f.Name)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// exportName is a document's or file's name in an export's files/ folder.
func exportName(id, name string) string { return id[:min(8, len(id))] + "-" + safeName(name) }

var unsafeNameRe = regexp.MustCompile(`[^A-Za-z0-9._ -]+`)

func safeName(n string) string {
	n = strings.Trim(unsafeNameRe.ReplaceAllString(n, "_"), ". ")
	if n == "" {
		n = "document"
	}
	return n
}
