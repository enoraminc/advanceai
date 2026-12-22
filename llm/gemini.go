package llm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"google.golang.org/genai"

	"github.com/enoraminc/advanceai/core"
)

// GeminiProvider implements the Provider interface using the google.golang.org/genai SDK.
type GeminiProvider struct {
	client   *genai.Client
	models   []string
	sessions sync.Map // sessionKey → *geminiSession
}

// geminiSession holds the turns of one run as the model sent them, including the
// thought signatures attached to text and function calls. mergeModelContents
// joins the pieces of a turn before the next request and drops parts that hold
// only a signature.
type geminiSession struct {
	history []*genai.Content
}

// NewGeminiProvider creates a provider using the given API key. models lists
// the model IDs to serve; with none, a built-in default is used.
func NewGeminiProvider(ctx context.Context, apiKey string, models ...string) (*GeminiProvider, error) {
	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:  apiKey,
		Backend: genai.BackendGeminiAPI,
	})
	if err != nil {
		return nil, fmt.Errorf("create gemini client: %w", err)
	}
	if len(models) == 0 {
		models = []string{"gemini-3.1-pro-preview", "gemini-3.1-flash-lite-preview"}
	}
	return &GeminiProvider{client: client, models: models}, nil
}

func (g *GeminiProvider) Name() string { return "gemini" }

// Client returns the underlying genai.Client for direct API calls (e.g., grounding).
func (g *GeminiProvider) Client() *genai.Client { return g.client }

func (g *GeminiProvider) Models() []string { return g.models }

// ClearSession implements SessionCleaner. Call it when the ReAct loop finishes.
func (g *GeminiProvider) ClearSession(key string) {
	g.sessions.Delete(key)
}

// Chat sends a streaming request to Gemini and returns events on a channel.
func (g *GeminiProvider) Chat(ctx context.Context, req ChatRequest) (<-chan core.StreamEvent, error) {
	model := req.Model
	if model == "" {
		model = g.models[0]
	}

	// If a session key is provided and we have a cached session, continue it.
	if req.SessionKey != "" {
		if val, ok := g.sessions.Load(req.SessionKey); ok {
			sess := val.(*geminiSession)
			return g.continueSession(ctx, sess, req, model)
		}
	}

	return g.newSession(ctx, req, model)
}

// buildConfig constructs the GenerateContentConfig from a ChatRequest.
func buildConfig(req ChatRequest) *genai.GenerateContentConfig {
	config := &genai.GenerateContentConfig{}
	if req.MaxTokens > 0 {
		config.MaxOutputTokens = int32(req.MaxTokens)
	}
	if req.Temperature > 0 {
		temp := float32(req.Temperature)
		config.Temperature = &temp
	}
	if req.System != "" {
		config.SystemInstruction = &genai.Content{
			Parts: []*genai.Part{{Text: req.System}},
			Role:  "user",
		}
	}
	if len(req.Tools) > 0 {
		config.Tools = convertToGeminiTools(req.Tools)
		if req.ForceToolUse {
			config.ToolConfig = &genai.ToolConfig{
				FunctionCallingConfig: &genai.FunctionCallingConfig{
					Mode: genai.FunctionCallingConfigModeAny,
				},
			}
		}
	}

	return config
}

// newSession creates a fresh session, calling the Gemini API directly.
func (g *GeminiProvider) newSession(ctx context.Context, req ChatRequest, model string) (<-chan core.StreamEvent, error) {
	config := buildConfig(req)
	contents := convertToGeminiHistory(req.Messages)

	// Log sizes only, never content.
	toolCount := 0
	if config.Tools != nil {
		for _, t := range config.Tools {
			toolCount += len(t.FunctionDeclarations)
		}
	}
	systemLen := 0
	if config.SystemInstruction != nil && len(config.SystemInstruction.Parts) > 0 {
		systemLen = len(config.SystemInstruction.Parts[0].Text)
	}
	slog.Info("gemini newSession",
		"model", model,
		"messages", len(contents),
		"tool_count", toolCount,
		"system_prompt_len", systemLen,
	)

	ch := make(chan core.StreamEvent, 32)
	sessionKey := req.SessionKey

	go func() {
		defer close(ch)
		responseContents := g.streamDirect(ctx, ch, model, contents, config)

		if sessionKey != "" && responseContents != nil && ctx.Err() == nil {
			fullHistory := make([]*genai.Content, len(contents))
			copy(fullHistory, contents)
			fullHistory = append(fullHistory, responseContents...)
			g.sessions.Store(sessionKey, &geminiSession{history: fullHistory})
		}
	}()

	return ch, nil
}

