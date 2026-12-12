package chat

// My documents and shared collections: documents kept for bots to use
// beyond one conversation.
//
//   - My documents: each person's own. Bots use them only in that person's
//     private chats (a direct chat with a bot, a Code chat), where no one
//     else reads the answers.
//   - Collections: made by admins, who name owners (who add and remove
//     documents), the people and groups who may read them, and the bots that
//     may use them. In a private chat, a bot may use the collections its
//     person may read; in a room, only the collections an admin opened to
//     that bot (everyone in the room can then ask about them).
//
// Each document is for models on your network only unless it's marked OK
// for cloud models (ingest.go).

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"sort"
	"strings"
	"time"

	"mcpserver/internal/ids"
)

const (
	recMyDoc       = "mydoc"   // owner-hash/id → DocRef
	recCollection  = "coll"    // id → Collection
	recCollDoc     = "colldoc" // collection/id → DocRef
	maxMyDocs      = 200
	maxCollections = 50
	maxCollDocs    = 500
)

// Collection is a shared set of documents.
type Collection struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Owners      []string  `json:"owners,omitempty"`   // may add and remove documents
	Everyone    bool      `json:"everyone,omitempty"` // everyone signed in may read it
	People      []string  `json:"people,omitempty"`
	Groups      []string  `json:"groups,omitempty"`
	Bots        []string  `json:"bots,omitempty"` // may use it in any conversation
	Created     time.Time `json:"created"`
}

func mineKey(user string) string {
	h := sha256.Sum256([]byte("mine:" + user))
	return hex.EncodeToString(h[:12])
}

func mineScope(user string) string      { return "mine/" + mineKey(user) }
func collScope(id string) string        { return "coll/" + id }
func mineCloudScope(user string) string { return "mine:" + mineKey(user) }
func collCloudScope(id string) string   { return "coll:" + id }

// ---------------------------------------------------------------- my documents

// MyDocs lists a person's own documents, newest first.
func (s *Service) MyDocs(user string) []DocRef {
	out := docList(s.recList(recMyDoc, mineKey(user)+"/"))
	for i := range out {
		out[i].Cloud = s.docMarked(mineCloudScope(user), out[i].ID)
	}
	return out
}

func docList(vals []string) []DocRef {
	out := []DocRef{}
	for _, v := range vals {
		var d DocRef
		if jsonUnmarshal(v, &d) == nil && d.ID != "" {
			out = append(out, d)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].AddedAt.After(out[j].AddedAt) })
	return out
}

// AddMyDoc adds a document to a person's own.
func (s *Service) AddMyDoc(ctx context.Context, user, name string, data []byte, cloud bool) (DocRef, error) {
	if len(s.recList(recMyDoc, mineKey(user)+"/")) >= maxMyDocs {
		return DocRef{}, inputErr("you can keep up to %d documents; delete some first", maxMyDocs)
	}
	var ref DocRef
	var err error
	if IsPicture(data) {
		ref, err = s.addPicture(ctx, mineScope(user), name, data, cloud) // pictures.go
	} else {
		ref, err = s.saveDoc(localUnless(ctx, cloud), mineScope(user), name, data)
	}
	if err != nil {
		return DocRef{}, err
	}
	ref.AddedBy, ref.AddedAt = user, time.Now().UTC()
	if err := s.recPut(ctx, recMyDoc, mineKey(user)+"/"+ref.ID, jsonString(ref)); err != nil {
		s.media.DeleteDoc(mineScope(user), ref.ID)
		return DocRef{}, err
	}
	go s.embedDoc(mineScope(user), "mine:"+mineKey(user)+":"+ref.ID, ref)
	if cloud {
		if err := s.setDocCloud(ctx, mineCloudScope(user), ref.ID, true); err != nil {
			return ref, err
		}
		ref.Cloud = true
	}
	return ref, nil
}

