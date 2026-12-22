package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/enoraminc/advanceai/core"
	"github.com/enoraminc/advanceai/tools"
)

type nilParts struct{ nilDraft bool }

func (nilParts) Plan(context.Context, *Invocation) ([]ChildTask, error) {
	return []ChildTask{{ID: "1"}}, nil
}
func (nilParts) RunChild(context.Context, ChildTask) (*ChildResult, error) { return nil, nil }
func (nilParts) Synthesize(context.Context, *Invocation, []*ChildResult, []error) (*SynthesizedResult, error) {
	return nil, nil
}
func (n nilParts) Draft(context.Context, GenerationRequest, []CritiqueItem) (*Draft, error) {
	if n.nilDraft {
		return nil, nil
	}
	return &Draft{}, nil
}
func (n nilParts) Evaluate(context.Context, GenerationRequest, *Draft) (*Verdict, error) {
	if n.nilDraft {
		return &Verdict{Accepted: true}, nil
	}
	return nil, nil
}

func TestRunners_NilResultsAreErrors(t *testing.T) {
	inv := &Invocation{Authoring: &Authoring{FreeText: "x"}}
	for name, r := range map[string]Runner{
		"synthesizer": NewOrchestratorWorkersRunner(nilParts{}, nilParts{}, nilParts{}),
		"generator":   NewEvaluatorOptimizerRunner(nilParts{nilDraft: true}, nilParts{nilDraft: true}, &fakePersister{}),
		"evaluator":   NewEvaluatorOptimizerRunner(nilParts{}, nilParts{}, &fakePersister{}),
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("panic: %v", p)
				}
			}()
			if _, err := r.Run(context.Background(), inv); !IsKind(err, ErrKindFatal) {
				t.Errorf("err = %v, want a fatal workflow error", err)
			}
		})
	}
}

type riskyTool struct {
	tools.Tool
	risk core.RiskLevel
	ran  *bool
}

func (r riskyTool) Name() string              { return "t" }
func (r riskyTool) RiskLevel() core.RiskLevel { return r.risk }
func (r riskyTool) Execute(context.Context, json.RawMessage) (json.RawMessage, error) {
	*r.ran = true
	return json.RawMessage(`{}`), nil
}

func direct(t *testing.T, risk core.RiskLevel) (*DirectRunner, *bool) {
	t.Helper()
	ran := new(bool)
	reg := tools.NewRegistry()
	if err := reg.Register(riskyTool{risk: risk, ran: ran}); err != nil {
		t.Fatal(err)
	}
	return NewDirectRunner(reg), ran
}

var callT = &Invocation{Preset: &Preset{Action: &Action{Tool: "t"}}}

func TestDirectRunner_RefusesProhibitedTool(t *testing.T) {
	r, ran := direct(t, core.RiskProhibited)
	if _, err := r.Run(context.Background(), callT); !IsKind(err, ErrKindFatal) || *ran {
		t.Errorf("err = %v, tool ran = %v", err, *ran)
	}
}

type flakyDispatcher struct{ err error }

func (f flakyDispatcher) DispatchIntent(context.Context, IntentRequest) (*IntentResult, error) {
	return nil, f.err
}

func TestRoutingRunner_KeepsTheDispatchersErrorKind(t *testing.T) {
	r := NewRoutingRunner(flakyDispatcher{NewError(ErrKindUserFixable, "no such agent", nil)})
	_, err := r.Run(context.Background(), &Invocation{AgentID: "a", Preset: &Preset{Intent: "x"}})
	if !IsKind(err, ErrKindUserFixable) {
		t.Errorf("err = %v, want user_fixable", err)
	}
	if _, err = NewRoutingRunner(flakyDispatcher{errors.New("net")}).Run(context.Background(), &Invocation{AgentID: "a", Preset: &Preset{Intent: "x"}}); !IsKind(err, ErrKindTransient) {
		t.Errorf("err = %v, want transient", err)
	}
}

func TestDirectRunner_MiddlewareCanRefuse(t *testing.T) {
	r, ran := direct(t, core.RiskHigh)
	var order []string
	mark := func(name string, refuse bool) tools.Middleware {
		return func(next tools.Tool) tools.Tool { return markTool{next, name, refuse, &order} }
	}
	r.Middleware = []tools.Middleware{mark("outer", false), mark("inner", true)}
	_, err := r.Run(context.Background(), callT)
	if !IsKind(err, ErrKindFatal) || !errors.Is(err, tools.ErrRefused) || *ran {
		t.Errorf("err = %v, tool ran = %v, want a fatal refusal", err, *ran)
	}
	if len(order) != 2 || order[0] != "outer" {
		t.Errorf("order = %v, want outer first", order)
	}
}

type markTool struct {
	tools.Tool
	name   string
	refuse bool
	order  *[]string
}

func (m markTool) Execute(ctx context.Context, in json.RawMessage) (json.RawMessage, error) {
	*m.order = append(*m.order, m.name)
	if m.refuse {
		return nil, tools.ErrRefused
	}
	return m.Tool.Execute(ctx, in)
}

type panickyChild struct{ regionsLike }
type regionsLike struct{}

func (regionsLike) Plan(context.Context, *Invocation) ([]ChildTask, error) {
	return []ChildTask{{ID: "1"}, {ID: "2"}}, nil
}
func (regionsLike) Synthesize(_ context.Context, _ *Invocation, _ []*ChildResult, errs []error) (*SynthesizedResult, error) {
	if countNonNilErrs(errs) != 1 {
		return nil, errors.New("want one failed child")
	}
	return &SynthesizedResult{Summary: "ok"}, nil
}
func (panickyChild) RunChild(_ context.Context, t ChildTask) (*ChildResult, error) {
	if t.ID == "2" {
		panic("boom")
	}
	return &ChildResult{TaskID: t.ID}, nil
}

func TestOrchestrator_ChildPanicIsAChildError(t *testing.T) {
	p := panickyChild{}
	if _, err := NewOrchestratorWorkersRunner(p, p, p).Run(context.Background(), &Invocation{}); err != nil {
		t.Error(err)
	}
}

func TestDirectRunner_RefusesProhibitedInAnySpelling(t *testing.T) {
	for _, risk := range []core.RiskLevel{"Prohibited", " PROHIBITED "} {
		r, ran := direct(t, risk)
		if _, err := r.Run(context.Background(), callT); !IsKind(err, ErrKindFatal) || *ran {
			t.Errorf("risk %q: err = %v, tool ran = %v", risk, err, *ran)
		}
	}
}

func TestDirectRunner_RefusesUnknownRisk(t *testing.T) {
	for _, risk := range []core.RiskLevel{"", "prohibitted", "critical"} {
		r, ran := direct(t, risk)
		if _, err := r.Run(context.Background(), callT); !IsKind(err, ErrKindFatal) || !errors.Is(err, tools.ErrRefused) || *ran {
			t.Errorf("risk %q: err = %v, tool ran = %v", risk, err, *ran)
		}
	}
	for _, risk := range []core.RiskLevel{core.RiskLow, core.RiskMedium, "High"} {
		r, ran := direct(t, risk)
		if _, err := r.Run(context.Background(), callT); err != nil || !*ran {
			t.Errorf("risk %q: err = %v, tool ran = %v", risk, err, *ran)
		}
	}
}
