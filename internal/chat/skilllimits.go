package chat

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"unicode"
)

// SkillLimits are set by admins (Skills → Skill settings).
type SkillLimits struct {
	// PerBot is how many skills a bot (or a console chat) may have.
	PerBot int `json:"per_bot,omitempty"` // default 200
	// Shortlist: without embeddings, the bot's model is asked which skill
	// fits a message from this many, chosen by the words they share with it
	// (so the question stays small however many skills a bot has).
	Shortlist int `json:"shortlist,omitempty"` // default 15
}

const (
	skillLimitsKey   = "skills.limits"
	defaultPerBot    = 200
	maxPerBot        = 1000
	defaultShortlist = 15
	maxShortlist     = 50
)

func (l SkillLimits) withDefaults() SkillLimits {
	if l.PerBot <= 0 {
		l.PerBot = defaultPerBot
	}
	if l.Shortlist <= 0 {
		l.Shortlist = defaultShortlist
	}
	return l
}

func (s *Service) SkillLimits() SkillLimits {
	var l SkillLimits
	_ = json.Unmarshal([]byte(s.settingValues()[skillLimitsKey]), &l)
	return l.withDefaults()
}

func (s *Service) SaveSkillLimits(ctx context.Context, l SkillLimits) error {
	if l.PerBot < 0 || l.PerBot > maxPerBot {
		return inputErr("a bot can have 1–%d skills", maxPerBot)
	}
	if l.Shortlist < 0 || l.Shortlist > maxShortlist || (l.Shortlist > 0 && l.Shortlist < 3) {
		return inputErr("the shortlist is 3–%d skills", maxShortlist)
	}
	b, _ := json.Marshal(l)
	if err := s.store.SetSetting(ctx, skillLimitsKey, string(b)); err != nil {
		return err
	}
	s.forgetSettings()
	return nil
}

// ---------------------------------------------------------------- the shortlist

var skillStopWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`the and for with that this from your you are was were have has had not but can could would should will
		what when where which who how why all any some into onto about than then them they their there here its it's our out use using
		make made get got want need please help just also only very more most such like each other been being does did doing done
		skill skills file files one two way thing things new`) {
		skillStopWords[w] = true
	}
}

// skillWords: a text's words, lowercased and roughly stemmed, without the
// common ones.
func skillWords(text string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if len([]rune(w)) < 3 || skillStopWords[w] {
			continue
		}
		out[stem(w)] = true
	}
	return out
}

func stem(w string) string {
	for _, suf := range []string{"ing", "ers", "ies", "ed", "er", "es", "s"} {
		if len(w) > len(suf)+3 && strings.HasSuffix(w, suf) {
			return strings.TrimSuffix(w, suf)
		}
	}
	return w
}

// shortlistSkills keeps the n skills whose name and description share the
// most words with the message (none if no skill shares any).
func shortlistSkills(have []Skill, text string, n int) []Skill {
	if len(have) <= n {
		return have
	}
	q := skillWords(text)
	type scored struct {
		i     int
		score float64
	}
	var list []scored
	for i, sk := range have {
		name := skillWords(strings.ReplaceAll(sk.Name, "-", " ") + " " + sk.Title)
		desc := skillWords(sk.Description)
		score := 0.0
		for w := range q {
			if name[w] {
				score += 2 // the name counts more than the description
			} else if desc[w] {
				score++
			}
		}
		if score > 0 {
			list = append(list, scored{i, score})
		}
	}
	sort.SliceStable(list, func(a, b int) bool { return list[a].score > list[b].score })
	if len(list) > n {
		list = list[:n]
	}
	out := make([]Skill, 0, len(list))
	for _, x := range list {
		out = append(out, have[x.i])
	}
	return out
}
