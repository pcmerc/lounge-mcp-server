package chat

// Model check-up (Admin → Model providers → Check models). Ollama models
// pulled straight from Hugging Face sometimes come without a chat template;
// they then answer by writing both sides of a conversation. The check asks
// Ollama about each model; Fix makes a chat version (same weights, a
// template and stop words) and can move the bots that use the old one to
// it. Replies that ran past their turn (cut off in package llm) are counted
// per model, so the admin sees which model to check.

import (
	"context"
	"strings"
	"sync"
	"time"

	"mcpserver/internal/llm"
)

// RanOnNote counts a model's replies that ran past their turn.
type RanOnNote struct {
	Backend string    `json:"backend"`
	Model   string    `json:"model"`
	Count   int       `json:"count"`
	Last    time.Time `json:"last"`
}

var ranOnMu sync.Mutex

func (s *Service) noteRanOn(ctx context.Context, backend, model string) {
	ranOnMu.Lock()
	defer ranOnMu.Unlock()
	key := backend + "|" + model
	n := RanOnNote{Backend: backend, Model: model}
	if v, ok := s.recGet(recRanOn, key); ok {
		_ = jsonUnmarshal(v, &n)
	}
	n.Count++
	n.Last = time.Now().UTC()
	_ = s.recPut(context.WithoutCancel(ctx), recRanOn, key, jsonString(n))
	s.log.Printf("chat: %s on %s wrote past the end of its reply (cut off); check the model under Admin → Model providers", model, backend)
}

// RanOnNotes lists the models whose replies ran past their turn.
func (s *Service) RanOnNotes() []RanOnNote {
	var out []RanOnNote
	for _, v := range s.recEntries(recRanOn, "") {
		var n RanOnNote
		if jsonUnmarshal(v, &n) == nil {
			out = append(out, n)
		}
	}
	return out
}

// ollamaURL is an Ollama backend's address.
func (s *Service) ollamaURL(backend string) (string, error) {
	if p, ok := s.provider(backend); ok {
		if p.Kind != llm.KindOllama {
			return "", inputErr("only Ollama models can be checked")
		}
		return p.BaseURL, nil
	}
	if o, ok := s.models[backend].(*llm.Ollama); ok {
		return o.BaseURL, nil
	}
	return "", inputErr("only Ollama models can be checked")
}

// CheckModels asks an Ollama backend about each of its models.
func (s *Service) CheckModels(ctx context.Context, backend string) ([]llm.ModelCheck, error) {
	base, err := s.ollamaURL(backend)
	if err != nil {
		return nil, err
	}
	client := providerHTTP(30 * time.Second)
	infos, err := llm.ListModelInfo(ctx, client, llm.KindOllama, base, "")
	if err != nil {
		return nil, inputErr("%v", err)
	}
	if len(infos) > 80 {
		infos = infos[:80]
	}
	out := make([]llm.ModelCheck, len(infos))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, m := range infos {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			c, err := llm.CheckOllamaModel(ctx, client, base, m.Name)
			if err != nil {
				c = llm.ModelCheck{Model: m.Name, Problem: "couldn't check it: " + err.Error()}
			}
			out[i] = c
		}()
	}
	wg.Wait()
	return out, nil
}

// FixModel makes name, a chat version of from in the given format, and
// moves the bots using from to it when asked. It returns the bots moved.
func (s *Service) FixModel(ctx context.Context, backend, from, name, format string, moveBots bool) ([]string, error) {
	base, err := s.ollamaURL(backend)
	if err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)
	if err := llm.FixOllamaModel(ctx, providerHTTP(5*time.Minute), base, from, name, format); err != nil {
		return nil, inputErr("%v", err)
	}
	if p, ok := s.provider(backend); ok && len(p.Models) > 0 && !containsStr(p.Models, name) {
		p.Models = append(p.Models, name) // its list of offered models
		if _, err := s.SaveProvider(ctx, p); err != nil {
			return nil, err
		}
	}
	_ = s.recDel(ctx, recRanOn, backend+"|"+from)
	var moved []string
	if moveBots {
		bots, err := s.store.ListBots(ctx)
		if err != nil {
			return nil, err
		}
		for _, b := range bots {
			if b.Backend == backend && b.Model == from {
				b.Model = name
				if _, err := s.SaveBot(ctx, b); err != nil {
					return moved, err
				}
				moved = append(moved, b.Label())
			}
		}
	}
	return moved, nil
}
