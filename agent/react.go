// Package agent runs the ReAct loop: call the model, execute the tools it asks
// for, feed the results back, and repeat until it answers in text.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"strings"
	"time"

	"github.com/enoraminc/advanceai/core"
	"github.com/enoraminc/advanceai/llm"
)

// RunConfig holds parameters for the ReAct loop.
type RunConfig struct {
	Model           string
	SystemPrompt    string
	MaxTokens       int
	Temperature     float64
	MaxSteps        int // default 10 if zero
	EnableWebSearch bool
	ForceFirstTool  bool
	SessionKey      string
}

// RunReAct runs the loop in the background and returns its events.
//
// A run that finished ends with EventDone; a failed one ends with EventError.
// When ctx is cancelled the channel may close without either, because nobody
// may be reading any more: treat a close without EventDone as a failure.
//
// Tools always receive valid JSON; a call without arguments receives {}. Auth,
// audit and policy are added by wrapping tools in middleware.
func RunReAct(
	ctx context.Context,
	provider llm.Provider,
	tools *ToolSet,
	config RunConfig,
	input core.Message,
	history []core.Message,
) <-chan core.StreamEvent {
	ch := make(chan core.StreamEvent, 32)
	go func() {
		defer close(ch)
		runReActLoop(ctx, provider, tools, config, input, history, ch)
	}()
	return ch
}

// responseResult holds the accumulated output from one provider call.
type responseResult struct {
	text      string
	toolCalls []core.ToolCall
	done      bool // the provider reported a finished response
	hasError  bool
}

// runReActLoop is the internal loop implementation.
func runReActLoop(
	ctx context.Context,
	provider llm.Provider,
	ts *ToolSet,
	config RunConfig,
	input core.Message,
	history []core.Message,
	outCh chan<- core.StreamEvent,
) {
	maxSteps := config.MaxSteps
	if maxSteps <= 0 {
		maxSteps = 10
	}

	// Build initial messages: history + user input.
	messages := make([]core.Message, 0, len(history)+1)
	messages = append(messages, history...)
	messages = append(messages, input)

	toolDefs := ts.ToDefs()

	for step := 0; step < maxSteps; step++ {
		// Check context before calling provider.
		if err := ctx.Err(); err != nil {
			sendStopped(outCh, err)
			return
		}

		forceToolUse := config.ForceFirstTool && step == 0

		req := llm.ChatRequest{
			Model:           config.Model,
			System:          config.SystemPrompt,
			Messages:        messages,
			Tools:           toolDefs,
			MaxTokens:       config.MaxTokens,
			Temperature:     config.Temperature,
			SessionKey:      config.SessionKey,
			EnableWebSearch: config.EnableWebSearch,
			ForceToolUse:    forceToolUse,
		}

		eventCh, err := provider.Chat(ctx, req)
		if err != nil {
			core.SendEvent(ctx, outCh, core.StreamEvent{
				Type:    core.EventError,
				Payload: map[string]string{"error": fmt.Sprintf("provider error: %v", err)},
			})
			return
		}

		// Collect the response from the provider stream.
		result := collectResponse(ctx, outCh, eventCh)
		if err := ctx.Err(); err != nil {
			sendStopped(outCh, err)
			return
		}
		if result.hasError {
			return
		}
		if !result.done {
			core.SendEvent(ctx, outCh, core.StreamEvent{
				Type:    core.EventError,
				Payload: map[string]string{"error": "the provider's response ended before it was complete"},
			})
			return
		}

		if len(result.toolCalls) == 0 {
			// Text-only response: we are done.
			core.SendEvent(ctx, outCh, core.StreamEvent{
				Type:    core.EventDone,
				Payload: map[string]any{"text": result.text},
			})
			return
		}

		// Append the assistant message with tool calls.
		assistantMsg := core.Message{
			Role:      core.RoleAssistant,
			Content:   result.text,
			ToolCalls: result.toolCalls,
		}
		messages = append(messages, assistantMsg)

		// Execute each tool call.
		toolResultMsg := executeTools(ctx, outCh, ts, result.toolCalls)
		messages = append(messages, toolResultMsg)

		// Loop back to call provider again with tool results.
	}

	// Max steps exceeded.
	core.SendEvent(ctx, outCh, core.StreamEvent{
		Type:    core.EventError,
		Payload: map[string]string{"error": fmt.Sprintf("max steps (%d) exceeded", maxSteps)},
	})
}

