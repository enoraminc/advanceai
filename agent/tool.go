package agent

import (
	"encoding/json"
	"log/slog"

	"github.com/enoraminc/advanceai/llm"
	"github.com/enoraminc/advanceai/tools"
)

// ToolSet is an immutable snapshot of tools for one agent run.
// Unlike tools.Registry, it cannot be mutated after creation.
type ToolSet struct {
	tools []tools.Tool
	index map[string]tools.Tool
}

// NewToolSet creates an immutable ToolSet from the given tools.
func NewToolSet(tt ...tools.Tool) *ToolSet {
	ts := &ToolSet{
		tools: make([]tools.Tool, len(tt)),
		index: make(map[string]tools.Tool, len(tt)),
	}
	copy(ts.tools, tt)
	for _, t := range tt {
		ts.index[t.Name()] = t
	}
	return ts
}

// Get returns the tool with the given name, or false if not found.
func (ts *ToolSet) Get(name string) (tools.Tool, bool) {
	t, ok := ts.index[name]
	return t, ok
}

// List returns all tools in the set.
func (ts *ToolSet) List() []tools.Tool {
	out := make([]tools.Tool, len(ts.tools))
	copy(out, ts.tools)
	return out
}

// ToDefs converts the ToolSet to LLM tool definitions for provider calls.
func (ts *ToolSet) ToDefs() []llm.ToolDef {
	defs := make([]llm.ToolDef, 0, len(ts.tools))
	for _, t := range ts.tools {
		var schema any
		raw := t.Schema()
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &schema); err != nil {
				slog.Error("agent: invalid tool schema", "tool", t.Name(), "error", err)
				continue // skip this tool rather than sending broken schema
			}
		}
		defs = append(defs, llm.ToolDef{
			Name:        t.Name(),
			Description: t.Description(),
			InputSchema: schema,
		})
	}
	return defs
}

// Len returns the number of tools.
func (ts *ToolSet) Len() int {
	return len(ts.tools)
}
