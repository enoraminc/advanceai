package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"
)

// OrchestratorWorkersRunner implements PatternOrchestratorWorkers: a planner
// splits the work, children run in parallel with narrow context, and a
// synthesizer merges what they return.
//
// Flow:
//  1. Planner decides N children from the invocation (e.g., one per item,
//     one per capability). Returns []ChildTask.
//  2. Runner spawns min(N, MaxParallel) goroutines; each calls the provided
//     ChildRunner on one task.
//  3. Runner awaits all via WaitGroup, collects results / errors.
//  4. Synthesizer merges child outputs into a single Result.
type OrchestratorWorkersRunner struct {
	Planner     ChildPlanner
	ChildRunner ChildRunner
	Synthesizer ResultSynthesizer

	// MaxParallel caps concurrent children. Zero or less means the hard ceiling
	// of 32.
	MaxParallel int
}

// NewOrchestratorWorkersRunner constructs the runner with a sensible
// MaxParallel default of 5. Override to tune.
func NewOrchestratorWorkersRunner(p ChildPlanner, c ChildRunner, s ResultSynthesizer) *OrchestratorWorkersRunner {
	return &OrchestratorWorkersRunner{
		Planner:     p,
		ChildRunner: c,
		Synthesizer: s,
		MaxParallel: 5,
	}
}

// Pattern implements Runner.Pattern.
func (*OrchestratorWorkersRunner) Pattern() Pattern { return PatternOrchestratorWorkers }

