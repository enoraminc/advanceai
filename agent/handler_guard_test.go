package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/enoraminc/advanceai/agent/agenttest"
	"github.com/enoraminc/advanceai/core"
	"github.com/enoraminc/advanceai/llm"
	"github.com/enoraminc/advanceai/tools"
)

func handlerFor(p llm.Provider, mw ...ToolMiddleware) *Handler {
	reg := llm.NewRegistry()
	reg.Register(p)
	return NewHandler(&Runner{
		Providers:    reg,
		Sessions:     NewInMemSessionStore(),
		ToolBuilder:  &StaticToolBuilder{Tools: NewToolSet()},
		Middleware:   mw,
		DefaultModel: p.Models()[0],
	})
}

func send(h http.Handler, user, contentType, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/chat", strings.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-User", user)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestHandler_ScopeAndSessionCannotCollide(t *testing.T) {
	p := &recordingProvider{}
	h := handlerFor(p)
	h.ScopeFromRequest = func(r *http.Request) string { return r.Header.Get("X-User") }
	send(h, "g:42", "application/json", `{"session_id":"s","message":"one"}`)
	send(h, "g", "application/json", `{"session_id":"42:s","message":"two"}`)
	if n := len(p.reqs[1].Messages); n != 1 {
		t.Errorf("the second user's model call carried %d messages, want 1", n)
	}
}

func TestHandler_RequestKeysAreUniqueClearedAndHideTheUser(t *testing.T) {
	p := &recordingProvider{}
	h := handlerFor(p)
	h.ScopeFromRequest = func(*http.Request) string { return "user-7" }
	seen := map[string]bool{}
	for range 200 {
		send(h, "", "application/json", `{"message":"hi"}`)
	}
	for i, r := range p.reqs {
		if seen[r.SessionKey] {
			t.Fatalf("request key %q was used twice", r.SessionKey)
		}
		seen[r.SessionKey] = true
		if len(r.Messages) != 1 {
			t.Fatalf("anonymous request %d carried %d messages, want 1", i, len(r.Messages))
		}
		if strings.Contains(r.SessionKey, "user-7") {
			t.Fatalf("request key %q contains the user", r.SessionKey)
		}
	}
	if len(p.cleared) != len(p.reqs) || p.cleared[0] != p.reqs[0].SessionKey {
		t.Errorf("cleared %d of %d provider sessions", len(p.cleared), len(p.reqs))
	}
}

func TestHandler_RequiresJSONContentType(t *testing.T) {
	h := handlerFor(&recordingProvider{})
	if rr := send(h, "", "text/plain", `{"message":"hi"}`); rr.Code != http.StatusUnsupportedMediaType {
		t.Errorf("text/plain: status = %d, want 415", rr.Code)
	}
	if rr := send(h, "", "application/json; charset=utf-8", `{"message":"hi"}`); rr.Code != http.StatusOK {
		t.Errorf("JSON with a charset: status = %d, want 200", rr.Code)
	}
}

func TestHandler_RefusesOversizedBody(t *testing.T) {
	p := &recordingProvider{}
	rr := send(handlerFor(p), "", "application/json", `{"message":"`+strings.Repeat("a", 1<<20)+`"}`)
	if rr.Code != http.StatusBadRequest || len(p.reqs) != 0 {
		t.Errorf("status = %d, model calls = %d, want 400 and 0", rr.Code, len(p.reqs))
	}
}

func TestHandler_FailedRunIsNotSaved(t *testing.T) {
	h := handlerFor(&recordingProvider{fail: true})
	send(h, "", "application/json", `{"session_id":"s","message":"hi"}`)
	s, _ := h.runner.Sessions.GetOrCreate(context.Background(), "s")
	if got, _ := s.History(context.Background(), 0); len(got) != 0 {
		t.Errorf("history holds %d messages after a failed run, want 0", len(got))
	}
}

func TestHandler_AppliesToolMiddleware(t *testing.T) {
	ran := false
	blocked := func(tl tools.Tool) tools.Tool {
		return toolFunc{tl.Name(), func(json.RawMessage) (json.RawMessage, error) { return nil, errors.New("blocked") }}
	}
	p := &agenttest.StubProvider{Name_: "stub", Models_: []string{"m"}, Responses: [][]core.StreamEvent{
		{{Type: core.EventToolCallStart, Payload: map[string]string{"id": "1", "tool_name": "t", "input": "{}"}}, {Type: core.EventDone}},
		{{Type: core.EventDone}},
	}}
	h := handlerFor(p, blocked)
	h.runner.ToolBuilder = &StaticToolBuilder{Tools: NewToolSet(toolFunc{"t", func(json.RawMessage) (json.RawMessage, error) {
		ran = true
		return json.RawMessage(`{}`), nil
	}})}
	rr := send(h, "", "application/json", `{"message":"hi"}`)
	if ran || !strings.Contains(rr.Body.String(), "blocked") {
		t.Errorf("tool ran = %v, body = %s", ran, rr.Body)
	}
}

func TestHandler_TimeoutIsReportedAndNotSaved(t *testing.T) {
	h := handlerFor(stallingProvider{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/chat", strings.NewReader(`{"session_id":"s","message":"hi"}`))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if body := rr.Body.String(); !strings.Contains(body, `"type":"error"`) || strings.Contains(body, `"type":"done"`) {
		t.Errorf("body = %s, want an error and no done", body)
	}
	s, _ := h.runner.Sessions.GetOrCreate(context.Background(), "s")
	if got, _ := s.History(context.Background(), 0); len(got) != 0 {
		t.Errorf("history holds %d messages, want 0", len(got))
	}
}

func TestHandler_PassesMaxTokens(t *testing.T) {
	p := &recordingProvider{}
	h := handlerFor(p)
	h.runner.MaxTokens = 9000
	send(h, "", "application/json", `{"message":"hi"}`)
	if got := p.reqs[0].MaxTokens; got != 9000 {
		t.Errorf("MaxTokens = %d, want 9000", got)
	}
}
