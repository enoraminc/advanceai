// Package llm defines the provider interface used by the agent loop, a
// registry that routes model IDs to providers, and adapters for Anthropic and
// Gemini.
package llm

import (
	"context"
	"fmt"
	"sync"

	"github.com/enoraminc/advanceai/core"
)

// ChatRequest holds the parameters for an LLM chat completion.
type ChatRequest struct {
	Model       string         `json:"model"`
	System      string         `json:"system"`
	Messages    []core.Message `json:"messages"`
	Tools       []ToolDef      `json:"tools,omitempty"`
	MaxTokens   int            `json:"max_tokens"`
	Temperature float64        `json:"temperature"`

	// SessionKey names one run of the agent loop. The Gemini adapter keeps the
	// model's own turns under it, because they carry thought signatures that
	// must be sent back; the Anthropic adapter ignores it. Use an unguessable
	// value and call SessionCleaner when the run ends.
	SessionKey string `json:"-"`

	// EnableWebSearch enables the provider's own web search. Only the Anthropic
	// adapter implements it (the web_search server-side tool); Gemini ignores it.
	EnableWebSearch bool `json:"-"`

	// ForceToolUse forces the model to call at least one tool instead of
	// responding with text. Maps to tool_choice:"any" (Anthropic) or
	// REQUIRED function calling mode (Gemini).
	ForceToolUse bool `json:"-"`
}

// ToolDef is a tool definition in the format expected by LLM APIs.
type ToolDef struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	InputSchema any    `json:"input_schema"` // JSON Schema object
}

// Provider abstracts different LLM backends (Anthropic, Gemini, etc.).
type Provider interface {
	// Name returns the provider identifier (e.g., "anthropic", "gemini").
	Name() string

	// Chat sends a chat completion request and returns a stream of events. The
	// stream ends with EventDone only when the model finished by itself. If it
	// was cut off, for example at the token limit, the stream ends with
	// EventError and an incomplete tool call is not emitted.
	Chat(ctx context.Context, req ChatRequest) (<-chan core.StreamEvent, error)

	// Embed generates an embedding vector for the given text.
	Embed(ctx context.Context, text string) ([]float32, error)

	// Models returns the list of model identifiers this provider supports.
	Models() []string
}

// SessionCleaner is an optional capability some providers implement to clean
// up per-request state keyed by ChatRequest.SessionKey. The ReAct loop uses
// SessionKey to let stateful providers (notably Gemini, which needs to preserve
// thought_signatures across function-call turns) carry context between
// iterations of the loop. After the loop exits, the handler should call
// ClearSession to free that state.
//
// Type-assert on this interface; providers that don't need cleanup simply
// don't implement it.
type SessionCleaner interface {
	ClearSession(key string)
}

// Registry manages multiple LLM providers and routes requests to the correct one.
type Registry struct {
	mu        sync.RWMutex
	providers map[string]Provider // keyed by provider name
	models    map[string]string   // model ID -> provider name
}

// NewRegistry creates an empty provider registry.
func NewRegistry() *Registry {
	return &Registry{
		providers: make(map[string]Provider),
		models:    make(map[string]string),
	}
}

// Register adds a provider and indexes its supported models.
func (r *Registry) Register(p Provider) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.providers[p.Name()] = p
	for _, model := range p.Models() {
		r.models[model] = p.Name()
	}
}

// ForModel returns the provider that handles the given model.
func (r *Registry) ForModel(model string) (Provider, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	providerName, ok := r.models[model]
	if !ok {
		return nil, fmt.Errorf("no provider registered for model %q", model)
	}
	return r.providers[providerName], nil
}

// Get returns a provider by name.
func (r *Registry) Get(name string) (Provider, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	p, ok := r.providers[name]
	if !ok {
		return nil, fmt.Errorf("provider %q not registered", name)
	}
	return p, nil
}

// Providers returns a snapshot of all registered providers. Returned
// order is unstable (map iteration); callers that need deterministic
// ordering should sort by Name().
func (r *Registry) Providers() []Provider {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Provider, 0, len(r.providers))
	for _, p := range r.providers {
		out = append(out, p)
	}
	return out
}
