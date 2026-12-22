package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/enoraminc/advanceai/core"
	"github.com/enoraminc/advanceai/tools"
)

// ToolLookup is the minimum interface DirectRunner needs to resolve a tool
// by name. *tools.Registry satisfies this; tests can inject fakes.
type ToolLookup interface {
	Get(name string) (tools.Tool, error)
}

// DirectRunner implements PatternDirect: it runs Preset.Action as a tool call
// without involving a model.
//
// Flow per invocation:
//  1. Expand Preset.Action.Args using the invocation's Item context.
//  2. Marshal expanded args to JSON (the tool contract is json.RawMessage).
//  3. Look up the tool by name in the registry.
//  4. Execute with the request context (respects cancellation/timeout).
//  5. Wrap raw output in a Result with duration.
//
// The preset names the tool, so no model is involved and no approval is asked by
// default. Tools that are prohibited or have an unknown risk level never run.
// Every other rule comes from Middleware; agent.WithToolPolicy fits here.
//
// Safe for concurrent use — holds no per-invocation state.
type DirectRunner struct {
	Registry ToolLookup

	// Middleware wraps the tool before it runs, first one outermost.
	Middleware []tools.Middleware
}

// NewDirectRunner returns a DirectRunner bound to a tool registry.
func NewDirectRunner(registry ToolLookup) *DirectRunner {
	return &DirectRunner{Registry: registry}
}

// Pattern implements Runner.Pattern.
func (*DirectRunner) Pattern() Pattern { return PatternDirect }

// Run implements Runner.Run for PatternDirect.
func (r *DirectRunner) Run(ctx context.Context, inv *Invocation) (*Result, error) {
	start := time.Now()
	if r == nil || r.Registry == nil {
		return nil, NewError(ErrKindFatal, "DirectRunner.Registry is nil", nil)
	}
	if inv == nil {
		return nil, NewError(ErrKindFatal, "nil invocation", nil)
	}
	if inv.Preset == nil {
		return nil, NewError(ErrKindFatal, "DirectRunner requires inv.Preset", nil)
	}
	if inv.Preset.Action == nil {
		return nil, NewError(ErrKindFatal, "DirectRunner requires inv.Preset.Action (use RoutingRunner for intent)", nil)
	}
	if inv.Preset.Action.Tool == "" {
		return nil, NewError(ErrKindFatal, "inv.Preset.Action.Tool is empty", nil)
	}

	// 1. Expand templated args against the item context.
	expanded, err := ExpandArgs(inv.Preset.Action.Args, inv.Item)
	if err != nil {
		// ExpandArgs already returns a *Error with ErrKindUserFixable.
		return nil, err
	}

	// 2. Marshal to json.RawMessage (tool contract).
	var input json.RawMessage
	if len(expanded) > 0 {
		buf, err := json.Marshal(expanded)
		if err != nil {
			return nil, &Error{
				Kind:    ErrKindFatal,
				Pattern: PatternDirect,
				Reason:  fmt.Sprintf("marshal tool args for %q", inv.Preset.Action.Tool),
				Cause:   err,
			}
		}
		input = buf
	} else {
		input = json.RawMessage(`{}`)
	}

	// 3. Resolve tool by name. The raw registry error goes in Cause; Reason,
	// which a host may show to clients, stays generic.
	tool, err := r.Registry.Get(inv.Preset.Action.Tool)
	if err != nil {
		return nil, &Error{
			Kind:    ErrKindFatal,
			Pattern: PatternDirect,
			Reason:  fmt.Sprintf("tool %q not found", inv.Preset.Action.Tool),
			Cause:   fmt.Errorf("%w: %v", ErrToolNotFound, err),
		}
	}

	switch risk := tool.RiskLevel().Normalize(); risk {
	case core.RiskLow, core.RiskMedium, core.RiskHigh:
	default: // prohibited, missing or misspelled
		return nil, &Error{
			Kind:    ErrKindFatal,
			Pattern: PatternDirect,
			Reason:  fmt.Sprintf("tool %q may not run: its risk level is %q", inv.Preset.Action.Tool, risk),
			Cause:   tools.ErrRefused,
		}
	}
	for i := len(r.Middleware) - 1; i >= 0; i-- {
		tool = r.Middleware[i](tool)
	}

	// 4. Execute. Tool errors are classified as Transient by default — the
	// retry policy can override if it knows better. Tool author's error
	// message is wrapped in .Reason.
	output, err := tool.Execute(ctx, input)
	if err != nil {
		return nil, classifyRunnerError(err, ctx, PatternDirect, fmt.Sprintf("tool %q execute failed", inv.Preset.Action.Tool))
	}

	// 5. Wrap in Result.
	return &Result{
		Pattern:    PatternDirect,
		Output:     output,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

// Compile-time check: DirectRunner satisfies Runner.
var _ Runner = (*DirectRunner)(nil)
