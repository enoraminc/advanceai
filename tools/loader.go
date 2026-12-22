package tools

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/enoraminc/advanceai/core"
)

// Declaration describes a tool as data, for example a row in the host's
// database. ExecutionConfig is the JSON form of HTTPExecutor.
type Declaration struct {
	ID              string
	Name            string
	Description     string
	InputSchema     string
	RiskLevel       string
	Enabled         bool
	ExecutionConfig string
}

// ParseRiskLevel converts a declared risk level, ignoring case and surrounding
// space. A missing or unrecognized level counts as high.
func ParseRiskLevel(s string) core.RiskLevel {
	switch level := core.RiskLevel(s).Normalize(); level {
	case core.RiskLow, core.RiskMedium, core.RiskHigh, core.RiskProhibited:
		return level
	default:
		return core.RiskHigh
	}
}

// ToolLoader loads tool declarations into a Registry.
type ToolLoader struct{}

// LoadInto registers the enabled declarations and returns how many it added.
// Prohibited tools are skipped, and so are names already registered: built-in
// tools win. A declaration with a broken ExecutionConfig is left out and
// reported in the error; the others still load.
func (l *ToolLoader) LoadInto(registry *Registry, decls []Declaration) (int, error) {
	registered := 0
	var problems []error
	for _, d := range decls {
		risk := ParseRiskLevel(d.RiskLevel)
		if !d.Enabled || risk == core.RiskProhibited {
			slog.Debug("skipping tool", "tool", d.Name, "id", d.ID, "enabled", d.Enabled, "risk", risk)
			continue
		}
		tool := NewDeclaredTool(d.ID, d.Name, d.Description, d.InputSchema, risk)
		if d.ExecutionConfig != "" {
			var executor HTTPExecutor
			if err := json.Unmarshal([]byte(d.ExecutionConfig), &executor); err != nil {
				problems = append(problems, fmt.Errorf("tool %q: execution config: %w", d.Name, err))
				continue
			}
			if executor.Endpoint == "" {
				problems = append(problems, fmt.Errorf("tool %q: execution config has no endpoint", d.Name))
				continue
			}
			tool.WithExecutor(&executor)
		}
		if err := registry.Register(tool); err != nil {
			slog.Debug("skipping duplicate tool", "tool", d.Name, "id", d.ID)
			continue
		}
		registered++
	}
	return registered, errors.Join(problems...)
}
