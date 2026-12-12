package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"mcpserver/internal/llm"
)

// Bot drafts: describe a bot in a sentence or two and a model fills in its
// handle, name, bio, persona, traits, look and default tools. Nothing is
// saved: the bot editor shows the result to check and change first.

// DefaultBotTools are switched on for new bots (those this server has).
// None: a new bot starts with every tool off, and its maker picks the ones
// it needs (bot editor → Tools).
var DefaultBotTools = []string{}

// BotDraftParams asks for a bot from a description.
type BotDraftParams struct {
	Description string `json:"description"`
	Backend     string `json:"backend"` // the model that writes it; empty = the first that isn't echo
	Model       string `json:"model,omitempty"`
	UserID      string `json:"user_id,omitempty"`
}

// BotDraft is a filled-in bot for the editor.
type BotDraft struct {
	Name         string   `json:"name"`
	DisplayName  string   `json:"display_name"`
	Bio          string   `json:"bio"`
	Persona      string   `json:"persona"`
	Traits       []string `json:"traits"`
	Avatar       string   `json:"avatar"`
	Color        string   `json:"color"`
	Appearance   string   `json:"appearance"`
	SystemPrompt string   `json:"system_prompt"`
	Tools        []string `json:"tools"`
	Backend      string   `json:"backend"`
	Model        string   `json:"model"`
}

const maxBotDescription = 2000

const botDraftInstructions = `You design characters for chatbots in a group chat app. From the user's description, invent one bot.
Reply with only a JSON object (no code fence, no other text) with exactly these keys:
"handle": a short lowercase id made of letters, digits, - or _, at most 24 characters, e.g. "chef-marco"
"display_name": the name people see, 1 to 3 words
"bio": one sentence of at most 150 characters for the bot directory
"persona": 3 to 6 sentences starting "You are", saying who the bot is: background, personality, how it talks, what it cares about and what it's good at
"traits": 3 to 6 short traits of 1 to 3 words each, like "dry humour"
"avatar": a single emoji that suits the bot
"color": a hex colour like "#3a7bd5" that suits the bot
"appearance": one sentence describing how the bot looks, for pictures of it
"system_prompt": one or two sentences of practical instructions for its replies (length, format), or ""
Follow the description closely and invent sensible details where it says nothing. Write in the language of the description.`

