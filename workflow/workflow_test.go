package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/enoraminc/advanceai/core"
	"github.com/enoraminc/advanceai/tools"
)

func TestPatternForInvocation_Direct(t *testing.T) {
	inv := &Invocation{
		Preset: &Preset{
			ID: "follow-up", Label: "Follow up",
			Action: &Action{Tool: "tasks.comment"},
		},
	}
	p, err := PatternForInvocation(inv)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if p != PatternDirect {
		t.Errorf("want PatternDirect, got %q", p)
	}
}

func TestPatternForInvocation_Routing(t *testing.T) {
	inv := &Invocation{
		Preset: &Preset{
			ID: "smart-escalate", Label: "Smart escalate",
			Intent: "Decide if {item.key} should escalate",
		},
	}
	p, err := PatternForInvocation(inv)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if p != PatternRouting {
		t.Errorf("want PatternRouting, got %q", p)
	}
}

func TestPatternForInvocation_Authoring(t *testing.T) {
	inv := &Invocation{
		Authoring: &Authoring{
			FreeText: "You are a senior PM…",
		},
	}
	p, err := PatternForInvocation(inv)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if p != PatternEvaluatorOptimizer {
		t.Errorf("want PatternEvaluatorOptimizer for authoring, got %q", p)
	}
}

func TestPatternForInvocation_Nil(t *testing.T) {
	_, err := PatternForInvocation(nil)
	if err == nil {
		t.Fatal("expected error on nil invocation")
	}
	if !IsKind(err, ErrKindFatal) {
		t.Errorf("expected ErrKindFatal, got %v", err)
	}
}

func TestPatternForInvocation_NoFieldsSet(t *testing.T) {
	_, err := PatternForInvocation(&Invocation{Source: "w"})
	if err == nil {
		t.Fatal("expected error when no invocation field is set")
	}
	if !IsKind(err, ErrKindUserFixable) {
		t.Errorf("expected ErrKindUserFixable, got %v", err)
	}
}

func TestPatternForInvocation_MultipleFieldsSet(t *testing.T) {
	inv := &Invocation{
		Preset: &Preset{
			ID: "x", Label: "x",
			Action: &Action{Tool: "t"},
		},
		Authoring: &Authoring{},
	}
	_, err := PatternForInvocation(inv)
	if err == nil {
		t.Fatal("expected error when multiple invocation fields are set")
	}
	if !IsKind(err, ErrKindFatal) {
		t.Errorf("expected ErrKindFatal, got %v", err)
	}
}

func TestPatternForInvocation_PresetBothActionAndIntent(t *testing.T) {
	inv := &Invocation{
		Preset: &Preset{
			ID: "x", Label: "x",
			Action: &Action{Tool: "t"},
			Intent: "also intent",
		},
	}
	_, err := PatternForInvocation(inv)
	if err == nil {
		t.Fatal("expected error when preset has both action and intent")
	}
	if !IsKind(err, ErrKindFatal) {
		t.Errorf("expected ErrKindFatal, got %v", err)
	}
}

// fakeRunner for Router tests — doesn't do real work, just records invocations.
type fakeRunner struct {
	pattern Pattern
	called  int
	lastInv *Invocation
}

func (f *fakeRunner) Pattern() Pattern { return f.pattern }
func (f *fakeRunner) Run(ctx context.Context, inv *Invocation) (*Result, error) {
	f.called++
	f.lastInv = inv
	return &Result{Pattern: f.pattern}, nil
}

