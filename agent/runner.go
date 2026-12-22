package agent

import (
	"context"

	"github.com/enoraminc/advanceai/llm"
)

// ProviderRegistry resolves model names to providers.
type ProviderRegistry interface {
	ForModel(model string) (llm.Provider, error)
}

// ToolBuilder constructs a scoped ToolSet for each request.
type ToolBuilder interface {
	BuildToolSet(ctx context.Context, agentID string) (*ToolSet, error)
}

// StaticToolBuilder always returns the same ToolSet.
type StaticToolBuilder struct {
	Tools *ToolSet
}

// BuildToolSet returns the static ToolSet regardless of context or agentID.
func (b *StaticToolBuilder) BuildToolSet(_ context.Context, _ string) (*ToolSet, error) {
	return b.Tools, nil
}

// PerAgentToolBuilder returns a scoped ToolSet per agentID.
// AgentIDs not present in the map receive an empty ToolSet.
// Use this when tools should only be available to specific agents.
type PerAgentToolBuilder struct {
	byAgent map[string]*ToolSet
	empty   *ToolSet
}

// NewPerAgentToolBuilder creates a PerAgentToolBuilder from the given map.
// The map is copied to prevent external mutation.
func NewPerAgentToolBuilder(m map[string]*ToolSet) *PerAgentToolBuilder {
	copied := make(map[string]*ToolSet, len(m))
	for k, v := range m {
		copied[k] = v
	}
	return &PerAgentToolBuilder{byAgent: copied, empty: NewToolSet()}
}

// BuildToolSet returns the ToolSet registered for agentID, or an empty
// ToolSet if the agentID is not found.
func (b *PerAgentToolBuilder) BuildToolSet(_ context.Context, agentID string) (*ToolSet, error) {
	if ts, ok := b.byAgent[agentID]; ok {
		return ts, nil
	}
	return b.empty, nil
}

// Runner holds the minimal dependencies for handling chat requests.
type Runner struct {
	Providers   ProviderRegistry
	ToolBuilder ToolBuilder
	Sessions    SessionStore
	Middleware  []ToolMiddleware

	// MaxTokens caps each model response. Zero means the provider's default. A
	// response that hits the cap ends the run with an error.
	MaxTokens int

	// DefaultModel is used when the request doesn't specify one.
	DefaultModel string
	// DefaultAgenticModel is used by workflow/agentdispatch when the agent does
	// not name a model, so that tool-heavy runs can use a different model from
	// plain chat. Empty falls back to DefaultModel.
	DefaultAgenticModel string
	// DefaultSystemPrompt is used when no agent-specific prompt is configured.
	DefaultSystemPrompt string
	// ModelForAgent overrides the default model for specific agent IDs. A model
	// named in the request still wins.
	ModelForAgent map[string]string
	// SystemPromptForAgent overrides DefaultSystemPrompt for specific agent IDs.
	SystemPromptForAgent map[string]string
}
