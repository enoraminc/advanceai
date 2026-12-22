package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/enoraminc/advanceai/core"
	"github.com/enoraminc/advanceai/llm"
	"github.com/enoraminc/advanceai/tools"
)

// stallingProvider sends the start of an answer and then nothing until the
// request is cancelled.
type stallingProvider struct{}

func (stallingProvider) Name() string                                     { return "stall" }
func (stallingProvider) Models() []string                                 { return []string{"stall"} }
func (stallingProvider) Embed(context.Context, string) ([]float32, error) { return nil, nil }
func (stallingProvider) Chat(ctx context.Context, _ llm.ChatRequest) (<-chan core.StreamEvent, error) {
	ch := make(chan core.StreamEvent)
	go func() {
		defer close(ch)
		core.SendEvent(ctx, ch, core.StreamEvent{Type: core.EventToken, Payload: map[string]string{"text": "partial"}})
		<-ctx.Done()
	}()
	return ch, nil
}

func TestRunReAct_TimeoutIsNeverDone(t *testing.T) {
	for range 300 {
		ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		var last core.StreamEventType
		for ev := range RunReAct(ctx, stallingProvider{}, NewToolSet(), RunConfig{}, core.Message{Role: core.RoleUser, Content: "hi"}, nil) {
			last = ev.Type
		}
		cancel()
		if last != core.EventError {
			t.Fatalf("last event = %q, want %q", last, core.EventError)
		}
	}
}

// toolFunc is a tool backed by a function.
type toolFunc struct {
	name string
	run  func(json.RawMessage) (json.RawMessage, error)
}

func (f toolFunc) Name() string              { return f.name }
func (f toolFunc) Description() string       { return "" }
func (f toolFunc) Schema() json.RawMessage   { return nil }
func (f toolFunc) RiskLevel() core.RiskLevel { return core.RiskLow }
func (f toolFunc) Execute(_ context.Context, in json.RawMessage) (json.RawMessage, error) {
	return f.run(in)
}

var _ tools.Tool = toolFunc{}

// runOne executes a single tool call through the loop's tool step.
func runOne(t *testing.T, input string, run func(json.RawMessage) (json.RawMessage, error)) core.ToolCall {
	t.Helper()
	ch := make(chan core.StreamEvent, 8)
	msg := executeTools(context.Background(), ch, NewToolSet(toolFunc{"t", run}), []core.ToolCall{{ID: "1", ToolName: "t", Input: input}})
	if len(msg.ToolCalls) != 1 {
		t.Fatalf("got %d results, want 1", len(msg.ToolCalls))
	}
	tc := msg.ToolCalls[0]
	if !json.Valid([]byte(tc.Output)) {
		t.Errorf("output is not JSON: %q", tc.Output)
	}
	return tc
}

func TestExecuteTools_EmptyInputBecomesObject(t *testing.T) {
	var got string
	runOne(t, "", func(in json.RawMessage) (json.RawMessage, error) {
		got = string(in)
		return json.RawMessage(`{}`), nil
	})
	if got != "{}" {
		t.Errorf("tool received %q, want {}", got)
	}
}

func TestExecuteTools_BrokenInputNeverReachesTheTool(t *testing.T) {
	called := false
	tc := runOne(t, `{"a": "tr`, func(json.RawMessage) (json.RawMessage, error) {
		called = true
		return json.RawMessage(`{}`), nil
	})
	if called {
		t.Error("tool ran with broken input")
	}
	if tc.Status != "error" {
		t.Errorf("status = %q, want error", tc.Status)
	}
}

func TestExecuteTools_PanicBecomesErrorResult(t *testing.T) {
	tc := runOne(t, `{}`, func(json.RawMessage) (json.RawMessage, error) { panic("boom") })
	if tc.Status != "error" {
		t.Errorf("status = %q, want error", tc.Status)
	}
	if strings.Contains(tc.Output, "boom") {
		t.Errorf("the panic value reached the model: %s", tc.Output)
	}
}

func TestExecuteTools_ErrorTextIsValidJSON(t *testing.T) {
	tc := runOne(t, `{}`, func(json.RawMessage) (json.RawMessage, error) { return nil, errors.New("bad \x1b[31m \x00 \xff") })
	if tc.Status != "error" {
		t.Errorf("status = %q, want error", tc.Status)
	}
}

// recordingProvider keeps every request and answers "ok".
type recordingProvider struct {
	reqs    []llm.ChatRequest
	cleared []string
	fail    bool
}

func (p *recordingProvider) Name() string                                     { return "rec" }
func (p *recordingProvider) Models() []string                                 { return []string{"test-model"} }
func (p *recordingProvider) Embed(context.Context, string) ([]float32, error) { return nil, nil }
func (p *recordingProvider) ClearSession(key string)                          { p.cleared = append(p.cleared, key) }
func (p *recordingProvider) Chat(_ context.Context, r llm.ChatRequest) (<-chan core.StreamEvent, error) {
	p.reqs = append(p.reqs, r)
	ch := make(chan core.StreamEvent, 2)
	ch <- core.StreamEvent{Type: core.EventToken, Payload: map[string]string{"text": "ok"}}
	if p.fail {
		ch <- core.StreamEvent{Type: core.EventError, Payload: map[string]string{"error": "down"}}
	} else {
		ch <- core.StreamEvent{Type: core.EventDone}
	}
	close(ch)
	return ch, nil
}

func TestRunReAct_ForceFirstTool(t *testing.T) {
	p := &recordingProvider{}
	for range RunReAct(context.Background(), p, NewToolSet(), RunConfig{ForceFirstTool: true}, core.Message{Role: core.RoleUser, Content: "x"}, nil) {
	}
	if len(p.reqs) != 1 || !p.reqs[0].ForceToolUse {
		t.Errorf("first request did not force a tool: %+v", p.reqs)
	}
}

// eventsProvider replays the same events for every request, then closes.
type eventsProvider struct {
	recordingProvider
	events []core.StreamEvent
}

func (p *eventsProvider) Chat(context.Context, llm.ChatRequest) (<-chan core.StreamEvent, error) {
	ch := make(chan core.StreamEvent, len(p.events))
	for _, ev := range p.events {
		ch <- ev
	}
	close(ch)
	return ch, nil
}

func TestRunReAct_StreamWithoutDoneIsAnError(t *testing.T) {
	text := core.StreamEvent{Type: core.EventToken, Payload: map[string]string{"text": "half"}}
	call := core.StreamEvent{Type: core.EventToolCallStart, Payload: map[string]string{"id": "1", "tool_name": "t", "input": "{}"}}
	for name, events := range map[string][]core.StreamEvent{"nothing": nil, "text": {text}, "tool call": {text, call}} {
		ran := false
		ts := NewToolSet(toolFunc{"t", func(json.RawMessage) (json.RawMessage, error) {
			ran = true
			return json.RawMessage(`{}`), nil
		}})
		var got []core.StreamEventType
		for ev := range RunReAct(context.Background(), &eventsProvider{events: events}, ts, RunConfig{MaxSteps: 1}, core.Message{Role: core.RoleUser, Content: "x"}, nil) {
			got = append(got, ev.Type)
		}
		if ran || len(got) != len(events)+1 || got[len(got)-1] != core.EventError {
			t.Errorf("%s: tool ran = %v, events = %v, want one error at the end", name, ran, got)
		}
	}
}
