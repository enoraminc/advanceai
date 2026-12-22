// Package workflow runs an invocation through one of several orchestration
// patterns, chosen from the shape of the invocation:
//
//	Invocation            Pattern               Model involved
//	--------------------  --------------------  --------------
//	Preset with Action    direct tool call      no
//	Preset with Intent    routing to an agent   yes
//	Authoring             evaluator-optimizer   up to the host
//	(call the runner)     orchestrator-workers  up to the host
//
// Runners depend on small interfaces for everything model or storage related,
// so each pattern can be tested without a provider.
package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/enoraminc/advanceai/tools"
)

// Pattern is the orchestration shape the Router selects for an invocation.
// Runners implement one Pattern each.
type Pattern string

const (
	// PatternDirect — preset.action: direct tool call, no LLM. Fast path.
	PatternDirect Pattern = "direct"

	// PatternRouting — preset.intent: dispatch to a single agent for ReAct.
	PatternRouting Pattern = "routing"

	// PatternEvaluatorOptimizer — a generator drafts, an evaluator critiques,
	// the generator revises.
	PatternEvaluatorOptimizer Pattern = "evaluator-optimizer"

	// PatternOrchestratorWorkers — fan out to children, then merge. The Router
	// never selects it from an invocation's shape; call the runner directly.
	PatternOrchestratorWorkers Pattern = "orchestrator-workers"
)

// Invocation is a single workflow request. Exactly one of Preset or Authoring
// is set; which one determines the Pattern.
type Invocation struct {
	// Source names where the request came from, for example a UI element.
	Source string
	// ItemID identifies the record the user targeted, if any.
	ItemID string
	// Item holds that record's fields, for "{item.key}" placeholders.
	Item map[string]any

	// AgentID is the agent to route an intent to.
	AgentID string

	Preset    *Preset
	Authoring *Authoring

	// OrgID / TenantID are passed on to the host's dispatcher, planner and
	// generator. Nothing in this module enforces them.
	OrgID    string
	TenantID string
}

// Preset is a predefined action on an item. Exactly one of Action or Intent is
// set.
type Preset struct {
	ID     string  `json:"id"`
	Label  string  `json:"label"`
	Action *Action `json:"action,omitempty"`
	Intent string  `json:"intent,omitempty"` // text for an agent, may use {item.*}
}

// Action is a direct tool call with templated arguments.
type Action struct {
	Tool string         `json:"tool"`
	Args map[string]any `json:"args,omitempty"`
}

// Authoring asks for new artifacts to be written from free text.
type Authoring struct {
	FreeText  string
	Scope     []string // allowed artifact kinds
	PersistTo string   // destination folder
}

// Result is what a Runner returns on success.
//
// Output is the tool's raw JSON for DirectRunner and a JSON summary for the
// others. Artifacts lists what a runner persisted, if anything.
type Result struct {
	Pattern    Pattern         `json:"pattern"`
	Output     json.RawMessage `json:"output,omitempty"`
	Artifacts  []ArtifactRef   `json:"artifacts,omitempty"`
	DurationMs int64           `json:"duration_ms"`
}

// ArtifactRef points to an artifact a Runner persisted.
type ArtifactRef struct {
	Scope string `json:"scope"`
	Path  string `json:"path"`
}

// Runner executes one Pattern. Each Pattern has one concrete implementation.
// Runner implementations must be safe for concurrent use (multiple Invocations
// may run in parallel against the same Runner).
type Runner interface {
	// Pattern returns the Pattern this Runner handles. Used by Router for
	// dispatch. Exactly one Runner per Pattern in a Router's registry.
	Pattern() Pattern

	// Run executes the invocation. Errors should be wrapped in *Error with a
	// Kind the caller can switch on.
	Run(ctx context.Context, inv *Invocation) (*Result, error)
}

// Router dispatches Invocations to the matching Runner. At most one Runner is
// registered per Pattern; attempting to re-register panics (registration is a
// boot-time concern, not dynamic).
type Router struct {
	runners map[Pattern]Runner
}

// NewRouter constructs a Router with no runners. Host must call Register for
// each pattern it wants to handle; PatternForInvocation never fails for
// unregistered patterns (Pick returns ErrPatternNotRegistered).
func NewRouter() *Router {
	return &Router{runners: map[Pattern]Runner{}}
}

// Register installs a Runner for its Pattern. Panics if a Runner is already
// registered for that Pattern — callers should register once at boot.
func (r *Router) Register(runner Runner) {
	if runner == nil {
		panic("workflow: Router.Register called with nil Runner")
	}
	p := runner.Pattern()
	if p == "" {
		panic("workflow: Runner.Pattern() returned empty string")
	}
	if _, dup := r.runners[p]; dup {
		panic(fmt.Sprintf("workflow: duplicate Runner registered for pattern %q", p))
	}
	r.runners[p] = runner
}

