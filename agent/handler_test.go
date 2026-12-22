package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/enoraminc/advanceai/agent/agenttest"
	"github.com/enoraminc/advanceai/core"
	"github.com/enoraminc/advanceai/llm"
)

// newTestRunner creates a Runner wired with StubProvider responses.
func newTestRunner(responses ...[]core.StreamEvent) *Runner {
	stub := &agenttest.StubProvider{
		Name_:     "stub",
		Responses: responses,
		Models_:   []string{"test-model"},
	}
	reg := llm.NewRegistry()
	reg.Register(stub)
	return &Runner{
		Providers:           reg,
		ToolBuilder:         &StaticToolBuilder{Tools: NewToolSet()},
		Sessions:            NewInMemSessionStore(),
		DefaultModel:        "test-model",
		DefaultSystemPrompt: "You are a helpful assistant.",
	}
}

// parseSSEEvents reads SSE data lines from the response body and decodes them.
func parseSSEEvents(body string) []core.StreamEvent {
	var events []core.StreamEvent
	scanner := bufio.NewScanner(strings.NewReader(body))
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := strings.TrimPrefix(line, "data: ")
		var ev core.StreamEvent
		if err := json.Unmarshal([]byte(data), &ev); err == nil {
			events = append(events, ev)
		}
	}
	return events
}

// postChat sends a chat request and returns the response recorder.
func postChat(t *testing.T, h *Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/chat", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

// tokenEvents builds a canned StubProvider response: one token + done.
func tokenEvents(text string) []core.StreamEvent {
	return []core.StreamEvent{
		{Type: core.EventToken, Payload: map[string]string{"text": text}},
		{Type: core.EventDone, Payload: map[string]any{"text": text}},
	}
}

func TestHandler_TextResponse(t *testing.T) {
	runner := newTestRunner(tokenEvents("Hello, world!"))
	h := NewHandler(runner)

	rr := postChat(t, h, `{"session_id":"s1","message":"Hi"}`)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
	if ct := rr.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("expected text/event-stream, got %q", ct)
	}

	events := parseSSEEvents(rr.Body.String())
	if len(events) == 0 {
		t.Fatal("expected SSE events, got none")
	}

	// Find token event.
	var foundToken, foundDone bool
	for _, ev := range events {
		if ev.Type == core.EventToken {
			foundToken = true
		}
		if ev.Type == core.EventDone {
			foundDone = true
		}
	}
	if !foundToken {
		t.Error("expected token event")
	}
	if !foundDone {
		t.Error("expected done event")
	}
}

func TestHandler_InvalidJSON(t *testing.T) {
	runner := newTestRunner()
	h := NewHandler(runner)

	req := httptest.NewRequest(http.MethodPost, "/chat", bytes.NewBufferString("not-json{{{"))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rr.Code)
	}
}

func TestHandler_MissingMessage(t *testing.T) {
	runner := newTestRunner()
	h := NewHandler(runner)

	rr := postChat(t, h, `{"session_id":"s1","message":""}`)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rr.Code)
	}
}

func TestHandler_SessionPersistence(t *testing.T) {
	runner := newTestRunner(
		tokenEvents("First response"),
		tokenEvents("Second response"),
	)
	h := NewHandler(runner)

	// First turn.
	rr1 := postChat(t, h, `{"session_id":"sess-persist","message":"Turn one"}`)
	if rr1.Code != http.StatusOK {
		t.Fatalf("turn 1: expected 200, got %d", rr1.Code)
	}

	// Second turn using same session_id.
	rr2 := postChat(t, h, `{"session_id":"sess-persist","message":"Turn two"}`)
	if rr2.Code != http.StatusOK {
		t.Fatalf("turn 2: expected 200, got %d", rr2.Code)
	}

	// Check session history has messages from both turns.
	sess, err := runner.Sessions.GetOrCreate(context.Background(), "sess-persist")
	if err != nil {
		t.Fatalf("GetOrCreate: %v", err)
	}
	history, err := sess.History(context.Background(), 0)
	if err != nil {
		t.Fatalf("History: %v", err)
	}

	// Expect at least 4 messages: user1, assistant1, user2, assistant2.
	if len(history) < 4 {
		t.Errorf("expected >= 4 messages in session history, got %d", len(history))
	}
}

