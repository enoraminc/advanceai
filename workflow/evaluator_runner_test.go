package workflow

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
)

// fakeGenerator implements Generator. Tracks call count + can emit a
// revision-aware draft (if given a .reviseFn).
type fakeGenerator struct {
	calls    int32
	draft    *Draft
	err      error
	reviseFn func(attempt int, critique []CritiqueItem) *Draft
}

func (f *fakeGenerator) Draft(ctx context.Context, req GenerationRequest, critique []CritiqueItem) (*Draft, error) {
	n := atomic.AddInt32(&f.calls, 1)
	if f.err != nil {
		return nil, f.err
	}
	if f.reviseFn != nil {
		return f.reviseFn(int(n), critique), nil
	}
	return f.draft, nil
}

// fakeEvaluator accepts/rejects based on .acceptAfter (1 = accept on first
// attempt, 2 = accept on second, 0 = never accept).
type fakeEvaluator struct {
	calls       int32
	acceptAfter int
	critique    []CritiqueItem
	err         error
}

func (f *fakeEvaluator) Evaluate(ctx context.Context, req GenerationRequest, draft *Draft) (*Verdict, error) {
	n := atomic.AddInt32(&f.calls, 1)
	if f.err != nil {
		return nil, f.err
	}
	if f.acceptAfter > 0 && int(n) >= f.acceptAfter {
		return &Verdict{Accepted: true}, nil
	}
	return &Verdict{Accepted: false, Critique: f.critique}, nil
}

// fakePersister records Persist calls + returns synthetic refs.
type fakePersister struct {
	calls int32
	refs  []ArtifactRef
	err   error
}

func (f *fakePersister) Persist(ctx context.Context, req GenerationRequest, draft *Draft) ([]ArtifactRef, error) {
	atomic.AddInt32(&f.calls, 1)
	if f.err != nil {
		return nil, f.err
	}
	if f.refs != nil {
		return f.refs, nil
	}
	return []ArtifactRef{{Scope: "persona", Path: req.PersistTo + draft.Name + ".yaml"}}, nil
}

func TestEvaluatorOptimizerRunner_AcceptsFirstDraft(t *testing.T) {
	gen := &fakeGenerator{
		draft: &Draft{Name: "junior-pm", Artifacts: []DraftArtifact{{Scope: "persona", Body: []byte("kind: persona\n")}}},
	}
	eval := &fakeEvaluator{acceptAfter: 1}
	persist := &fakePersister{refs: []ArtifactRef{{Scope: "persona", Path: "personas/junior-pm.yaml"}}}

	r := NewEvaluatorOptimizerRunner(gen, eval, persist)

	inv := &Invocation{
		Source: "active-tasks",
		Authoring: &Authoring{
			PersistTo: "personas/", Scope: []string{"persona"},
			FreeText: "You are a junior PM — check TASK-1 every 2 days",
		},
	}

	res, err := r.Run(context.Background(), inv)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Pattern != PatternEvaluatorOptimizer {
		t.Errorf("Pattern = %q", res.Pattern)
	}
	if len(res.Artifacts) != 1 {
		t.Errorf("Artifacts = %d, want 1", len(res.Artifacts))
	}
	if gen.calls != 1 {
		t.Errorf("generator calls = %d, want 1", gen.calls)
	}
	if persist.calls != 1 {
		t.Errorf("persister calls = %d, want 1", persist.calls)
	}
}

