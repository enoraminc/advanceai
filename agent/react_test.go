package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/enoraminc/advanceai/agent/agenttest"
	"github.com/enoraminc/advanceai/core"
	"github.com/enoraminc/advanceai/llm"
)

// drain collects all events from the channel.
func drain(ch <-chan core.StreamEvent) []core.StreamEvent {
	var events []core.StreamEvent
	for ev := range ch {
		events = append(events, ev)
	}
	return events
}

func TestRunReAct_TextOnly(t *testing.T) {
	provider := &agenttest.StubProvider{
		Name_: "stub",
		Responses: [][]core.StreamEvent{
			{
				{Type: core.EventToken, Payload: map[string]string{"text": "Hello!"}},
				{Type: core.EventDone, Payload: map[string]any{}},
			},
		},
	}

	ts := NewToolSet()
	config := RunConfig{Model: "test-model", MaxSteps: 5}
	input := core.Message{Role: core.RoleUser, Content: "Hi"}

	ch := RunReAct(context.Background(), provider, ts, config, input, nil)
	events := drain(ch)

	// Should have a token event and a done event.
	var gotToken, gotDone bool
	for _, ev := range events {
		switch ev.Type {
		case core.EventToken:
			gotToken = true
			payload := ev.Payload.(map[string]string)
			if payload["text"] != "Hello!" {
				t.Fatalf("token text = %q, want %q", payload["text"], "Hello!")
			}
		case core.EventDone:
			gotDone = true
		}
	}
	if !gotToken {
		t.Fatal("expected token event")
	}
	if !gotDone {
		t.Fatal("expected done event")
	}
}

func TestRunReAct_ToolCallThenText(t *testing.T) {
	provider := &agenttest.StubProvider{
		Name_: "stub",
		Responses: [][]core.StreamEvent{
			// Call 1: LLM requests a tool call.
			{
				{Type: core.EventToolCallStart, Payload: map[string]string{
					"id":        "tc_1",
					"tool_name": "get_weather",
					"input":     `{"city":"NYC"}`,
				}},
				{Type: core.EventDone, Payload: map[string]any{}},
			},
			// Call 2: LLM responds with text after seeing tool result.
			{
				{Type: core.EventToken, Payload: map[string]string{"text": "It's 72F"}},
				{Type: core.EventDone, Payload: map[string]any{}},
			},
		},
	}

	weatherTool := &agenttest.StubTool{
		Name_:        "get_weather",
		Description_: "gets weather",
		Schema_:      json.RawMessage(`{"type":"object"}`),
		Output:       json.RawMessage(`{"temp":72}`),
	}

	ts := NewToolSet(weatherTool)
	config := RunConfig{Model: "test-model", MaxSteps: 5}
	input := core.Message{Role: core.RoleUser, Content: "What's the weather in NYC?"}

	ch := RunReAct(context.Background(), provider, ts, config, input, nil)
	events := drain(ch)

	// Verify we got: tool_call_start, tool_call_result, token, done.
	types := make([]core.StreamEventType, len(events))
	for i, ev := range events {
		types[i] = ev.Type
	}

	expected := []core.StreamEventType{
		core.EventToolCallStart,
		core.EventToolCallResult,
		core.EventToken,
		core.EventDone,
	}
	if len(types) != len(expected) {
		t.Fatalf("got %d events %v, want %d events %v", len(types), types, len(expected), expected)
	}
	for i, typ := range expected {
		if types[i] != typ {
			t.Fatalf("event[%d] = %q, want %q", i, types[i], typ)
		}
	}

	// Verify tool was called with correct input.
	if len(weatherTool.Calls) != 1 {
		t.Fatalf("tool called %d times, want 1", len(weatherTool.Calls))
	}
	if string(weatherTool.Calls[0]) != `{"city":"NYC"}` {
		t.Fatalf("tool input = %s, want %s", weatherTool.Calls[0], `{"city":"NYC"}`)
	}
}

func TestRunReAct_MaxSteps(t *testing.T) {
	// Provider always returns a tool call (infinite loop).
	var responses [][]core.StreamEvent
	for i := 0; i < 10; i++ {
		responses = append(responses, []core.StreamEvent{
			{Type: core.EventToolCallStart, Payload: map[string]string{
				"id":        fmt.Sprintf("tc_%d", i),
				"tool_name": "echo",
				"input":     `{"x":"y"}`,
			}},
			{Type: core.EventDone, Payload: map[string]any{}},
		})
	}

	provider := &agenttest.StubProvider{Name_: "stub", Responses: responses}
	echoTool := &agenttest.StubTool{
		Name_:  "echo",
		Output: json.RawMessage(`{"result":"ok"}`),
	}

	ts := NewToolSet(echoTool)
	config := RunConfig{Model: "test-model", MaxSteps: 2}
	input := core.Message{Role: core.RoleUser, Content: "loop forever"}

	ch := RunReAct(context.Background(), provider, ts, config, input, nil)
	events := drain(ch)

	// Last event should be an error about max steps.
	last := events[len(events)-1]
	if last.Type != core.EventError {
		t.Fatalf("last event type = %q, want %q", last.Type, core.EventError)
	}
	payload := last.Payload.(map[string]string)
	if payload["error"] == "" {
		t.Fatal("expected error message about max steps")
	}
}