func TestRouter_PickAndDispatch(t *testing.T) {
	r := NewRouter()
	direct := &fakeRunner{pattern: PatternDirect}
	routing := &fakeRunner{pattern: PatternRouting}
	r.Register(direct)
	r.Register(routing)

	inv := &Invocation{
		Preset: &Preset{
			ID: "x", Label: "x",
			Action: &Action{Tool: "t"},
		},
	}
	got, err := r.Pick(inv)
	if err != nil {
		t.Fatalf("Pick error: %v", err)
	}
	if got != direct {
		t.Errorf("Pick returned wrong Runner (want direct)")
	}

	res, err := r.Dispatch(context.Background(), inv)
	if err != nil {
		t.Fatalf("Dispatch error: %v", err)
	}
	if direct.called != 1 {
		t.Errorf("expected DirectRunner called once, got %d", direct.called)
	}
	if res.Pattern != PatternDirect {
		t.Errorf("unexpected Result.Pattern=%q", res.Pattern)
	}
}

func TestRouter_PatternNotRegistered(t *testing.T) {
	r := NewRouter()
	// No Runners registered — Pick must return an error wrapping
	// ErrPatternNotRegistered.
	inv := &Invocation{
		Preset: &Preset{
			ID: "x", Label: "x",
			Action: &Action{Tool: "t"},
		},
	}
	_, err := r.Pick(inv)
	if err == nil {
		t.Fatal("expected error when pattern has no registered Runner")
	}
	if !errors.Is(err, ErrPatternNotRegistered) {
		t.Errorf("expected ErrPatternNotRegistered in error chain, got %v", err)
	}
	if !IsKind(err, ErrKindFatal) {
		t.Errorf("expected ErrKindFatal, got %v", err)
	}
}

func TestRouter_Register_DuplicatePanics(t *testing.T) {
	r := NewRouter()
	r.Register(&fakeRunner{pattern: PatternDirect})
	defer func() {
		if recover() == nil {
			t.Error("expected panic on duplicate Register")
		}
	}()
	r.Register(&fakeRunner{pattern: PatternDirect})
}

func TestRouter_Register_NilPanics(t *testing.T) {
	r := NewRouter()
	defer func() {
		if recover() == nil {
			t.Error("expected panic on Register(nil)")
		}
	}()
	r.Register(nil)
}

func TestRouter_Register_EmptyPatternPanics(t *testing.T) {
	r := NewRouter()
	defer func() {
		if recover() == nil {
			t.Error("expected panic on Runner with empty Pattern")
		}
	}()
	r.Register(&fakeRunner{pattern: ""})
}

func TestError_ErrorFormat(t *testing.T) {
	cause := errors.New("underlying")
	e := &Error{
		Kind:    ErrKindTransient,
		Pattern: PatternDirect,
		Reason:  "tool execute failed",
		Cause:   cause,
	}
	msg := e.Error()
	for _, want := range []string{"transient", "direct", "tool execute failed", "underlying"} {
		if !containsSubstring(msg, want) {
			t.Errorf("error message missing %q: %s", want, msg)
		}
	}
	if !errors.Is(e, cause) {
		t.Error("errors.Is(e, cause) returned false")
	}
}

func TestError_ErrorFormat_NoPattern(t *testing.T) {
	e := &Error{Kind: ErrKindFatal, Reason: "early failure"}
	msg := e.Error()
	// No pattern in message when not set.
	if containsSubstring(msg, "[]") {
		t.Errorf("empty pattern should be omitted, got %s", msg)
	}
}

func TestIsKind(t *testing.T) {
	e := &Error{Kind: ErrKindTransient, Reason: "x"}
	if !IsKind(e, ErrKindTransient) {
		t.Error("IsKind should return true for matching kind")
	}
	if IsKind(e, ErrKindFatal) {
		t.Error("IsKind should return false for non-matching kind")
	}
	if IsKind(errors.New("not-a-workflow-error"), ErrKindTransient) {
		t.Error("IsKind should return false for non-workflow errors")
	}
	wrapped := fmt.Errorf("wrap: %w", e)
	if !IsKind(wrapped, ErrKindTransient) {
		t.Error("IsKind should unwrap to find the workflow error")
	}
}

