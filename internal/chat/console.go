package chat

// Code: talking straight to a model, outside the rooms and direct
// chats. Each console chat is a private conversation (kind "console") with
// only its owner in it; the model answering is not a bot from the
// directory but one made up for the chat from its settings (which model,
// instructions, temperature, web search), kept in a record. Everything else
// is the ordinary machinery: messages, replies as they're written, try
// again, edit, attachments, and a code session as the chat's workspace
// (the made-up bot can always use one: it gets the code tools when the
// chat has a session).
//
// Admins turn it on, choose who may use it and which models it offers
// (Admin → Code).

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"mcpserver/internal/llm"
	"mcpserver/internal/tools"
)

const (
	ConvConsole    = "console"
	ConsoleBotName = "console" // the made-up bot's name (no real bot may take it)
	FeatureConsole = "console"

	consoleConfigKey = "console.config"
	recConsole       = "console" // conversation id → ConsoleChat

	maxConsoleModels = 200
	maxConsoleChats  = 2000 // per person
	maxConsoleSystem = 20000
)

// DefaultConsoleSystem is what the model is told when the chat has no
// instructions of its own (admins can change it).
const DefaultConsoleSystem = "You are a helpful assistant for programming and technical work. Be direct and accurate, " +
	"and say so when you're not sure. Use Markdown; put code in fenced code blocks with the language name."

// ConsoleModel is a model the console offers.
type ConsoleModel struct {
	Backend string `json:"backend"`
	Model   string `json:"model"`
	Label   string `json:"label,omitempty"`
}

func (m ConsoleModel) label() string {
	if m.Label != "" {
		return m.Label
	}
	return m.Model
}

// ConsoleConfig is set by admins.
type ConsoleConfig struct {
	Who    string         `json:"who"` // admins, groups or everyone
	Groups []string       `json:"groups,omitempty"`
	Models []ConsoleModel `json:"models"`
	System string         `json:"system,omitempty"` // default instructions ("" = DefaultConsoleSystem)
}

func (c *ConsoleConfig) Normalize() error {
	switch c.Who {
	case "", "admins":
		c.Who = "admins"
	case "groups", "everyone":
	default:
		return inputErr("who must be admins, groups or everyone")
	}
	if c.Who != "groups" {
		c.Groups = nil
	}
	if len(c.Models) > maxConsoleModels {
		return inputErr("that's more than %d models", maxConsoleModels)
	}
	seen := map[string]bool{}
	out := c.Models[:0:0]
	for _, m := range c.Models {
		m.Backend, m.Model, m.Label = strings.TrimSpace(m.Backend), strings.TrimSpace(m.Model), strings.TrimSpace(m.Label)
		if m.Backend == "" || m.Model == "" || seen[m.Backend+"\x00"+m.Model] {
			continue
		}
		if len(m.Model) > 200 || len(m.Label) > 80 {
			return inputErr("model names are at most 200 characters, and labels 80")
		}
		seen[m.Backend+"\x00"+m.Model] = true
		out = append(out, m)
	}
	c.Models = out
	c.System = strings.TrimSpace(c.System)
	if len(c.System) > maxConsoleSystem {
		return inputErr("the instructions are longer than %d characters", maxConsoleSystem)
	}
	return nil
}

func (s *Service) ConsoleConfig() ConsoleConfig {
	var c ConsoleConfig
	_ = json.Unmarshal([]byte(s.settingValues()[consoleConfigKey]), &c)
	_ = c.Normalize() // checked when it was saved; this fills in defaults
	return c
}

func (s *Service) SaveConsoleConfig(ctx context.Context, c ConsoleConfig) (ConsoleConfig, error) {
	if err := c.Normalize(); err != nil {
		return c, err
	}
	for _, m := range c.Models {
		if _, ok := s.chatModel(m.Backend); !ok {
			return c, inputErr("there's no model provider called %q", m.Backend)
		}
	}
	b, _ := json.Marshal(c)
	if err := s.store.SetSetting(ctx, consoleConfigKey, string(b)); err != nil {
		return c, err
	}
	s.forgetSettings()
	return c, nil
}

