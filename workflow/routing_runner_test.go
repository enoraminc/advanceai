package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
)

// fakeDispatcher implements IntentDispatcher for RoutingRunner tests.
type fakeDispatcher struct {
	gotReqs   []IntentRequest
	returns   *IntentResult
	returnErr error
}

func (f *fakeDispatcher) DispatchIntent(ctx context.Context, req IntentRequest) (*IntentResult, error) {
	f.gotReqs = append(f.gotReqs, req)
	if f.returnErr != nil {
		return nil, f.returnErr
	}
	if f.returns != nil {
		return f.returns, nil
	}
	return &IntentResult{FinalText: "ok"}, nil
}

func TestRoutingRunner_HappyPath(t *testing.T) {
	d := &fakeDispatcher{returns: &IntentResult{FinalText: "Escalated TASK-1"}}
	r := NewRoutingRunner(d)

	inv := &Invocation{
		Source:   "active-tasks",
		Item:     map[string]any{"key": "TASK-1", "assignee": "alice"},
		AgentID:  "project-agent",
		OrgID:    "acme",
		TenantID: "acme",
		Preset: &Preset{
			ID:     "smart-escalate",
			Label:  "Smart escalate",
			Intent: "Decide if {item.key} assigned to {item.assignee} should escalate and post a comment",
		},
	}

	res, err := r.Run(context.Background(), inv)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Pattern != PatternRouting {
		t.Errorf("Result.Pattern=%q, want routing", res.Pattern)
	}

	if len(d.gotReqs) != 1 {
		t.Fatalf("dispatcher called %d times, want 1", len(d.gotReqs))
	}
	got := d.gotReqs[0]
	if got.AgentID != "project-agent" {
		t.Errorf("AgentID = %q", got.AgentID)
	}
	if got.OrgID != "acme" {
		t.Errorf("OrgID = %q", got.OrgID)
	}
	// Intent must have item placeholders resolved.
	wantIntent := "Decide if TASK-1 assigned to alice should escalate and post a comment"
	if got.Intent != wantIntent {
		t.Errorf("Intent = %q\n want %q", got.Intent, wantIntent)
	}
}

func TestRoutingRunner_PassesMaxSteps(t *testing.T) {
	d := &fakeDispatcher{}
	r := NewRoutingRunner(d)
	r.DefaultMaxSteps = 7

	inv := &Invocation{
		AgentID: "x",
		Item:    map[string]any{},
		Preset:  &Preset{ID: "x", Label: "x", Intent: "hello"},
	}
	if _, err := r.Run(context.Background(), inv); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if d.gotReqs[0].MaxSteps != 7 {
		t.Errorf("MaxSteps = %d, want 7", d.gotReqs[0].MaxSteps)
	}
}

func TestRoutingRunner_NilDispatcher(t *testing.T) {
	r := &RoutingRunner{}
	inv := &Invocation{
		AgentID: "x",
		Preset:  &Preset{ID: "x", Label: "x", Intent: "hi"},
	}
	_, err := r.Run(context.Background(), inv)
	if !IsKind(err, ErrKindFatal) {
		t.Errorf("nil dispatcher should produce Fatal error, got %v", err)
	}
}

func TestRoutingRunner_MissingIntent(t *testing.T) {
	d := &fakeDispatcher{}
	r := NewRoutingRunner(d)
	inv := &Invocation{
		AgentID: "x",
		Preset:  &Preset{ID: "x", Label: "x"}, // no intent
	}
	_, err := r.Run(context.Background(), inv)
	if !IsKind(err, ErrKindFatal) {
		t.Errorf("missing intent should produce Fatal, got %v", err)
	}
}

func TestRoutingRunner_MissingAgentID(t *testing.T) {
	d := &fakeDispatcher{}
	r := NewRoutingRunner(d)
	inv := &Invocation{
		Preset: &Preset{ID: "x", Label: "x", Intent: "hi"},
	}
	_, err := r.Run(context.Background(), inv)
	if !IsKind(err, ErrKindUserFixable) {
		t.Errorf("missing agentID should produce UserFixable, got %v", err)
	}
}

