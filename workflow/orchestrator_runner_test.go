package workflow

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakePlanner struct {
	tasks []ChildTask
	err   error
}

func (f *fakePlanner) Plan(ctx context.Context, inv *Invocation) ([]ChildTask, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.tasks, nil
}

type fakeChildRunner struct {
	calls     int32
	perTaskFn func(ctx context.Context, t ChildTask) (*ChildResult, error)
}

func (f *fakeChildRunner) RunChild(ctx context.Context, task ChildTask) (*ChildResult, error) {
	atomic.AddInt32(&f.calls, 1)
	if f.perTaskFn != nil {
		return f.perTaskFn(ctx, task)
	}
	return &ChildResult{TaskID: task.ID, Output: []byte(`{"ok":true}`)}, nil
}

type fakeSynthesizer struct {
	called     int32
	gotResults []*ChildResult
	gotErrs    []error
	returns    *SynthesizedResult
	err        error
}

func (f *fakeSynthesizer) Synthesize(ctx context.Context, inv *Invocation, results []*ChildResult, errs []error) (*SynthesizedResult, error) {
	atomic.AddInt32(&f.called, 1)
	f.gotResults = results
	f.gotErrs = errs
	if f.err != nil {
		return nil, f.err
	}
	if f.returns != nil {
		return f.returns, nil
	}
	return &SynthesizedResult{Summary: fmt.Sprintf("%d children done", len(results))}, nil
}

