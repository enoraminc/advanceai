package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// EvaluatorOptimizerRunner implements PatternEvaluatorOptimizer, the
// generator / critic loop used to author artifacts from free text.
//
//  1. Generator drafts one or more artifacts.
//  2. Evaluator accepts the draft or returns a critique.
//  3. On rejection the Generator revises using that critique, up to
//     MaxRetries times.
//  4. An accepted draft goes to the Persister. A rejected one never does.
//
// The runner knows nothing about prompts, validators or storage; those live
// behind the three interfaces.
type EvaluatorOptimizerRunner struct {
	Generator Generator
	Evaluator Evaluator
	Persister ArtifactPersister

	// MaxRetries bounds the loop: 0 means a single attempt.
	MaxRetries int

	// AvailableTools is copied into every GenerationRequest so a generator can
	// choose from the host's real tool names instead of guessing. Optional.
	AvailableTools []string
}

// NewEvaluatorOptimizerRunner constructs the runner with three retries.
// Missing dependencies surface at Run time as a Fatal error.
func NewEvaluatorOptimizerRunner(gen Generator, eval Evaluator, persist ArtifactPersister) *EvaluatorOptimizerRunner {
	return &EvaluatorOptimizerRunner{
		Generator:  gen,
		Evaluator:  eval,
		Persister:  persist,
		MaxRetries: 3,
	}
}

// Pattern implements Runner.Pattern.
func (*EvaluatorOptimizerRunner) Pattern() Pattern { return PatternEvaluatorOptimizer }

// Run implements Runner.Run. If the loop does not converge it returns a
// UserFixable *Error whose message carries the last critique.
func (r *EvaluatorOptimizerRunner) Run(ctx context.Context, inv *Invocation) (*Result, error) {
	start := time.Now()
	if r == nil || r.Generator == nil || r.Evaluator == nil || r.Persister == nil {
		return nil, NewError(ErrKindFatal, "EvaluatorOptimizerRunner missing Generator / Evaluator / Persister", nil)
	}
	if inv == nil {
		return nil, NewError(ErrKindFatal, "nil invocation", nil)
	}
	req, err := buildGenerationRequest(inv)
	if err != nil {
		return nil, err
	}
	// Copy so that a host mutating its slice cannot change the request mid-run.
	req.AvailableTools = append([]string(nil), r.AvailableTools...)

	maxAttempts := r.MaxRetries + 1
	var lastCritique []CritiqueItem

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, &Error{
				Kind:    ErrKindFatal,
				Pattern: PatternEvaluatorOptimizer,
				Reason:  "context canceled during evaluator-optimizer loop",
				Cause:   err,
			}
		}

		draft, genErr := r.Generator.Draft(ctx, req, lastCritique)
		if genErr != nil {
			// Malformed model output is common and worth another attempt, so
			// it becomes critique instead of ending the loop.
			var retriable *RetriableGeneratorError
			if errors.As(genErr, &retriable) {
				lastCritique = []CritiqueItem{{
					Message: "generator could not produce valid draft",
					Fix:     retriable.Feedback,
				}}
				slog.Info("workflow: retrying generator with feedback",
					"attempt", attempt, "feedback", retriable.Feedback)
				continue
			}
			return nil, classifyRunnerError(genErr, ctx, PatternEvaluatorOptimizer,
				fmt.Sprintf("generator failed on attempt %d", attempt))
		}

		if draft == nil {
			return nil, &Error{Kind: ErrKindFatal, Pattern: PatternEvaluatorOptimizer, Reason: "generator returned no draft"}
		}

		verdict, evalErr := r.Evaluator.Evaluate(ctx, req, draft)
		if evalErr != nil {
			// The evaluator itself failed; this is not a "draft is bad" verdict.
			return nil, classifyRunnerError(evalErr, ctx, PatternEvaluatorOptimizer, "evaluator failed")
		}
		if verdict == nil {
			return nil, &Error{Kind: ErrKindFatal, Pattern: PatternEvaluatorOptimizer, Reason: "evaluator returned no verdict"}
		}
		if !verdict.Accepted {
			lastCritique = verdict.Critique
			continue
		}

		refs, persistErr := r.Persister.Persist(ctx, req, draft)
		if persistErr != nil {
			return nil, &Error{
				Kind: ErrKindTransient, Pattern: PatternEvaluatorOptimizer,
				Reason: "persist accepted draft", Cause: persistErr,
			}
		}
		output, _ := json.Marshal(map[string]any{
			"accepted":   true,
			"attempts":   attempt,
			"artifacts":  refs,
			"draft_name": draft.Name,
		})
		return &Result{
			Pattern:    PatternEvaluatorOptimizer,
			Output:     output,
			Artifacts:  refs,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}

	reason := "evaluator-optimizer did not converge within max retries"
	if len(lastCritique) > 0 {
		var parts []string
		for _, c := range lastCritique {
			parts = append(parts, c.Message)
		}
		reason = fmt.Sprintf("%s: %s", reason, strings.Join(parts, "; "))
	}
	return nil, &Error{Kind: ErrKindUserFixable, Pattern: PatternEvaluatorOptimizer, Reason: reason}
}

