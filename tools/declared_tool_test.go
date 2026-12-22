package tools

import (
	"encoding/json"
	"testing"

	"github.com/enoraminc/advanceai/core"
)

func TestDeclaredTool_Name(t *testing.T) {
	ft := NewDeclaredTool("tool-123", "web_search", "Search the web", `{"type":"object"}`, core.RiskMedium)
	if ft.Name() != "web_search" {
		t.Errorf("Name() = %q, want %q", ft.Name(), "web_search")
	}
}

func TestDeclaredTool_Description(t *testing.T) {
	ft := NewDeclaredTool("tool-123", "web_search", "Search the web", `{"type":"object"}`, core.RiskMedium)
	if ft.Description() != "Search the web" {
		t.Errorf("Description() = %q, want %q", ft.Description(), "Search the web")
	}
}

func TestDeclaredTool_Schema(t *testing.T) {
	schema := `{"type":"object","properties":{"query":{"type":"string"}}}`
	ft := NewDeclaredTool("tool-123", "web_search", "Search the web", schema, core.RiskLow)
	raw := ft.Schema()
	if string(raw) != schema {
		t.Errorf("Schema() = %q, want %q", string(raw), schema)
	}
}

func TestDeclaredTool_SchemaEmpty(t *testing.T) {
	ft := NewDeclaredTool("tool-123", "web_search", "Search the web", "", core.RiskLow)
	raw := ft.Schema()
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("Schema() returned invalid JSON: %v", err)
	}
}

func TestDeclaredTool_RiskLevel(t *testing.T) {
	ft := NewDeclaredTool("tool-123", "web_search", "Search the web", "{}", core.RiskHigh)
	if ft.RiskLevel() != core.RiskHigh {
		t.Errorf("RiskLevel() = %q, want %q", ft.RiskLevel(), core.RiskHigh)
	}
}

func TestDeclaredTool_ID(t *testing.T) {
	ft := NewDeclaredTool("tool-123", "web_search", "Search the web", "{}", core.RiskLow)
	if ft.ID() != "tool-123" {
		t.Errorf("ID() = %q, want %q", ft.ID(), "tool-123")
	}
}

func TestDeclaredTool_RegistersInRegistry(t *testing.T) {
	r := NewRegistry()
	ft := NewDeclaredTool("tool-123", "web_search", "Search the web", "{}", core.RiskLow)
	if err := r.Register(ft); err != nil {
		t.Fatalf("Register() failed: %v", err)
	}
	got, err := r.Get("web_search")
	if err != nil {
		t.Fatalf("Get() after Register() failed: %v", err)
	}
	if got.Name() != "web_search" {
		t.Errorf("got Name() = %q, want %q", got.Name(), "web_search")
	}
}