// DeleteMyDoc deletes one of a person's documents.
func (s *Service) DeleteMyDoc(ctx context.Context, user, id string) error {
	if _, ok := s.recGet(recMyDoc, mineKey(user)+"/"+id); !ok {
		return ErrNotFound
	}
	_ = s.recDel(ctx, recMyDoc, mineKey(user)+"/"+id)
	_ = s.recDel(ctx, recDocCloud, docCloudKey(mineCloudScope(user), id))
	_ = s.recDelPrefix(ctx, recEmbed, "mine:"+mineKey(user)+":"+id+"/")
	s.media.DeleteDoc(mineScope(user), id)
	return nil
}

// SetMyDocCloud marks one of a person's documents OK, or not, for cloud models.
func (s *Service) SetMyDocCloud(ctx context.Context, user, id string, on bool) error {
	if _, ok := s.recGet(recMyDoc, mineKey(user)+"/"+id); !ok {
		return ErrNotFound
	}
	return s.setDocCloud(ctx, mineCloudScope(user), id, on)
}

// MyDocFile: a person's document, for download.
func (s *Service) MyDocFile(user, id string) (path, kind, name string, err error) {
	v, ok := s.recGet(recMyDoc, mineKey(user)+"/"+id)
	if !ok {
		return "", "", "", ErrNotFound
	}
	var d DocRef
	_ = jsonUnmarshal(v, &d)
	path, kind, err = s.DocumentFile(mineScope(user), id)
	return path, kind, d.Name, err
}

// forgetMyDocs: an account's documents go with it.
func (s *Service) forgetMyDocs(ctx context.Context, user string) {
	for _, d := range s.MyDocs(user) {
		_ = s.DeleteMyDoc(ctx, user, d.ID)
	}
}

// ---------------------------------------------------------------- collections

