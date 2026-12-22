package agent

import (
	"encoding/json"
	"testing"

	"github.com/enoraminc/advanceai/agent/agenttest"
)

func TestToolSet_GetExists(t *testing.T) {
	tool := &agenttest.StubTool{Name_: "echo", Description_: "echoes input"}
	ts := NewToolSet(tool)

	got, ok := ts.Get("echo")
	if !ok {
		t.Fatal("expected tool to be found")
	}
	if got.Name() != "echo" {
		t.Fatalf("got name %q, want %q", got.Name(), "echo")
	}
}

func TestToolSet_GetMissing(t *testing.T) {
	ts := NewToolSet()

	_, ok := ts.Get("missing")
	if ok {
		t.Fatal("expected tool not to be found")
	}
}

func TestToolSet_List(t *testing.T) {
	a := &agenttest.StubTool{Name_: "a"}
	b := &agenttest.StubTool{Name_: "b"}
	ts := NewToolSet(a, b)

	list := ts.List()
	if len(list) != 2 {
		t.Fatalf("got %d tools, want 2", len(list))
	}
	if list[0].Name() != "a" || list[1].Name() != "b" {
		t.Fatalf("unexpected tool order: %q, %q", list[0].Name(), list[1].Name())
	}

	// Verify List returns a copy (mutation doesn't affect original).
	list[0] = nil
	if ts.tools[0] == nil {
		t.Fatal("List did not return a defensive copy")
	}
}

func TestToolSet_ToDefs(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"x":{"type":"string"}}}`)
	tool := &agenttest.StubTool{
		Name_:        "greet",
		Description_: "says hello",
		Schema_:      schema,
	}
	ts := NewToolSet(tool)

	defs := ts.ToDefs()
	if len(defs) != 1 {
		t.Fatalf("got %d defs, want 1", len(defs))
	}
	if defs[0].Name != "greet" {
		t.Fatalf("got name %q, want %q", defs[0].Name, "greet")
	}
	if defs[0].Description != "says hello" {
		t.Fatalf("got description %q, want %q", defs[0].Description, "says hello")
	}
	if defs[0].InputSchema == nil {
		t.Fatal("expected InputSchema to be non-nil")
	}
}

func TestToolSet_Empty(t *testing.T) {
	ts := NewToolSet()

	if ts.Len() != 0 {
		t.Fatalf("got Len %d, want 0", ts.Len())
	}
	if len(ts.List()) != 0 {
		t.Fatal("expected empty list")
	}
	if len(ts.ToDefs()) != 0 {
		t.Fatal("expected empty defs")
	}
}
