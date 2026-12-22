package agent

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/enoraminc/advanceai/core"
	"github.com/enoraminc/advanceai/tools"
)

// stubScopedTool is a minimal tools.Tool for scope-isolation testing.
type stubScopedTool struct{ name string }

func (s *stubScopedTool) Name() string              { return s.name }
func (s *stubScopedTool) Description() string       { return "" }
func (s *stubScopedTool) Schema() json.RawMessage   { return json.RawMessage(`{}`) }
func (s *stubScopedTool) RiskLevel() core.RiskLevel { return core.RiskLow }
func (s *stubScopedTool) Execute(_ context.Context, _ json.RawMessage) (json.RawMessage, error) {
	return json.RawMessage(`null`), nil
}

// Tools of one agent must never be reachable from another.
func TestPerAgentToolBuilder_ScopesToolsPerAgent(t *testing.T) {
	billing := []tools.Tool{
		&stubScopedTool{name: "issue_refund"},
		&stubScopedTool{name: "get_invoice"},
	}
	project := []tools.Tool{
		&stubScopedTool{name: "task_save"},
		&stubScopedTool{name: "project_list"},
	}
	b := NewPerAgentToolBuilder(map[string]*ToolSet{
		"billing-agent": NewToolSet(billing...),
		"project-agent": NewToolSet(project...),
	})

	billingSet, err := b.BuildToolSet(context.Background(), "billing-agent")
	if err != nil {
		t.Fatalf("BuildToolSet billing: %v", err)
	}
	if _, ok := billingSet.Get("issue_refund"); !ok {
		t.Error("billing-agent missing issue_refund")
	}
	if _, ok := billingSet.Get("task_save"); ok {
		t.Error("SCOPE LEAK: billing-agent can see task_save")
	}

	projectSet, err := b.BuildToolSet(context.Background(), "project-agent")
	if err != nil {
		t.Fatalf("BuildToolSet project: %v", err)
	}
	if _, ok := projectSet.Get("task_save"); !ok {
		t.Error("project-agent missing task_save")
	}
	if _, ok := projectSet.Get("issue_refund"); ok {
		t.Error("SCOPE LEAK: project-agent can see issue_refund")
	}
}

func TestPerAgentToolBuilder_UnknownAgentGetsEmptySet(t *testing.T) {
	b := NewPerAgentToolBuilder(map[string]*ToolSet{
		"billing-agent": NewToolSet(&stubScopedTool{name: "issue_refund"}),
	})
	ts, err := b.BuildToolSet(context.Background(), "random-agent")
	if err != nil {
		t.Fatalf("BuildToolSet: %v", err)
	}
	if len(ts.List()) != 0 {
		t.Errorf("unknown agent should get empty ToolSet, got %d tools", len(ts.List()))
	}
}

// Map mutation after construction must not affect the builder. Guards the
// defensive copy in NewPerAgentToolBuilder.
func TestPerAgentToolBuilder_MapCopiedDefensively(t *testing.T) {
	m := map[string]*ToolSet{"a": NewToolSet(&stubScopedTool{name: "x"})}
	b := NewPerAgentToolBuilder(m)
	delete(m, "a")
	ts, err := b.BuildToolSet(context.Background(), "a")
	if err != nil {
		t.Fatalf("BuildToolSet: %v", err)
	}
	if _, ok := ts.Get("x"); !ok {
		t.Error("mutating source map affected builder — defensive copy missing")
	}
}

// Empty agent ID must get an empty set.
func TestPerAgentToolBuilder_EmptyAgentIDGetsEmptySet(t *testing.T) {
	b := NewPerAgentToolBuilder(map[string]*ToolSet{
		"billing-agent": NewToolSet(&stubScopedTool{name: "issue_refund"}),
	})
	ts, err := b.BuildToolSet(context.Background(), "")
	if err != nil {
		t.Fatalf("BuildToolSet: %v", err)
	}
	if len(ts.List()) != 0 {
		t.Errorf("empty agent id should get empty ToolSet, got %d tools", len(ts.List()))
	}
}