// fakeTool implements tools.Tool for testing — records executions.
type fakeTool struct {
	name       string
	desc       string
	schema     json.RawMessage
	riskLevel  core.RiskLevel
	returns    json.RawMessage
	returnsErr error
	gotInputs  []json.RawMessage
}

func (f *fakeTool) Name() string              { return f.name }
func (f *fakeTool) Description() string       { return f.desc }
func (f *fakeTool) Schema() json.RawMessage   { return f.schema }
func (f *fakeTool) RiskLevel() core.RiskLevel { return f.riskLevel }
func (f *fakeTool) Execute(ctx context.Context, input json.RawMessage) (json.RawMessage, error) {
	f.gotInputs = append(f.gotInputs, input)
	if f.returnsErr != nil {
		return nil, f.returnsErr
	}
	return f.returns, nil
}

// fakeRegistry implements ToolLookup.
type fakeRegistry struct {
	tools map[string]tools.Tool
}

func (r *fakeRegistry) Get(name string) (tools.Tool, error) {
	t, ok := r.tools[name]
	if !ok {
		return nil, fmt.Errorf("not found: %s", name)
	}
	return t, nil
}

func TestDirectRunner_HappyPath(t *testing.T) {
	ft := &fakeTool{
		riskLevel: core.RiskLow,
		name:      "tasks.comment",
		returns:   json.RawMessage(`{"comment_id":"c-123","ok":true}`),
	}
	reg := &fakeRegistry{tools: map[string]tools.Tool{"tasks.comment": ft}}
	r := NewDirectRunner(reg)

	inv := &Invocation{
		Source: "active-tasks",
		ItemID: "TASK-1",
		Item:   map[string]any{"key": "TASK-1", "assignee": "alice"},
		Preset: &Preset{
			ID: "follow-up", Label: "Follow up",
			Action: &Action{
				Tool: "tasks.comment",
				Args: map[string]any{
					"task_id": "{item.key}",
					"body":    "Following up on {item.key} with {item.assignee}",
				},
			},
		},
	}

	res, err := r.Run(context.Background(), inv)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Pattern != PatternDirect {
		t.Errorf("Result.Pattern=%q, want direct", res.Pattern)
	}
	if string(res.Output) != `{"comment_id":"c-123","ok":true}` {
		t.Errorf("Result.Output mismatch: %s", res.Output)
	}

	// Verify the args expanded correctly.
	if len(ft.gotInputs) != 1 {
		t.Fatalf("tool called %d times, want 1", len(ft.gotInputs))
	}
	var gotArgs map[string]any
	if err := json.Unmarshal(ft.gotInputs[0], &gotArgs); err != nil {
		t.Fatalf("unmarshal inputs: %v", err)
	}
	if gotArgs["task_id"] != "TASK-1" {
		t.Errorf("task_id not expanded: %v", gotArgs["task_id"])
	}
	if gotArgs["body"] != "Following up on TASK-1 with alice" {
		t.Errorf("body not expanded: %v", gotArgs["body"])
	}
}

func TestDirectRunner_ToolNotFound(t *testing.T) {
	reg := &fakeRegistry{tools: map[string]tools.Tool{}}
	r := NewDirectRunner(reg)
	inv := &Invocation{
		Preset: &Preset{
			ID: "x", Label: "x",
			Action: &Action{Tool: "does.not.exist"},
		},
	}
	_, err := r.Run(context.Background(), inv)
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, ErrToolNotFound) {
		t.Errorf("expected ErrToolNotFound in chain, got %v", err)
	}
	if !IsKind(err, ErrKindFatal) {
		t.Errorf("expected ErrKindFatal, got %v", err)
	}
	// The client-visible Reason
	// must NOT echo the raw registry error text. Only the tool name is
	// safe; anything else belongs in Cause.
	var herr *Error
	if !errors.As(err, &herr) {
		t.Fatalf("expected *Error, got %T", err)
	}
	if strings.Contains(herr.Reason, "registered") || strings.Contains(herr.Reason, "register") {
		t.Errorf("Reason leaked registry-internal detail: %q", herr.Reason)
	}
}