var _ Runner = (*EvaluatorOptimizerRunner)(nil)

// Generator drafts artifacts from the user's free text. On a retry,
// previousCritique holds the reasons the last draft was rejected.
type Generator interface {
	Draft(ctx context.Context, req GenerationRequest, previousCritique []CritiqueItem) (*Draft, error)
}

// Evaluator accepts or rejects a Draft. Implementations should run the same
// validation the host applies to hand-written artifacts: whatever is accepted
// here is persisted.
type Evaluator interface {
	Evaluate(ctx context.Context, req GenerationRequest, draft *Draft) (*Verdict, error)
}

// ArtifactPersister stores an accepted Draft and reports where it went.
type ArtifactPersister interface {
	Persist(ctx context.Context, req GenerationRequest, draft *Draft) ([]ArtifactRef, error)
}

// RetriableGeneratorError is returned by a Generator that could not produce a
// draft but should be asked again, for example because the model's output did
// not parse. Feedback is passed to the next attempt as critique.
type RetriableGeneratorError struct {
	Feedback string
	Cause    error
}

// Error implements error.
func (e *RetriableGeneratorError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("workflow: generator retriable: %s (cause: %v)", e.Feedback, e.Cause)
	}
	return "workflow: generator retriable: " + e.Feedback
}

// Unwrap exposes the underlying cause for errors.Is/As.
func (e *RetriableGeneratorError) Unwrap() error { return e.Cause }

// GenerationRequest is the input shared by Generator, Evaluator and Persister.
type GenerationRequest struct {
	FreeText       string
	Scope          []string // allowed DraftArtifact.Scope values
	PersistTo      string   // destination folder
	Source         string
	Item           map[string]any
	AvailableTools []string
	OrgID          string
	TenantID       string
}

// Draft is a single generation attempt. It may hold several artifacts that
// must be validated and persisted together.
type Draft struct {
	Name      string // short identifier for logs
	Artifacts []DraftArtifact
}

// DraftArtifact is one file in a Draft.
type DraftArtifact struct {
	Scope    string         `json:"scope"`
	Filename string         `json:"filename"` // no path
	Body     []byte         `json:"body"`
	Meta     map[string]any `json:"meta,omitempty"`
}

// Verdict is the Evaluator's decision.
type Verdict struct {
	Accepted bool
	Critique []CritiqueItem
}

// CritiqueItem is one reason a Draft was rejected.
type CritiqueItem struct {
	Artifact string // DraftArtifact.Filename; empty = general
	Field    string // path of the offending field, if known
	Message  string
	Fix      string // one-line hint for the next attempt
}

func buildGenerationRequest(inv *Invocation) (GenerationRequest, error) {
	if inv.Authoring == nil {
		return GenerationRequest{}, NewError(ErrKindFatal, "evaluator-optimizer requires Authoring on the invocation", nil)
	}
	if strings.TrimSpace(inv.Authoring.FreeText) == "" {
		return GenerationRequest{}, NewError(ErrKindUserFixable, "authoring free text is required", nil)
	}
	return GenerationRequest{
		FreeText:  inv.Authoring.FreeText,
		Scope:     inv.Authoring.Scope,
		PersistTo: inv.Authoring.PersistTo,
		Source:    inv.Source,
		Item:      inv.Item,
		OrgID:     inv.OrgID,
		TenantID:  inv.TenantID,
	}, nil
}