// continueSession sends the stored turns plus the newest message, normally a
// tool result, with the settings of the new request.
func (g *GeminiProvider) continueSession(ctx context.Context, sess *geminiSession, req ChatRequest, model string) (<-chan core.StreamEvent, error) {
	// Merge consecutive model Contents so the API sees clean alternating turns.
	merged := mergeModelContents(sess.history)

	// Append the current input (typically a FunctionResponse turn).
	if len(req.Messages) > 0 {
		last := req.Messages[len(req.Messages)-1]
		lastContents := convertToGeminiHistory([]core.Message{last})
		merged = append(merged, lastContents...)
	}

	ch := make(chan core.StreamEvent, 32)
	sessionKey := req.SessionKey

	go func() {
		defer close(ch)
		responseContents := g.streamDirect(ctx, ch, model, merged, buildConfig(req))

		if sessionKey != "" && responseContents != nil && ctx.Err() == nil {
			fullHistory := make([]*genai.Content, len(merged))
			copy(fullHistory, merged)
			fullHistory = append(fullHistory, responseContents...)
			g.sessions.Store(sessionKey, &geminiSession{history: fullHistory})
		}
	}()

	return ch, nil
}

// mergeModelContents collapses consecutive model Content objects (produced by
// streaming chunks stored separately) into a single Content with all Parts
// combined. It also filters out Parts that have no data oneof field set
// (e.g. ThoughtSignature-only end-of-thinking markers) because the Gemini API
// rejects Parts without a data field (text, function_call, etc.).
func mergeModelContents(contents []*genai.Content) []*genai.Content {
	if len(contents) == 0 {
		return nil
	}

	var result []*genai.Content
	for i := 0; i < len(contents); i++ {
		c := contents[i]
		if c.Role != "model" {
			result = append(result, c)
			continue
		}

		// Collect all consecutive model Contents into one, filtering out
		// Parts that lack a data oneof field (ThoughtSignature-only markers).
		merged := &genai.Content{
			Role:  "model",
			Parts: make([]*genai.Part, 0),
		}
		for i < len(contents) && contents[i].Role == "model" {
			for _, p := range contents[i].Parts {
				if hasPartData(p) {
					merged.Parts = append(merged.Parts, p)
				}
			}
			i++
		}
		i-- // Adjust for the outer loop's i++

		if len(merged.Parts) > 0 {
			result = append(result, merged)
		}
	}

	return result
}

// hasPartData reports whether a Part has at least one data oneof field set.
// Parts with only Thought/ThoughtSignature (no text, no function_call, etc.)
// are rejected by the Gemini API with "required oneof field 'data'".
func hasPartData(p *genai.Part) bool {
	return p.Text != "" ||
		p.InlineData != nil ||
		p.FileData != nil ||
		p.FunctionCall != nil ||
		p.FunctionResponse != nil ||
		p.ExecutableCode != nil ||
		p.CodeExecutionResult != nil
}

// streamDirect streams one response and returns its content for the session
// history, or nil on failure. A rate limit is retried only while nothing has
// been received.
func (g *GeminiProvider) streamDirect(ctx context.Context, ch chan<- core.StreamEvent, model string, contents []*genai.Content, config *genai.GenerateContentConfig) []*genai.Content {
	fail := func(err error) {
		core.SendEvent(ctx, ch, core.StreamEvent{Type: core.EventError, Payload: map[string]string{"error": err.Error()}})
	}

	const maxAttempts = 3
	backoff := 2 * time.Second
	for attempt := 1; ; attempt++ {
		var received []*genai.Content
		var finish genai.FinishReason
		var streamErr error
		chunks := 0

		for resp, err := range g.client.Models.GenerateContentStream(ctx, model, contents, config) {
			if err != nil {
				streamErr = err
				break
			}
			chunks++
			for _, cand := range resp.Candidates {
				if cand.FinishReason != "" {
					finish = cand.FinishReason
				}
				if cand.Content != nil {
					sendParts(ctx, ch, cand.Content.Parts)
					received = append(received, cand.Content)
				}
			}
		}

		if streamErr != nil {
			if chunks > 0 || attempt == maxAttempts || !isRateLimitError(streamErr) {
				fail(streamErr)
				return nil
			}
			slog.Warn("gemini rate limited, retrying", "attempt", attempt, "backoff", backoff)
			select {
			case <-ctx.Done():
				fail(ctx.Err())
				return nil
			case <-time.After(backoff):
			}
			backoff *= 2
			continue
		}

		switch finish {
		case genai.FinishReasonStop:
			core.SendEvent(ctx, ch, core.StreamEvent{Type: core.EventDone, Payload: map[string]string{"model": model}})
			return received
		case "":
			fail(errors.New("the response ended before the model finished"))
		default:
			fail(fmt.Errorf("the model stopped early: %s", finish))
		}
		return nil
	}
}

func isRateLimitError(err error) bool {
	var apiErr genai.APIError
	return errors.As(err, &apiErr) && apiErr.Code == http.StatusTooManyRequests
}

