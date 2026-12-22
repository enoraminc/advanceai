package tools

import (
	"testing"

	"github.com/enoraminc/advanceai/core"
)

func TestParseRiskLevel(t *testing.T) {
	tests := []struct {
		input string
		want  core.RiskLevel
	}{
		{"low", core.RiskLow},
		{"medium", core.RiskMedium},
		{"high", core.RiskHigh},
		{"prohibited", core.RiskProhibited},
		{"", core.RiskHigh},
		{"unknown", core.RiskHigh},
	}
	for _, tt := range tests {
		got := ParseRiskLevel(tt.input)
		if got != tt.want {
			t.Errorf("ParseRiskLevel(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestToolLoader_LoadInto_EmptyList(t *testing.T) {
	loader := &ToolLoader{}
	registry := NewRegistry()

	count, err := loader.LoadInto(registry, nil)
	if err != nil {
		t.Fatalf("LoadInto() returned error: %v", err)
	}
	if count != 0 {
		t.Errorf("LoadInto(nil) = %d, want 0", count)
	}
}

func TestToolLoader_LoadInto_RegistersTools(t *testing.T) {
	loader := &ToolLoader{}
	registry := NewRegistry()

	docs := []Declaration{
		{ID: "id-1", Name: "search", Description: "Search the web", InputSchema: `{"type":"object"}`, RiskLevel: "low", Enabled: true},
		{ID: "id-2", Name: "code_exec", Description: "Execute code", InputSchema: `{"type":"object"}`, RiskLevel: "medium", Enabled: true},
	}

	count, err := loader.LoadInto(registry, docs)
	if err != nil {
		t.Fatalf("LoadInto() returned error: %v", err)
	}
	if count != 2 {
		t.Errorf("LoadInto() = %d, want 2", count)
	}

	tool, err := registry.Get("search")
	if err != nil {
		t.Fatalf("Get(search) failed: %v", err)
	}
	if tool.RiskLevel() != core.RiskLow {
		t.Errorf("search risk = %q, want %q", tool.RiskLevel(), core.RiskLow)
	}

	tool2, err := registry.Get("code_exec")
	if err != nil {
		t.Fatalf("Get(code_exec) failed: %v", err)
	}
	if tool2.RiskLevel() != core.RiskMedium {
		t.Errorf("code_exec risk = %q, want %q", tool2.RiskLevel(), core.RiskMedium)
	}
}

func TestToolLoader_LoadInto_SkipsDisabledTools(t *testing.T) {
	loader := &ToolLoader{}
	registry := NewRegistry()

	docs := []Declaration{
		{ID: "id-1", Name: "enabled_tool", Description: "Active", InputSchema: "{}", RiskLevel: "low", Enabled: true},
		{ID: "id-2", Name: "disabled_tool", Description: "Inactive", InputSchema: "{}", RiskLevel: "low", Enabled: false},
	}

	count, err := loader.LoadInto(registry, docs)
	if err != nil {
		t.Fatalf("LoadInto() returned error: %v", err)
	}
	if count != 1 {
		t.Errorf("LoadInto() = %d, want 1", count)
	}
	if _, err := registry.Get("disabled_tool"); err == nil {
		t.Error("disabled_tool should not be in registry")
	}
}

func TestToolLoader_LoadInto_SkipsDuplicateNames(t *testing.T) {
	loader := &ToolLoader{}
	registry := NewRegistry()

	_ = registry.Register(&mockTool{name: "search"})

	docs := []Declaration{
		{ID: "id-1", Name: "search", Description: "Duplicate", InputSchema: "{}", RiskLevel: "low", Enabled: true},
		{ID: "id-2", Name: "new_tool", Description: "New one", InputSchema: "{}", RiskLevel: "low", Enabled: true},
	}

	count, err := loader.LoadInto(registry, docs)
	if err != nil {
		t.Fatalf("LoadInto() returned error: %v", err)
	}
	if count != 1 {
		t.Errorf("LoadInto() = %d, want 1 (search is duplicate)", count)
	}
}

func TestToolLoader_LoadInto_SkipsProhibitedTools(t *testing.T) {
	loader := &ToolLoader{}
	registry := NewRegistry()

	docs := []Declaration{
		{ID: "id-1", Name: "safe_tool", Description: "OK", InputSchema: "{}", RiskLevel: "low", Enabled: true},
		{ID: "id-2", Name: "banned_tool", Description: "Bad", InputSchema: "{}", RiskLevel: "prohibited", Enabled: true},
	}

	count, err := loader.LoadInto(registry, docs)
	if err != nil {
		t.Fatalf("LoadInto() returned error: %v", err)
	}
	if count != 1 {
		t.Errorf("LoadInto() = %d, want 1 (prohibited excluded)", count)
	}
}
