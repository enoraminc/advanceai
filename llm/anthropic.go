package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"github.com/enoraminc/advanceai/core"
)

// AnthropicProvider implements the Provider interface using the Anthropic SDK.
type AnthropicProvider struct {
	client *anthropic.Client
	models []string
}

// NewAnthropicProvider creates a provider that uses the given API key. models
// lists the model IDs to serve; with none, a built-in default is used.
func NewAnthropicProvider(apiKey string, models ...string) *AnthropicProvider {
	client := anthropic.NewClient(option.WithAPIKey(apiKey))
	if len(models) == 0 {
		models = []string{"claude-sonnet-4-6"}
	}
	return &AnthropicProvider{client: &client, models: models}
}

func (a *AnthropicProvider) Name() string { return "anthropic" }

func (a *AnthropicProvider) Models() []string { return a.models }

// Chat sends a streaming message request to Anthropic and returns events on a channel.
func (a *AnthropicProvider) Chat(ctx context.Context, req ChatRequest) (<-chan core.StreamEvent, error) {
	messages := convertToAnthropicMessages(req.Messages)
	tools := convertToAnthropicTools(req.Tools)

	model := req.Model
	if model == "" {
		model = a.models[0]
	}

	maxTokens := int64(req.MaxTokens)
	if maxTokens == 0 {
		maxTokens = 4096
	}

	params := anthropic.MessageNewParams{
		Model:     anthropic.Model(model),
		MaxTokens: maxTokens,
		Messages:  messages,
	}

	if req.System != "" {
		params.System = []anthropic.TextBlockParam{
			{Text: req.System},
		}
	}

	if req.EnableWebSearch {
		// Filter out any custom "web_search" tool — Anthropic uses its native
		// server-side web search instead (which also uses the name "web_search").
		filtered := tools[:0]
		for _, t := range tools {
			if t.OfTool != nil && t.OfTool.Name == "web_search" {
				continue
			}
			filtered = append(filtered, t)
		}
		params.Tools = append(filtered, anthropic.ToolUnionParam{
			OfWebSearchTool20250305: &anthropic.WebSearchTool20250305Param{},
		})
	} else if len(tools) > 0 {
		params.Tools = tools
	}

	// Force tool use when requested — prevents the model from responding with
	// text-based tool call simulation instead of using actual function calling.
	if req.ForceToolUse && len(params.Tools) > 0 {
		params.ToolChoice = anthropic.ToolChoiceUnionParam{
			OfAny: &anthropic.ToolChoiceAnyParam{},
		}
	}

	if req.Temperature > 0 {
		params.Temperature = anthropic.Float(req.Temperature)
	}

	slog.Info("anthropic Chat request",
		"model", model,
		"messages", len(messages),
		"tools_in", len(req.Tools),
		"tools_converted", len(params.Tools),
		"system_len", len(req.System),
		"web_search", req.EnableWebSearch,
	)

	ch := make(chan core.StreamEvent, 32)
	go func() {
		defer close(ch)

		// The SDK retries rate limits and server errors by itself, before the
		// stream starts. Once text may have been sent there is no retry.
		stream := a.client.Messages.NewStreaming(ctx, params)
		defer stream.Close()

		var st anthropicStream
		for stream.Next() {
			st.process(ctx, ch, stream.Current())
		}
		err := stream.Err()
		if err == nil {
			err = st.stopError()
		}
		if err != nil {
			core.SendEvent(ctx, ch, core.StreamEvent{Type: core.EventError, Payload: map[string]string{"error": err.Error()}})
			return
		}
		st.flushTool(ctx, ch)
		core.SendEvent(ctx, ch, core.StreamEvent{Type: core.EventDone, Payload: map[string]string{"model": model}})
	}()

	return ch, nil
}

// anthropicStream is the state of one streamed response.
type anthropicStream struct {
	toolID, toolName, toolInput string // tool call being received
	stopReason                  anthropic.StopReason
}

// stopError returns nil if the model finished by itself.
func (s *anthropicStream) stopError() error {
	switch s.stopReason {
	case anthropic.StopReasonEndTurn, anthropic.StopReasonToolUse, anthropic.StopReasonStopSequence:
		return nil
	case "":
		return errors.New("the response ended before the model finished")
	default:
		return fmt.Errorf("the model stopped early: %s", s.stopReason)
	}
}

// flushTool emits the tool call received so far, if any.
func (s *anthropicStream) flushTool(ctx context.Context, ch chan<- core.StreamEvent) {
	if s.toolID == "" {
		return
	}
	core.SendEvent(ctx, ch, core.StreamEvent{
		Type:    core.EventToolCallStart,
		Payload: map[string]string{"id": s.toolID, "tool_name": s.toolName, "input": s.toolInput},
	})
	s.toolID, s.toolName, s.toolInput = "", "", ""
}

