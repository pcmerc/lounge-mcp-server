package chat

// Search by meaning. When an admin picks an embedding model (Admin → Model
// providers → Search by meaning: an Ollama model such as nomic-embed-text, or
// one on an OpenAI-compatible server), searches match what text means, not
// only its words:
//
//   - message search (the Search button, and bots' recall): the best word
//     matches anywhere, plus the latest few hundred messages of each
//     conversation searched, ranked by both;
//   - the passages bots read from long shared documents and from their
//     libraries.
//
// Word and meaning rankings are combined (reciprocal rank fusion), so exact
// names and numbers still count. Vectors are made once per text and kept as
// records (embed: <scope>/<hash>, scope being the conversation, or the bot's
// library document), made in the background as messages and documents
// arrive; they're deleted with what they came from, and all of them when the
// model changes. Encrypted messages are never sent to the model. Without a
// model, or when it doesn't answer, search works on words as before.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"mcpserver/internal/docs"
	"mcpserver/internal/embed"
	"mcpserver/internal/llm"
)

const (
	settingSemantic  = "semantic"
	queryEmbedTime   = 8 * time.Second
	rrfK             = 60
	fuseDepth        = 30  // from each ranking
	recentPerConv    = 300 // messages looked at by meaning, in one conversation
	recentConvs      = 25  // conversations, for "all my conversations"
	recentPerConvAll = 120
	embedNowBudget   = 96 // texts embedded while someone waits; the rest later
)

// SemanticConfig is the embedding model search uses.
type SemanticConfig struct {
	Provider string `json:"provider"` // a model provider's name (ollama or openai kind)
	Model    string `json:"model"`
}

// SemanticSettings is the configured model, if any.
func (s *Service) SemanticSettings() (SemanticConfig, bool) {
	var c SemanticConfig
	v := s.CachedSetting(settingSemantic)
	if v == "" || json.Unmarshal([]byte(v), &c) != nil || c.Provider == "" || c.Model == "" {
		return SemanticConfig{}, false
	}
	return c, true
}

func (s *Service) embedClient(c SemanticConfig) (*embed.Client, error) {
	p, ok := s.provider(c.Provider)
	if !ok {
		return nil, inputErr("there's no model provider called %q", c.Provider)
	}
	kind := ""
	switch p.Kind {
	case llm.KindOllama:
		kind = embed.KindOllama
	case llm.KindOpenAI:
		kind = embed.KindOpenAI
	default:
		return nil, inputErr("%s can't make embeddings: choose an Ollama or OpenAI-compatible provider", p.Name)
	}
	return &embed.Client{Kind: kind, BaseURL: p.BaseURL, APIKey: p.APIKey, Model: strings.TrimSpace(c.Model), HTTP: providerHTTP(2 * time.Minute)}, nil
}

// embedder is the client search uses now, or nil.
func (s *Service) embedder() *embed.Client {
	c, ok := s.SemanticSettings()
	if !ok {
		return nil
	}
	e, err := s.embedClient(c)
	if err != nil {
		return nil
	}
	return e
}

// SemanticOn reports whether search by meaning is set up.
func (s *Service) SemanticOn() bool { return s.embedder() != nil }

// TestSemantic embeds a sentence with a model, and says how long its vectors are.
func (s *Service) TestSemantic(ctx context.Context, c SemanticConfig) (int, error) {
	e, err := s.embedClient(c)
	if err != nil {
		return 0, err
	}
	vs, err := e.Embed(ctx, []string{"Where did we put the meeting notes?"})
	if err != nil {
		return 0, inputErr("%v", err)
	}
	if len(vs) != 1 || len(vs[0]) < 8 {
		return 0, inputErr("the model didn't return a vector; is it an embedding model?")
	}
	return len(vs[0]), nil
}

// SaveSemanticSettings sets the model (clear turns search by meaning off).
// A different model starts over: vectors from the old one are dropped.
func (s *Service) SaveSemanticSettings(ctx context.Context, c SemanticConfig, clear bool) (SemanticConfig, error) {
	old, had := s.SemanticSettings()
	if clear {
		if err := s.store.SetSetting(ctx, settingSemantic, ""); err != nil {
			return SemanticConfig{}, err
		}
		s.forgetSettings()
		_ = s.recDelPrefix(ctx, recEmbed, "")
		return SemanticConfig{}, nil
	}
	c.Provider, c.Model = strings.TrimSpace(c.Provider), strings.TrimSpace(c.Model)
	if c.Model == "" || len(c.Model) > 200 {
		return SemanticConfig{}, inputErr("enter the embedding model's name, e.g. nomic-embed-text")
	}
	if _, err := s.embedClient(c); err != nil {
		return SemanticConfig{}, err
	}
	if err := s.store.SetSetting(ctx, settingSemantic, jsonString(c)); err != nil {
		return SemanticConfig{}, err
	}
	s.forgetSettings()
	if !had || old != c {
		_ = s.recDelPrefix(ctx, recEmbed, "")
	}
	return c, nil
}

