package llm

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/enoraminc/advanceai/core"
)

var _ SessionCleaner = (*GeminiProvider)(nil)

func TestAdapters_ModelLists(t *testing.T) {
	if got := NewAnthropicProvider("unused").Models(); len(got) == 0 {
		t.Error("anthropic default model list is empty")
	}
	if got := NewAnthropicProvider("unused", "m1").Models(); len(got) != 1 || got[0] != "m1" {
		t.Errorf("anthropic models = %v, want [m1]", got)
	}
	g, err := NewGeminiProvider(context.Background(), "unused", "m2")
	if err != nil {
		t.Fatal(err)
	}
	if got := g.Models(); len(got) != 1 || got[0] != "m2" {
		t.Errorf("gemini models = %v, want [m2]", got)
	}
}

func TestGemini_ClearSession(t *testing.T) {
	g := &GeminiProvider{}
	g.sessions.Store("k", &geminiSession{})
	g.ClearSession("k")
	if _, ok := g.sessions.Load("k"); ok {
		t.Error("session survived ClearSession")
	}
}

var toolTurn = []core.Message{
	{Role: core.RoleUser, Content: "weather?"},
	{Role: core.RoleAssistant, ToolCalls: []core.ToolCall{{ID: "c1", ToolName: "weather", Input: `{"city":"Oslo"}`}}},
	{Role: core.RoleTool, ToolCalls: []core.ToolCall{{ID: "c1", ToolName: "weather", Output: `{"temp":3}`}}},
}

func TestAnthropic_ConvertsToolTurn(t *testing.T) {
	out := convertToAnthropicMessages(toolTurn)
	if len(out) != 3 {
		t.Fatalf("got %d messages, want 3", len(out))
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	var msgs []struct {
		Role    string
		Content []struct {
			Type      string
			ID        string
			ToolUseID string `json:"tool_use_id"`
		}
	}
	if err := json.Unmarshal(b, &msgs); err != nil {
		t.Fatal(err)
	}
	if c := msgs[1].Content[0]; msgs[1].Role != "assistant" || c.Type != "tool_use" || c.ID != "c1" {
		t.Errorf("tool call converted to %+v", msgs[1])
	}
	if c := msgs[2].Content[0]; msgs[2].Role != "user" || c.Type != "tool_result" || c.ToolUseID != "c1" {
		t.Errorf("tool result converted to %+v", msgs[2])
	}
}

func TestGemini_ConvertsToolTurn(t *testing.T) {
	out := convertToGeminiHistory(toolTurn)
	if len(out) != 3 {
		t.Fatalf("got %d contents, want 3", len(out))
	}
	if fc := out[1].Parts[0].FunctionCall; out[1].Role != "model" || fc == nil || fc.Name != "weather" || fc.Args["city"] != "Oslo" {
		t.Errorf("tool call converted to %+v", out[1].Parts[0])
	}
	if fr := out[2].Parts[0].FunctionResponse; out[2].Role != "user" || fr == nil || fr.ID != "c1" {
		t.Errorf("tool result converted to %+v", out[2].Parts[0])
	}
}