func TestRoutingRunner_BadTemplateUserFixable(t *testing.T) {
	d := &fakeDispatcher{}
	r := NewRoutingRunner(d)
	inv := &Invocation{
		AgentID: "x",
		Item:    map[string]any{"key": "TASK-1"},
		Preset: &Preset{
			ID: "x", Label: "x",
			Intent: "Check {item.missing_field}",
		},
	}
	_, err := r.Run(context.Background(), inv)
	if !IsKind(err, ErrKindUserFixable) {
		t.Errorf("bad template should produce UserFixable, got %v", err)
	}
	if !errors.Is(err, ErrArgTemplate) {
		t.Errorf("expected ErrArgTemplate, got %v", err)
	}
}

func TestRoutingRunner_DispatchFailureTransient(t *testing.T) {
	d := &fakeDispatcher{returnErr: fmt.Errorf("rate limited")}
	r := NewRoutingRunner(d)
	inv := &Invocation{
		AgentID: "x",
		Preset:  &Preset{ID: "x", Label: "x", Intent: "hi"},
	}
	_, err := r.Run(context.Background(), inv)
	if !IsKind(err, ErrKindTransient) {
		t.Errorf("dispatch failure should be Transient, got %v", err)
	}
}

// A dispatcher that returns (nil, nil) is reported as a transient error.
func TestRoutingRunner_NilResultNilError(t *testing.T) {
	// fakeDispatcher with returns=nil + returnErr=nil → DispatchIntent
	// falls through to `return &IntentResult{FinalText: "ok"}`
	// by default; simulate a no-op dispatcher explicitly.
	d := &nilNilDispatcher{}
	r := NewRoutingRunner(d)
	inv := &Invocation{
		AgentID: "x",
		Preset:  &Preset{ID: "x", Label: "x", Intent: "hi"},
	}
	_, err := r.Run(context.Background(), inv)
	if !IsKind(err, ErrKindTransient) {
		t.Errorf("nil dispatcher result should be Transient, got %v", err)
	}
}

type nilNilDispatcher struct{}

func (nilNilDispatcher) DispatchIntent(ctx context.Context, req IntentRequest) (*IntentResult, error) {
	return nil, nil
}

// Result.Output stays valid JSON when the agent text has quotes and newlines.
func TestRoutingRunner_OutputIsValidJSON(t *testing.T) {
	d := &fakeDispatcher{returns: &IntentResult{
		FinalText: `line one "quoted"` + "\nline two",
	}}
	r := NewRoutingRunner(d)
	inv := &Invocation{
		AgentID: "x",
		Preset:  &Preset{ID: "x", Label: "x", Intent: "hi"},
	}
	res, err := r.Run(context.Background(), inv)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	var got map[string]any
	if uErr := json.Unmarshal(res.Output, &got); uErr != nil {
		t.Fatalf("Output is not valid JSON: %v (raw=%s)", uErr, res.Output)
	}
	if got["text"] != `line one "quoted"`+"\nline two" {
		t.Errorf("round-trip text mismatch: %v", got["text"])
	}
}

func TestRoutingRunner_CanceledCtxIsFatal(t *testing.T) {
	d := &fakeDispatcher{returnErr: fmt.Errorf("aborted")}
	r := NewRoutingRunner(d)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	inv := &Invocation{
		AgentID: "x",
		Preset:  &Preset{ID: "x", Label: "x", Intent: "hi"},
	}
	_, err := r.Run(ctx, inv)
	if !IsKind(err, ErrKindFatal) {
		t.Errorf("canceled ctx should produce Fatal, got %v", err)
	}
}

func TestExpandText_HappyPath(t *testing.T) {
	out, err := ExpandText("Watch {item.key} daily", map[string]any{"key": "TASK-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out != "Watch TASK-1 daily" {
		t.Errorf("out = %q", out)
	}
}

func TestExpandText_PlainString(t *testing.T) {
	out, err := ExpandText("no placeholders here", map[string]any{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out != "no placeholders here" {
		t.Errorf("out = %q", out)
	}
}

func TestExpandText_MissingField(t *testing.T) {
	_, err := ExpandText("Check {item.missing}", map[string]any{"other": "v"})
	if err == nil {
		t.Fatal("expected error")
	}
	if !IsKind(err, ErrKindUserFixable) {
		t.Errorf("expected UserFixable, got %v", err)
	}
}

func TestExpandText_SinglePlaceholderStringifies(t *testing.T) {
	// Unlike ExpandArgs, ExpandText always returns a string (intents go to the
	// LLM as text). Non-string placeholders get stringified.
	out, err := ExpandText("{item.count}", map[string]any{"count": 42})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out != "42" {
		t.Errorf("out = %q, want \"42\"", out)
	}
}
