package chat

// Automatic model fallback: a bot can list up to three backup models,
// tried in order when its own fails (the provider is down, times out, or is
// over its token limit). A local bot falls back to a cloud model only when
// an admin allows it (FeatureCloudFallback): otherwise a conversation meant
// to stay on your network could be sent to an outside service. The reply
// notes which model answered.

import (
	"context"
	"errors"
	"sync"

	"mcpserver/internal/llm"
)

const maxFallbacks = 3

// ModelChoice is a backend and (optionally) its model.
type ModelChoice struct {
	Backend string `json:"backend"`
	Model   string `json:"model,omitempty"`
}

func (m ModelChoice) label() string {
	if m.Model == "" {
		return m.Backend
	}
	return m.Backend + " · " + m.Model
}

// cloudBackend: the backend sends conversations outside your network.
func (s *Service) cloudBackend(name string) bool {
	p, ok := s.provider(name)
	return ok && p.Cloud
}

// checkFallbacks validates a bot's backups (on save).
func (s *Service) checkFallbacks(b *Bot) error {
	if len(b.Fallbacks) > maxFallbacks {
		return inputErr("bot %s: up to %d backup models", b.Name, maxFallbacks)
	}
	var keep []ModelChoice
	for _, f := range b.Fallbacks {
		if f.Backend == "" {
			continue
		}
		if len(f.Model) > 200 {
			return inputErr("bot %s: a backup model's name is too long", b.Name)
		}
		if _, ok := s.chatModel(f.Backend); !ok {
			return inputErr("bot %s: unknown backup backend %q", b.Name, f.Backend)
		}
		if f.Backend == b.Backend && f.Model == b.Model {
			continue // the same as its own
		}
		if !s.cloudBackend(b.Backend) && s.cloudBackend(f.Backend) && !s.FeatureOn(FeatureCloudFallback) {
			return inputErr("bot %s runs on your network, and %s is a cloud service: an admin has to allow local bots to fall back to cloud models (Settings) first", b.Name, f.Backend)
		}
		keep = append(keep, f)
	}
	b.Fallbacks = keep
	return nil
}

// botModel: the bot's model, with its backups when it has any.
func (s *Service) botModel(b Bot) (*fallbackModel, bool) {
	chain := []ModelChoice{{Backend: b.Backend, Model: b.Model}}
	for _, f := range b.Fallbacks {
		// Checked again here: the setting may have changed since the bot was saved.
		if !s.cloudBackend(b.Backend) && s.cloudBackend(f.Backend) && !s.FeatureOn(FeatureCloudFallback) {
			continue
		}
		chain = append(chain, f)
	}
	if _, ok := s.chatModel(b.Backend); !ok && len(chain) == 1 {
		return nil, false
	}
	return &fallbackModel{svc: s, chain: chain}, true
}

// fallbackModel tries each model in turn. Once a backup has answered, the
// rest of the reply (its tool rounds) stays with it.
type fallbackModel struct {
	svc   *Service
	chain []ModelChoice
	mu    sync.Mutex
	at    int // the model in use
}

// Used is the model that answered last, and whether it was a backup.
func (f *fallbackModel) Used() (ModelChoice, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.chain[f.at], f.at > 0
}

func (f *fallbackModel) Chat(ctx context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
	f.mu.Lock()
	start := f.at
	f.mu.Unlock()
	var firstErr error
	for i := start; i < len(f.chain); i++ {
		c := f.chain[i]
		cm, ok := f.svc.chatModel(c.Backend)
		if !ok {
			continue
		}
		r := req
		if i > 0 {
			r.Model = c.Model
		}
		resp, err := cm.Chat(ctx, r)
		if err == nil {
			f.mu.Lock()
			f.at = i
			f.mu.Unlock()
			if i > start {
				f.svc.log.Printf("chat: %s failed (%v); %s answered instead", f.chain[start].label(), firstErr, c.label())
			}
			return resp, nil
		}
		if firstErr == nil {
			firstErr = err
		}
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return resp, err // stopped: no backups
		}
	}
	if firstErr == nil {
		firstErr = errors.New("no model is available")
	}
	return llm.ChatResponse{}, firstErr
}

// current is the model in use now.
func (f *fallbackModel) current() llm.ChatModel {
	c, _ := f.Used()
	cm, _ := f.svc.chatModel(c.Backend)
	return cm
}

// Unload passes through to the model in use (reloading a stuck model).
func (f *fallbackModel) Unload(ctx context.Context, model string) error {
	if u, ok := f.current().(llm.Unloader); ok {
		return u.Unload(ctx, model)
	}
	return errors.ErrUnsupported
}
