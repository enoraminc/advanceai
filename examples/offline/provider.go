package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/enoraminc/advanceai/core"
	"github.com/enoraminc/advanceai/llm"
)

// ruleProvider stands in for a language model. It implements llm.Provider with
// a few fixed rules, so the example needs no network and no API key. It is not
// a model: it only recognizes the words "order" and "refund".
type ruleProvider struct{}

func (ruleProvider) Name() string     { return "rules" }
func (ruleProvider) Models() []string { return []string{"rules-1"} }

func (ruleProvider) Chat(ctx context.Context, req llm.ChatRequest) (<-chan core.StreamEvent, error) {
	if len(req.Messages) == 0 {
		return nil, fmt.Errorf("rules: no messages")
	}
	ch := make(chan core.StreamEvent)
	go func() {
		defer close(ch)
		last := req.Messages[len(req.Messages)-1]
		if last.Role == core.RoleTool {
			for _, c := range last.ToolCalls {
				say(ctx, ch, fmt.Sprintf("%s returned %s. ", c.ToolName, c.Output))
			}
		} else {
			text := strings.ToLower(last.Content)
			switch {
			case strings.Contains(text, "refund"):
				callTool(ctx, ch, "refund_order", map[string]any{"order_id": "A-100", "amount": 25})
			case strings.Contains(text, "order"):
				callTool(ctx, ch, "lookup_order", map[string]any{"order_id": "A-100"})
			default:
				say(ctx, ch, "Ask me about an order or a refund.")
			}
		}
		core.SendEvent(ctx, ch, core.StreamEvent{Type: core.EventDone})
	}()
	return ch, nil
}

// Embed returns letter frequencies: enough to rank short notes in a demo.
func (ruleProvider) Embed(_ context.Context, text string) ([]float32, error) {
	v := make([]float32, 26)
	for _, r := range strings.ToLower(text) {
		if r >= 'a' && r <= 'z' {
			v[r-'a']++
		}
	}
	return v, nil
}

func say(ctx context.Context, ch chan<- core.StreamEvent, text string) {
	core.SendEvent(ctx, ch, core.StreamEvent{Type: core.EventToken, Payload: map[string]string{"text": text}})
}

func callTool(ctx context.Context, ch chan<- core.StreamEvent, name string, args map[string]any) {
	input, _ := json.Marshal(args)
	core.SendEvent(ctx, ch, core.StreamEvent{Type: core.EventToolCallStart, Payload: map[string]string{
		"id": "call-1", "tool_name": name, "input": string(input),
	}})
}
