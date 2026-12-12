package chat

// Skills: reusable know-how a bot loads only when a message calls for it,
// such as "review a commercial lease" or "draft a demand letter". A skill is
// a name, a one-line description of when to use it, instructions, and
// optional reference files (text). It's the SKILL.md format other AI tools
// use, so skills can be imported and exported as a zip.
//
// Anyone can make skills. A skill is private until shared: its owner asks,
// an admin approves (admins' own skills are shared when they say so). A bot
// can use the shared skills, and its owner's private ones. Changing a shared
// skill (unless you're an admin) sends it back for approval; meanwhile only
// its owner's bots use it.
//
// Which skill a reply uses (skillturn.go): one named with /name at the start
// of the message, else the attached skill that best fits the message.

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
	"unsafe"

	"mcpserver/internal/ids"
)

// Skill statuses.
const (
	SkillPrivate = "private"
	SkillPending = "pending" // asked to be shared; waiting for an admin
	SkillShared  = "shared"

	maxSkillInstructions = 30000
	maxSkillFileChars    = 4 << 20 // all files together (installed skills bring scripts and references)
	maxSkillFiles        = 150
)

// SkillFile is a skill's reference file (its text).
type SkillFile struct {
	Name string `json:"name"`
	Text string `json:"text"`
	Size int    `json:"size,omitempty"` // in lists, which leave the text out
}

// Skill is a package of know-how.
type Skill struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"` // what /name calls it: lower-case letters, digits and dashes
	Title        string       `json:"title"`
	Description  string       `json:"description"` // when to use it
	Instructions string       `json:"instructions"`
	Files        []SkillFile  `json:"files,omitempty"`
	Owner        string       `json:"owner"`
	Status       string       `json:"status"`
	ReviewedBy   string       `json:"reviewed_by,omitempty"`
	ReviewNote   string       `json:"review_note,omitempty"` // why a share was turned down
	Source       *SkillSource `json:"source,omitempty"`      // installed from a repository (plugins.go)
	CreatedAt    time.Time    `json:"created_at"`
	UpdatedAt    time.Time    `json:"updated_at"`
}

var skillNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,40}$`)

// reservedSkills are names built into the Lounge.
var reservedSkills = map[string]bool{"research": true, "help": true, "review": true, "refactor": true, "code": true}

// Skills lists every skill, by name.
func (s *Service) Skills() []Skill {
	var out []Skill
	all := s.recEntries(recSkill, "")
	for id, v := range all {
		if sk, ok := s.parseSkill(id, v); ok && sk.ID != "" {
			out = append(out, sk)
		}
	}
	s.skillMemoMu.Lock()
	if len(s.skillMemo) > len(all) { // deleted skills
		for id := range s.skillMemo {
			if _, ok := all[id]; !ok {
				delete(s.skillMemo, id)
			}
		}
	}
	s.skillMemoMu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// parseSkill decodes a stored skill, remembering the result for as long as
// its record is the same (installed skills can be megabytes, and the list
// is read often).
func (s *Service) parseSkill(id, v string) (Skill, bool) {
	s.skillMemoMu.Lock()
	m, ok := s.skillMemo[id]
	s.skillMemoMu.Unlock()
	if !ok || unsafe.StringData(m.raw) != unsafe.StringData(v) || len(m.raw) != len(v) {
		var sk Skill
		if jsonUnmarshal(v, &sk) != nil {
			return Skill{}, false
		}
		m = skillMemo{raw: v, sk: sk}
		s.skillMemoMu.Lock()
		if s.skillMemo == nil {
			s.skillMemo = map[string]skillMemo{}
		}
		s.skillMemo[id] = m
		s.skillMemoMu.Unlock()
	}
	sk := m.sk
	sk.Files = slices.Clone(m.sk.Files) // callers may change their copy
	return sk, true
}

type skillMemo struct {
	raw string // the record it came from
	sk  Skill
}

// SkillByID finds a skill.
func (s *Service) SkillByID(id string) (Skill, bool) {
	v, ok := s.recGet(recSkill, id)
	if !ok {
		return Skill{}, false
	}
	return s.parseSkill(id, v)
}

// VisibleSkill: who may see a skill. Shared ones everyone; others their
// owner and admins.
func VisibleSkill(sk Skill, userID string, admin bool) bool {
	return sk.Status == SkillShared || sk.Owner == userID || admin
}

// SkillUsableBy: may a bot use a skill? Shared ones, and its owner's own.
func SkillUsableBy(sk Skill, b Bot) bool {
	return sk.Status == SkillShared || (b.Owner != "" && sk.Owner == b.Owner)
}

// SaveSkill creates a skill (ID empty) or changes one. by is who saves it.
func (s *Service) SaveSkill(ctx context.Context, by string, admin bool, sk Skill) (Skill, error) {
	return s.saveSkill(ctx, by, admin, sk, nil)
}

// saveSkill: src is set only by installs (plugins.go); otherwise a skill
// keeps the source it has (people can't claim one).
func (s *Service) saveSkill(ctx context.Context, by string, admin bool, sk Skill, src *SkillSource) (Skill, error) {
	sk.Source = src
	sk.Name = strings.ToLower(strings.TrimSpace(sk.Name))
	sk.Title = strings.TrimSpace(sk.Title)
	sk.Description = strings.TrimSpace(sk.Description)
	sk.Instructions = strings.TrimSpace(sk.Instructions)
	switch {
	case !skillNameRe.MatchString(sk.Name):
		return Skill{}, inputErr("a skill's name is 2 to 41 lower-case letters, digits and dashes, like lease-review")
	case reservedSkills[sk.Name]:
		return Skill{}, inputErr("/%s is built in: choose another name", sk.Name)
	case sk.Description == "" || len(sk.Description) > 500:
		return Skill{}, inputErr("say in a sentence when the skill should be used (up to 500 characters)")
	case sk.Instructions == "" || utf8.RuneCountInString(sk.Instructions) > maxSkillInstructions:
		return Skill{}, inputErr("a skill needs instructions (up to %d characters)", maxSkillInstructions)
	case len(sk.Files) > maxSkillFiles:
		return Skill{}, inputErr("up to %d files per skill", maxSkillFiles)
	}
	total := 0
	for i, f := range sk.Files {
		f.Name = strings.TrimSpace(f.Name)
		if f.Name == "" || len(f.Name) > 200 || !utf8.ValidString(f.Text) {
			return Skill{}, inputErr("each file needs a name and text")
		}
		if !safeSkillFileName(f.Name) {
			return Skill{}, inputErr("%q isn't a file name a skill can have (no .., leading /, backslashes or control characters)", f.Name)
		}
		if f.Text == "" && f.Size > 0 { // a list's copy: saving it would empty the file
			return Skill{}, inputErr("that copy of the skill is out of date: open it again")
		}
		f.Size = 0
		total += utf8.RuneCountInString(f.Text)
		sk.Files[i] = f
	}
	if total > maxSkillFileChars {
		return Skill{}, inputErr("a skill's files can hold up to %d characters of text together", maxSkillFileChars)
	}
	if sk.Title == "" {
		sk.Title = strings.ReplaceAll(sk.Name, "-", " ")
		sk.Title = strings.ToUpper(sk.Title[:1]) + sk.Title[1:]
	}
	for _, other := range s.Skills() {
		if other.Name == sk.Name && other.ID != sk.ID {
			return Skill{}, inputErr("there's already a skill called /%s", sk.Name)
		}
	}
	now := time.Now().UTC()
	if sk.ID == "" {
		sk.ID, sk.Owner, sk.CreatedAt, sk.Status = ids.New(), by, now, SkillPrivate
	} else {
		old, ok := s.SkillByID(sk.ID)
		if !ok {
			return Skill{}, ErrNotFound
		}
		if old.Owner != by && !admin {
			return Skill{}, inputErr("only its owner or an admin can change a skill")
		}
		sk.Owner, sk.CreatedAt, sk.Status, sk.ReviewedBy = old.Owner, old.CreatedAt, old.Status, old.ReviewedBy
		if src == nil {
			sk.Source = old.Source
		}
		if sk.Status == SkillShared && !admin { // changed: an admin looks again
			sk.Status, sk.ReviewedBy = SkillPending, ""
		}
	}
	sk.UpdatedAt = now
	if err := s.recPut(ctx, recSkill, sk.ID, jsonString(sk)); err != nil {
		return Skill{}, err
	}
	return sk, nil
}

func (s *Service) ownSkill(id, by string, admin bool) (Skill, error) {
	sk, ok := s.SkillByID(id)
	if !ok {
		return Skill{}, ErrNotFound
	}
	if sk.Owner != by && !admin {
		return Skill{}, inputErr("only its owner or an admin can do that")
	}
	return sk, nil
}

// DeleteSkill removes a skill (bots that had it just don't any more).
func (s *Service) DeleteSkill(ctx context.Context, id, by string, admin bool) error {
	sk, err := s.ownSkill(id, by, admin)
	if err != nil {
		return err
	}
	if err := s.recDel(ctx, recSkill, id); err != nil {
		return err
	}
	if sk.Source != nil { // from a plugin: it stays deleted (plugins.go)
		s.dropFromInstall(ctx, sk.Source.Install, id)
	}
	return nil
}

// SkillShareResult is how sharing (or not) one of several skills went.
type SkillShareResult struct {
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Status string `json:"status,omitempty"` // as it is now
	Error  string `json:"error,omitempty"`
}

// ShareSkills shares several skills (an admin's are shared at once,
// others' are sent for review), or (share false) makes them private again,
// each only if the person may, as ShareSkill. Ones already that way are
// left as they are.
func (s *Service) ShareSkills(ctx context.Context, ids []string, by string, admin, share bool) ([]SkillShareResult, error) {
	if len(ids) == 0 {
		return nil, inputErr("choose some skills")
	}
	if len(ids) > maxBulkDelete {
		return nil, inputErr("that's more than %d skills at once", maxBulkDelete)
	}
	out := make([]SkillShareResult, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		r := SkillShareResult{ID: id}
		sk, ok := s.SkillByID(id)
		if !ok {
			r.Error = "it's gone"
			out = append(out, r)
			continue
		}
		r.Name, r.Status = sk.Name, string(sk.Status)
		already := (share && (sk.Status == SkillShared || (!admin && sk.Status == SkillPending))) || (!share && sk.Status == SkillPrivate)
		if !already {
			got, err := s.ShareSkill(ctx, id, by, admin, share)
			if err != nil {
				r.Error = err.Error()
			} else {
				r.Status = string(got.Status)
			}
		}
		out = append(out, r)
	}
	return out, nil
}

// maxBulkDelete is how many skills one request may delete.
const maxBulkDelete = 1000

// SkillDeleted is how deleting one of several skills went.
type SkillDeleted struct {
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"`
	Error string `json:"error,omitempty"`
}