// Collections lists every collection (for admins), by name.
func (s *Service) Collections() []Collection {
	out := []Collection{}
	for _, v := range s.recList(recCollection, "") {
		var c Collection
		if jsonUnmarshal(v, &c) == nil && c.ID != "" {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// Collection finds one.
func (s *Service) Collection(id string) (Collection, bool) {
	v, ok := s.recGet(recCollection, id)
	if !ok {
		return Collection{}, false
	}
	var c Collection
	return c, jsonUnmarshal(v, &c) == nil
}

func (s *Service) inGroups(user string, groups []string) bool {
	for _, g := range s.cachedGroups() {
		if slices.Contains(groups, g.ID) && slices.Contains(g.Members, user) {
			return true
		}
	}
	return false
}

// MayReadCollection: this person may see and use it.
func (s *Service) MayReadCollection(u *User, c Collection) bool {
	return u != nil && (u.IsAdmin || c.Everyone || slices.Contains(c.People, u.ID) || slices.Contains(c.Owners, u.ID) || s.inGroups(u.ID, c.Groups))
}

// MayEditCollection: this person may add and remove its documents.
func MayEditCollection(u *User, c Collection) bool {
	return u != nil && (u.IsAdmin || slices.Contains(c.Owners, u.ID))
}

// CollectionsFor lists the collections someone may read.
func (s *Service) CollectionsFor(u *User) []Collection {
	out := []Collection{}
	for _, c := range s.Collections() {
		if s.MayReadCollection(u, c) {
			out = append(out, c)
		}
	}
	return out
}

// SaveCollection makes or changes a collection (admins).
func (s *Service) SaveCollection(ctx context.Context, c Collection) (Collection, error) {
	var err error
	if c.Name, err = cleanTitle(c.Name, 80); err != nil || c.Name == "" {
		return c, inputErr("a collection's name: 1 to 80 characters")
	}
	if c.Description, err = cleanTitle(c.Description, 500); err != nil {
		return c, inputErr("the description: %v", err)
	}
	c.Owners, c.People, c.Groups, c.Bots = cleanIDs(c.Owners), cleanIDs(c.People), cleanIDs(c.Groups), cleanIDs(c.Bots)
	if len(c.Owners)+len(c.People)+len(c.Groups)+len(c.Bots) > 1000 {
		return c, inputErr("too many people, groups or bots")
	}
	if c.ID == "" {
		if len(s.Collections()) >= maxCollections {
			return c, inputErr("up to %d collections", maxCollections)
		}
		c.ID = strings.ReplaceAll(ids.New(), "-", "")[:20]
		c.Created = time.Now().UTC()
	} else {
		old, ok := s.Collection(c.ID)
		if !ok {
			return c, ErrNotFound
		}
		c.Created = old.Created
	}
	for _, x := range s.Collections() {
		if x.ID != c.ID && strings.EqualFold(x.Name, c.Name) {
			return c, inputErr("there's a collection called %q already", c.Name)
		}
	}
	return c, s.recPut(ctx, recCollection, c.ID, jsonString(c))
}

// DeleteCollection deletes a collection and its documents.
func (s *Service) DeleteCollection(ctx context.Context, id string) error {
	if _, ok := s.Collection(id); !ok {
		return ErrNotFound
	}
	for _, d := range s.CollectionDocs(id) {
		_ = s.DeleteCollectionDoc(ctx, id, d.ID)
	}
	return s.recDel(ctx, recCollection, id)
}

// CollectionDocs lists a collection's documents, newest first.
func (s *Service) CollectionDocs(id string) []DocRef {
	out := docList(s.recList(recCollDoc, id+"/"))
	for i := range out {
		out[i].Cloud = s.docMarked(collCloudScope(id), out[i].ID)
	}
	return out
}

// AddCollectionDoc adds a document (by an owner or an admin: checked by the caller).
func (s *Service) AddCollectionDoc(ctx context.Context, id, by, name string, data []byte, cloud bool) (DocRef, error) {
	if _, ok := s.Collection(id); !ok {
		return DocRef{}, ErrNotFound
	}
	if len(s.recList(recCollDoc, id+"/")) >= maxCollDocs {
		return DocRef{}, inputErr("a collection holds up to %d documents", maxCollDocs)
	}
	var ref DocRef
	var err error
	if IsPicture(data) {
		ref, err = s.addPicture(ctx, collScope(id), name, data, cloud) // pictures.go
	} else {
		ref, err = s.saveDoc(localUnless(ctx, cloud), collScope(id), name, data)
	}
	if err != nil {
		return DocRef{}, err
	}
	ref.AddedBy, ref.AddedAt = by, time.Now().UTC()
	if err := s.recPut(ctx, recCollDoc, id+"/"+ref.ID, jsonString(ref)); err != nil {
		s.media.DeleteDoc(collScope(id), ref.ID)
		return DocRef{}, err
	}
	go s.embedDoc(collScope(id), "coll:"+id+":"+ref.ID, ref)
	if cloud {
		if err := s.setDocCloud(ctx, collCloudScope(id), ref.ID, true); err != nil {
			return ref, err
		}
		ref.Cloud = true
	}
	return ref, nil
}

// DeleteCollectionDoc removes a document from a collection.
func (s *Service) DeleteCollectionDoc(ctx context.Context, id, docID string) error {
	if _, ok := s.recGet(recCollDoc, id+"/"+docID); !ok {
		return ErrNotFound
	}
	_ = s.recDel(ctx, recCollDoc, id+"/"+docID)
	_ = s.recDel(ctx, recDocCloud, docCloudKey(collCloudScope(id), docID))
	_ = s.recDelPrefix(ctx, recEmbed, "coll:"+id+":"+docID+"/")
	s.media.DeleteDoc(collScope(id), docID)
	return nil
}

// SetCollectionDocCloud marks a collection's document OK, or not, for cloud models.
func (s *Service) SetCollectionDocCloud(ctx context.Context, id, docID string, on bool) error {
	if _, ok := s.recGet(recCollDoc, id+"/"+docID); !ok {
		return ErrNotFound
	}
	return s.setDocCloud(ctx, collCloudScope(id), docID, on)
}

// CollectionDocFile: a collection's document, for download.
func (s *Service) CollectionDocFile(id, docID string) (path, kind, name string, err error) {
	v, ok := s.recGet(recCollDoc, id+"/"+docID)
	if !ok {
		return "", "", "", ErrNotFound
	}
	var d DocRef
	_ = jsonUnmarshal(v, &d)
	path, kind, err = s.DocumentFile(collScope(id), docID)
	return path, kind, d.Name, err
}
