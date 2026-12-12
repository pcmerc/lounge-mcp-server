package chat

// Publishing: a lasting link to an artifact (one file of one version of a
// project). Links are 128-bit random ids. Each says who may open it:
// people signed in to the Lounge, or anyone with the link (admins can turn
// the second kind off). The publisher, or an admin, can point it at a newer
// version (same link), change who may open it, or take it down. A link
// stops working by itself when its conversation, message or publisher is
// gone, or the publisher can no longer read the conversation.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
)

const (
	publishPrefix = "published."

	VisibilityUsers  = "users"  // anyone signed in to this Lounge
	VisibilityPublic = "public" // anyone with the link

	FeaturePublicLinks = "public_links"

	maxPublications = 2000 // per server; settings hold them
)

// Publication is a published artifact.
type Publication struct {
	ID             string    `json:"id"`
	ConversationID string    `json:"conversation_id"`
	MessageID      string    `json:"message_id"` // the version shown
	Project        string    `json:"project"`
	Path           string    `json:"path,omitempty"` // the file shown ("" = the project's main artifact)
	Title          string    `json:"title"`
	Visibility     string    `json:"visibility"`
	Kind           string    `json:"kind,omitempty"` // "" (an artifact) or "code" (a live code session page)
	UserID         string    `json:"user_id"`        // who published it
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// PublishCode is the kind of a published code session page.
const PublishCode = "code"

// ErrPublicLinksOff is returned for public links while admins have them off.
var ErrPublicLinksOff = errors.New("public links are turned off on this server")

func newPublicationID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func validVisibility(v string) bool { return v == VisibilityUsers || v == VisibilityPublic }

// Publications lists every published artifact, newest first.
func (s *Service) Publications() []Publication {
	var out []Publication
	for k, v := range s.settingValues() {
		if !strings.HasPrefix(k, publishPrefix) || v == "" {
			continue
		}
		var p Publication
		if json.Unmarshal([]byte(v), &p) == nil && p.ID != "" {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out
}

// Publication returns one by id.
func (s *Service) Publication(id string) (Publication, bool) {
	if id == "" || len(id) > 64 {
		return Publication{}, false
	}
	v := s.settingValues()[publishPrefix+id]
	if v == "" {
		return Publication{}, false
	}
	var p Publication
	return p, json.Unmarshal([]byte(v), &p) == nil
}

func (s *Service) savePublication(ctx context.Context, p Publication) error {
	b, _ := json.Marshal(p)
	if err := s.store.SetSetting(ctx, publishPrefix+p.ID, string(b)); err != nil {
		return err
	}
	s.forgetSettings()
	return nil
}

// PublishParams says what to publish. The caller has checked that UserID
// can read the conversation.
type PublishParams struct {
	UserID, ConversationID, MessageID, Path, Visibility, Title string
}

// Publish publishes an artifact. If this person already published this
// project from this conversation, that link is updated instead, so it keeps
// its address.
func (s *Service) Publish(ctx context.Context, p PublishParams) (Publication, error) {
	if !validVisibility(p.Visibility) {
		return Publication{}, inputErr("visibility must be %q or %q", VisibilityUsers, VisibilityPublic)
	}
	if p.Visibility == VisibilityPublic && !s.FeatureOn(FeaturePublicLinks) {
		return Publication{}, ErrPublicLinksOff
	}
	proj, _, err := s.ProjectAt(ctx, p.ConversationID, p.MessageID)
	if err != nil {
		return Publication{}, ErrNotFound
	}
	if p.Path != "" {
		if _, ok := proj.file(p.Path); !ok {
			return Publication{}, inputErr("%s isn't in this version", p.Path)
		}
	}
	title := strings.TrimSpace(p.Title)
	if title == "" {
		title = proj.Name
	}
	if len(title) > 120 {
		title = title[:120]
	}
	now := time.Now().UTC()
	for _, old := range s.Publications() {
		if old.UserID == p.UserID && old.ConversationID == p.ConversationID && old.Project == proj.Name && old.Path == p.Path {
			old.MessageID, old.Visibility, old.Title, old.UpdatedAt = p.MessageID, p.Visibility, title, now
			return old, s.savePublication(ctx, old)
		}
	}
	if len(s.Publications()) >= maxPublications {
		return Publication{}, inputErr("this server has %d published links already; take some down first", maxPublications)
	}
	pub := Publication{ID: newPublicationID(), ConversationID: p.ConversationID, MessageID: p.MessageID, Project: proj.Name,
		Path: p.Path, Title: title, Visibility: p.Visibility, UserID: p.UserID, CreatedAt: now, UpdatedAt: now}
	return pub, s.savePublication(ctx, pub)
}

// PublishCodePage publishes a conversation's live code session page. The
// caller has checked that userID belongs to the conversation. Publishing
// again updates the same link.
func (s *Service) PublishCodePage(ctx context.Context, userID, convID, visibility, title string) (Publication, error) {
	if !validVisibility(visibility) {
		return Publication{}, inputErr("visibility must be %q or %q", VisibilityUsers, VisibilityPublic)
	}
	if visibility == VisibilityPublic && !s.FeatureOn(FeaturePublicLinks) {
		return Publication{}, ErrPublicLinksOff
	}
	cs, ok := s.CodeSessionOf(convID)
	if !ok {
		return Publication{}, ErrNotFound
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = orStr(cs.Report.Title, "Code session")
	}
	if len(title) > 120 {
		title = title[:120]
	}
	now := time.Now().UTC()
	for _, old := range s.Publications() {
		if old.Kind == PublishCode && old.UserID == userID && old.ConversationID == convID {
			old.Visibility, old.Title, old.UpdatedAt = visibility, title, now
			return old, s.savePublication(ctx, old)
		}
	}
	if len(s.Publications()) >= maxPublications {
		return Publication{}, inputErr("this server has %d published links already; take some down first", maxPublications)
	}
	pub := Publication{ID: newPublicationID(), ConversationID: convID, Kind: PublishCode, Project: "code session", Title: title,
		Visibility: visibility, UserID: userID, CreatedAt: now, UpdatedAt: now}
	return pub, s.savePublication(ctx, pub)
}

// UpdatePublication changes which version a link shows, or who may open
// it. Empty fields stay as they are.
func (s *Service) UpdatePublication(ctx context.Context, id, messageID, visibility string) (Publication, error) {
	pub, ok := s.Publication(id)
	if !ok {
		return Publication{}, ErrNotFound
	}
	if visibility != "" {
		if !validVisibility(visibility) {
			return Publication{}, inputErr("visibility must be %q or %q", VisibilityUsers, VisibilityPublic)
		}
		if visibility == VisibilityPublic && !s.FeatureOn(FeaturePublicLinks) {
			return Publication{}, ErrPublicLinksOff
		}
		pub.Visibility = visibility
	}
	if messageID != "" && pub.Kind == PublishCode {
		return Publication{}, inputErr("a code session page always shows the session as it is")
	}
	if messageID != "" {
		proj, _, err := s.ProjectAt(ctx, pub.ConversationID, messageID)
		if err != nil || proj.Name != pub.Project {
			return Publication{}, inputErr("that isn't a version of %s", pub.Project)
		}
		pub.MessageID = messageID
	}
	pub.UpdatedAt = time.Now().UTC()
	return pub, s.savePublication(ctx, pub)
}

// Unpublish takes a link down for good.
func (s *Service) Unpublish(ctx context.Context, id string) error {
	if _, ok := s.Publication(id); !ok {
		return ErrNotFound
	}
	if err := s.store.SetSetting(ctx, publishPrefix+id, ""); err != nil {
		return err
	}
	s.forgetSettings()
	return nil
}

// LatestVersion is the newest version of the project a link shows.
func (s *Service) LatestVersion(ctx context.Context, pub Publication) (ProjectVersion, bool) {
	_, hist, err := s.ProjectAt(ctx, pub.ConversationID, pub.MessageID)
	if err != nil || len(hist) == 0 {
		return ProjectVersion{}, false
	}
	return hist[len(hist)-1], true
}