// ---------------------------------------------------------------- vectors

func textKey(scope, text string) string {
	h := sha256.Sum256([]byte(text))
	return scope + "/" + hex.EncodeToString(h[:12])
}

// vectors returns what's kept for each text (nil where there's none yet),
// embedding up to budget missing ones now and the rest in the background.
func (s *Service) vectors(ctx context.Context, e *embed.Client, scope string, texts []string, budget int) [][]float32 {
	out := make([][]float32, len(texts))
	var missing []int
	for i, t := range texts {
		if v, ok := s.recGet(recEmbed, textKey(scope, t)); ok {
			out[i] = embed.Unpack(v)
		} else {
			missing = append(missing, i)
		}
	}
	if len(missing) == 0 {
		return out
	}
	now := missing[:min(len(missing), budget)]
	later := missing[len(now):]
	if len(now) > 0 {
		batch := make([]string, len(now))
		for j, i := range now {
			batch[j] = texts[i]
		}
		if vs, err := e.Embed(ctx, batch); err == nil {
			for j, i := range now {
				out[i] = vs[j]
				_ = s.recPut(context.WithoutCancel(ctx), recEmbed, textKey(scope, texts[i]), embed.Pack(vs[j]))
			}
		} else {
			s.log.Printf("chat: embeddings: %v", err)
			later = missing
		}
	}
	if len(later) > 0 {
		rest := make([]string, len(later))
		for j, i := range later {
			rest[j] = texts[i]
		}
		s.embedLater(scope, rest)
	}
	return out
}

type embedJob struct {
	scope string
	texts []string
}

// embedLater makes vectors in the background, one batch at a time; when
// the queue is full the work is dropped (it's done when next needed).
func (s *Service) embedLater(scope string, texts []string) {
	if len(texts) == 0 || s.embedder() == nil {
		return
	}
	s.embedQOnce.Do(func() {
		s.embedQ = make(chan embedJob, 512)
		go func() {
			for j := range s.embedQ {
				s.embedNow(j.scope, j.texts)
			}
		}()
	})
	select {
	case s.embedQ <- embedJob{scope: scope, texts: texts}:
	default:
	}
}

// embedNow embeds texts that aren't kept yet (for the background queue).
func (s *Service) embedNow(scope string, texts []string) {
	e := s.embedder()
	if e == nil {
		return
	}
	var todo []string
	seen := map[string]bool{}
	for _, t := range texts {
		k := textKey(scope, t)
		if _, ok := s.recGet(recEmbed, k); ok || seen[k] || strings.TrimSpace(t) == "" {
			continue
		}
		seen[k] = true
		todo = append(todo, t)
	}
	for start := 0; start < len(todo); start += 32 {
		batch := todo[start:min(len(todo), start+32)]
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		vs, err := e.Embed(ctx, batch)
		cancel()
		if err != nil {
			s.log.Printf("chat: embeddings: %v", err)
			return
		}
		for i, t := range batch {
			_ = s.recPut(context.Background(), recEmbed, textKey(scope, t), embed.Pack(vs[i]))
		}
	}
}

// queryVector embeds what someone is searching for (quickly, or not at all).
func queryVector(ctx context.Context, e *embed.Client, q string) []float32 {
	ctx, cancel := context.WithTimeout(ctx, queryEmbedTime)
	defer cancel()
	vs, err := e.Embed(ctx, []string{q})
	if err != nil || len(vs) != 1 {
		return nil
	}
	return vs[0]
}

// fuse combines rankings (best first) by reciprocal rank.
func fuse(rankings ...[]string) []string {
	score := map[string]float64{}
	for _, r := range rankings {
		for i, k := range r {
			score[k] += 1 / float64(rrfK+i+1)
		}
	}
	keys := make([]string, 0, len(score))
	for k := range score {
		keys = append(keys, k)
	}
	sort.SliceStable(keys, func(i, j int) bool {
		if score[keys[i]] != score[keys[j]] {
			return score[keys[i]] > score[keys[j]]
		}
		return keys[i] < keys[j]
	})
	return keys
}

// byMeaning ranks items by how close their vectors are to q (best first),
// keeping those that are at all close.
func byMeaning(q []float32, vecs [][]float32, depth int) []int {
	type hit struct {
		i  int
		sc float64
	}
	var hits []hit
	for i, v := range vecs {
		if v == nil {
			continue
		}
		if sc := embed.Dot(q, v); sc > 0.2 {
			hits = append(hits, hit{i, sc})
		}
	}
	sort.SliceStable(hits, func(a, b int) bool { return hits[a].sc > hits[b].sc })
	out := make([]int, 0, min(depth, len(hits)))
	for _, h := range hits[:min(depth, len(hits))] {
		out = append(out, h.i)
	}
	return out
}

