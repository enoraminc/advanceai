package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"google.golang.org/genai"

	"github.com/enoraminc/advanceai/core"
)

// These tests run both adapters against a server on this machine that replays
// recorded-style responses. Nothing is sent to a real service.

type reply struct {
	status int
	events []string // SSE data lines
	tail   string   // sent last without the "data:" prefix, as the Gemini API reports errors
}

// fakeAPI serves one reply per request and records the request bodies. After
// the last reply it keeps repeating it.
func fakeAPI(t *testing.T, replies ...reply) (url string, bodies *[]map[string]any) {
	t.Helper()
	bodies = &[]map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		*bodies = append(*bodies, body)
		rep := replies[min(len(*bodies), len(replies))-1]
		if rep.status != 0 {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After-Ms", "1")
			w.WriteHeader(rep.status)
			fmt.Fprintf(w, `{"error":{"code":%d,"type":"rate_limit_error","message":"slow down"}}`, rep.status)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range rep.events {
			var typed struct{ Type string }
			_ = json.Unmarshal([]byte(e), &typed)
			if typed.Type != "" {
				fmt.Fprintf(w, "event: %s\n", typed.Type)
			}
			fmt.Fprintf(w, "data: %s\n\n", e)
		}
		if rep.tail != "" {
			fmt.Fprintf(w, "%s\n\n", rep.tail)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, bodies
}

func anthropicAt(url string) *AnthropicProvider {
	c := anthropic.NewClient(option.WithAPIKey("unused"), option.WithBaseURL(url))
	return &AnthropicProvider{client: &c, models: []string{"m"}}
}

func geminiAt(t *testing.T, url string) *GeminiProvider {
	t.Helper()
	c, err := genai.NewClient(context.Background(), &genai.ClientConfig{
		APIKey: "unused", Backend: genai.BackendGeminiAPI, HTTPOptions: genai.HTTPOptions{BaseURL: url},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &GeminiProvider{client: c, models: []string{"m"}}
}

// result is what a consumer sees of one Chat call.
type result struct {
	text  string
	calls []map[string]string
	last  core.StreamEventType
	err   string
}

func chat(t *testing.T, p Provider, req ChatRequest) result {
	t.Helper()
	if req.Messages == nil {
		req.Messages = []core.Message{{Role: core.RoleUser, Content: "hi"}}
	}
	ch, err := p.Chat(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	var r result
	for ev := range ch {
		r.last = ev.Type
		m, _ := ev.Payload.(map[string]string)
		switch ev.Type {
		case core.EventToken:
			r.text += m["text"]
		case core.EventToolCallStart:
			r.calls = append(r.calls, m)
		case core.EventError:
			r.err = m["error"]
		}
	}
	return r
}

const (
	aStart = `{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","content":[],"model":"m","stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}}`
	aText  = `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`
	aHello = `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hello"}}`
	aTool  = `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"c1","name":"look","input":{}}}`
	aEnd   = `{"type":"content_block_stop","index":0}`
	aStop  = `{"type":"message_stop"}`
)

func aArgs(s string) string {
	q, _ := json.Marshal(s)
	return fmt.Sprintf(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":%s}}`, q)
}

func aReason(s string) string {
	return fmt.Sprintf(`{"type":"message_delta","delta":{"stop_reason":%q,"stop_sequence":null},"usage":{"output_tokens":5}}`, s)
}

func TestAnthropicStream_Text(t *testing.T) {
	url, _ := fakeAPI(t, reply{events: []string{aStart, aText, aHello, aEnd, aReason("end_turn"), aStop}})
	if r := chat(t, anthropicAt(url), ChatRequest{}); r.text != "Hello" || r.last != core.EventDone {
		t.Errorf("got %+v, want Hello then done", r)
	}
}

func TestAnthropicStream_ToolCall(t *testing.T) {
	url, _ := fakeAPI(t, reply{events: []string{aStart, aTool, aArgs(`{"id"`), aArgs(`:7}`), aEnd, aReason("tool_use"), aStop}})
	r := chat(t, anthropicAt(url), ChatRequest{})
	if len(r.calls) != 1 || r.calls[0]["tool_name"] != "look" || r.calls[0]["input"] != `{"id":7}` || r.last != core.EventDone {
		t.Errorf("got %+v", r)
	}
}

func TestAnthropicStream_CutOffIsAnError(t *testing.T) {
	for name, events := range map[string][]string{
		"text at the token limit":      {aStart, aText, aHello, aEnd, aReason("max_tokens"), aStop},
		"tool call at the token limit": {aStart, aTool, aArgs(`{"a": "tr`), aEnd, aReason("max_tokens"), aStop},
		"refusal":                      {aStart, aText, aHello, aEnd, aReason("refusal"), aStop},
		"no stop reason":               {aStart, aText, aHello},
	} {
		url, _ := fakeAPI(t, reply{events: events})
		if r := chat(t, anthropicAt(url), ChatRequest{}); r.last != core.EventError || len(r.calls) != 0 {
			t.Errorf("%s: got %+v, want an error and no tool call", name, r)
		}
	}
}

func TestAnthropicStream_DoesNotRepeatTextAfterAnError(t *testing.T) {
	url, bodies := fakeAPI(t, reply{events: []string{aStart, aText, aHello, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`}})
	r := chat(t, anthropicAt(url), ChatRequest{})
	if r.text != "Hello" || r.last != core.EventError || len(*bodies) != 1 {
		t.Errorf("got %+v after %d requests, want one Hello, an error, one request", r, len(*bodies))
	}
}

func TestAnthropicStream_RetriesBeforeAnyOutput(t *testing.T) {
	url, bodies := fakeAPI(t, reply{status: 429}, reply{events: []string{aStart, aText, aHello, aEnd, aReason("end_turn"), aStop}})
	if r := chat(t, anthropicAt(url), ChatRequest{}); r.text != "Hello" || r.last != core.EventDone || len(*bodies) != 2 {
		t.Errorf("got %+v after %d requests", r, len(*bodies))
	}
}

func TestAnthropicRequest_KeepsSchemaAndToolErrors(t *testing.T) {
	url, bodies := fakeAPI(t, reply{events: []string{aStart, aReason("end_turn"), aStop}})
	chat(t, anthropicAt(url), ChatRequest{
		Tools: []ToolDef{{Name: "look", InputSchema: map[string]any{
			"type": "object", "required": []any{"a"}, "additionalProperties": false,
			"properties": map[string]any{"a": map[string]any{"$ref": "#/$defs/A"}},
			"$defs":      map[string]any{"A": map[string]any{"type": "string"}},
		}}},
		Messages: []core.Message{
			{Role: core.RoleUser, Content: "x"},
			{Role: core.RoleAssistant, ToolCalls: []core.ToolCall{{ID: "1", ToolName: "look", Input: "{}"}}},
			{Role: core.RoleTool, ToolCalls: []core.ToolCall{{ID: "1", ToolName: "look", Output: `{"error":"no"}`, Status: "error"}}},
		},
	})
	sent, _ := json.Marshal((*bodies)[0])
	for _, want := range []string{`"$defs":{"A":{"type":"string"}}`, `"additionalProperties":false`, `"required":["a"]`, `"$ref":"#/$defs/A"`, `"is_error":true`} {
		if !strings.Contains(string(sent), want) {
			t.Errorf("request lacks %s:\n%s", want, sent)
		}
	}
}

func gChunk(part, reason string) string {
	fin := ""
	if reason != "" {
		fin = fmt.Sprintf(`,"finishReason":%q`, reason)
	}
	return fmt.Sprintf(`{"candidates":[{"content":{"role":"model","parts":[%s]}%s}]}`, part, fin)
}

const (
	gHello = `{"text":"Hello"}`
	gCall  = `{"functionCall":{"name":"look","args":{"id":7}}}`
)

func TestGeminiStream_TextAndToolCall(t *testing.T) {
	url, _ := fakeAPI(t, reply{events: []string{gChunk(gHello, ""), gChunk(gCall, "STOP")}})
	r := chat(t, geminiAt(t, url), ChatRequest{})
	if r.text != "Hello" || len(r.calls) != 1 || r.calls[0]["input"] != `{"id":7}` || r.last != core.EventDone {
		t.Errorf("got %+v", r)
	}
}

func TestGeminiStream_CutOffIsAnError(t *testing.T) {
	for _, reason := range []string{"MAX_TOKENS", "SAFETY", "MALFORMED_FUNCTION_CALL", ""} {
		url, _ := fakeAPI(t, reply{events: []string{gChunk(gHello, reason)}})
		if r := chat(t, geminiAt(t, url), ChatRequest{}); r.last != core.EventError {
			t.Errorf("finish reason %q: got %+v, want an error", reason, r)
		}
	}
}

func TestGeminiStream_DoesNotRepeatTextAfterAnError(t *testing.T) {
	url, bodies := fakeAPI(t, reply{events: []string{gChunk(gHello, "")}, tail: `{"error":{"code":429,"message":"rate limit","status":"RESOURCE_EXHAUSTED"}}`})
	r := chat(t, geminiAt(t, url), ChatRequest{})
	if r.text != "Hello" || r.last != core.EventError || len(*bodies) != 1 {
		t.Errorf("got %+v after %d requests, want one Hello, an error, one request", r, len(*bodies))
	}
}

func TestGeminiStream_RetriesOnlyRateLimits(t *testing.T) {
	ok := reply{events: []string{gChunk(gHello, "STOP")}}
	url, bodies := fakeAPI(t, reply{status: 429}, ok)
	if r := chat(t, geminiAt(t, url), ChatRequest{}); r.text != "Hello" || len(*bodies) != 2 {
		t.Errorf("429: got %+v after %d requests", r, len(*bodies))
	}
	url, bodies = fakeAPI(t, reply{status: 400}, ok)
	if r := chat(t, geminiAt(t, url), ChatRequest{}); r.last != core.EventError || len(*bodies) != 1 {
		t.Errorf("400: got %+v after %d requests", r, len(*bodies))
	}
}

func TestGeminiSession_ContinuesWithTheNewRequestSettings(t *testing.T) {
	url, bodies := fakeAPI(t, reply{events: []string{gChunk(gCall, "STOP")}}, reply{events: []string{gChunk(gHello, "STOP")}})
	g := geminiAt(t, url)
	req := ChatRequest{SessionKey: "k", ForceToolUse: true, Tools: []ToolDef{{Name: "look"}}}
	chat(t, g, req)
	req.ForceToolUse = false
	req.Messages = []core.Message{{Role: core.RoleTool, ToolCalls: []core.ToolCall{{ID: "look", ToolName: "look", Output: `{}`}}}}
	chat(t, g, req)
	if n := len((*bodies)[1]["contents"].([]any)); n != 3 {
		t.Errorf("second request carried %d turns, want 3", n)
	}
	if _, forced := (*bodies)[1]["toolConfig"]; forced {
		t.Error("the second request still forces a tool call")
	}
}

func TestAnthropicStream_ServerToolInputStaysOutOfToolCalls(t *testing.T) {
	const (
		search = `{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"s1","name":"web_search","input":{}}}`
		found  = `{"type":"content_block_start","index":0,"content_block":{"type":"web_search_tool_result","tool_use_id":"s1","content":[]}}`
	)
	for name, events := range map[string][]string{
		"search first": {aStart, search, aArgs(`{"query":"w"}`), aEnd, found, aEnd, aTool, aArgs(`{"a":1}`), aEnd, aReason("tool_use"), aStop},
		"tool first":   {aStart, aTool, aArgs(`{"a":1}`), aEnd, search, aArgs(`{"query":"w"}`), aEnd, found, aEnd, aReason("tool_use"), aStop},
	} {
		url, _ := fakeAPI(t, reply{events: events})
		r := chat(t, anthropicAt(url), ChatRequest{})
		if len(r.calls) != 1 || r.calls[0]["tool_name"] != "look" || r.calls[0]["input"] != `{"a":1}` || r.last != core.EventDone {
			t.Errorf("%s: got %+v, want one call with {\"a\":1}", name, r)
		}
	}
}
