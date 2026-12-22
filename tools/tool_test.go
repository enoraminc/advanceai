package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/enoraminc/advanceai/core"
)

// mockTool is a test implementation of the Tool interface.
type mockTool struct {
	name        string
	description string
	schema      json.RawMessage
	riskLevel   core.RiskLevel
	execResult  json.RawMessage
	execErr     error
}

func (m *mockTool) Name() string              { return m.name }
func (m *mockTool) Description() string       { return m.description }
func (m *mockTool) Schema() json.RawMessage   { return m.schema }
func (m *mockTool) RiskLevel() core.RiskLevel { return m.riskLevel }
func (m *mockTool) Execute(_ context.Context, _ json.RawMessage) (json.RawMessage, error) {
	return m.execResult, m.execErr
}

func TestNewRegistry(t *testing.T) {
	r := NewRegistry()
	if r == nil {
		t.Fatal("NewRegistry() returned nil")
	}
	if len(r.tools) != 0 {
		t.Errorf("expected empty tools map, got %d entries", len(r.tools))
	}
}

func TestRegister_Success(t *testing.T) {
	r := NewRegistry()
	tool := &mockTool{name: "test_tool", description: "A test tool"}

	err := r.Register(tool)
	if err != nil {
		t.Fatalf("Register() returned unexpected error: %v", err)
	}

	// Verify the tool was registered.
	got, err := r.Get("test_tool")
	if err != nil {
		t.Fatalf("Get() after Register() returned error: %v", err)
	}
	if got.Name() != "test_tool" {
		t.Errorf("Get().Name() = %q, want %q", got.Name(), "test_tool")
	}
}

func TestRegister_DuplicateReturnsError(t *testing.T) {
	r := NewRegistry()
	tool1 := &mockTool{name: "dup_tool"}
	tool2 := &mockTool{name: "dup_tool"}

	if err := r.Register(tool1); err != nil {
		t.Fatalf("first Register() failed: %v", err)
	}
	err := r.Register(tool2)
	if err == nil {
		t.Fatal("expected error on duplicate Register(), got nil")
	}
}

func TestRegister_MultipleToolsWithDifferentNames(t *testing.T) {
	r := NewRegistry()
	tools := []*mockTool{
		{name: "tool_a"},
		{name: "tool_b"},
		{name: "tool_c"},
	}

	for _, tool := range tools {
		if err := r.Register(tool); err != nil {
			t.Fatalf("Register(%q) failed: %v", tool.name, err)
		}
	}

	list := r.List()
	if len(list) != 3 {
		t.Errorf("List() returned %d tools, want 3", len(list))
	}
}

func TestGet_NotFound(t *testing.T) {
	r := NewRegistry()

	_, err := r.Get("nonexistent")
	if err == nil {
		t.Fatal("expected error for nonexistent tool, got nil")
	}
}

func TestGet_ReturnsCorrectTool(t *testing.T) {
	r := NewRegistry()
	_ = r.Register(&mockTool{name: "alpha", description: "Alpha tool"})
	_ = r.Register(&mockTool{name: "beta", description: "Beta tool"})

	got, err := r.Get("beta")
	if err != nil {
		t.Fatalf("Get(beta) failed: %v", err)
	}
	if got.Description() != "Beta tool" {
		t.Errorf("Get(beta).Description() = %q, want %q", got.Description(), "Beta tool")
	}
}

func TestList_EmptyRegistry(t *testing.T) {
	r := NewRegistry()
	list := r.List()
	if len(list) != 0 {
		t.Errorf("List() on empty registry returned %d tools, want 0", len(list))
	}
}

