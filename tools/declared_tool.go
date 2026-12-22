package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/enoraminc/advanceai/core"
)

// DeclaredTool is a tool described by data (a config file or database row)
// instead of Go code.
type DeclaredTool struct {
	id          string
	name        string
	description string
	schema      json.RawMessage
	riskLevel   core.RiskLevel
	executor    *HTTPExecutor
}

// NewDeclaredTool creates a DeclaredTool from its declared fields.
func NewDeclaredTool(id, name, description, inputSchema string, riskLevel core.RiskLevel) *DeclaredTool {
	schema := json.RawMessage(inputSchema)
	if inputSchema == "" {
		schema = json.RawMessage(`{"type":"object"}`)
	}
	return &DeclaredTool{
		id:          id,
		name:        name,
		description: description,
		schema:      schema,
		riskLevel:   riskLevel,
	}
}

func (f *DeclaredTool) ID() string                { return f.id }
func (f *DeclaredTool) Name() string              { return f.name }
func (f *DeclaredTool) Description() string       { return f.description }
func (f *DeclaredTool) Schema() json.RawMessage   { return f.schema }
func (f *DeclaredTool) RiskLevel() core.RiskLevel { return f.riskLevel }

// WithExecutor configures an HTTP execution backend for this tool.
func (f *DeclaredTool) WithExecutor(executor *HTTPExecutor) *DeclaredTool {
	f.executor = executor
	return f
}

// Execute delegates to the HTTP executor. Without one it returns an error.
func (f *DeclaredTool) Execute(ctx context.Context, input json.RawMessage) (json.RawMessage, error) {
	if f.executor == nil {
		return nil, fmt.Errorf("tool %q has no execution backend", f.name)
	}
	return f.executor.Execute(ctx, input)
}