func TestEvaluatorOptimizerRunner_RetriesUntilAccepted(t *testing.T) {
	gen := &fakeGenerator{
		reviseFn: func(attempt int, critique []CritiqueItem) *Draft {
			// Generator sees the critique on retry.
			return &Draft{Name: fmt.Sprintf("attempt-%d", attempt)}
		},
	}
	eval := &fakeEvaluator{
		acceptAfter: 3, // reject 1st + 2nd, accept 3rd
		critique:    []CritiqueItem{{Message: "missing cadence"}},
	}
	persist := &fakePersister{}

	r := NewEvaluatorOptimizerRunner(gen, eval, persist)
	r.MaxRetries = 5

	inv := &Invocation{
		Authoring: &Authoring{
			PersistTo: "widgets/", Scope: []string{"widget"},
			FreeText: "make a widget for blocked tasks",
		},
	}
	_, err := r.Run(context.Background(), inv)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if gen.calls != 3 {
		t.Errorf("generator calls = %d, want 3 (2 retries + success)", gen.calls)
	}
	if eval.calls != 3 {
		t.Errorf("evaluator calls = %d, want 3", eval.calls)
	}
	if persist.calls != 1 {
		t.Errorf("persister should be called only on success, got %d", persist.calls)
	}
}

func TestEvaluatorOptimizerRunner_ExhaustsRetries_UserFixable(t *testing.T) {
	gen := &fakeGenerator{draft: &Draft{Name: "bad"}}
	eval := &fakeEvaluator{
		acceptAfter: 99, // never accept
		critique:    []CritiqueItem{{Message: "still broken"}, {Message: "also bad"}},
	}
	persist := &fakePersister{}

	r := NewEvaluatorOptimizerRunner(gen, eval, persist)
	r.MaxRetries = 2 // 3 attempts total

	inv := &Invocation{
		Authoring: &Authoring{
			PersistTo: "p/", Scope: []string{"persona"},
			FreeText: "nope",
		},
	}
	_, err := r.Run(context.Background(), inv)
	if err == nil {
		t.Fatal("expected error")
	}
	if !IsKind(err, ErrKindUserFixable) {
		t.Errorf("expected UserFixable, got %v", err)
	}
	if gen.calls != 3 {
		t.Errorf("generator calls = %d, want 3 (MaxRetries=2 + initial)", gen.calls)
	}
	// Error should surface the critique so UI can display.
	msg := err.Error()
	if !containsSubstring(msg, "still broken") || !containsSubstring(msg, "also bad") {
		t.Errorf("error message should include critique: %s", msg)
	}
	if persist.calls != 0 {
		t.Errorf("persister should NOT be called on failure, got %d", persist.calls)
	}
}

func TestEvaluatorOptimizerRunner_GeneratorErrorTransient(t *testing.T) {
	gen := &fakeGenerator{err: fmt.Errorf("LLM rate limited")}
	r := NewEvaluatorOptimizerRunner(gen, &fakeEvaluator{}, &fakePersister{})

	inv := &Invocation{
		Authoring: &Authoring{
			PersistTo: "p/", Scope: []string{"persona"},
			FreeText: "x",
		},
	}
	_, err := r.Run(context.Background(), inv)
	if !IsKind(err, ErrKindTransient) {
		t.Errorf("LLM rate limit should be Transient, got %v", err)
	}
}

// When a Generator returns a classified
// *Error (e.g., UserFixable "free text too short"), the runner must
// preserve that Kind instead of blanket-classifying it as Transient.
func TestEvaluatorOptimizerRunner_PreservesGeneratorErrorKind(t *testing.T) {
	gen := &fakeGenerator{err: NewError(ErrKindUserFixable, "free text too short for a meaningful draft", nil)}
	r := NewEvaluatorOptimizerRunner(gen, &fakeEvaluator{}, &fakePersister{})

	inv := &Invocation{
		Authoring: &Authoring{
			PersistTo: "p/", Scope: []string{"persona"},
			FreeText: "x",
		},
	}
	_, err := r.Run(context.Background(), inv)
	if !IsKind(err, ErrKindUserFixable) {
		t.Errorf("generator-returned UserFixable should be preserved, got %v", err)
	}
}