func TestList_ReturnsAllRegisteredTools(t *testing.T) {
	r := NewRegistry()
	_ = r.Register(&mockTool{name: "tool1"})
	_ = r.Register(&mockTool{name: "tool2"})
	_ = r.Register(&mockTool{name: "tool3"})

	list := r.List()
	if len(list) != 3 {
		t.Errorf("List() returned %d tools, want 3", len(list))
	}

	names := make(map[string]bool)
	for _, tool := range list {
		names[tool.Name()] = true
	}
	for _, want := range []string{"tool1", "tool2", "tool3"} {
		if !names[want] {
			t.Errorf("List() missing tool %q", want)
		}
	}
}

func TestAllowedFor_EmptyAllowList(t *testing.T) {
	r := NewRegistry()
	_ = r.Register(&mockTool{name: "tool_a"})
	_ = r.Register(&mockTool{name: "tool_b"})

	// Empty allowed list means no tools are allowed.
	result := r.AllowedFor([]string{})
	if len(result) != 0 {
		t.Errorf("AllowedFor(empty) returned %d tools, want 0", len(result))
	}
}

func TestAllowedFor_SubsetOfTools(t *testing.T) {
	r := NewRegistry()
	_ = r.Register(&mockTool{name: "tool_a"})
	_ = r.Register(&mockTool{name: "tool_b"})
	_ = r.Register(&mockTool{name: "tool_c"})

	result := r.AllowedFor([]string{"tool_a", "tool_c"})
	if len(result) != 2 {
		t.Fatalf("AllowedFor([tool_a, tool_c]) returned %d tools, want 2", len(result))
	}

	names := make(map[string]bool)
	for _, tool := range result {
		names[tool.Name()] = true
	}
	if !names["tool_a"] || !names["tool_c"] {
		t.Errorf("AllowedFor result missing expected tools, got: %v", names)
	}
	if names["tool_b"] {
		t.Error("AllowedFor result should not include tool_b")
	}
}

func TestAllowedFor_NonexistentToolNameIgnored(t *testing.T) {
	r := NewRegistry()
	_ = r.Register(&mockTool{name: "real_tool"})

	result := r.AllowedFor([]string{"real_tool", "fake_tool"})
	if len(result) != 1 {
		t.Errorf("AllowedFor with nonexistent name returned %d tools, want 1", len(result))
	}
}

func TestAllowedFor_AllToolsAllowed(t *testing.T) {
	r := NewRegistry()
	_ = r.Register(&mockTool{name: "tool_a"})
	_ = r.Register(&mockTool{name: "tool_b"})

	result := r.AllowedFor([]string{"tool_a", "tool_b"})
	if len(result) != 2 {
		t.Errorf("AllowedFor(all) returned %d tools, want 2", len(result))
	}
}

func TestRegistry_ConcurrentAccess(t *testing.T) {
	r := NewRegistry()
	done := make(chan struct{})

	// Register tools concurrently.
	go func() {
		for i := 0; i < 100; i++ {
			_ = r.Register(&mockTool{name: "concurrent_" + string(rune('a'+i%26)) + string(rune('0'+i/26))})
		}
		done <- struct{}{}
	}()

	// Read tools concurrently.
	go func() {
		for i := 0; i < 100; i++ {
			_ = r.List()
		}
		done <- struct{}{}
	}()

	<-done
	<-done
}

func TestClone_CopiesAllTools(t *testing.T) {
	r := NewRegistry()
	_ = r.Register(&mockTool{name: "tool_a"})
	_ = r.Register(&mockTool{name: "tool_b"})

	cloned := r.Clone()
	if len(cloned.List()) != 2 {
		t.Errorf("Clone().List() has %d tools, want 2", len(cloned.List()))
	}
}

func TestClone_IsIndependent(t *testing.T) {
	r := NewRegistry()
	_ = r.Register(&mockTool{name: "tool_a"})

	cloned := r.Clone()
	_ = cloned.Register(&mockTool{name: "tool_b"})

	if len(r.List()) != 1 {
		t.Errorf("original registry has %d tools after clone mutation, want 1", len(r.List()))
	}
	if len(cloned.List()) != 2 {
		t.Errorf("cloned registry has %d tools, want 2", len(cloned.List()))
	}
}