// Run implements Runner.Run for PatternOrchestratorWorkers.
func (r *OrchestratorWorkersRunner) Run(ctx context.Context, inv *Invocation) (*Result, error) {
	start := time.Now()
	if r == nil || r.Planner == nil || r.ChildRunner == nil || r.Synthesizer == nil {
		return nil, NewError(ErrKindFatal,
			"OrchestratorWorkersRunner missing Planner / ChildRunner / Synthesizer", nil)
	}
	if inv == nil {
		return nil, NewError(ErrKindFatal, "nil invocation", nil)
	}

	// 1. Plan.
	tasks, err := r.Planner.Plan(ctx, inv)
	if err != nil {
		return nil, classifyRunnerError(err, ctx, PatternOrchestratorWorkers, "planner failed")
	}
	if len(tasks) == 0 {
		// Nothing to do — not an error. Returns empty result for uniform
		// caller handling.
		output, _ := json.Marshal(map[string]any{"children": 0})
		return &Result{
			Pattern:    PatternOrchestratorWorkers,
			Output:     output,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}

	// 2. Fan out. Defensive clamps:
	//   - MaxParallel <= 0 (struct-literal construction that skipped the
	//     NewOrchestratorWorkersRunner default) → hard ceiling of
	//     maxParallelCeiling to prevent accidental thousand-goroutine fan-outs.
	//   - parallel > len(tasks) → len(tasks) (no point spinning idle slots).
	const maxParallelCeiling = 32
	parallel := r.MaxParallel
	if parallel <= 0 {
		parallel = maxParallelCeiling
	}
	if parallel > len(tasks) {
		parallel = len(tasks)
	}
	sem := make(chan struct{}, parallel)
	results := make([]*ChildResult, len(tasks))
	errs := make([]error, len(tasks))

	// CRITICAL: acquire the semaphore INSIDE the goroutine, gated by
	// ctx.Done. If we acquired in the parent loop, a canceled ctx during
	// a saturated fan-out would leave the parent blocked on `sem <-`
	// forever — the running children never hit the cancel path because
	// Run is still in the dispatch loop.
	var wg sync.WaitGroup
	for i, task := range tasks {
		i, task := i, task
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Acquire or abort on cancel.
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				errs[i] = ctx.Err()
				return
			}
			// Re-check after acquire: ctx may have canceled while waiting.
			if ctx.Err() != nil {
				errs[i] = ctx.Err()
				return
			}
			defer func() {
				if p := recover(); p != nil {
					slog.Error("workflow: child panicked", "task", task.ID, "panic", p, "stack", string(debug.Stack()))
					errs[i] = errors.New("the child failed unexpectedly")
				}
			}()
			out, err := r.ChildRunner.RunChild(ctx, task)
			if err != nil {
				errs[i] = err
				return
			}
			results[i] = out
		}()
	}
	wg.Wait()

	// If the whole invocation was canceled, don't pretend to synthesize a
	// successful result — surface Fatal so the caller's retry policy sees
	// the cancel.
	if ctx.Err() != nil {
		return nil, &Error{
			Kind:    ErrKindFatal,
			Pattern: PatternOrchestratorWorkers,
			Reason:  "context canceled during fan-out",
			Cause:   ctx.Err(),
		}
	}

	// 3. Synthesize. Synthesizer sees both results and errors — it can
	// decide whether partial failure is acceptable.
	final, err := r.Synthesizer.Synthesize(ctx, inv, results, errs)
	if err != nil {
		return nil, classifyRunnerError(err, ctx, PatternOrchestratorWorkers, "synthesizer failed")
	}
	if final == nil {
		return nil, &Error{Kind: ErrKindFatal, Pattern: PatternOrchestratorWorkers, Reason: "synthesizer returned nothing"}
	}

	output, _ := json.Marshal(map[string]any{
		"children":  len(tasks),
		"succeeded": countNonNil(results),
		"failed":    countNonNilErrs(errs),
		"summary":   final.Summary,
	})
	return &Result{
		Pattern:    PatternOrchestratorWorkers,
		Output:     output,
		Artifacts:  final.Artifacts,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

// Compile-time check.
var _ Runner = (*OrchestratorWorkersRunner)(nil)

// ChildPlanner decides how to fan out an invocation into one or more
// ChildTasks. Called once per orchestrator invocation.
type ChildPlanner interface {
	Plan(ctx context.Context, inv *Invocation) ([]ChildTask, error)
}

// ChildRunner executes a single child task. Called N times in parallel
// (subject to OrchestratorWorkersRunner.MaxParallel).
//
// Implementations are typically narrow ReAct loops with agent-scoped tool
// sets — the "worker" in orchestrator-workers.
type ChildRunner interface {
	RunChild(ctx context.Context, task ChildTask) (*ChildResult, error)
}

// ResultSynthesizer merges child outputs (and errors) into the parent's
// final Result. Gets both results AND errors so it can decide whether
// partial success is acceptable.
type ResultSynthesizer interface {
	Synthesize(ctx context.Context, inv *Invocation, results []*ChildResult, errs []error) (*SynthesizedResult, error)
}

// ChildTask is one unit of work for a ChildRunner.
type ChildTask struct {
	// ID uniquely identifies the task within a single fan-out (for logging).
	ID string

	// AgentID — which agent the child runs under.
	AgentID string

	// Intent or Tool — caller picks one. Intent → Routing-style child;
	// Tool+Args → Direct-style child. ChildRunner implementations inspect
	// both.
	Intent string
	Tool   string
	Args   map[string]any

	// Context passed to the child — the parent's Invocation.Item for the
	// item-scoped tasks, or custom data for ad-hoc tasks.
	Context map[string]any

	// OrgID / TenantID inherited from parent invocation.
	OrgID    string
	TenantID string
}

// ChildResult is what a single child returns on success.
type ChildResult struct {
	TaskID    string
	Output    json.RawMessage // child-defined shape
	Artifacts []ArtifactRef   // optional — children may produce artifacts
	Meta      map[string]any  // optional — narration, tokens used, etc.
}

// SynthesizedResult is the Synthesizer's merged output.
type SynthesizedResult struct {
	Summary   string // short human-readable roll-up for logs / UI
	Artifacts []ArtifactRef
}

// countNonNil counts non-nil entries in a generic any-slice. Used for the
// succeeded/failed count in output JSON.
func countNonNil[T any](slice []*T) int {
	n := 0
	for _, s := range slice {
		if s != nil {
			n++
		}
	}
	return n
}

// Specialization for []error (error is an interface, counts differently).
func countNonNilErrs(errs []error) int {
	n := 0
	for _, e := range errs {
		if e != nil {
			n++
		}
	}
	return n
}