// ---------------------------------------------------------------- passages

// rankPassages picks the passages that best answer question: by words, and
// by meaning when a model is set up.
func (s *Service) rankPassages(ctx context.Context, scopeOf func(docs.Passage) string, passages []docs.Passage, question string, limit int) []docs.Passage {
	words := docs.Search(passages, question, fuseDepth)
	e := s.embedder()
	if e == nil || strings.TrimSpace(question) == "" || len(passages) == 0 {
		return words[:min(limit, len(words))]
	}
	q := queryVector(ctx, e, question)
	if q == nil {
		return words[:min(limit, len(words))]
	}
	key := func(p docs.Passage) string { return textKey("", p.DocID+"\x00"+p.Text) }
	vecs := make([][]float32, len(passages))
	groups := map[string][]int{}
	for i, p := range passages {
		sc := scopeOf(p)
		groups[sc] = append(groups[sc], i)
	}
	budget := embedNowBudget
	for sc, idxs := range groups {
		texts := make([]string, len(idxs))
		for j, i := range idxs {
			texts[j] = passages[i].Text
		}
		vs := s.vectors(ctx, e, sc, texts, budget)
		budget = max(0, budget-len(texts))
		for j, i := range idxs {
			vecs[i] = vs[j]
		}
	}
	idx := map[string]docs.Passage{}
	var wordKeys, meaningKeys []string
	for _, p := range words {
		k := key(p)
		idx[k] = p
		wordKeys = append(wordKeys, k)
	}
	for _, i := range byMeaning(q, vecs, fuseDepth) {
		k := key(passages[i])
		if _, ok := idx[k]; !ok {
			idx[k] = passages[i]
		}
		meaningKeys = append(meaningKeys, k)
	}
	var out []docs.Passage
	for _, k := range fuse(wordKeys, meaningKeys) {
		out = append(out, idx[k])
		if len(out) == limit {
			break
		}
	}
	return out
}

// embedPassages makes vectors for a document's passages in the background.
func (s *Service) embedPassages(scope, docID, name, text string, paged bool) {
	if s.embedder() == nil || text == "" {
		return
	}
	ps := docs.Chunk(docID, name, text, paged)
	texts := make([]string, len(ps))
	for i, p := range ps {
		texts[i] = p.Text
	}
	s.embedLater(scope, texts)
}

func libraryEmbedScope(bot, docID string) string   { return "lib:" + bot + ":" + docID }
func sharedEmbedScope(convID, docID string) string { return convID + "/doc:" + docID }
func messageEmbedScope(convID string) string       { return convID + "/m" }

// ---------------------------------------------------------------- messages