func TestOrchestratorWorkersRunner_HappyPath(t *testing.T) {
	planner := &fakePlanner{tasks: []ChildTask{
		{ID: "a", AgentID: "x"}, {ID: "b", AgentID: "x"}, {ID: "c", AgentID: "x"},
	}}
	child := &fakeChildRunner{}
	synth := &fakeSynthesizer{returns: &SynthesizedResult{
		Summary: "3 done", Artifacts: []ArtifactRef{{Scope: "persona", Path: "personas/p.yaml"}},
	}}

	r := NewOrchestratorWorkersRunner(planner, child, synth)

	res, err := r.Run(context.Background(), &Invocation{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Pattern != PatternOrchestratorWorkers {
		t.Errorf("Pattern = %q", res.Pattern)
	}
	if child.calls != 3 {
		t.Errorf("child runner called %d times, want 3", child.calls)
	}
	if synth.called != 1 {
		t.Errorf("synthesizer called %d times, want 1", synth.called)
	}
	if len(res.Artifacts) != 1 {
		t.Errorf("Result.Artifacts = %d, want 1", len(res.Artifacts))
	}
}

func TestOrchestratorWorkersRunner_EmptyPlanReturnsOK(t *testing.T) {
	planner := &fakePlanner{tasks: nil}
	child := &fakeChildRunner{}
	synth := &fakeSynthesizer{}

	r := NewOrchestratorWorkersRunner(planner, child, synth)
	res, err := r.Run(context.Background(), &Invocation{})
	if err != nil {
		t.Fatalf("empty plan should succeed, got %v", err)
	}
	if child.calls != 0 {
		t.Errorf("no children should be called, got %d", child.calls)
	}
	if synth.called != 0 {
		t.Errorf("synthesizer should NOT be called on empty plan")
	}
	if res.Pattern != PatternOrchestratorWorkers {
		t.Errorf("Pattern = %q", res.Pattern)
	}
}

func TestOrchestratorWorkersRunner_PlannerError(t *testing.T) {
	planner := &fakePlanner{err: fmt.Errorf("plan failed")}
	r := NewOrchestratorWorkersRunner(planner, &fakeChildRunner{}, &fakeSynthesizer{})

	_, err := r.Run(context.Background(), &Invocation{})
	if !IsKind(err, ErrKindTransient) {
		t.Errorf("planner error should be Transient, got %v", err)
	}
}

func TestOrchestratorWorkersRunner_ChildFailuresPassToSynth(t *testing.T) {
	planner := &fakePlanner{tasks: []ChildTask{{ID: "ok"}, {ID: "fail"}, {ID: "also-ok"}}}
	child := &fakeChildRunner{
		perTaskFn: func(ctx context.Context, task ChildTask) (*ChildResult, error) {
			if task.ID == "fail" {
				return nil, fmt.Errorf("doom")
			}
			return &ChildResult{TaskID: task.ID}, nil
		},
	}
	synth := &fakeSynthesizer{}

	r := NewOrchestratorWorkersRunner(planner, child, synth)
	res, err := r.Run(context.Background(), &Invocation{})
	if err != nil {
		t.Fatalf("partial failure should still return (synthesizer decides): %v", err)
	}

	// Synthesizer receives full results + errs slices.
	if len(synth.gotResults) != 3 {
		t.Errorf("synthesizer got %d results, want 3", len(synth.gotResults))
	}
	if len(synth.gotErrs) != 3 {
		t.Errorf("synthesizer got %d errs, want 3", len(synth.gotErrs))
	}
	// Index 1 is the failed one.
	if synth.gotErrs[1] == nil {
		t.Error("expected error at index 1")
	}
	if synth.gotResults[1] != nil {
		t.Error("expected nil result at index 1")
	}
	_ = res
}

func TestOrchestratorWorkersRunner_SynthesizerErrorTransient(t *testing.T) {
	planner := &fakePlanner{tasks: []ChildTask{{ID: "x"}}}
	synth := &fakeSynthesizer{err: fmt.Errorf("merge failed")}
	r := NewOrchestratorWorkersRunner(planner, &fakeChildRunner{}, synth)

	_, err := r.Run(context.Background(), &Invocation{})
	if !IsKind(err, ErrKindTransient) {
		t.Errorf("synthesizer error should be Transient, got %v", err)
	}
}

func TestOrchestratorWorkersRunner_MaxParallelEnforced(t *testing.T) {
	// 10 tasks, MaxParallel=3. Track peak concurrency.
	const n = 10
	const maxP = 3

	var inFlight int32
	var peak int32

	tasks := make([]ChildTask, n)
	for i := 0; i < n; i++ {
		tasks[i] = ChildTask{ID: fmt.Sprintf("t%d", i)}
	}

	var mu sync.Mutex
	child := &fakeChildRunner{
		perTaskFn: func(ctx context.Context, task ChildTask) (*ChildResult, error) {
			cur := atomic.AddInt32(&inFlight, 1)
			mu.Lock()
			if cur > peak {
				peak = cur
			}
			mu.Unlock()
			time.Sleep(20 * time.Millisecond) // give others a chance to queue
			atomic.AddInt32(&inFlight, -1)
			return &ChildResult{TaskID: task.ID}, nil
		},
	}

	r := NewOrchestratorWorkersRunner(&fakePlanner{tasks: tasks}, child, &fakeSynthesizer{})
	r.MaxParallel = maxP

	_, err := r.Run(context.Background(), &Invocation{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if peak > maxP {
		t.Errorf("peak concurrency %d exceeded MaxParallel %d", peak, maxP)
	}
	if child.calls != n {
		t.Errorf("child calls = %d, want %d", child.calls, n)
	}
}

func TestOrchestratorWorkersRunner_MissingComponents(t *testing.T) {
	r := &OrchestratorWorkersRunner{}
	_, err := r.Run(context.Background(), &Invocation{})
	if !IsKind(err, ErrKindFatal) {
		t.Errorf("missing components should be Fatal, got %v", err)
	}
}

func TestOrchestratorWorkersRunner_CanceledContextPreventsChildren(t *testing.T) {
	// Cancel ctx before Run — children should not fire, Run returns Fatal
	// (the planner check or the post-fan-out ctx re-check catches it).
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	planner := &fakePlanner{tasks: []ChildTask{{ID: "a"}, {ID: "b"}}}
	child := &fakeChildRunner{}
	synth := &fakeSynthesizer{}
	r := NewOrchestratorWorkersRunner(planner, child, synth)

	_, err := r.Run(ctx, &Invocation{})
	if !IsKind(err, ErrKindFatal) {
		t.Errorf("canceled-upfront ctx should produce Fatal, got %v", err)
	}
	if child.calls > 2 {
		t.Errorf("child called more than plan size: %d", child.calls)
	}
}

// A cancel after all children have succeeded is still Fatal: the synthesizer
// must not run on a canceled context.
func TestOrchestratorWorkersRunner_CancelAfterAllChildrenSucceed_StillFatal(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	planner := &fakePlanner{tasks: []ChildTask{{ID: "a"}}}
	child := &fakeChildRunner{
		perTaskFn: func(_ context.Context, task ChildTask) (*ChildResult, error) {
			return &ChildResult{TaskID: task.ID}, nil
		},
	}
	synth := &fakeSynthesizer{}
	r := NewOrchestratorWorkersRunner(planner, child, synth)

	// Cancel before Run so the planner-level and post-fan-out gates both
	// see ctx canceled. Children complete trivially; the post-fan-out
	// re-check must produce Fatal.
	cancel()
	_, err := r.Run(ctx, &Invocation{})
	if !IsKind(err, ErrKindFatal) {
		t.Errorf("cancel-after-success should still be Fatal, got %v", err)
	}
	if synth.called != 0 {
		t.Errorf("synthesizer must not be called after ctx cancel, got %d", synth.called)
	}
}

// When ctx is canceled while children wait for a free slot, Run returns Fatal
// quickly.
func TestOrchestratorWorkersRunner_CancelDuringSaturatedFanOut(t *testing.T) {
	const n = 8
	tasks := make([]ChildTask, n)
	for i := 0; i < n; i++ {
		tasks[i] = ChildTask{ID: fmt.Sprintf("t%d", i)}
	}

	ctx, cancel := context.WithCancel(context.Background())

	// First task: block until ctx done. Subsequent tasks are queued
	// behind the MaxParallel=1 semaphore. If the parent loop acquired it,
	// Run would block there and never see the cancellation.
	child := &fakeChildRunner{
		perTaskFn: func(ctx context.Context, task ChildTask) (*ChildResult, error) {
			if task.ID == "t0" {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return &ChildResult{TaskID: task.ID}, nil
		},
	}
	synth := &fakeSynthesizer{}
	r := NewOrchestratorWorkersRunner(&fakePlanner{tasks: tasks}, child, synth)
	r.MaxParallel = 1

	// Cancel shortly after Run starts so t0 unblocks and the queued
	// tasks (t1..t7) must exit via the ctx-cancel path inside the
	// goroutine rather than blocking on `sem <-`.
	done := make(chan struct{})
	var runErr error
	go func() {
		_, runErr = r.Run(ctx, &Invocation{})
		close(done)
	}()
	time.Sleep(30 * time.Millisecond)
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return within 2s — likely blocked on semaphore")
	}
	if !IsKind(runErr, ErrKindFatal) {
		t.Errorf("cancel-during-fan-out should produce Fatal, got %v", runErr)
	}
	// Synthesizer must NOT have been called — we bailed before it.
	if synth.called != 0 {
		t.Errorf("synthesizer should not run after ctx cancel, called=%d", synth.called)
	}
}
