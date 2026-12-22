// Package tools defines the Tool interface, a registry, and tools that are
// declared as data and executed over HTTP.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/enoraminc/advanceai/core"
)

// Tool represents a capability an agent can invoke.
type Tool interface {
	// Name returns the tool's unique name.
	Name() string

	// Description returns a human-readable description for the LLM.
	Description() string

	// Schema returns the JSON Schema for the tool's input parameters.
	Schema() json.RawMessage

	// RiskLevel returns the tool's risk classification.
	RiskLevel() core.RiskLevel

	// Execute runs the tool with the given input.
	Execute(ctx context.Context, input json.RawMessage) (json.RawMessage, error)
}

// Registry manages available tools and validates access.
type Registry struct {
	mu    sync.RWMutex
	tools map[string]Tool
}

// NewRegistry creates an empty tool registry.
func NewRegistry() *Registry {
	return &Registry{
		tools: make(map[string]Tool),
	}
}

// Register adds a tool to the registry.
func (r *Registry) Register(t Tool) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.tools[t.Name()]; exists {
		return fmt.Errorf("tool %q already registered", t.Name())
	}
	r.tools[t.Name()] = t
	return nil
}

// Replace overwrites an existing tool entry. Used to wrap an
// already registered tool.
func (r *Registry) Replace(name string, t Tool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tools[name] = t
}

// Remove deletes a tool from the registry by name. No-op if not found.
func (r *Registry) Remove(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.tools, name)
}

// Get retrieves a tool by name.
func (r *Registry) Get(name string) (Tool, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[name]
	if !ok {
		return nil, fmt.Errorf("tool %q not found", name)
	}
	return t, nil
}

// List returns all registered tools.
func (r *Registry) List() []Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()

	result := make([]Tool, 0, len(r.tools))
	for _, t := range r.tools {
		result = append(result, t)
	}
	return result
}

// AllowedFor returns the registered tools whose names are in allowedNames.
func (r *Registry) AllowedFor(allowedNames []string) []Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()

	allowed := make(map[string]bool, len(allowedNames))
	for _, name := range allowedNames {
		allowed[name] = true
	}

	result := make([]Tool, 0)
	for name, t := range r.tools {
		if allowed[name] {
			result = append(result, t)
		}
	}
	return result
}

// Clone creates a new Registry with copies of all currently registered tools.
func (r *Registry) Clone() *Registry {
	r.mu.RLock()
	defer r.mu.RUnlock()

	cloned := &Registry{
		tools: make(map[string]Tool, len(r.tools)),
	}
	for name, tool := range r.tools {
		cloned.tools[name] = tool
	}
	return cloned
}