// CanUseConsole: it's on, and the person is allowed (admins always).
func (s *Service) CanUseConsole(userID string, admin bool) bool {
	if !s.FeatureOn(FeatureConsole) {
		return false
	}
	if admin {
		return true
	}
	c := s.ConsoleConfig()
	switch c.Who {
	case "everyone":
		return true
	case "groups":
		for _, g := range s.cachedGroups() {
			if slices.Contains(c.Groups, g.ID) && slices.Contains(g.Members, userID) {
				return true
			}
		}
	}
	return false
}

// ConsoleModels: the models on offer whose provider still exists.
func (s *Service) ConsoleModels() []ConsoleModel {
	out := []ConsoleModel{}
	for _, m := range s.ConsoleConfig().Models {
		if _, ok := s.chatModel(m.Backend); ok {
			out = append(out, m)
		}
	}
	return out
}

func (s *Service) consoleModel(backend, model string) (ConsoleModel, bool) {
	for _, m := range s.ConsoleModels() {
		if m.Backend == backend && m.Model == model {
			return m, true
		}
	}
	return ConsoleModel{}, false
}

// ConsoleChat is a console chat's settings.
type ConsoleChat struct {
	ID          string    `json:"id"`
	Owner       string    `json:"owner"`
	Title       string    `json:"title"`
	Backend     string    `json:"backend"`
	Model       string    `json:"model"`
	System      string    `json:"system,omitempty"`
	Temperature *float64  `json:"temperature,omitempty"`
	Web         bool      `json:"web,omitempty"`
	NoFiles     bool      `json:"no_files,omitempty"` // code stays in the reply instead of becoming files
	Tools       []string  `json:"tools,omitempty"`    // registry tools (and memory_add/search) the model may call
	Pictures    string    `json:"pictures,omitempty"` // picture generator ("" = none)
	Skills      []string  `json:"skills,omitempty"`   // skill IDs (the owner's own, or shared)
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (s *Service) ConsoleChatOf(convID string) (ConsoleChat, bool) {
	raw, ok := s.recGet(recConsole, convID)
	if !ok {
		return ConsoleChat{}, false
	}
	var c ConsoleChat
	if json.Unmarshal([]byte(raw), &c) != nil {
		return ConsoleChat{}, false
	}
	c.ID = convID
	return c, true
}

func (s *Service) putConsoleChat(ctx context.Context, c ConsoleChat) error {
	c.UpdatedAt = time.Now().UTC()
	b, _ := json.Marshal(c)
	return s.recPut(ctx, recConsole, c.ID, string(b))
}

// ConsoleChats lists someone's console chats, newest first.
func (s *Service) ConsoleChats(userID string) []ConsoleChat {
	out := []ConsoleChat{}
	for id, raw := range s.recEntries(recConsole, "") {
		var c ConsoleChat
		if json.Unmarshal([]byte(raw), &c) == nil && c.Owner == userID {
			c.ID = id
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b ConsoleChat) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return out
}

// NewConsoleChat starts a chat with one of the console's models.
func (s *Service) NewConsoleChat(ctx context.Context, user Participant, backend, model string) (Conversation, ConsoleChat, error) {
	if _, ok := s.consoleModel(backend, model); !ok {
		return Conversation{}, ConsoleChat{}, inputErr("that model isn't offered in the console")
	}
	if len(s.ConsoleChats(user.ID)) >= maxConsoleChats {
		return Conversation{}, ConsoleChat{}, inputErr("you have %d console chats: delete some first", maxConsoleChats)
	}
	user.Kind = KindUser
	if err := user.validate(); err != nil {
		return Conversation{}, ConsoleChat{}, err
	}
	conv, err := s.store.CreateConversation(ctx, Conversation{
		Kind: ConvConsole, Visibility: VisPrivate, Title: "New chat", CreatedBy: user.ID,
		Participants: []Participant{s.participantFor(ctx, user)},
	})
	if err != nil {
		return Conversation{}, ConsoleChat{}, err
	}
	c := ConsoleChat{ID: conv.ID, Owner: user.ID, Backend: backend, Model: model, CreatedAt: time.Now().UTC()}
	if err := s.putConsoleChat(ctx, c); err != nil {
		if derr := s.DeleteConversation(ctx, conv.ID); derr != nil {
			s.log.Printf("console: removing half-made chat %s: %v", conv.ID, derr)
		}
		return Conversation{}, ConsoleChat{}, err
	}
	return conv, c, nil
}

// ConsoleUpdate is a change to a chat's settings (nil: unchanged).
type ConsoleUpdate struct {
	Title       *string   `json:"title"`
	Backend     *string   `json:"backend"`
	Model       *string   `json:"model"`
	System      *string   `json:"system"`
	Temperature *float64  `json:"temperature"`
	NoTemp      bool      `json:"no_temperature"` // back to the model's own
	Web         *bool     `json:"web"`
	Files       *bool     `json:"files"`
	Tools       *[]string `json:"tools"`
	Pictures    *string   `json:"pictures"`
	Skills      *[]string `json:"skills"`
}

func (s *Service) UpdateConsoleChat(ctx context.Context, convID string, u ConsoleUpdate) (ConsoleChat, error) {
	c, ok := s.ConsoleChatOf(convID)
	if !ok {
		return c, inputErr("that isn't a console chat")
	}
	if u.Title != nil {
		t := strings.Join(strings.Fields(*u.Title), " ")
		if len(t) > 120 {
			return c, inputErr("the title is longer than 120 characters")
		}
		c.Title = t
	}
	if u.Backend != nil || u.Model != nil {
		b, m := c.Backend, c.Model
		if u.Backend != nil {
			b = *u.Backend
		}
		if u.Model != nil {
			m = *u.Model
		}
		if _, ok := s.consoleModel(b, m); !ok {
			return c, inputErr("that model isn't offered in the console")
		}
		c.Backend, c.Model = b, m
	}
	if u.System != nil {
		sys := strings.TrimSpace(*u.System)
		if len(sys) > maxConsoleSystem {
			return c, inputErr("the instructions are longer than %d characters", maxConsoleSystem)
		}
		c.System = sys
	}
	if u.NoTemp {
		c.Temperature = nil
	} else if u.Temperature != nil {
		t := *u.Temperature
		if t < 0 || t > 2 {
			return c, inputErr("temperature is between 0 and 2")
		}
		c.Temperature = &t
	}
	if u.Web != nil {
		c.Web = *u.Web
	}
	if u.Tools != nil {
		var list []string
		seen := map[string]bool{}
		for _, name := range *u.Tools {
			if seen[name] {
				continue
			}
			if _, ok := s.tools.Get(name); !ok && !(isMemoryTool(name) && s.memory != nil) && name != pollToolName {
				return c, inputErr("there's no tool called %q", name)
			}
			seen[name] = true
			list = append(list, name)
		}
		if len(list) > 40 {
			return c, inputErr("that's more than 40 tools")
		}
		c.Tools = list
	}
	if u.Pictures != nil {
		if *u.Pictures != "" {
			if _, err := s.store.GetImageBackend(ctx, *u.Pictures); err != nil {
				return c, inputErr("there's no picture generator called %q", *u.Pictures)
			}
		}
		c.Pictures = *u.Pictures
	}
	if u.Files != nil {
		c.NoFiles = !*u.Files
	}
	if u.Skills != nil {
		var list []string
		for _, id := range *u.Skills {
			sk, ok := s.SkillByID(id)
			if !ok || !SkillUsableBy(sk, Bot{Owner: c.Owner}) {
				return c, inputErr("that skill isn't yours or shared")
			}
			if !slices.Contains(list, id) {
				list = append(list, id)
			}
		}
		if max := s.SkillLimits().PerBot; len(list) > max {
			return c, inputErr("that's more than %d skills (an admin can change this under Skills → Skill settings)", max)
		}
		c.Skills = list
	}
	return c, s.putConsoleChat(ctx, c)
}

// titleConsoleChat names an untitled chat after its first message.
func (s *Service) titleConsoleChat(ctx context.Context, convID, content string) {
	c, ok := s.ConsoleChatOf(convID)
	if !ok || c.Title != "" {
		return
	}
	t := strings.Join(strings.Fields(strings.ReplaceAll(content, "```", " ")), " ")
	if t == "" {
		t = "Untitled"
	}
	c.Title = truncate(t, 60)
	_ = s.putConsoleChat(ctx, c)
}

// consoleBot is the model answering in a console chat, as a bot.
func (s *Service) consoleBot(ctx context.Context, conv *Conversation) (Bot, error) {
	c, ok := s.ConsoleChatOf(conv.ID)
	if !ok {
		return Bot{}, inputErr("this console chat's settings are missing")
	}
	owner, err := s.store.GetUser(ctx, c.Owner)
	if err != nil || !s.CanUseConsole(owner.ID, owner.IsAdmin) {
		return Bot{}, inputErr("Code isn't available to you any more")
	}
	m, ok := s.consoleModel(c.Backend, c.Model)
	if !ok {
		return Bot{}, inputErr("%s isn't offered in the console any more: pick another model", c.Model)
	}
	sys := c.System
	if sys == "" {
		sys = orStr(s.ConsoleConfig().System, DefaultConsoleSystem)
	}
	b := Bot{Name: ConsoleBotName, DisplayName: m.label(), Backend: m.Backend, Model: m.Model, SystemPrompt: sys,
		Temperature: c.Temperature, HistoryLimit: 80, MaxToolRounds: 8, Vision: VisionDirect, Code: true,
		Owner: c.Owner, Skills: c.Skills} // (skills: the owner's own and shared ones, as for a bot they made)
	if c.Web {
		b.WebSearch = WebTool
	}
	for _, t := range c.Tools { // admin-only tools only while the owner is an admin
		if !IsRestrictedTool(t) || owner.IsAdmin {
			b.Tools = append(b.Tools, t)
		}
	}
	if c.Pictures != "" && s.imagesEnabled() {
		if _, err := s.store.GetImageBackend(ctx, c.Pictures); err == nil {
			b.ImageBackend, b.ImageMode, b.ImageAuto = c.Pictures, ImageInline, "requests"
		}
	}
	// Files: whole files it writes (named code blocks, which work with any
	// model) go to the chat's project, one .zip of them all, and stay in the
	// reply too. With a working workspace they go there instead (the code
	// tools; see codeContext).
	cs, hasWS := s.CodeSessionOf(conv.ID)
	workspace := hasWS && cs.Status != "failed" && s.CodeOn()
	if !c.NoFiles && !workspace {
		b.Files = FilesBlocks
	}
	for _, be := range s.Backends() {
		if be.Name == m.Backend && be.Kind == llm.KindAnthropic {
			b.MaxTokens = 8192 // its API needs a number, and 1024 is short for code
		}
	}
	b.Profile.Avatar = "✦"
	return b, nil
}

// botIn is the bot called name in a conversation: in a console chat, its
// model.
func (s *Service) botIn(ctx context.Context, conv *Conversation, name string) (Bot, error) {
	if conv.Kind == ConvConsole {
		if name != ConsoleBotName {
			return Bot{}, inputErr("only the console's model answers here")
		}
		return s.consoleBot(ctx, conv)
	}
	return s.botByName(ctx, name)
}

// IsConsole reports whether a conversation is a console chat.
func IsConsole(c *Conversation) bool { return c != nil && c.Kind == ConvConsole }

// projectConv: for naming a console chat's project, the chat with its own
// title.
func (s *Service) projectConv(conv *Conversation) *Conversation {
	if conv.Kind != ConvConsole {
		return conv
	}
	c := *conv
	c.Title = "project"
	if cc, ok := s.ConsoleChatOf(conv.ID); ok && cc.Title != "" {
		c.Title = cc.Title
	}
	return &c
}

// consoleWorkspaceRule: in a console chat with a workspace, what the person
// asks for is made there.
const consoleWorkspaceRule = "\n\nThis chat has a workspace: scripts, programs and other files the person asks for belong in it. " +
	"Create them with workspace_write (or workspace_apply for several), then say in your reply which files you made, " +
	"and how to run them (or run them with run_command when that's useful). Don't only paste the code into the chat. " +
	"If you show a whole file in your reply, name it on the code block's first line, like ```python hello.py: it's saved to the workspace under that name. " +
	"If the person asks to put the files back (the workspace was reset, or files were deleted), use workspace_restore: it writes back every file you made in this chat."

// consoleBlocksToWorkspace: what a model pastes into its reply instead of
// writing it with workspace_write still gets into the workspace, through the
// same tool (so it's in the reply's undo step and follows the permission
// mode), and the reply keeps the code:
//   - a named code block (```python hello.py) is saved under its name;
//   - when nothing was written this turn, unnamed blocks get a name: the one
//     the person's request gives (hello.py), one made from the request
//     ("a script that prints hello" → hello.py), or, for a changed version,
//     the name the chat's last file in that language had.
func (s *Service) consoleBlocksToWorkspace(ctx context.Context, toolset map[string]tools.Tool, turn *codeTurn, history []Message, text string) string {
	if _, ok := toolset["workspace_write"]; !ok || turn == nil || turn.plan {
		return text
	}
	turn.mu.Lock()
	wrote := len(turn.changed) > 0
	turn.mu.Unlock()
	if !wrote {
		text = nameConsoleBlocks(text, history)
	}
	_, blocks := takeFileBlocks(text)
	var failed, saved []string
	for i, f := range blocks {
		raw, _ := json.Marshal(map[string]string{"path": f.Path, "content": string(f.Data)})
		if out, isErr := s.runTool(ctx, toolset, llm.ToolCall{ID: fmt.Sprintf("block%d", i), Name: "workspace_write", Arguments: raw}, nil, 0); isErr {
			failed = append(failed, f.Path+": "+truncate(out, 200))
		} else {
			saved = append(saved, "`"+f.Path+"`")
		}
	}
	if len(saved) > 0 && !wrote {
		text = strings.TrimSpace(text) + "\n\n*Saved in the workspace: " + strings.Join(saved, ", ") + ".*"
	}
	if len(failed) > 0 {
		text = strings.TrimSpace(text) + "\n\n(Not saved in the workspace: " + strings.Join(failed, "; ") + ")"
	}
	return text
}

var (
	consoleFenceRe = regexp.MustCompile("(?ms)^([ \\t]*```+)([^\\n`]*)\\n(.*?)\\n([ \\t]*```+)[ \\t]*$")
	askFileRe      = regexp.MustCompile(`(?i)\b(write|create|make|generate|build|give me|implement|draft|need|want|save|code up|put)\b[\s\S]*\b(script|program|file|app|application|tool|utility|module|class|function|cli|page|website|game|server|bot|hello world)s?\b`)
	reqFileRe      = regexp.MustCompile(`\b([A-Za-z_][\w-]*\.([A-Za-z0-9]{1,8}))\b`)
	shellLangs     = map[string]bool{"sh": true, "bash": true, "shell": true, "zsh": true, "console": true}
	langExt        = map[string]string{"python": "py", "py": "py", "python3": "py", "bash": "sh", "sh": "sh", "shell": "sh", "zsh": "sh",
		"javascript": "js", "js": "js", "node": "js", "typescript": "ts", "ts": "ts", "go": "go", "golang": "go", "ruby": "rb", "rb": "rb",
		"rust": "rs", "rs": "rs", "java": "java", "c": "c", "cpp": "cpp", "c++": "cpp", "csharp": "cs", "cs": "cs", "php": "php",
		"perl": "pl", "lua": "lua", "r": "R", "html": "html", "css": "css", "json": "json", "yaml": "yaml", "yml": "yaml", "toml": "toml",
		"sql": "sql", "powershell": "ps1", "ps1": "ps1", "kotlin": "kt", "swift": "swift", "dockerfile": "Dockerfile", "makefile": "Makefile"}
	nameStop = map[string]bool{}
)

func init() {
	for _, w := range strings.Fields(`a an the and or to of for in on with that which who it its this me my please can could would you your i we us
		write create make generate build give implement draft need want save code put new simple small quick basic tiny test sample example
		script scripts program programs file files app application tool utility module class function cli page website game server bot
		python python3 py bash shell sh zsh javascript js node typescript ts go golang ruby rust java c cpp php perl lua html css json yaml sql powershell
		prints print printing say says saying output outputs display displays show shows return returns should will just also then some one`) {
		nameStop[w] = true
	}
}

func extOf(lang string) string { return langExt[strings.ToLower(lang)] }

// guessFileName: from the request, a short name for a file with extension ext.
func guessFileName(request, ext string) string {
	if ext == "Dockerfile" || ext == "Makefile" {
		return ext
	}
	if ext == "html" {
		return "index.html"
	}
	var words []string
	for _, w := range regexp.MustCompile(`[A-Za-z][A-Za-z0-9]*`).FindAllString(strings.ToLower(request), -1) {
		if !nameStop[w] && len(words) < 3 {
			words = append(words, w)
		}
	}
	name := strings.Join(words, "_")
	if name == "" {
		name = "main"
		if ext == "sh" {
			name = "script"
		}
	}
	return name + "." + ext
}

// nameConsoleBlocks gives unnamed whole-file code blocks a file name (in
// their fence, so the reply shows it and takeFileBlocks picks them up).
func nameConsoleBlocks(text string, history []Message) string {
	var request string
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Kind == MsgMessage && history[i].AuthorKind == KindUser {
			request = history[i].Content
			break
		}
	}
	asked := askFileRe.MatchString(request) || reqFileRe.MatchString(request) && regexp.MustCompile(`(?i)\b(write|create|make|generate|build|give|implement|need|want|save)\b`).MatchString(request)
	// Earlier files of this chat, by extension: a changed version keeps its name.
	earlier := map[string]string{}
	for _, m := range history {
		if m.AuthorKind != KindBot || m.Kind != MsgMessage {
			continue
		}
		_, files := takeFileBlocks(m.Content)
		for _, f := range files {
			if e := path.Ext(f.Path); e != "" {
				earlier[e[1:]] = f.Path
			}
		}
	}
	// Unnamed blocks per extension (one per extension is taken as the file;
	// several of the same kind are examples unless the person asked).
	count, longest := map[string]int{}, map[string]string{}
	for _, m := range consoleFenceRe.FindAllStringSubmatch(text, -1) {
		if f := strings.Fields(m[2]); len(f) == 1 {
			if e := extOf(f[0]); e != "" {
				count[e]++
				if len(m[3]) > len(longest[e]) {
					longest[e] = m[3]
				}
			}
		}
	}
	used := map[string]bool{}
	return consoleFenceRe.ReplaceAllStringFunc(text, func(block string) string {
		m := consoleFenceRe.FindStringSubmatch(block)
		f := strings.Fields(m[2])
		if len(f) != 1 || strings.TrimSpace(m[3]) == "" {
			return block // named already, or no language
		}
		lang, body := f[0], m[3]
		ext := extOf(lang)
		if ext == "" {
			return block
		}
		if shellLangs[strings.ToLower(lang)] && !strings.HasPrefix(body, "#!") &&
			!(asked && regexp.MustCompile(`(?i)\b(bash|shell|sh)\b`).MatchString(request) && strings.Count(body, "\n") >= 2) {
			return block // commands to run, not a script
		}
		if count[ext] > 1 && body != longest[ext] {
			return block // several: the biggest is the file, the rest examples
		}
		var name string
		switch {
		case asked:
			for _, rm := range reqFileRe.FindAllStringSubmatch(request, -1) {
				if strings.EqualFold(rm[2], ext) {
					name = rm[1]
				}
			}
			if name == "" {
				name = guessFileName(request, ext)
			}
		case earlier[ext] != "" && count[ext] == 1:
			name = earlier[ext]
		default:
			return block
		}
		for base, i := strings.TrimSuffix(name, "."+ext), 2; used[name]; i++ {
			name = fmt.Sprintf("%s_%d.%s", base, i, ext)
		}
		used[name] = true
		return m[1] + lang + " " + name + "\n" + body + "\n" + m[4]
	})
}

// ConsoleBot is the model answering in a console chat, as a bot (for the
// "/" list and the like).
func (s *Service) ConsoleBot(ctx context.Context, conv *Conversation) (Bot, error) {
	return s.consoleBot(ctx, conv)
}