// Same contract for the Evaluator.
func TestEvaluatorOptimizerRunner_PreservesEvaluatorErrorKind(t *testing.T) {
	gen := &fakeGenerator{draft: &Draft{}}
	eval := &fakeEvaluator{err: NewError(ErrKindFatal, "validator misconfigured", nil)}
	r := NewEvaluatorOptimizerRunner(gen, eval, &fakePersister{})

	inv := &Invocation{
		Authoring: &Authoring{
			PersistTo: "p/", Scope: []string{"persona"},
			FreeText: "x",
		},
	}
	_, err := r.Run(context.Background(), inv)
	if !IsKind(err, ErrKindFatal) {
		t.Errorf("evaluator-returned Fatal should be preserved, got %v", err)
	}
}

func TestEvaluatorOptimizerRunner_EvaluatorErrorTransient(t *testing.T) {
	gen := &fakeGenerator{draft: &Draft{}}
	eval := &fakeEvaluator{err: fmt.Errorf("validator blew up")}
	r := NewEvaluatorOptimizerRunner(gen, eval, &fakePersister{})

	inv := &Invocation{
		Authoring: &Authoring{
			PersistTo: "p/", Scope: []string{"persona"},
			FreeText: "x",
		},
	}
	_, err := r.Run(context.Background(), inv)
	if !IsKind(err, ErrKindTransient) {
		t.Errorf("evaluator error should be Transient, got %v", err)
	}
}

func TestEvaluatorOptimizerRunner_PersisterErrorTransient(t *testing.T) {
	gen := &fakeGenerator{draft: &Draft{Name: "ok"}}
	eval := &fakeEvaluator{acceptAfter: 1}
	persist := &fakePersister{err: fmt.Errorf("blob store offline")}
	r := NewEvaluatorOptimizerRunner(gen, eval, persist)

	inv := &Invocation{
		Authoring: &Authoring{
			PersistTo: "p/", Scope: []string{"persona"},
			FreeText: "x",
		},
	}
	_, err := r.Run(context.Background(), inv)
	if !IsKind(err, ErrKindTransient) {
		t.Errorf("persister error should be Transient, got %v", err)
	}
	if !containsSubstring(err.Error(), "blob store offline") {
		t.Errorf("error should surface persister's cause: %s", err.Error())
	}
}

func TestEvaluatorOptimizerRunner_EmptyFreeTextUserFixable(t *testing.T) {
	r := NewEvaluatorOptimizerRunner(&fakeGenerator{}, &fakeEvaluator{}, &fakePersister{})
	inv := &Invocation{
		Authoring: &Authoring{
			PersistTo: "p/",
			FreeText:  "   ",
		},
	}
	_, err := r.Run(context.Background(), inv)
	if !IsKind(err, ErrKindUserFixable) {
		t.Errorf("empty free text should be UserFixable, got %v", err)
	}
}

func TestEvaluatorOptimizerRunner_GeneratorSeesCritique(t *testing.T) {
	var seenCritiques [][]CritiqueItem
	gen := &fakeGenerator{
		reviseFn: func(attempt int, critique []CritiqueItem) *Draft {
			seenCritiques = append(seenCritiques, critique)
			return &Draft{Name: "x"}
		},
	}
	eval := &fakeEvaluator{
		acceptAfter: 2,
		critique:    []CritiqueItem{{Message: "add cadence"}},
	}
	r := NewEvaluatorOptimizerRunner(gen, eval, &fakePersister{})

	inv := &Invocation{
		Authoring: &Authoring{
			PersistTo: "p/", Scope: []string{"persona"},
			FreeText: "x",
		},
	}
	if _, err := r.Run(context.Background(), inv); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(seenCritiques) != 2 {
		t.Fatalf("generator called %d times, want 2", len(seenCritiques))
	}
	// First call sees nil critique, second call sees previous attempt's critique.
	if len(seenCritiques[0]) != 0 {
		t.Errorf("first attempt should have no critique")
	}
	if len(seenCritiques[1]) != 1 || seenCritiques[1][0].Message != "add cadence" {
		t.Errorf("second attempt should see rejection critique, got %+v", seenCritiques[1])
	}
}