func TestRunReAct_ContextCancellation(t *testing.T) {
	// Provider blocks until context is cancelled.
	provider := &agenttest.StubProvider{
		Name_: "stub",
		Responses: [][]core.StreamEvent{
			// This response will be sent, but context will be cancelled during tool execution.
			{
				{Type: core.EventToolCallStart, Payload: map[string]string{
					"id":        "tc_1",
					"tool_name": "slow",
					"input":     `{}`,
				}},
				{Type: core.EventDone, Payload: map[string]any{}},
			},
		},
	}

	slowTool := &agenttest.StubTool{
		Name_:  "slow",
		Output: json.RawMessage(`{}`),
	}

	ts := NewToolSet(slowTool)
	config := RunConfig{Model: "test-model", MaxSteps: 5}
	input := core.Message{Role: core.RoleUser, Content: "go"}

	ctx, cancel := context.WithCancel(context.Background())

	ch := RunReAct(ctx, provider, ts, config, input, nil)

	// Cancel immediately.
	cancel()

	// Channel should close without panic.
	deadline := time.After(2 * time.Second)
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return // channel closed, success
			}
		case <-deadline:
			t.Fatal("channel did not close within timeout after context cancellation")
		}
	}
}

func TestRunReAct_ToolError(t *testing.T) {
	provider := &agenttest.StubProvider{
		Name_: "stub",
		Responses: [][]core.StreamEvent{
			// Call 1: LLM requests a tool call.
			{
				{Type: core.EventToolCallStart, Payload: map[string]string{
					"id":        "tc_1",
					"tool_name": "fail_tool",
					"input":     `{}`,
				}},
				{Type: core.EventDone, Payload: map[string]any{}},
			},
			// Call 2: LLM responds with text after seeing tool error.
			{
				{Type: core.EventToken, Payload: map[string]string{"text": "Sorry, failed."}},
				{Type: core.EventDone, Payload: map[string]any{}},
			},
		},
	}

	failTool := &agenttest.StubTool{
		Name_: "fail_tool",
		Err:   fmt.Errorf("connection refused"),
	}

	ts := NewToolSet(failTool)
	config := RunConfig{Model: "test-model", MaxSteps: 5}
	input := core.Message{Role: core.RoleUser, Content: "do the thing"}

	ch := RunReAct(context.Background(), provider, ts, config, input, nil)
	events := drain(ch)

	// Should have: tool_call_start, tool_call_result (with error), token, done.
	var foundToolResult bool
	for _, ev := range events {
		if ev.Type == core.EventToolCallResult {
			foundToolResult = true
			payload := ev.Payload.(map[string]string)
			if payload["status"] != "error" {
				t.Fatalf("tool result status = %q, want %q", payload["status"], "error")
			}
			if payload["output"] == "" {
				t.Fatal("expected error output in tool result")
			}
		}
	}
	if !foundToolResult {
		t.Fatal("expected tool_call_result event")
	}

	// Verify loop continued and we got a text response.
	last := events[len(events)-1]
	if last.Type != core.EventDone {
		t.Fatalf("last event = %q, want %q", last.Type, core.EventDone)
	}
}

// ErrorProvider always returns an error from Chat.
type ErrorProvider struct {
	Name_ string
	Err   error
}

func (e *ErrorProvider) Name() string { return e.Name_ }
func (e *ErrorProvider) Chat(_ context.Context, _ llm.ChatRequest) (<-chan core.StreamEvent, error) {
	return nil, e.Err
}
func (e *ErrorProvider) Embed(_ context.Context, _ string) ([]float32, error) { return nil, nil }
func (e *ErrorProvider) Models() []string                                     { return []string{"err-model"} }

func TestRunReAct_ProviderChatError(t *testing.T) {
	provider := &ErrorProvider{
		Name_: "err",
		Err:   fmt.Errorf("connection refused"),
	}

	ts := NewToolSet()
	config := RunConfig{Model: "err-model", MaxSteps: 5}
	input := core.Message{Role: core.RoleUser, Content: "Hi"}

	ch := RunReAct(context.Background(), provider, ts, config, input, nil)
	events := drain(ch)

	if len(events) == 0 {
		t.Fatal("expected at least one event")
	}
	last := events[len(events)-1]
	if last.Type != core.EventError {
		t.Fatalf("last event type = %q, want %q", last.Type, core.EventError)
	}
}

