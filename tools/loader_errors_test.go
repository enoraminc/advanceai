package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/enoraminc/advanceai/core"
)

func TestParseRiskLevel_SpellingAndOmission(t *testing.T) {
	for in, want := range map[string]core.RiskLevel{
		" Prohibited ": core.RiskProhibited, "LOW": core.RiskLow, "": core.RiskHigh, "lo": core.RiskHigh,
	} {
		if got := ParseRiskLevel(in); got != want {
			t.Errorf("ParseRiskLevel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDeclaredTool_WithoutExecutorFails(t *testing.T) {
	if _, err := NewDeclaredTool("1", "t", "", "", core.RiskLow).Execute(context.Background(), json.RawMessage(`{}`)); err == nil {
		t.Error("expected an error")
	}
}

func TestToolLoader_ReportsBrokenConfigAndLoadsTheRest(t *testing.T) {
	reg := NewRegistry()
	n, err := (&ToolLoader{}).LoadInto(reg, []Declaration{
		{Name: "broken", RiskLevel: "low", Enabled: true, ExecutionConfig: `{"endpoint":`},
		{Name: "nowhere", RiskLevel: "low", Enabled: true, ExecutionConfig: `{}`},
		{Name: "banned", RiskLevel: "Prohibited", Enabled: true},
		{Name: "good", RiskLevel: "low", Enabled: true, ExecutionConfig: `{"endpoint":"https://example.com/hook"}`},
	})
	if n != 1 || err == nil || !strings.Contains(err.Error(), "broken") || !strings.Contains(err.Error(), "nowhere") {
		t.Errorf("loaded %d, err = %v; want 1 and both problems named", n, err)
	}
	if _, err := reg.Get("good"); err != nil {
		t.Error(err)
	}
}
