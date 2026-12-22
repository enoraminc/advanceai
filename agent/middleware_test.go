package agent

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/enoraminc/advanceai/agent/agenttest"
	"github.com/enoraminc/advanceai/core"
	"github.com/enoraminc/advanceai/tools"
)

// recordingSink implements AuditSink, records entries.
type recordingSink struct {
	entries []AuditEntry
}

func (s *recordingSink) LogToolCall(_ context.Context, e AuditEntry) {
	s.entries = append(s.entries, e)
}

func allowAll(context.Context, string, core.RiskLevel) (bool, bool)      { return true, false }
func denyAll(context.Context, string, core.RiskLevel) (bool, bool)       { return false, false }
func askAlways(context.Context, string, core.RiskLevel) (bool, bool)     { return true, true }
func approveAll(context.Context, string, json.RawMessage) (bool, error)  { return true, nil }
func approveNone(context.Context, string, json.RawMessage) (bool, error) { return false, nil }
func approveErr(context.Context, string, json.RawMessage) (bool, error) {
	return true, errors.New("approval desk closed")
}

// newStub creates a StubTool with a fixed name and output.
func newStub(name string, output json.RawMessage, err error) *agenttest.StubTool {
	return &agenttest.StubTool{
		Name_:  name,
		Output: output,
		Err:    err,
	}
}

func TestWithAudit_LogsCall(t *testing.T) {
	sink := &recordingSink{}
	output := json.RawMessage(`{"result":"ok"}`)
	input := json.RawMessage(`{"x":1}`)

	tool := newStub("my_tool", output, nil)
	wrapped := WithAudit(sink)(tool)

	out, err := wrapped.Execute(context.Background(), input)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(out) != string(output) {
		t.Errorf("output mismatch: got %s, want %s", out, output)
	}
	if len(sink.entries) != 1 {
		t.Fatalf("expected 1 audit entry, got %d", len(sink.entries))
	}

	e := sink.entries[0]
	if e.ToolName != "my_tool" {
		t.Errorf("ToolName: got %q, want %q", e.ToolName, "my_tool")
	}
	if string(e.Input) != string(input) {
		t.Errorf("Input: got %s, want %s", e.Input, input)
	}
	if string(e.Output) != string(output) {
		t.Errorf("Output: got %s, want %s", e.Output, output)
	}
	if e.Error != nil {
		t.Errorf("Error: got %v, want nil", e.Error)
	}
	if e.Duration < 0 {
		t.Errorf("Duration: expected >= 0, got %v", e.Duration)
	}
	if e.Timestamp.IsZero() {
		t.Error("Timestamp: expected non-zero")
	}
}

func TestWithAudit_LogsError(t *testing.T) {
	sink := &recordingSink{}
	stubErr := errors.New("tool exploded")
	input := json.RawMessage(`{}`)

	tool := newStub("fail_tool", nil, stubErr)
	wrapped := WithAudit(sink)(tool)

	out, err := wrapped.Execute(context.Background(), input)
	if !errors.Is(err, stubErr) {
		t.Errorf("error: got %v, want %v", err, stubErr)
	}
	if out != nil {
		t.Errorf("output: got %s, want nil", out)
	}
	if len(sink.entries) != 1 {
		t.Fatalf("expected 1 audit entry, got %d", len(sink.entries))
	}

	e := sink.entries[0]
	if e.Error == nil {
		t.Error("expected Error to be set in audit entry")
	}
	if e.Output != nil {
		t.Errorf("expected nil Output in audit entry, got %s", e.Output)
	}
}

func TestWithToolPolicy(t *testing.T) {
	for _, tt := range []struct {
		name    string
		policy  ToolPolicy
		approve Approver
		runs    bool
	}{
		{"allowed", allowAll, nil, true},
		{"denied", denyAll, approveAll, false},
		{"approved", askAlways, approveAll, true},
		{"not approved", askAlways, approveNone, false},
		{"nobody to ask", askAlways, nil, false},
		{"approval failed", askAlways, approveErr, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tool := newStub("wire", json.RawMessage(`{}`), nil)
			_, err := WithToolPolicy(tt.policy, tt.approve)(tool).Execute(context.Background(), json.RawMessage(`{}`))
			if ran := len(tool.Calls) == 1; ran != tt.runs {
				t.Errorf("tool ran = %v, want %v", ran, tt.runs)
			}
			if errors.Is(err, tools.ErrRefused) == tt.runs {
				t.Errorf("err = %v", err)
			}
		})
	}
}

// The first middleware is the outermost: a refused call never reaches the audit
// middleware behind it.
func TestApplyMiddleware_FirstIsOutermost(t *testing.T) {
	sink := &recordingSink{}
	tool := newStub("t", json.RawMessage(`{"v":1}`), nil)
	wrapped, _ := ApplyMiddleware(NewToolSet(tool), WithToolPolicy(denyAll, nil), WithAudit(sink)).Get("t")
	if _, err := wrapped.Execute(context.Background(), json.RawMessage(`{}`)); !errors.Is(err, tools.ErrRefused) {
		t.Errorf("err = %v, want a refusal", err)
	}
	if len(sink.entries) != 0 || len(tool.Calls) != 0 {
		t.Errorf("audit entries = %d, tool calls = %d, want none", len(sink.entries), len(tool.Calls))
	}
}