// collectResponse drains the provider event channel, forwarding tokens and
// thinking events to the output channel, and accumulating tool calls.
func collectResponse(ctx context.Context, outCh chan<- core.StreamEvent, eventCh <-chan core.StreamEvent) responseResult {
	var result responseResult
	var currentToolID string
	var currentToolName string
	var currentToolInput string

	for event := range eventCh {
		if ctx.Err() != nil {
			return result
		}

		switch event.Type {
		case core.EventToken:
			core.SendEvent(ctx, outCh, event)
			if payload, ok := event.Payload.(map[string]string); ok {
				result.text += payload["text"]
			}

		case core.EventToolCallStart:
			core.SendEvent(ctx, outCh, event)
			if payload, ok := event.Payload.(map[string]string); ok {
				if id, exists := payload["id"]; exists && payload["tool_name"] != "" {
					// Finalize any previous tool call.
					if currentToolID != "" {
						result.toolCalls = append(result.toolCalls, core.ToolCall{
							ID:       currentToolID,
							ToolName: currentToolName,
							Input:    currentToolInput,
							Status:   "pending",
						})
					}
					currentToolID = id
					currentToolName = payload["tool_name"]
					currentToolInput = ""
					if inp, ok := payload["input"]; ok {
						currentToolInput = inp
					}
				}
				if partialJSON, exists := payload["partial_json"]; exists {
					currentToolInput += partialJSON
				}
			}

		case core.EventThinking:
			core.SendEvent(ctx, outCh, event)

		case core.EventError:
			core.SendEvent(ctx, outCh, event)
			result.hasError = true
			return result

		case core.EventDone:
			// Provider signals stream complete. Don't forward yet;
			// we might still need to loop for tool calls.
			result.done = true
		}
	}

	// Finalize any pending tool call.
	if currentToolID != "" {
		result.toolCalls = append(result.toolCalls, core.ToolCall{
			ID:       currentToolID,
			ToolName: currentToolName,
			Input:    currentToolInput,
			Status:   "pending",
		})
	}

	return result
}

// sendStopped reports a cancelled run if there is room in the channel. It must
// not wait: the reader may be gone.
func sendStopped(outCh chan<- core.StreamEvent, cause error) {
	select {
	case outCh <- core.StreamEvent{
		Type:    core.EventError,
		Payload: map[string]string{"error": "run stopped: " + cause.Error()},
	}:
	default:
	}
}

// executeTools runs each tool call, sends events, and builds a tool result message.
func executeTools(ctx context.Context, outCh chan<- core.StreamEvent, ts *ToolSet, toolCalls []core.ToolCall) core.Message {
	var completed []core.ToolCall
	for _, tc := range toolCalls {
		if ctx.Err() != nil {
			break
		}
		start := time.Now()
		output, err := runTool(ctx, ts, tc)
		tc.DurationMs = time.Since(start).Milliseconds()
		if err != nil {
			// The model sees the error and can react to it.
			msg, _ := json.Marshal(map[string]string{"error": err.Error()})
			tc.Status, tc.Output = "error", string(msg)
		} else {
			tc.Status, tc.Output = "success", string(output)
		}
		core.SendEvent(ctx, outCh, core.StreamEvent{
			Type: core.EventToolCallResult,
			Payload: map[string]string{
				"id":        tc.ID,
				"tool_name": tc.ToolName,
				"output":    tc.Output,
				"status":    tc.Status,
			},
		})
		completed = append(completed, tc)
	}
	return core.Message{Role: core.RoleTool, ToolCalls: completed}
}

// runTool executes one call. A panic in the tool becomes an error, so that one
// tool cannot take the process down.
func runTool(ctx context.Context, ts *ToolSet, tc core.ToolCall) (out json.RawMessage, err error) {
	tool, ok := ts.Get(tc.ToolName)
	if !ok {
		return nil, fmt.Errorf("tool %q not found", tc.ToolName)
	}
	input := json.RawMessage(tc.Input)
	if strings.TrimSpace(tc.Input) == "" {
		input = json.RawMessage(`{}`)
	}
	if !json.Valid(input) {
		return nil, errors.New("the tool input is not valid JSON; the tool was not run")
	}
	defer func() {
		if p := recover(); p != nil {
			slog.Error("agent: tool panicked", "tool", tc.ToolName, "panic", p, "stack", string(debug.Stack()))
			out, err = nil, errors.New("the tool failed unexpectedly")
		}
	}()
	return tool.Execute(ctx, input)
}