// SearchMessages finds messages by words, and by meaning when a model is
// set up (see the top of this file). Filters (person, dates, files,
// threads) narrow it; with filters and no words, it lists the newest
// messages that fit.
func (s *Service) SearchMessages(ctx context.Context, q SearchQuery) ([]Message, error) {
	done, err := s.searches.enter(ctx, searcher(q))
	if err != nil {
		return nil, err
	}
	defer done()
	limit := clampLimit(q.Limit, 10, 100)
	q.Query = strings.TrimSpace(q.Query)
	f := q.Filter
	filtered := f.Active()
	e := s.embedder()
	var words []Message
	if q.Query != "" {
		wq := q
		if e != nil || filtered {
			wq.Limit = 100
		}
		var err error
		if words, err = s.store.SearchMessages(ctx, wq); err != nil {
			return nil, err
		}
		words = f.keep(words)
	}
	if !filtered && (e == nil || q.Query == "") {
		return words[:min(limit, len(words))], nil
	}
	pool := s.searchPool(ctx, q, filtered, words)
	if q.Query == "" { // filters only: the newest that fit
		sort.SliceStable(pool, func(i, j int) bool {
			if !pool[i].CreatedAt.Equal(pool[j].CreatedAt) {
				return pool[i].CreatedAt.After(pool[j].CreatedAt)
			}
			return pool[i].Seq > pool[j].Seq // the same time (a coarse clock): the later one
		})
		return pool[:min(limit, len(pool))], nil
	}
	var qv []float32
	if e != nil {
		qv = queryVector(ctx, e, q.Query)
	}
	if qv == nil { // words only: what the store found, then recent messages with every word
		seen := map[string]bool{}
		for _, m := range words {
			seen[m.ID] = true
		}
		toks := strings.Fields(strings.ToLower(q.Query))
		for _, m := range pool {
			if seen[m.ID] || len(words) >= limit {
				continue
			}
			lc := strings.ToLower(m.Content)
			all := true
			for _, t := range toks {
				all = all && strings.Contains(lc, t)
			}
			if all {
				words = append(words, m)
				seen[m.ID] = true
			}
		}
		return words[:min(limit, len(words))], nil
	}
	// By meaning too: rank the pool against the question.
	byID := map[string]Message{}
	for _, m := range words {
		byID[m.ID] = m
	}
	var cands []Message
	group := map[string][]int{}
	for _, m := range pool {
		if IsEncrypted(m) || strings.TrimSpace(m.Content) == "" {
			continue
		}
		cands = append(cands, m)
		group[m.ConversationID] = append(group[m.ConversationID], len(cands)-1)
	}
	vecs := make([][]float32, len(cands))
	budget := embedNowBudget
	for cid, idxs := range group {
		texts := make([]string, len(idxs))
		for j, i := range idxs {
			texts[j] = cands[i].Content
		}
		vs := s.vectors(ctx, e, messageEmbedScope(cid), texts, budget)
		budget = max(0, budget-len(texts))
		for j, i := range idxs {
			vecs[i] = vs[j]
		}
	}
	var wordKeys, meaningKeys []string
	for _, m := range words {
		wordKeys = append(wordKeys, m.ID)
	}
	for _, i := range byMeaning(qv, vecs, fuseDepth) {
		meaningKeys = append(meaningKeys, cands[i].ID)
		if _, ok := byID[cands[i].ID]; !ok {
			byID[cands[i].ID] = cands[i]
		}
	}
	var out []Message
	for _, id := range fuse(wordKeys, meaningKeys) {
		out = append(out, byID[id])
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

// searchPool: the recent messages a search looks through itself (by
// meaning, or with filters), plus the word matches, filtered and without
// repeats.
func (s *Service) searchPool(ctx context.Context, q SearchQuery, filtered bool, words []Message) []Message {
	var convs []string
	if q.ConversationID != "" {
		convs = []string{q.ConversationID}
	} else {
		list, err := s.store.ListConversations(ctx, ConversationFilter{ParticipantKind: q.ParticipantKind, ParticipantID: q.ParticipantID, Limit: recentConvs})
		if err == nil {
			for _, c := range list {
				convs = append(convs, c.ID)
			}
		}
	}
	per := recentPerConv
	if len(convs) > 1 {
		per = recentPerConvAll
	}
	if filtered {
		per *= 2
	}
	seen := map[string]bool{}
	var out []Message
	add := func(m Message) {
		if seen[m.ID] || m.Kind != MsgMessage {
			return
		}
		seen[m.ID] = true
		m.Vector = nil
		out = append(out, m)
	}
	for _, cid := range convs {
		msgs, err := s.store.ListMessages(ctx, cid, MessageQuery{BeforeSeq: q.BeforeSeq, Limit: per})
		if err != nil {
			continue
		}
		for _, m := range q.Filter.keep(msgs) {
			add(m)
		}
	}
	for _, m := range words {
		add(m)
	}
	return out
}

// SearchFilter narrows a message search.
type SearchFilter struct {
	FromKind string // with FromID: who wrote it
	FromID   string
	After    time.Time // written on or after
	Before   time.Time // written before
	HasFile  bool      // with a picture, video, document or encrypted file
	Threads  string    // "only": replies in threads; "none": not in threads
}

// Active reports whether the filter narrows anything.
func (f SearchFilter) Active() bool {
	return f.FromID != "" || !f.After.IsZero() || !f.Before.IsZero() || f.HasFile || f.Threads != ""
}

func (f SearchFilter) keep(ms []Message) []Message {
	if !f.Active() {
		return ms
	}
	out := ms[:0:0]
	for _, m := range ms {
		switch {
		case f.FromID != "" && (m.AuthorKind != f.FromKind || m.AuthorID != f.FromID):
		case !f.After.IsZero() && m.CreatedAt.Before(f.After):
		case !f.Before.IsZero() && !m.CreatedAt.Before(f.Before):
		case f.HasFile && !hasFile(m):
		case f.Threads == "only" && ThreadOf(m) == "":
		case f.Threads == "none" && ThreadOf(m) != "":
		default:
			out = append(out, m)
		}
	}
	return out
}

func hasFile(m Message) bool {
	for _, k := range []string{"images", "docs", "e2e_files", "files"} {
		if _, ok := m.Data[k]; ok {
			return true
		}
	}
	return false
}

// embedMessage makes a new message's vector in the background.
func (s *Service) embedMessage(m Message) {
	if m.Kind != MsgMessage || IsEncrypted(m) || strings.TrimSpace(m.Content) == "" {
		return
	}
	s.embedLater(messageEmbedScope(m.ConversationID), []string{m.Content})
}