func TestDirectRunner_ToolExecuteError(t *testing.T) {
	ft := &fakeTool{
		riskLevel:  core.RiskLow,
		name:       "tasks.comment",
		returnsErr: fmt.Errorf("upstream: server unavailable"),
	}
	reg := &fakeRegistry{tools: map[string]tools.Tool{"tasks.comment": ft}}
	r := NewDirectRunner(reg)

	inv := &Invocation{
		Preset: &Preset{
			ID: "x", Label: "x",
			Action: &Action{Tool: "tasks.comment"},
		},
	}
	_, err := r.Run(context.Background(), inv)
	if err == nil {
		t.Fatal("expected error")
	}
	// Tool errors default to Transient (retry-appropriate).
	if !IsKind(err, ErrKindTransient) {
		t.Errorf("expected ErrKindTransient, got %v", err)
	}
	if !containsSubstring(err.Error(), "upstream: server unavailable") {
		t.Errorf("tool error message not surfaced: %v", err)
	}
}

func TestDirectRunner_ContextCanceledIsFatal(t *testing.T) {
	// Simulate a context already canceled at call time. Tool error combined
	// with ctx.Err() promotes the Kind to Fatal (caller aborted).
	ft := &fakeTool{
		riskLevel:  core.RiskLow,
		name:       "x",
		returnsErr: fmt.Errorf("execution aborted"),
	}
	reg := &fakeRegistry{tools: map[string]tools.Tool{"x": ft}}
	r := NewDirectRunner(reg)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // canceled before Run

	inv := &Invocation{
		Preset: &Preset{ID: "x", Label: "x", Action: &Action{Tool: "x"}},
	}
	_, err := r.Run(ctx, inv)
	if err == nil {
		t.Fatal("expected error on canceled context")
	}
	if !IsKind(err, ErrKindFatal) {
		t.Errorf("canceled ctx should produce Fatal kind, got %v", err)
	}
}

func TestDirectRunner_EmptyArgs(t *testing.T) {
	ft := &fakeTool{
		riskLevel: core.RiskLow,
		name:      "billing.get_invoice",
		returns:   json.RawMessage(`{"total":123}`),
	}
	reg := &fakeRegistry{tools: map[string]tools.Tool{"billing.get_invoice": ft}}
	r := NewDirectRunner(reg)

	inv := &Invocation{
		Preset: &Preset{
			ID: "show-invoice", Label: "Check",
			Action: &Action{Tool: "billing.get_invoice"}, // no args
		},
	}
	_, err := r.Run(context.Background(), inv)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(ft.gotInputs) != 1 {
		t.Fatalf("want 1 call, got %d", len(ft.gotInputs))
	}
	if string(ft.gotInputs[0]) != "{}" {
		t.Errorf("empty args should marshal to {}, got %s", ft.gotInputs[0])
	}
}

func TestDirectRunner_BadTemplateReturnsUserFixable(t *testing.T) {
	reg := &fakeRegistry{tools: map[string]tools.Tool{"t": &fakeTool{riskLevel: core.RiskLow, name: "t"}}}
	r := NewDirectRunner(reg)

	inv := &Invocation{
		Item: map[string]any{"key": "TASK-1"},
		Preset: &Preset{
			ID: "x", Label: "x",
			Action: &Action{
				Tool: "t",
				Args: map[string]any{"body": "{item.missing_field}"},
			},
		},
	}
	_, err := r.Run(context.Background(), inv)
	if err == nil {
		t.Fatal("expected error on missing template field")
	}
	if !IsKind(err, ErrKindUserFixable) {
		t.Errorf("expected ErrKindUserFixable, got %v", err)
	}
	if !errors.Is(err, ErrArgTemplate) {
		t.Errorf("expected ErrArgTemplate in chain, got %v", err)
	}
}

func containsSubstring(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
