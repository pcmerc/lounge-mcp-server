package chat

// Using skills in a reply (skills.go): which one, and how it reaches the bot.
//
//   - "/name …" at the start of the message picks that skill (one the bot
//     has); "/research …" or "research: …" asks for research (research.go).
//   - Otherwise, when the bot has skills, the one that fits the message:
//     by meaning when search by meaning is set up, else the bot's model is
//     asked (one short extra call), and it may say none fits.
//
// The chosen skill's instructions and files go into the bot's instructions
// for that reply only, and the reply notes which skill it used.

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"mcpserver/internal/embed"
	"mcpserver/internal/llm"
)

const (
	skillMatchScore  = 0.45  // how close (by meaning) a skill's description must be
	maxSkillPrompt   = 40000 // characters of a skill's instructions and files per reply
	skillPickTimeout = 30 * time.Second
)

var slashRe = regexp.MustCompile(`^\s*/([a-z0-9][a-z0-9-]{1,40})(?:\s|$)`)

// slashesRe: the /names a message starts with ("/lease-review /client-memo
// sum this up"): each is a skill to use, in that order.
var slashesRe = regexp.MustCompile(`^\s*(?:/[a-z0-9][a-z0-9-]{1,40}(?:\s+|$))+`)
var slashNameRe = regexp.MustCompile(`/([a-z0-9][a-z0-9-]{1,40})`)

// maxSkillsPerReply: skills one reply may use (asked for, matched or loaded).
const maxSkillsPerReply = 3