// TestApplyMiddleware_AllowedChain verifies audit fires when security allows.
func TestApplyMiddleware_AllowedChain(t *testing.T) {
	sink := &recordingSink{}
	output := json.RawMessage(`{"v":1}`)
	tool := newStub("t", output, nil)
	ts := NewToolSet(tool)

	wrapped := ApplyMiddleware(ts, WithToolPolicy(allowAll, nil), WithAudit(sink))

	wt, _ := wrapped.Get("t")
	_, _ = wt.Execute(context.Background(), json.RawMessage(`{}`))

	if len(sink.entries) != 1 {
		t.Errorf("expected 1 audit entry, got %d", len(sink.entries))
	}
	if len(tool.Calls) != 1 {
		t.Errorf("expected 1 tool call, got %d", len(tool.Calls))
	}
}

func TestWithAudit_LogsEvenOnToolError(t *testing.T) {
	sink := &recordingSink{}
	stubErr := errors.New("disk full")
	input := json.RawMessage(`{"key":"val"}`)

	tool := newStub("flakey", nil, stubErr)
	wrapped := WithAudit(sink)(tool)

	_, _ = wrapped.Execute(context.Background(), input)

	if len(sink.entries) != 1 {
		t.Fatalf("expected 1 audit entry even on tool error, got %d", len(sink.entries))
	}
	e := sink.entries[0]
	if e.Error == nil {
		t.Error("expected audit entry to record the error")
	}
	if e.ToolName != "flakey" {
		t.Errorf("ToolName: got %q, want %q", e.ToolName, "flakey")
	}
}

func TestApplyMiddleware_TripleStack(t *testing.T) {
	outerSink := &recordingSink{}
	innerSink := &recordingSink{}
	output := json.RawMessage(`{"v":1}`)
	tool := newStub("t", output, nil)
	ts := NewToolSet(tool)

	// Stack: outerAudit -> security(allow) -> innerAudit -> tool
	wrapped := ApplyMiddleware(ts,
		WithAudit(outerSink),
		WithToolPolicy(allowAll, nil),
		WithAudit(innerSink),
	)

	wt, _ := wrapped.Get("t")
	_, _ = wt.Execute(context.Background(), json.RawMessage(`{}`))

	// Both audit sinks should have fired.
	if len(outerSink.entries) != 1 {
		t.Errorf("outer audit: expected 1 entry, got %d", len(outerSink.entries))
	}
	if len(innerSink.entries) != 1 {
		t.Errorf("inner audit: expected 1 entry, got %d", len(innerSink.entries))
	}
	if len(tool.Calls) != 1 {
		t.Errorf("expected 1 tool call, got %d", len(tool.Calls))
	}
}

func TestMiddleware_PreservesToolMetadata(t *testing.T) {
	schema := json.RawMessage(`{"type":"object"}`)
	tool := &agenttest.StubTool{
		Name_:        "my_tool",
		Description_: "does stuff",
		Schema_:      schema,
	}

	sink := &recordingSink{}
	wrapped := WithAudit(sink)(tool)

	if wrapped.Name() != "my_tool" {
		t.Errorf("Name: got %q, want %q", wrapped.Name(), "my_tool")
	}
	if wrapped.Description() != "does stuff" {
		t.Errorf("Description: got %q, want %q", wrapped.Description(), "does stuff")
	}
	if string(wrapped.Schema()) != string(schema) {
		t.Errorf("Schema: got %s, want %s", wrapped.Schema(), schema)
	}
	if wrapped.RiskLevel() != core.RiskLow {
		t.Errorf("RiskLevel: got %v, want %v", wrapped.RiskLevel(), core.RiskLow)
	}
}

func TestApplyMiddleware_Empty(t *testing.T) {
	output := json.RawMessage(`{"v":1}`)
	tool := newStub("t", output, nil)
	ts := NewToolSet(tool)

	result := ApplyMiddleware(ts) // no middleware

	if result.Len() != ts.Len() {
		t.Errorf("len: got %d, want %d", result.Len(), ts.Len())
	}

	wt, ok := result.Get("t")
	if !ok {
		t.Fatal("tool not found after empty ApplyMiddleware")
	}

	out, err := wt.Execute(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(out) != string(output) {
		t.Errorf("output: got %s, want %s", out, output)
	}
}

type spelledRisk struct{ tools.Tool }

func (spelledRisk) RiskLevel() core.RiskLevel { return " Prohibited" }

func TestWithToolPolicy_NormalizesRisk(t *testing.T) {
	var got core.RiskLevel
	policy := func(_ context.Context, _ string, risk core.RiskLevel) (bool, bool) {
		got = risk
		return false, false
	}
	_, _ = WithToolPolicy(policy, nil)(spelledRisk{newStub("t", nil, nil)}).Execute(context.Background(), nil)
	if got != core.RiskProhibited {
		t.Errorf("policy saw risk %q, want %q", got, core.RiskProhibited)
	}
}