// sendParts turns the parts of one response chunk into events.
func sendParts(ctx context.Context, ch chan<- core.StreamEvent, parts []*genai.Part) {
	for _, part := range parts {
		if part.Text != "" {
			ev := core.StreamEvent{Type: core.EventToken, Payload: map[string]string{"text": part.Text}}
			if part.Thought {
				ev = core.StreamEvent{Type: core.EventThinking, Payload: map[string]string{"thinking": part.Text}}
			}
			core.SendEvent(ctx, ch, ev)
		}
		if fc := part.FunctionCall; fc != nil {
			args, err := json.Marshal(fc.Args)
			if err != nil || fc.Args == nil {
				args = []byte("{}")
			}
			id := fc.ID
			if id == "" {
				id = fc.Name // Gemini may leave the ID out
			}
			core.SendEvent(ctx, ch, core.StreamEvent{
				Type:    core.EventToolCallStart,
				Payload: map[string]string{"id": id, "tool_name": fc.Name, "input": string(args)},
			})
		}
	}
}

// embeddingDims is the requested embedding size.
const embeddingDims = 2048

// Embed generates an embedding vector using Gemini's embedding model.
func (g *GeminiProvider) Embed(ctx context.Context, text string) ([]float32, error) {
	dims := int32(embeddingDims)
	res, err := g.client.Models.EmbedContent(ctx, "gemini-embedding-001",
		[]*genai.Content{genai.NewContentFromText(text, "user")},
		&genai.EmbedContentConfig{
			OutputDimensionality: &dims,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("gemini embed: %w", err)
	}
	if len(res.Embeddings) == 0 || len(res.Embeddings[0].Values) == 0 {
		return nil, fmt.Errorf("gemini embed returned empty embedding")
	}
	return res.Embeddings[0].Values, nil
}

// Close is a no-op for the new SDK (no explicit close needed).
func (g *GeminiProvider) Close() {}

// convertToGeminiHistory builds Gemini conversation history from stored messages.
// Uses native FunctionCall/FunctionResponse structures so the Gemini API
// correctly recognises tool-call turns (required for function-calling models).
func convertToGeminiHistory(msgs []core.Message) []*genai.Content {
	if len(msgs) == 0 {
		return nil
	}

	var history []*genai.Content

	for _, m := range msgs {
		switch m.Role {
		case core.RoleUser:
			var parts []*genai.Part
			if m.Content != "" {
				parts = append(parts, &genai.Part{Text: m.Content})
			}
			// Add inline image attachments for multimodal messages.
			for _, att := range m.Attachments {
				if att.InlineData != "" && strings.HasPrefix(att.ContentType, "image/") {
					decoded, err := base64.StdEncoding.DecodeString(att.InlineData)
					if err != nil {
						slog.Warn("gemini: failed to decode inline image", "filename", att.Filename, "error", err)
						continue
					}
					parts = append(parts, &genai.Part{
						InlineData: &genai.Blob{
							MIMEType: att.ContentType,
							Data:     decoded,
						},
					})
				}
			}
			if len(parts) == 0 {
				parts = []*genai.Part{{Text: ""}}
			}
			history = append(history, &genai.Content{
				Role:  "user",
				Parts: parts,
			})

		case core.RoleAssistant:
			var parts []*genai.Part
			if m.Content != "" {
				parts = append(parts, &genai.Part{Text: m.Content})
			}
			for _, tc := range m.ToolCalls {
				var args map[string]any
				if tc.Input != "" {
					_ = json.Unmarshal([]byte(tc.Input), &args)
				}
				if args == nil {
					args = map[string]any{}
				}
				id := tc.ID
				if id == "" {
					id = tc.ToolName
				}
				parts = append(parts, &genai.Part{
					FunctionCall: &genai.FunctionCall{
						ID:   id,
						Name: tc.ToolName,
						Args: args,
					},
				})
			}
			if len(parts) == 0 {
				parts = []*genai.Part{{Text: ""}}
			}
			history = append(history, &genai.Content{
				Role:  "model",
				Parts: parts,
			})

		case core.RoleTool:
			var parts []*genai.Part
			for _, tc := range m.ToolCalls {
				var result map[string]any
				if tc.Output != "" {
					_ = json.Unmarshal([]byte(tc.Output), &result)
				}
				if result == nil {
					result = map[string]any{"result": tc.Output}
				}
				id := tc.ID
				if id == "" {
					id = tc.ToolName
				}
				parts = append(parts, &genai.Part{
					FunctionResponse: &genai.FunctionResponse{
						ID:       id,
						Name:     tc.ToolName,
						Response: result,
					},
				})
			}
			history = append(history, &genai.Content{
				Role:  "user",
				Parts: parts,
			})
		}
	}

	return history
}

// convertToGeminiTools converts our tool defs to Gemini function declarations.
func convertToGeminiTools(tools []ToolDef) []*genai.Tool {
	var funcs []*genai.FunctionDeclaration
	for _, t := range tools {
		fd := &genai.FunctionDeclaration{
			Name:        t.Name,
			Description: t.Description,
		}

		// Use ParametersJsonSchema for maximum compatibility with our JSON Schema definitions.
		if t.InputSchema != nil {
			fd.ParametersJsonSchema = t.InputSchema
		}

		funcs = append(funcs, fd)
	}
	return []*genai.Tool{{FunctionDeclarations: funcs}}
}