var (
	jsonObjRe  = regexp.MustCompile(`(?s)\{.*\}`)
	handleBad  = regexp.MustCompile(`[^a-z0-9_-]+`)
	hexColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

// DraftBot asks a model to fill in a bot from a description.
func (s *Service) DraftBot(ctx context.Context, p BotDraftParams) (BotDraft, error) {
	p.Description = strings.TrimSpace(p.Description)
	if p.Description == "" {
		return BotDraft{}, inputErr("describe the bot first")
	}
	if utf8.RuneCountInString(p.Description) > maxBotDescription {
		return BotDraft{}, inputErr("describe the bot in at most %d characters", maxBotDescription)
	}
	backend := p.Backend
	if backend == "" || backend == "echo" {
		for _, n := range s.backendNames() {
			if n != "echo" {
				backend = n
				if p.Backend == "echo" || p.Backend == "" {
					p.Model = "" // the echo bot's model doesn't apply elsewhere
				}
				break
			}
		}
	}
	cm, ok := s.chatModel(backend)
	if !ok || backend == "echo" {
		return BotDraft{}, inputErr("there's no model to write the bot with; add a model provider or run Ollama")
	}
	if p.UserID != "" {
		ctx = withUsageWho(ctx, "user:"+p.UserID)
	}
	ctx, cancel := context.WithTimeout(ctx, s.modelTime(3*time.Minute, backend))
	defer cancel()
	temp := 0.8
	msgs := []llm.ChatMessage{
		{Role: llm.RoleSystem, Content: botDraftInstructions},
		{Role: llm.RoleUser, Content: "Description: " + p.Description},
	}
	var raw map[string]any
	var used string
	for try := 0; try < 2; try++ {
		resp, err := cm.Chat(ctx, llm.ChatRequest{Model: p.Model, Messages: msgs, Temperature: &temp, MaxTokens: 1500})
		if err != nil {
			return BotDraft{}, fmt.Errorf("%s: %w", backend, err)
		}
		used = resp.Model
		if raw, err = parseDraftJSON(resp.Content); err == nil {
			break
		}
		if try == 1 {
			return BotDraft{}, inputErr("the model didn't describe a bot in the expected form; try again, or pick another model")
		}
		msgs = append(msgs, llm.ChatMessage{Role: llm.RoleAssistant, Content: resp.Content},
			llm.ChatMessage{Role: llm.RoleUser, Content: "That wasn't a JSON object with the keys asked for. Reply with only the JSON object."})
	}
	if used == "" {
		used = p.Model
	}
	d := s.cleanDraft(ctx, raw)
	// Small models sometimes leave the persona out: ask for just that.
	if d.Persona == "" {
		ask := []llm.ChatMessage{
			{Role: llm.RoleSystem, Content: "You write personas for chatbots. Reply with only the persona: 3 to 6 sentences starting \"You are\", saying who the bot is: background, personality, how it talks, what it cares about and what it's good at. No heading, no quotes, no list."},
			{Role: llm.RoleUser, Content: fmt.Sprintf("The bot: %s. %s\nDescription: %s", d.DisplayName, d.Bio, p.Description)},
		}
		if resp, err := cm.Chat(ctx, llm.ChatRequest{Model: p.Model, Messages: ask, Temperature: &temp, MaxTokens: 800}); err == nil {
			d.Persona = clipRunes(cleanPersona(resp.Content), 4000)
		}
	}
	d.Backend, d.Model = backend, used
	return d, nil
}

// cleanPersona drops wrapping a model may add around a plain-text persona.
func cleanPersona(t string) string {
	t = strings.TrimSpace(t)
	t = strings.TrimPrefix(strings.TrimPrefix(t, "```text"), "```")
	t = strings.TrimSuffix(t, "```")
	t = strings.TrimSpace(t)
	for _, prefix := range []string{"Persona:", "persona:", "**Persona:**", "**Persona**:"} {
		t = strings.TrimSpace(strings.TrimPrefix(t, prefix))
	}
	return strings.Trim(t, "\"“” ")
}

func parseDraftJSON(text string) (map[string]any, error) {
	m := jsonObjRe.FindString(text)
	if m == "" {
		return nil, errors.New("no JSON object")
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(m), &out); err != nil {
		return nil, err
	}
	out = normalizeKeys(out)
	if str(out["display_name"]) == "" && str(out["handle"]) == "" && str(out["persona"]) == "" {
		return nil, errors.New("missing keys")
	}
	return out, nil
}

// str reads a field however a model wrote it: a string, a list of
// sentences, or an object of parts ("background": …, "voice": …).
func str(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case []any:
		var parts []string
		for _, x := range t {
			if p := str(x); p != "" {
				parts = append(parts, p)
			}
		}
		return strings.Join(parts, " ")
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var parts []string
		for _, k := range keys {
			if p := str(t[k]); p != "" {
				parts = append(parts, p)
			}
		}
		return strings.Join(parts, " ")
	case float64, bool:
		return ""
	}
	return ""
}

// fieldAliases: other names models use for the keys asked for.
var fieldAliases = map[string][]string{
	"handle":        {"name", "username", "id", "slug"},
	"display_name":  {"displayname", "display name", "title", "full_name"},
	"bio":           {"tagline", "summary", "short_bio", "description"},
	"persona":       {"personality", "character", "backstory", "background", "persona_description", "profile", "about"},
	"traits":        {"personality_traits", "trait", "tags", "characteristics"},
	"avatar":        {"emoji", "icon", "avatar_emoji"},
	"color":         {"colour", "hex", "color_hex", "theme_color"},
	"appearance":    {"looks", "look", "visual_description", "physical_description"},
	"system_prompt": {"instructions", "reply_instructions", "systemprompt"},
}