func TestEvaluatorOptimizerRunner_MissingComponent(t *testing.T) {
	r := &EvaluatorOptimizerRunner{Generator: nil, Evaluator: &fakeEvaluator{}, Persister: &fakePersister{}}
	inv := &Invocation{
		Authoring: &Authoring{PersistTo: "p/", FreeText: "x"},
	}
	_, err := r.Run(context.Background(), inv)
	if !IsKind(err, ErrKindFatal) {
		t.Errorf("missing Generator should be Fatal, got %v", err)
	}
}

func TestEvaluatorOptimizerRunner_InvalidInvocationShape(t *testing.T) {
	r := NewEvaluatorOptimizerRunner(&fakeGenerator{}, &fakeEvaluator{}, &fakePersister{})
	// No Authoring — fatal shape error.
	inv := &Invocation{
		Preset: &Preset{ID: "x", Label: "x", Intent: "x"},
	}
	_, err := r.Run(context.Background(), inv)
	if !IsKind(err, ErrKindFatal) {
		t.Errorf("preset invocation given to evaluator-optimizer should be Fatal, got %v", err)
	}
}

func TestEvaluatorOptimizerRunner_ContextCancelDuringLoop(t *testing.T) {
	// Force generator to loop by always rejecting; cancel ctx between.
	gen := &fakeGenerator{draft: &Draft{}}
	eval := &fakeEvaluator{acceptAfter: 99, critique: []CritiqueItem{{Message: "no"}}}
	r := NewEvaluatorOptimizerRunner(gen, eval, &fakePersister{})
	r.MaxRetries = 10

	ctx, cancel := context.WithCancel(context.Background())
	// Cancel after 2 iterations.
	gen.reviseFn = func(attempt int, critique []CritiqueItem) *Draft {
		if attempt >= 2 {
			cancel()
		}
		return &Draft{}
	}

	inv := &Invocation{
		Authoring: &Authoring{PersistTo: "p/", FreeText: "x"},
	}
	_, err := r.Run(ctx, inv)
	if err == nil {
		t.Fatal("expected error after cancel")
	}
	var h *Error
	if !errors.As(err, &h) {
		t.Fatalf("expected *Error, got %T: %v", err, err)
	}
	if h.Kind != ErrKindFatal {
		t.Errorf("canceled ctx should be Fatal, got %s", h.Kind)
	}
}

// scriptedGenerator fails once with a retriable error, then succeeds.
type scriptedGenerator struct {
	seen []CritiqueItem
	req  GenerationRequest
	n    int
}

func (g *scriptedGenerator) Draft(_ context.Context, req GenerationRequest, critique []CritiqueItem) (*Draft, error) {
	g.n++
	if g.n == 1 {
		return nil, &RetriableGeneratorError{Feedback: "return two documents"}
	}
	g.seen, g.req = critique, req
	return &Draft{Name: "ok"}, nil
}

func TestEvaluatorOptimizerRunner_RetriableGeneratorErrorBecomesCritique(t *testing.T) {
	gen := &scriptedGenerator{}
	persist := &fakePersister{}
	r := NewEvaluatorOptimizerRunner(gen, &fakeEvaluator{acceptAfter: 1}, persist)
	r.AvailableTools = []string{"tasks.get", "tasks.comment"}

	if _, err := r.Run(context.Background(), &Invocation{Authoring: &Authoring{FreeText: "x", PersistTo: "p/"}}); err != nil {
		t.Fatal(err)
	}
	if len(gen.seen) != 1 || gen.seen[0].Fix != "return two documents" {
		t.Errorf("second attempt saw %+v, want the feedback", gen.seen)
	}
	if len(gen.req.AvailableTools) != 2 || gen.req.PersistTo != "p/" {
		t.Errorf("request lost host settings: %+v", gen.req)
	}
	if persist.calls != 1 {
		t.Errorf("persister called %d times, want 1", persist.calls)
	}
}