// PatternForInvocation picks the Pattern from the Invocation shape. Pure
// function — no side effects, doesn't consult registered Runners. Used by
// Router.Pick and exposed for callers that want to inspect what would run
// without dispatching.
//
// Returns an empty Pattern + error if the Invocation shape is ambiguous
// (no field set, multiple fields set, or Preset has both action and intent).
func PatternForInvocation(inv *Invocation) (Pattern, error) {
	if inv == nil {
		return "", &Error{Kind: ErrKindFatal, Reason: "nil invocation"}
	}
	count := 0
	if inv.Preset != nil {
		count++
	}
	if inv.Authoring != nil {
		count++
	}
	if count == 0 {
		return "", &Error{Kind: ErrKindUserFixable, Reason: "invocation must set exactly one of Preset/Authoring (got none)"}
	}
	if count > 1 {
		return "", &Error{Kind: ErrKindFatal, Reason: "invocation must set exactly one of Preset/Authoring (got multiple)"}
	}

	switch {
	case inv.Preset != nil:
		hasAction := inv.Preset.Action != nil
		hasIntent := inv.Preset.Intent != ""
		if hasAction && hasIntent {
			return "", &Error{Kind: ErrKindFatal, Reason: "preset has both action and intent"}
		}
		if hasAction {
			return PatternDirect, nil
		}
		if hasIntent {
			return PatternRouting, nil
		}
		return "", &Error{Kind: ErrKindFatal, Reason: "preset has neither action nor intent"}
	case inv.Authoring != nil:
		return PatternEvaluatorOptimizer, nil
	}
	// Unreachable.
	return "", &Error{Kind: ErrKindFatal, Reason: "internal: unhandled invocation shape"}
}

// Pick returns the Runner for an Invocation. Returns ErrPatternNotRegistered
// wrapped in *Error if no Runner handles the selected Pattern.
func (r *Router) Pick(inv *Invocation) (Runner, error) {
	p, err := PatternForInvocation(inv)
	if err != nil {
		return nil, err
	}
	runner, ok := r.runners[p]
	if !ok {
		return nil, &Error{
			Kind:    ErrKindFatal,
			Pattern: p,
			Reason:  fmt.Sprintf("no Runner registered for pattern %q", p),
			Cause:   ErrPatternNotRegistered,
		}
	}
	return runner, nil
}

// Dispatch picks the Runner and runs the invocation. Convenience wrapper for
// the common "pick + run" flow.
func (r *Router) Dispatch(ctx context.Context, inv *Invocation) (*Result, error) {
	runner, err := r.Pick(inv)
	if err != nil {
		return nil, err
	}
	return runner.Run(ctx, inv)
}

// Errors carry a Kind that a retry policy can switch on.

// ErrKind categorizes an Error for retry/UX decisions.
type ErrKind string

const (
	// ErrKindTransient — retry with backoff. Examples: tool timeout,
	// upstream unavailable, rate-limited.
	ErrKindTransient ErrKind = "transient"

	// ErrKindUserFixable — the user must change something.
	// Examples: unknown template field, missing free text.
	ErrKindUserFixable ErrKind = "user_fixable"

	// ErrKindFatal — don't retry. Examples: tool not registered, verify
	// pre-condition failed, programming error in runner.
	ErrKindFatal ErrKind = "fatal"
)

// Error is the error type returned by this package. Use errors.As to unwrap and
// inspect Kind / Pattern for retry decisions.
type Error struct {
	Kind    ErrKind
	Pattern Pattern // empty if the error happened before pattern selection
	Reason  string
	Cause   error
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil workflow.Error>"
	}
	msg := fmt.Sprintf("workflow[%s]", e.Kind)
	if e.Pattern != "" {
		msg += fmt.Sprintf("[%s]", e.Pattern)
	}
	msg += ": " + e.Reason
	if e.Cause != nil {
		msg += ": " + e.Cause.Error()
	}
	return msg
}

func (e *Error) Unwrap() error { return e.Cause }

// Sentinel causes for programmatic checks.
var (
	ErrPatternNotRegistered = errors.New("no Runner registered for pattern")
	ErrToolNotFound         = errors.New("tool not found in registry")
	ErrArgTemplate          = errors.New("arg template expansion failed")
)

// NewError constructs an Error with a fresh Kind / Reason / optional cause.
// Prefer this over struct-literal construction so call-sites are searchable.
func NewError(kind ErrKind, reason string, cause error) *Error {
	return &Error{Kind: kind, Reason: reason, Cause: cause}
}

// IsKind checks if err is or wraps a *Error with the given Kind. Convenience
// for retry policies: `if workflow.IsKind(err, workflow.ErrKindTransient) { retry }`.
func IsKind(err error, kind ErrKind) bool {
	var h *Error
	if errors.As(err, &h) {
		return h.Kind == kind
	}
	return false
}

// classifyRunnerError wraps an error from a tool or a pluggable part into a
// *Error with the right Kind. If the cause is already a *Error, its Kind is
// kept. Otherwise a refused tool call or a canceled ctx is Fatal and everything
// else Transient.
func classifyRunnerError(cause error, ctx context.Context, pattern Pattern, reason string) *Error {
	var h *Error
	if errors.As(cause, &h) {
		// Already classified by the plugin; re-wrap so the reason chain
		// picks up the runner-level context without dropping Kind.
		return &Error{Kind: h.Kind, Pattern: pattern, Reason: reason, Cause: cause}
	}
	kind := ErrKindTransient
	if ctx.Err() != nil || errors.Is(cause, tools.ErrRefused) {
		kind = ErrKindFatal
	}
	return &Error{Kind: kind, Pattern: pattern, Reason: reason, Cause: cause}
}