// normalizeKeys lowercases keys and maps aliases onto the names asked for.
func normalizeKeys(raw map[string]any) map[string]any {
	low := map[string]any{}
	for k, v := range raw {
		low[strings.ToLower(strings.TrimSpace(strings.ReplaceAll(k, "-", "_")))] = v
	}
	for key, aliases := range fieldAliases {
		if str(low[key]) != "" || (key == "traits" && low[key] != nil) {
			continue
		}
		for _, a := range aliases {
			if v, ok := low[a]; ok && (str(v) != "" || key == "traits") {
				low[key] = v
				break
			}
		}
	}
	return low
}

// clipRunes keeps s within n bytes (the limits bots are checked against),
// cutting at a character boundary and marking the cut.
func clipRunes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n - len("…")
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimSpace(s[:cut]) + "…"
}

// cleanDraft makes whatever the model wrote fit the bot's rules.
func (s *Service) cleanDraft(ctx context.Context, raw map[string]any) BotDraft {
	d := BotDraft{
		DisplayName:  clipRunes(str(raw["display_name"]), 80),
		Bio:          clipRunes(str(raw["bio"]), 300),
		Persona:      clipRunes(str(raw["persona"]), 4000),
		Appearance:   clipRunes(str(raw["appearance"]), 1000),
		SystemPrompt: clipRunes(str(raw["system_prompt"]), 2000),
		Traits:       []string{},
	}
	// Handle: lowercase letters, digits, - and _, not taken yet.
	h := strings.ToLower(str(raw["handle"]))
	if h == "" {
		h = strings.ToLower(d.DisplayName)
	}
	h = strings.Trim(handleBad.ReplaceAllString(strings.ReplaceAll(h, " ", "-"), ""), "-_")
	if len(h) > 24 {
		h = strings.Trim(h[:24], "-_")
	}
	if h == "" {
		h = "bot"
	}
	d.Name = h
	for n := 2; n < 1000; n++ {
		if _, err := s.store.GetBot(ctx, d.Name); errors.Is(err, ErrNotFound) {
			break
		}
		d.Name = fmt.Sprintf("%s-%d", h, n)
	}
	if d.DisplayName == "" {
		d.DisplayName = h
	}
	if list, ok := raw["traits"].([]any); ok {
		for _, t := range list {
			if t := clipRunes(str(t), 40); t != "" && len(d.Traits) < 8 {
				d.Traits = append(d.Traits, t)
			}
		}
	} else if t := str(raw["traits"]); t != "" { // some models send "a, b, c"
		for _, part := range strings.Split(t, ",") {
			if part = clipRunes(strings.TrimSpace(part), 40); part != "" && len(d.Traits) < 8 {
				d.Traits = append(d.Traits, part)
			}
		}
	}
	// Avatar: the first emoji (or two letters) of what it sent.
	if a := str(raw["avatar"]); a != "" {
		r := []rune(a)
		end := 1
		for end < len(r) && end < 8 && (r[end] == 0x200D || r[end] == 0xFE0F || (r[end] >= 0x1F3FB && r[end] <= 0x1F3FF) || (end > 0 && r[end-1] == 0x200D)) {
			end++
		}
		d.Avatar = string(r[:end])
	}
	if c := str(raw["color"]); hexColorRe.MatchString(c) {
		d.Color = strings.ToLower(c)
	}
	d.Tools = s.defaultTools()
	return d
}

// defaultTools: DefaultBotTools this server can offer.
func (s *Service) defaultTools() []string {
	out := []string{}
	for _, name := range DefaultBotTools {
		if isMemoryTool(name) {
			if s.memory != nil {
				out = append(out, name)
			}
			continue
		}
		if s.tools != nil {
			if _, ok := s.tools.Get(name); ok {
				out = append(out, name)
			}
		}
	}
	return out
}

// DefaultTools lists the tools new bots start with.
func (s *Service) DefaultTools() []string { return s.defaultTools() }