// leadingSlashes: the names a message starts with, without repeats.
func leadingSlashes(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range slashNameRe.FindAllStringSubmatch(slashesRe.FindString(text), -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	return out
}

var researchPrefixRe = regexp.MustCompile(`(?i)^\s*(?:research:|/research(?:\s|$))`)

// skillUse is what a reply used, for its message.
type skillUse struct {
	Skill    *Skill
	How      string   // "asked" (/name) or "matched"
	Research bool     // /research or research:
	More     []*Skill // more asked for (/a /b …), after Skill
}

// all: the skills this reply uses, in order.
func (u skillUse) all() []*Skill {
	if u.Skill == nil {
		return nil
	}
	return append([]*Skill{u.Skill}, u.More...)
}

// pickSkill decides which skill (if any) this reply uses.
func (s *Service) pickSkill(ctx context.Context, b Bot, cm llm.ChatModel, history []Message) skillUse {
	asker := lastAsker(history, b)
	if asker == nil || asker.AuthorKind != KindUser || IsEncrypted(*asker) {
		return skillUse{}
	}
	text := asker.Content
	use := skillUse{Research: researchPrefixRe.MatchString(text)}
	have := s.botSkills(b)
	// "/a /b do this": each of the bot's skills named, in order (up to three).
	for _, name := range leadingSlashes(text) {
		if name == "research" {
			use.Research = true
			continue
		}
		for i := range have {
			if have[i].Name != name {
				continue
			}
			switch {
			case use.Skill == nil:
				use.Skill, use.How = &have[i], "asked"
			case len(use.More)+1 < maxSkillsPerReply:
				use.More = append(use.More, &have[i])
			}
		}
	}
	if use.Skill != nil {
		return use
	}
	if len(have) == 0 || use.Research {
		return use
	}
	if sk := s.matchSkill(ctx, have, text); sk != nil {
		use.Skill, use.How = sk, "matched"
		return use
	}
	if s.embedder() != nil { // by meaning nothing was close: none fits
		return use
	}
	// Without embeddings the model is asked, from a shortlist: the skills
	// that share the most words with the message (skilllimits.go).
	short := shortlistSkills(have, text, s.SkillLimits().Shortlist)
	if len(short) == 0 {
		return use
	}
	if sk := askForSkill(ctx, cm, b, short, text); sk != nil {
		use.Skill, use.How = sk, "matched"
	}
	return use
}

// matchSkill compares the message with each skill's description by meaning.
func (s *Service) matchSkill(ctx context.Context, have []Skill, text string) *Skill {
	e := s.embedder()
	if e == nil {
		return nil
	}
	q := queryVector(ctx, e, truncate(text, 2000))
	if q == nil {
		return nil
	}
	best, score := -1, skillMatchScore
	for i, sk := range have {
		vs := s.vectors(ctx, e, "skill:"+sk.ID, []string{sk.Title + ": " + sk.Description}, 1)
		if len(vs) == 1 && vs[0] != nil {
			if d := embed.Dot(q, vs[0]); d > score {
				best, score = i, d
			}
		}
	}
	if best < 0 {
		return nil
	}
	return &have[best]
}

// askForSkill asks the bot's model which skill fits (or none).
func askForSkill(ctx context.Context, cm llm.ChatModel, b Bot, have []Skill, text string) *Skill {
	var list strings.Builder
	for _, sk := range have {
		fmt.Fprintf(&list, "- %s: %s\n", sk.Name, sk.Description)
	}
	temp := 0.0
	qctx, cancel := context.WithTimeout(ctx, skillPickTimeout)
	defer cancel()
	resp, err := cm.Chat(qctx, llm.ChatRequest{Model: b.Model, Temperature: &temp, MaxTokens: 20, Messages: []llm.ChatMessage{
		{Role: llm.RoleSystem, Content: "You choose which skill (a set of instructions) fits a request, if any."},
		{Role: llm.RoleUser, Content: "Skills:\n" + list.String() + "\nRequest:\n" + truncate(text, 2000) +
			"\n\nWhich one skill is clearly meant for this request? Reply with only its name, or NONE if none clearly fits."}}})
	if err != nil {
		return nil
	}
	got := strings.ToLower(strings.Trim(strings.TrimSpace(strings.SplitN(cleanPrompt(resp.Content), "\n", 2)[0]), "`\"'./ "))
	for i := range have {
		if have[i].Name == got {
			return &have[i]
		}
	}
	return nil
}

// skillPrompt is what the bot is told for a reply that uses skills. With
// several, they share the room (maxSkillPrompt) fairly; what doesn't fit,
// the bot reads with skill_file.
func skillPrompt(use skillUse) string {
	list := use.all()
	if len(list) == 0 {
		return ""
	}
	var b strings.Builder
	if len(list) == 1 {
		sk := list[0]
		fmt.Fprintf(&b, "\n\nSkill for this reply: %s (/%s).", sk.Title, sk.Name)
		if use.How == "asked" {
			fmt.Fprintf(&b, " The person asked for it by starting their message with /%s.", sk.Name)
		}
		b.WriteString(" Follow its instructions for this reply:")
		writeSkill(&b, sk, maxSkillPrompt)
		return b.String()
	}
	names := make([]string, len(list))
	for i, sk := range list {
		names[i] = "/" + sk.Name
	}
	fmt.Fprintf(&b, "\n\nSkills for this reply, as the person asked by starting their message with %s: follow all of them, in that order "+
		"(the first for what to do, the later ones as they say; where they disagree, the earlier one wins unless the person said otherwise).", strings.Join(names, " "))
	for _, sk := range list {
		fmt.Fprintf(&b, "\n\n## Skill %s (/%s)", sk.Title, sk.Name)
		writeSkill(&b, sk, maxSkillPrompt/len(list))
	}
	return b.String()
}

// writeSkill adds a skill's instructions and files within room characters.
func writeSkill(b *strings.Builder, sk *Skill, room int) {
	instr := sk.Instructions
	if len(instr) > room-300 {
		instr = truncate(instr, room-300) + fmt.Sprintf("\n(The rest of /%s's instructions didn't fit here: read SKILL.md with skill_file.)", sk.Name)
	}
	b.WriteString("\n\n" + instr)
	left := room - len(instr)
	if len(sk.Files) > 0 && left > 500 {
		b.WriteString("\n\nThe skill's reference files (use them as the instructions say):")
		for _, f := range sk.Files {
			if left <= 200 {
				fmt.Fprintf(b, "\n\n(%s and more files were left out here: too long. Read them with skill_file when you need them.)", f.Name)
				break
			}
			t := truncate(f.Text, left-100)
			fmt.Fprintf(b, "\n\n=== %s ===\n%s", f.Name, t)
			left -= len(t) + len(f.Name) + 10
		}
	} else if len(sk.Files) > 0 {
		fmt.Fprintf(b, "\n\n(/%s has %d reference files: read them with skill_file when you need them.)", sk.Name, len(sk.Files))
	}
}

// data is what the reply keeps about the skill it used.
// lastUserText: what the person last asked this bot (for choosing which of
// its skills to offer).
func lastUserText(history []Message, b Bot) string {
	if m := lastAsker(history, b); m != nil && m.AuthorKind == KindUser && !IsEncrypted(*m) {
		return m.Content
	}
	return ""
}

// abilitiesNote tells the bot what it can actually do here, so it doesn't
// guess from what language models generally can't do.
func (s *Service) abilitiesNote(ctx context.Context, b Bot, tools []llm.ToolDef, webOn bool, skills []Skill) string {
	var can []string
	switch {
	case !webOn || b.webMode() == WebOff:
		can = append(can, "You can't search the web in this chat; if someone asks you to, say so (an admin can turn web search on for you).")
	case b.webMode() == WebTool:
		can = append(can, "You can search the web and read web pages with your web_search and read_web_page tools: use them for anything current, specific or that you're unsure of.")
	case b.webMode() == WebResearch:
		can = append(can, "You can search the web: for questions that need it, the Lounge researches before you reply (several searches, reading the most useful pages) and gives you the sources. People can also ask for research by starting a message with research:.")
	default:
		can = append(can, "You can search the web: for questions that need current information, the Lounge searches before you reply and gives you the results. People can ask for deeper research by starting a message with research:.")
	}
	if len(skills) > 0 {
		names := make([]string, len(skills))
		for i, sk := range skills {
			names[i] = "/" + sk.Name + " (" + sk.Description + ")"
		}
		can = append(can, "You have skills (sets of instructions the Lounge gives you when a request fits one, or when someone starts a message with its /name): "+strings.Join(names, "; ")+".")
	}
	var named []string
	for _, d := range tools {
		if d.Name != webSearchToolName && d.Name != readPageToolName {
			named = append(named, d.Name)
		}
	}
	if len(named) > 0 {
		can = append(can, "Your other tools: "+strings.Join(named, ", ")+".")
	}
	if len(s.Library(b.Name)) > 0 {
		can = append(can, "You have a reference library of documents; passages that match the conversation are given to you.")
	}
	return "\n\nWhat you can do here (when asked about your abilities, answer from this, not from what you assume about AI models):\n- " + strings.Join(can, "\n- ")
}