// DeleteSkills deletes several skills, each only if the person may (their
// own; any, for admins). One that can't be deleted doesn't stop the rest.
func (s *Service) DeleteSkills(ctx context.Context, ids []string, by string, admin bool) ([]SkillDeleted, error) {
	if len(ids) == 0 {
		return nil, inputErr("choose some skills to delete")
	}
	if len(ids) > maxBulkDelete {
		return nil, inputErr("that's more than %d skills at once", maxBulkDelete)
	}
	out := make([]SkillDeleted, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		r := SkillDeleted{ID: id}
		if sk, ok := s.SkillByID(id); ok {
			r.Name = sk.Name
		}
		if err := s.DeleteSkill(ctx, id, by, admin); err != nil {
			r.Error = err.Error()
			if errors.Is(err, ErrNotFound) {
				r.Error = "it's gone already"
			}
		}
		out = append(out, r)
	}
	return out, nil
}

// ShareSkill asks for a skill to be shared (an admin's is shared at once),
// or (share false) makes it private again.
func (s *Service) ShareSkill(ctx context.Context, id, by string, admin, share bool) (Skill, error) {
	sk, err := s.ownSkill(id, by, admin)
	if err != nil {
		return Skill{}, err
	}
	switch {
	case !share:
		sk.Status = SkillPrivate
	case admin:
		sk.Status, sk.ReviewedBy = SkillShared, by
	default:
		sk.Status = SkillPending
	}
	sk.ReviewNote = ""
	sk.UpdatedAt = time.Now().UTC()
	return sk, s.recPut(ctx, recSkill, sk.ID, jsonString(sk))
}

// ReviewSkill: an admin approves sharing a skill, or turns it down (with a note).
func (s *Service) ReviewSkill(ctx context.Context, id, admin string, approve bool, note string) (Skill, error) {
	sk, ok := s.SkillByID(id)
	if !ok {
		return Skill{}, ErrNotFound
	}
	if sk.Status != SkillPending {
		return Skill{}, inputErr("that skill isn't waiting to be shared")
	}
	sk.ReviewedBy, sk.ReviewNote = admin, ""
	if approve {
		sk.Status = SkillShared
	} else {
		sk.Status, sk.ReviewNote = SkillPrivate, truncate(strings.TrimSpace(note), 500)
	}
	return sk, s.recPut(ctx, recSkill, sk.ID, jsonString(sk))
}

// botSkills are the skills a bot has and may use.
func (s *Service) botSkills(b Bot) []Skill {
	var out []Skill
	for _, id := range b.Skills {
		if sk, ok := s.SkillByID(id); ok && SkillUsableBy(sk, b) {
			out = append(out, sk)
		}
	}
	return out
}

// forgetUserSkills: a deleted person's private skills go; shared ones stay.
func (s *Service) forgetUserSkills(ctx context.Context, userID string) {
	for _, sk := range s.Skills() {
		if sk.Owner == userID && sk.Status != SkillShared {
			_ = s.recDel(ctx, recSkill, sk.ID)
		}
	}
}

// safeSkillFileName: a relative path that stays in the skill's folder
// (scripts put the files in containers by these names).
func safeSkillFileName(n string) bool {
	if n == "" || strings.HasPrefix(n, "/") || strings.ContainsAny(n, "\\:") {
		return false
	}
	for _, r := range n {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	for _, part := range strings.Split(n, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}