// process handles a single streaming event.
func (s *anthropicStream) process(ctx context.Context, ch chan<- core.StreamEvent, event anthropic.MessageStreamEventUnion) {
	switch e := event.AsAny().(type) {
	case anthropic.ContentBlockStartEvent:
		s.flushTool(ctx, ch) // a new block ends the one before it
		switch variant := e.ContentBlock.AsAny().(type) {
		case anthropic.ToolUseBlock:
			s.toolID, s.toolName = variant.ID, variant.Name
		case anthropic.ThinkingBlock:
			core.SendEvent(ctx, ch, core.StreamEvent{
				Type:    core.EventThinking,
				Payload: map[string]string{"thinking": variant.Thinking},
			})
		}
	case anthropic.ContentBlockDeltaEvent:
		switch delta := e.Delta.AsAny().(type) {
		case anthropic.TextDelta:
			core.SendEvent(ctx, ch, core.StreamEvent{
				Type:    core.EventToken,
				Payload: map[string]string{"text": delta.Text},
			})
		case anthropic.InputJSONDelta:
			// Server tools such as web search stream input too. It is not ours.
			if s.toolID != "" {
				s.toolInput += delta.PartialJSON
			}
		}
	case anthropic.MessageDeltaEvent:
		s.stopReason = e.Delta.StopReason
	}
}

// Embed is not supported by Anthropic — use Gemini for embeddings.
func (a *AnthropicProvider) Embed(ctx context.Context, text string) ([]float32, error) {
	slog.Warn("AnthropicProvider.Embed called — use Gemini provider for embeddings")
	return nil, fmt.Errorf("anthropic does not provide embeddings; use gemini provider")
}

// convertToAnthropicMessages converts our internal messages to Anthropic format.
func convertToAnthropicMessages(msgs []core.Message) []anthropic.MessageParam {
	var out []anthropic.MessageParam
	for _, m := range msgs {
		switch m.Role {
		case core.RoleUser:
			var blocks []anthropic.ContentBlockParamUnion
			if m.Content != "" {
				blocks = append(blocks, anthropic.NewTextBlock(m.Content))
			}
			// Add inline image attachments for multimodal messages.
			for _, att := range m.Attachments {
				if att.InlineData != "" && strings.HasPrefix(att.ContentType, "image/") {
					blocks = append(blocks, anthropic.NewImageBlockBase64(att.ContentType, att.InlineData))
				}
			}
			if len(blocks) > 0 {
				out = append(out, anthropic.NewUserMessage(blocks...))
			}

		case core.RoleAssistant:
			var blocks []anthropic.ContentBlockParamUnion
			if m.Content != "" {
				blocks = append(blocks, anthropic.NewTextBlock(m.Content))
			}
			for _, tc := range m.ToolCalls {
				var input any
				if tc.Input != "" {
					var parsed map[string]any
					if err := json.Unmarshal([]byte(tc.Input), &parsed); err == nil {
						input = parsed
					} else {
						input = map[string]any{}
					}
				} else {
					input = map[string]any{}
				}
				blocks = append(blocks, anthropic.NewToolUseBlock(tc.ID, input, tc.ToolName))
			}
			if len(blocks) > 0 {
				out = append(out, anthropic.NewAssistantMessage(blocks...))
			}

		case core.RoleTool:
			// All tool results for a batch must be in a single user message.
			var blocks []anthropic.ContentBlockParamUnion
			for _, tc := range m.ToolCalls {
				blocks = append(blocks, anthropic.NewToolResultBlock(tc.ID, tc.Output, tc.Status == "error"))
			}
			if len(blocks) > 0 {
				out = append(out, anthropic.NewUserMessage(blocks...))
			}
		}
	}
	return out
}

// convertToAnthropicTools converts our tool defs to Anthropic format.
func convertToAnthropicTools(defs []ToolDef) []anthropic.ToolUnionParam {
	var out []anthropic.ToolUnionParam
	skipped := 0
	for _, t := range defs {
		schemaBytes, err := json.Marshal(t.InputSchema)
		if err != nil {
			slog.Error("failed to marshal tool schema", "tool", t.Name, "error", err)
			skipped++
			continue
		}

		var schema anthropic.ToolInputSchemaParam
		if err := json.Unmarshal(schemaBytes, &schema); err != nil {
			slog.Error("failed to unmarshal tool schema for Anthropic",
				"tool", t.Name,
				"error", err,
				"raw_schema", string(schemaBytes),
			)
			skipped++
			continue
		}

		// The SDK type names only type, properties and required. Send the other
		// keys ($defs, additionalProperties and so on) as they are.
		var extra map[string]any
		_ = json.Unmarshal(schemaBytes, &extra)
		for _, known := range []string{"type", "properties", "required"} {
			delete(extra, known)
		}
		schema.ExtraFields = extra

		out = append(out, anthropic.ToolUnionParam{
			OfTool: &anthropic.ToolParam{
				Name:        t.Name,
				Description: anthropic.String(t.Description),
				InputSchema: schema,
			},
		})
	}
	if skipped > 0 {
		slog.Warn("anthropic tool conversion: some tools skipped",
			"total", len(defs),
			"converted", len(out),
			"skipped", skipped,
		)
	}
	return out
}
