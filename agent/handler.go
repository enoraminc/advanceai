package agent

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"time"

	"github.com/enoraminc/advanceai/core"
	"github.com/enoraminc/advanceai/llm"
)

// AgentRequest is the JSON body for the chat endpoint.
type AgentRequest struct {
	SessionID    string         `json:"session_id"`
	Message      string         `json:"message"`
	Model        string         `json:"model,omitempty"`
	SystemPrompt string         `json:"system_prompt,omitempty"`
	AgentID      string         `json:"agent_id,omitempty"`
	Messages     []core.Message `json:"messages,omitempty"` // client-supplied history override
}

// Handler is the SSE HTTP handler for chat. It accepts JSON only and streams
// model output as it arrives. It does not authenticate callers, decide which
// agent_id they may use, or filter text; the host adds all three.
type Handler struct {
	runner *Runner

	// ScopeFromRequest returns an isolation scope (typically the authenticated
	// user ID) used to namespace session IDs server-side. Without this, two
	// different callers passing the same client-supplied session_id would
	// share history — a cross-user data leak.
	//
	// Contract:
	//   - nil: no scoping. Only appropriate for a single-user local host.
	//   - set: must return a non-empty string per request. Returning "" is
	//     treated as an auth failure and the handler responds 401.
	ScopeFromRequest func(*http.Request) string
}

// NewHandler creates a new SSE handler backed by the given Runner.
func NewHandler(runner *Runner) *Handler {
	return &Handler{runner: runner}
}

// ServeHTTP handles a POST request and streams ReAct events as SSE.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// 1. Parse JSON body. Requiring the JSON content type keeps plain HTML forms
	// on other sites from posting here.
	if ct, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || ct != "application/json" {
		http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1 MB limit
	var req AgentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, fmt.Sprintf("invalid JSON: %v", err), http.StatusBadRequest)
		return
	}
	if req.Message == "" {
		http.Error(w, "message is required", http.StatusBadRequest)
		return
	}
	if req.SessionID == "" {
		req.SessionID = "anon-" + rand.Text()
	}

	// Scope the session key to the authenticated caller. An empty scope is
	// refused rather than treated as "no scope".
	var scopedSessionID string
	if h.ScopeFromRequest != nil {
		scope := h.ScopeFromRequest(r)
		if scope == "" {
			http.Error(w, "unauthorized: missing caller identity", http.StatusUnauthorized)
			return
		}
		// The length keeps ("a:b", "c") and ("a", "b:c") apart.
		scopedSessionID = fmt.Sprintf("%d:%s:%s", len(scope), scope, req.SessionID)
	} else {
		scopedSessionID = req.SessionID
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()

	// 2. Resolve model.
	// Precedence: request override > per-agent override > runner default.
	model := req.Model
	if model == "" && req.AgentID != "" {
		if override, ok := h.runner.ModelForAgent[req.AgentID]; ok && override != "" {
			model = override
		}
	}
	if model == "" {
		model = h.runner.DefaultModel
	}

	// 3. Get provider.
	provider, err := h.runner.Providers.ForModel(model)
	if err != nil {
		http.Error(w, fmt.Sprintf("provider error: %v", err), http.StatusBadRequest)
		return
	}

	// 4. Get/create session (keyed by scope-prefixed ID, set above).
	session, err := h.runner.Sessions.GetOrCreate(ctx, scopedSessionID)
	if err != nil {
		http.Error(w, fmt.Sprintf("session error: %v", err), http.StatusInternalServerError)
		return
	}

	// 5. Get history.
	var history []core.Message
	if len(req.Messages) > 0 {
		history = req.Messages
	} else {
		history, err = session.History(ctx, 20)
		if err != nil {
			http.Error(w, fmt.Sprintf("history error: %v", err), http.StatusInternalServerError)
			return
		}
	}

	// 6. Build tools.
	tools, err := h.runner.ToolBuilder.BuildToolSet(ctx, req.AgentID)
	if err != nil {
		http.Error(w, fmt.Sprintf("tool build error: %v", err), http.StatusInternalServerError)
		return
	}

	// 7. Apply middleware.
	tools = ApplyMiddleware(tools, h.runner.Middleware...)

	// 8. Build input message.
	input := core.Message{Role: core.RoleUser, Content: req.Message}

	// 9. Build RunConfig.
	// Precedence: request override > per-agent override > runner default.
	systemPrompt := req.SystemPrompt
	if systemPrompt == "" && req.AgentID != "" {
		if override, ok := h.runner.SystemPromptForAgent[req.AgentID]; ok && override != "" {
			systemPrompt = override
		}
	}
	if systemPrompt == "" {
		systemPrompt = h.runner.DefaultSystemPrompt
	}
	// Unique per-request session key. Stateful providers (notably Gemini)
	// use this to preserve conversation state across the ReAct loop's
	// iterations — particularly the thought_signatures that Gemini requires
	// on function_call parts in subsequent turns. Stateless providers
	// (Anthropic) ignore the key. Cleanup happens after the loop exits.
	sessionKey := "req-" + rand.Text()
	if cleaner, ok := provider.(llm.SessionCleaner); ok {
		defer cleaner.ClearSession(sessionKey)
	}

	config := RunConfig{
		Model:        model,
		SystemPrompt: systemPrompt,
		SessionKey:   sessionKey,
		MaxTokens:    h.runner.MaxTokens,
	}

	// 10. Set SSE headers BEFORE starting the stream.
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	// 11. Call RunReAct.
	eventCh := RunReAct(ctx, provider, tools, config, input, history)

	flusher, canFlush := w.(http.Flusher)

	// 12 & 13. Drain channel, write each event as SSE.
	var assistantText string
	var done, failed bool
	writeEvent := func(event core.StreamEvent) error {
		data, err := json.Marshal(event)
		if err != nil {
			slog.Error("agent: failed to marshal SSE event", "type", event.Type, "error", err)
			return nil
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return err
		}
		if canFlush {
			flusher.Flush()
		}
		return nil
	}
	for event := range eventCh {
		// Track assistant text for session persistence.
		if event.Type == core.EventToken {
			if payload, ok := event.Payload.(map[string]string); ok {
				assistantText += payload["text"]
			}
		}
		done = done || event.Type == core.EventDone
		failed = failed || event.Type == core.EventError
		if writeEvent(event) != nil {
			return // client disconnected
		}
	}
	if !done && !failed {
		// The run was cut off before it could report why.
		_ = writeEvent(core.StreamEvent{
			Type:    core.EventError,
			Payload: map[string]string{"error": "the run did not finish"},
		})
	}

	// 14. After a finished run only: append user + assistant messages to session.
	if done {
		if err := session.Append(ctx, input); err != nil {
			slog.Error("agent: failed to persist user message", "error", err)
		}
		if assistantText != "" {
			if err := session.Append(ctx, core.Message{Role: core.RoleAssistant, Content: assistantText}); err != nil {
				slog.Error("agent: failed to persist assistant message", "error", err)
			}
		}
	}
}