func TestRunReAct_EmptyHistory(t *testing.T) {
	provider := &agenttest.StubProvider{
		Name_: "stub",
		Responses: [][]core.StreamEvent{
			{
				{Type: core.EventToken, Payload: map[string]string{"text": "Hi!"}},
				{Type: core.EventDone, Payload: map[string]any{}},
			},
		},
	}

	ts := NewToolSet()
	config := RunConfig{Model: "test-model", MaxSteps: 5}
	input := core.Message{Role: core.RoleUser, Content: "Hello"}

	ch := RunReAct(context.Background(), provider, ts, config, input, []core.Message{})
	events := drain(ch)

	var gotDone bool
	for _, ev := range events {
		if ev.Type == core.EventDone {
			gotDone = true
		}
	}
	if !gotDone {
		t.Fatal("expected done event with empty history")
	}
}

func TestRunReAct_MultipleToolCallsInOneResponse(t *testing.T) {
	provider := &agenttest.StubProvider{
		Name_: "stub",
		Responses: [][]core.StreamEvent{
			// Call 1: LLM requests TWO tool calls at once.
			{
				{Type: core.EventToolCallStart, Payload: map[string]string{
					"id":        "tc_1",
					"tool_name": "get_weather",
					"input":     `{"city":"NYC"}`,
				}},
				{Type: core.EventToolCallStart, Payload: map[string]string{
					"id":        "tc_2",
					"tool_name": "get_time",
					"input":     `{"tz":"EST"}`,
				}},
				{Type: core.EventDone, Payload: map[string]any{}},
			},
			// Call 2: LLM text response after both tool results.
			{
				{Type: core.EventToken, Payload: map[string]string{"text": "NYC: 72F, EST time"}},
				{Type: core.EventDone, Payload: map[string]any{}},
			},
		},
	}

	weatherTool := &agenttest.StubTool{
		Name_:  "get_weather",
		Output: json.RawMessage(`{"temp":72}`),
	}
	timeTool := &agenttest.StubTool{
		Name_:  "get_time",
		Output: json.RawMessage(`{"time":"3pm"}`),
	}

	ts := NewToolSet(weatherTool, timeTool)
	config := RunConfig{Model: "test-model", MaxSteps: 5}
	input := core.Message{Role: core.RoleUser, Content: "Weather and time?"}

	ch := RunReAct(context.Background(), provider, ts, config, input, nil)
	events := drain(ch)

	// Count tool_call_result events — should be 2.
	var resultCount int
	for _, ev := range events {
		if ev.Type == core.EventToolCallResult {
			resultCount++
		}
	}
	if resultCount != 2 {
		t.Fatalf("expected 2 tool_call_result events, got %d", resultCount)
	}

	// Both tools must have been called.
	if len(weatherTool.Calls) != 1 {
		t.Errorf("weather tool called %d times, want 1", len(weatherTool.Calls))
	}
	if len(timeTool.Calls) != 1 {
		t.Errorf("time tool called %d times, want 1", len(timeTool.Calls))
	}
}

func TestRunReAct_ToolNotFound(t *testing.T) {
	provider := &agenttest.StubProvider{
		Name_: "stub",
		Responses: [][]core.StreamEvent{
			// LLM requests a tool that doesn't exist.
			{
				{Type: core.EventToolCallStart, Payload: map[string]string{
					"id":        "tc_1",
					"tool_name": "nonexistent_tool",
					"input":     `{}`,
				}},
				{Type: core.EventDone, Payload: map[string]any{}},
			},
			// LLM text response after seeing tool-not-found error.
			{
				{Type: core.EventToken, Payload: map[string]string{"text": "Sorry, can't do that."}},
				{Type: core.EventDone, Payload: map[string]any{}},
			},
		},
	}

	ts := NewToolSet() // empty — no tools
	config := RunConfig{Model: "test-model", MaxSteps: 5}
	input := core.Message{Role: core.RoleUser, Content: "use nonexistent"}

	ch := RunReAct(context.Background(), provider, ts, config, input, nil)
	events := drain(ch)

	// Should get a tool_call_result with error status.
	var foundResult bool
	for _, ev := range events {
		if ev.Type == core.EventToolCallResult {
			foundResult = true
			payload := ev.Payload.(map[string]string)
			if payload["status"] != "error" {
				t.Fatalf("tool result status = %q, want %q", payload["status"], "error")
			}
		}
	}
	if !foundResult {
		t.Fatal("expected tool_call_result event for missing tool")
	}
}

func TestRunReAct_DefaultMaxSteps(t *testing.T) {
	provider := &agenttest.StubProvider{
		Name_: "stub",
		Responses: [][]core.StreamEvent{
			{
				{Type: core.EventToken, Payload: map[string]string{"text": "ok"}},
				{Type: core.EventDone, Payload: map[string]any{}},
			},
		},
	}

	ts := NewToolSet()
	config := RunConfig{Model: "test-model"} // MaxSteps = 0 → default 10
	input := core.Message{Role: core.RoleUser, Content: "Hi"}

	ch := RunReAct(context.Background(), provider, ts, config, input, nil)
	events := drain(ch)

	var gotDone bool
	for _, ev := range events {
		if ev.Type == core.EventDone {
			gotDone = true
		}
	}
	if !gotDone {
		t.Fatal("expected done event with default MaxSteps")
	}
}
