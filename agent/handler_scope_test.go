package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/enoraminc/advanceai/core"
)

// When ScopeFromRequest is configured, two callers using the
// same client-supplied session_id must not see each other's history.
func TestHandler_SessionScopedByRequestIdentity(t *testing.T) {
	runner := newTestRunner(
		tokenEvents("alice-reply"),
		tokenEvents("bob-reply"),
		tokenEvents("alice-reply-2"),
	)
	runner.Sessions = NewInMemSessionStore()
	h := NewHandler(runner)
	h.ScopeFromRequest = func(r *http.Request) string {
		return r.Header.Get("X-Test-User")
	}

	post := func(user, sessionID, message string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{
			"session_id": sessionID,
			"message":    message,
		})
		req := httptest.NewRequest(http.MethodPost, "/chat", strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-User", user)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr
	}

	// Alice sends a message under session "shared-id".
	aliceResp := post("alice", "shared-id", "my secret plan")
	if aliceResp.Code != http.StatusOK {
		t.Fatalf("alice POST: status=%d, body=%s", aliceResp.Code, aliceResp.Body.String())
	}

	// Bob uses the SAME session_id "shared-id". Must get an empty history,
	// not Alice's.
	aliceSess, err := runner.Sessions.GetOrCreate(nil, "5:alice:shared-id")
	if err != nil {
		t.Fatalf("lookup alice session: %v", err)
	}
	aliceHist, _ := aliceSess.History(nil, 10)
	if len(aliceHist) < 1 {
		t.Fatalf("alice session should have history after her POST, got %d messages", len(aliceHist))
	}

	bobSess, err := runner.Sessions.GetOrCreate(nil, "3:bob:shared-id")
	if err != nil {
		t.Fatalf("lookup bob session: %v", err)
	}
	bobHist, _ := bobSess.History(nil, 10)
	if len(bobHist) != 0 {
		t.Errorf("bob session leaked history from alice: %d messages in bob's session before he posted", len(bobHist))
	}

	// Explicit isolation: bob posts under same id; alice's history unchanged.
	bobResp := post("bob", "shared-id", "bob message")
	if bobResp.Code != http.StatusOK {
		t.Fatalf("bob POST: status=%d", bobResp.Code)
	}
	aliceHist2, _ := aliceSess.History(nil, 10)
	if len(aliceHist2) != len(aliceHist) {
		t.Errorf("bob's POST mutated alice's session (len %d -> %d)", len(aliceHist), len(aliceHist2))
	}
}

// When ScopeFromRequest is nil, sessions are keyed by the raw session_id.
// That is only acceptable for a single-user host.
func TestHandler_UnscopedSessions(t *testing.T) {
	runner := newTestRunner(tokenEvents("reply"))
	h := NewHandler(runner)
	// Do NOT set ScopeFromRequest.

	post := func(sessionID string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"session_id": sessionID, "message": "hi"})
		req := httptest.NewRequest(http.MethodPost, "/chat", strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr
	}
	if rr := post("s1"); rr.Code != http.StatusOK {
		t.Fatalf("unscoped POST: status=%d", rr.Code)
	}
	// Session exists under raw id "s1" (no prefix).
	if _, err := runner.Sessions.GetOrCreate(nil, "s1"); err != nil {
		t.Fatalf("session s1 not found: %v", err)
	}
}

// When ScopeFromRequest is set and returns empty (missing claims, ACL failure),
// the handler MUST reject the request rather than fall back to unscoped keys.
// Silent fallback would re-open the cross-user leak.
func TestHandler_EmptyScopeRejected(t *testing.T) {
	runner := newTestRunner(tokenEvents("reply"))
	h := NewHandler(runner)
	h.ScopeFromRequest = func(r *http.Request) string { return "" } // no identity

	body, _ := json.Marshal(map[string]any{"session_id": "s1", "message": "hi"})
	req := httptest.NewRequest(http.MethodPost, "/chat", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401 — empty scope must be rejected, not silently unscoped", rr.Code)
	}
}

// Request-supplied messages[] override still works with scoping on
// (history is client-owned, not server-loaded).
func TestHandler_ScopedWithClientMessagesOverride(t *testing.T) {
	runner := newTestRunner(tokenEvents("ok"))
	h := NewHandler(runner)
	h.ScopeFromRequest = func(r *http.Request) string { return "alice" }

	body, _ := json.Marshal(map[string]any{
		"session_id": "new-session",
		"message":    "hi",
		"messages":   []core.Message{{Role: core.RoleUser, Content: "prior"}},
	})
	req := httptest.NewRequest(http.MethodPost, "/chat", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}
}
