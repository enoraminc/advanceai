// Package agentdispatch implements workflow.IntentDispatcher on top of the
// ReAct loop. It is a separate package so that workflow does not depend on
// agent.
package agentdispatch

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/enoraminc/advanceai/agent"
	"github.com/enoraminc/advanceai/core"
	"github.com/enoraminc/advanceai/workflow"
)

// ReactIntentDispatcher runs an intent through agent.RunReAct with the model,
// prompt, tools and middleware the Runner has configured for that agent, so a
// routed workflow behaves like chat with the same agent.
type ReactIntentDispatcher struct {
	// Runner is the shared agent.Runner — source of ToolBuilder + per-agent
	// model/prompt overrides. Must be non-nil.
	Runner *agent.Runner
	// Providers maps model name → llm.Provider. Must be non-nil.
	Providers agent.ProviderRegistry
}

// NewReactIntentDispatcher constructs a dispatcher. Nil arguments produce
// an error at DispatchIntent time.
func NewReactIntentDispatcher(runner *agent.Runner, providers agent.ProviderRegistry) *ReactIntentDispatcher {
	return &ReactIntentDispatcher{
		Runner:    runner,
		Providers: providers,
	}
}

// DispatchIntent runs one ReAct loop against the configured agent.
//
// Resolves (in order):
//   - model: ModelForAgent[agentID], DefaultAgenticModel, DefaultModel
//   - systemPrompt: Runner.SystemPromptForAgent[agentID] → Runner.DefaultSystemPrompt
//   - tools: Runner.ToolBuilder.BuildToolSet(ctx, agentID)
//   - provider: Providers.ForModel(resolvedModel)
//
// Consumes the event channel until EventDone (success) or EventError
// (failure). A channel that closes without either also counts as failure.
// req.OrgID and req.TenantID are not used.
func (d *ReactIntentDispatcher) DispatchIntent(ctx context.Context, req workflow.IntentRequest) (*workflow.IntentResult, error) {
	if d == nil || d.Runner == nil {
		return nil, fmt.Errorf("react dispatcher: Runner is nil")
	}
	if d.Providers == nil {
		return nil, fmt.Errorf("react dispatcher: Providers is nil")
	}
	if req.AgentID == "" {
		return nil, fmt.Errorf("react dispatcher: AgentID is empty")
	}

	model := d.Runner.DefaultModel
	if d.Runner.DefaultAgenticModel != "" {
		model = d.Runner.DefaultAgenticModel
	}
	if m, ok := d.Runner.ModelForAgent[req.AgentID]; ok && m != "" {
		model = m
	}
	if model == "" {
		return nil, fmt.Errorf("react dispatcher: no model configured for agent %q", req.AgentID)
	}

	// Resolve system prompt.
	systemPrompt := d.Runner.DefaultSystemPrompt
	if sp, ok := d.Runner.SystemPromptForAgent[req.AgentID]; ok && sp != "" {
		systemPrompt = sp
	}

	// Resolve provider.
	provider, err := d.Providers.ForModel(model)
	if err != nil {
		return nil, fmt.Errorf("react dispatcher: provider lookup for model %q: %w", model, err)
	}

	// Build tool set for this agent.
	if d.Runner.ToolBuilder == nil {
		return nil, fmt.Errorf("react dispatcher: Runner.ToolBuilder is nil")
	}
	tools, err := d.Runner.ToolBuilder.BuildToolSet(ctx, req.AgentID)
	if err != nil {
		return nil, fmt.Errorf("react dispatcher: build tools for agent %q: %w", req.AgentID, err)
	}
	// Apply runner middleware (audit, security, etc.) — workflow runs
	// pass the same gates as chat.
	tools = agent.ApplyMiddleware(tools, d.Runner.Middleware...)

	cfg := agent.RunConfig{
		Model:        model,
		SystemPrompt: systemPrompt,
		MaxTokens:    d.Runner.MaxTokens,
		MaxSteps:     req.MaxSteps,
		SessionKey:   "", // each dispatch is stateless
	}

	input := core.Message{
		Role:    "user",
		Content: req.Intent,
	}

	eventCh := agent.RunReAct(ctx, provider, tools, cfg, input, nil /* no history */)

	return drainReActChannel(eventCh)
}

// drainReActChannel consumes events from RunReAct until EventDone / EventError
// or channel close. Accumulates final text + tool traces. Context cancellation
// propagates to the caller.
func drainReActChannel(eventCh <-chan core.StreamEvent) (*workflow.IntentResult, error) {
	result := &workflow.IntentResult{}
	results := 0

	for ev := range eventCh {
		switch ev.Type {
		case core.EventToolCallStart:
			// Tool call event — record name if available.
			if name, ok := payloadString(ev.Payload, "tool_name"); ok {
				result.ToolCalls = append(result.ToolCalls, workflow.ToolCallTrace{Name: name, OK: true})
			}
		case core.EventToolCallResult:
			// Results arrive in call order, one per started call.
			if results < len(result.ToolCalls) {
				if status, _ := payloadString(ev.Payload, "status"); status == "error" {
					result.ToolCalls[results].OK = false
					result.ToolCalls[results].Error, _ = payloadString(ev.Payload, "output")
				}
				results++
			}
		case core.EventDone:
			// Final text may be in payload["text"].
			if text, ok := payloadString(ev.Payload, "text"); ok {
				result.FinalText = text
			}
			return result, nil
		case core.EventError:
			// Log the raw payload so the underlying cause isn't lost even
			// when payloadString can't extract the "error" field (e.g.,
			// non-string error object).
			errMsg, ok := payloadString(ev.Payload, "error")
			if !ok || errMsg == "" {
				slog.Warn("agentdispatch: EventError with unparseable payload",
					"payload", fmt.Sprintf("%+v", ev.Payload))
				errMsg = "unknown react error"
			}
			return nil, fmt.Errorf("react: %s", errMsg)
		}
	}

	return nil, fmt.Errorf("react: the run did not finish")
}

// payloadString safely extracts a string field from a StreamEvent.Payload.
// Supports both map[string]any and map[string]string variants.
func payloadString(payload any, key string) (string, bool) {
	switch p := payload.(type) {
	case map[string]any:
		if v, ok := p[key]; ok {
			if s, ok := v.(string); ok {
				return s, true
			}
		}
	case map[string]string:
		if v, ok := p[key]; ok {
			return v, true
		}
	}
	return "", false
}

// Compile-time check that ReactIntentDispatcher satisfies
// workflow.IntentDispatcher.
var _ workflow.IntentDispatcher = (*ReactIntentDispatcher)(nil)
