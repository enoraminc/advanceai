package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// IntentDispatcher runs one intent against an agent. The agentdispatch package
// provides an implementation backed by the ReAct loop.
type IntentDispatcher interface {
	DispatchIntent(ctx context.Context, req IntentRequest) (*IntentResult, error)
}

// IntentRequest is one agent invocation. The dispatcher picks the model,
// system prompt, and tool set by AgentID.
type IntentRequest struct {
	// AgentID is the agent to route to.
	AgentID string

	// Intent is the expanded user message — `{item.*}` placeholders must
	// already be substituted before DispatchIntent is called.
	Intent string

	// OrgID / TenantID come from the invocation. The agentdispatch
	// implementation does not use them.
	OrgID    string
	TenantID string

	// MaxSteps caps the ReAct loop. Zero uses the dispatcher's default.
	MaxSteps int
}

// IntentResult is the agent's final output and the tools it called.
type IntentResult struct {
	FinalText string          `json:"final_text"`
	ToolCalls []ToolCallTrace `json:"tool_calls,omitempty"`
}

// ToolCallTrace is a minimal record of one tool invocation during an agent
// run. Used for observability + debugging; not persisted beyond the result.
type ToolCallTrace struct {
	Name  string `json:"name"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// RoutingRunner implements PatternRouting: it expands Preset.Intent and hands
// it to an agent. Use it when the arguments need reasoning; use DirectRunner
// when they do not.
//
// Safe for concurrent use.
type RoutingRunner struct {
	Dispatcher IntentDispatcher
	// DefaultMaxSteps caps the ReAct loop when the invocation doesn't.
	// Zero falls through to the dispatcher's own default.
	DefaultMaxSteps int
}

// NewRoutingRunner constructs a RoutingRunner bound to a dispatcher.
func NewRoutingRunner(dispatcher IntentDispatcher) *RoutingRunner {
	return &RoutingRunner{Dispatcher: dispatcher}
}

// Pattern implements Runner.Pattern.
func (*RoutingRunner) Pattern() Pattern { return PatternRouting }

// Run implements Runner.Run for PatternRouting.
func (r *RoutingRunner) Run(ctx context.Context, inv *Invocation) (*Result, error) {
	start := time.Now()
	if r == nil || r.Dispatcher == nil {
		return nil, NewError(ErrKindFatal, "RoutingRunner.Dispatcher is nil", nil)
	}
	if inv == nil {
		return nil, NewError(ErrKindFatal, "nil invocation", nil)
	}
	if inv.Preset == nil {
		return nil, NewError(ErrKindFatal, "RoutingRunner requires inv.Preset", nil)
	}
	if strings.TrimSpace(inv.Preset.Intent) == "" {
		return nil, NewError(ErrKindFatal, "RoutingRunner requires inv.Preset.Intent (use DirectRunner for action)", nil)
	}
	if strings.TrimSpace(inv.AgentID) == "" {
		return nil, NewError(ErrKindUserFixable, "RoutingRunner requires inv.AgentID", nil)
	}

	// Expand {item.*} placeholders in the intent text.
	expanded, err := ExpandText(inv.Preset.Intent, inv.Item)
	if err != nil {
		return nil, err // already a *Error with ErrKindUserFixable
	}

	req := IntentRequest{
		AgentID:  inv.AgentID,
		Intent:   expanded,
		OrgID:    inv.OrgID,
		TenantID: inv.TenantID,
		MaxSteps: r.DefaultMaxSteps,
	}

	out, err := r.Dispatcher.DispatchIntent(ctx, req)
	if err != nil {
		return nil, classifyRunnerError(err, ctx, PatternRouting, fmt.Sprintf("dispatch intent to agent %q", inv.AgentID))
	}
	// Dispatcher contract permits (nil, nil) for no-op returns; guard
	// before dereferencing.
	if out == nil {
		return nil, &Error{
			Kind:    ErrKindTransient,
			Pattern: PatternRouting,
			Reason:  fmt.Sprintf("dispatcher returned nil result for agent %q", inv.AgentID),
		}
	}

	// Output JSON via encoder (safer than fmt.Sprintf/%q for arbitrary
	// LLM text — handles control chars + UTF-8 corners consistently).
	output, _ := json.Marshal(map[string]any{
		"text":       out.FinalText,
		"tool_calls": len(out.ToolCalls),
	})
	return &Result{
		Pattern:    PatternRouting,
		Output:     output,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

// Compile-time check: *RoutingRunner implements Runner.
var _ Runner = (*RoutingRunner)(nil)

// ExpandText expands `{item.*}` placeholders in a string template. Thin
// wrapper over expandString that always returns a string result (stringifies
// typed values — routing intents are always text sent to the LLM).
func ExpandText(template string, item map[string]any) (string, error) {
	v, err := expandString(template, item, "intent")
	if err != nil {
		return "", err
	}
	return stringify(v), nil
}