func TestHandler_DefaultModel(t *testing.T) {
	runner := newTestRunner(tokenEvents("Using default model"))
	h := NewHandler(runner)

	// No model field in request — should fall back to runner.DefaultModel.
	rr := postChat(t, h, `{"session_id":"s-default","message":"Hello"}`)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d; body: %s", rr.Code, rr.Body.String())
	}

	events := parseSSEEvents(rr.Body.String())
	var foundDone bool
	for _, ev := range events {
		if ev.Type == core.EventDone {
			foundDone = true
		}
	}
	if !foundDone {
		t.Error("expected done event when using default model")
	}
}

func TestHandler_UnknownModel(t *testing.T) {
	runner := newTestRunner()
	h := NewHandler(runner)

	rr := postChat(t, h, `{"session_id":"s1","message":"Hi","model":"unknown-model"}`)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown model, got %d", rr.Code)
	}
}

func TestHandler_ToolCallFlow(t *testing.T) {
	runner := newTestRunner(
		// Call 1: LLM requests a tool.
		[]core.StreamEvent{
			{Type: core.EventToolCallStart, Payload: map[string]string{
				"id":        "tc_1",
				"tool_name": "echo",
				"input":     `{"msg":"hi"}`,
			}},
			{Type: core.EventDone, Payload: map[string]any{}},
		},
		// Call 2: LLM text response.
		[]core.StreamEvent{
			{Type: core.EventToken, Payload: map[string]string{"text": "Echoed!"}},
			{Type: core.EventDone, Payload: map[string]any{"text": "Echoed!"}},
		},
	)
	echoTool := &agenttest.StubTool{
		Name_:  "echo",
		Output: json.RawMessage(`{"echoed":"hi"}`),
	}
	runner.ToolBuilder = &StaticToolBuilder{Tools: NewToolSet(echoTool)}
	h := NewHandler(runner)

	rr := postChat(t, h, `{"session_id":"s-tool","message":"echo hi"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d; body: %s", rr.Code, rr.Body.String())
	}

	events := parseSSEEvents(rr.Body.String())

	// Expect sequence: tool_call_start, tool_call_result, token, done.
	types := make([]core.StreamEventType, 0, len(events))
	for _, ev := range events {
		types = append(types, ev.Type)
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

	// Verify tool was actually called.
	if len(echoTool.Calls) != 1 {
		t.Fatalf("echo tool called %d times, want 1", len(echoTool.Calls))
	}
}

func TestHandler_SSEFormat(t *testing.T) {
	runner := newTestRunner(tokenEvents("Hello"))
	h := NewHandler(runner)

	rr := postChat(t, h, `{"session_id":"s-sse","message":"Hi"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}

	body := rr.Body.String()

	// Every non-empty chunk must be "data: ...\n\n".
	lines := strings.Split(body, "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if !strings.HasPrefix(trimmed, "data: ") {
			t.Errorf("SSE line missing 'data: ' prefix: %q", trimmed)
		}
	}

	// Body must contain at least one "data: " line.
	if !strings.Contains(body, "data: ") {
		t.Fatal("response body has no SSE data lines")
	}

	// Each data line payload must be valid JSON.
	scanner := bufio.NewScanner(strings.NewReader(body))
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		payload := strings.TrimPrefix(line, "data: ")
		if !json.Valid([]byte(payload)) {
			t.Errorf("SSE payload is not valid JSON: %q", payload)
		}
	}
}

func TestHandler_ProviderStreamError(t *testing.T) {
	// Provider returns a stream that emits an error event.
	runner := newTestRunner([]core.StreamEvent{
		{Type: core.EventError, Payload: map[string]string{"error": "rate limited"}},
	})
	h := NewHandler(runner)

	rr := postChat(t, h, `{"session_id":"s-err","message":"Hi"}`)
	// Handler should still return 200 (SSE headers already sent).
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}

	events := parseSSEEvents(rr.Body.String())
	var foundError bool
	for _, ev := range events {
		if ev.Type == core.EventError {
			foundError = true
		}
	}
	if !foundError {
		t.Fatal("expected error event in SSE stream")
	}
}

func TestHandler_ClientHistoryOverride(t *testing.T) {
	runner := newTestRunner(tokenEvents("Reply"))
	h := NewHandler(runner)

	body := `{
		"session_id": "s-override",
		"message": "continue",
		"messages": [
			{"role": "user", "content": "previous question"},
			{"role": "assistant", "content": "previous answer"}
		]
	}`
	rr := postChat(t, h, body)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d; body: %s", rr.Code, rr.Body.String())
	}

	events := parseSSEEvents(rr.Body.String())
	var gotDone bool
	for _, ev := range events {
		if ev.Type == core.EventDone {
			gotDone = true
		}
	}
	if !gotDone {
		t.Fatal("expected done event with client-supplied history")
	}
}
