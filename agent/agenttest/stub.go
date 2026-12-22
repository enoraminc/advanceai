// Package agenttest has stand-ins for a model and a tool, for tests of code that
// uses the agent package.
package agenttest

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/enoraminc/advanceai/core"
	"github.com/enoraminc/advanceai/llm"
)

// StubProvider returns canned StreamEvents. Each call to Chat() pops the next
// response from the Responses slice. Thread-safe.
type StubProvider struct {
	Name_     string
	Responses [][]core.StreamEvent // each Chat() call consumes the next entry
	Models_   []string

	mu      sync.Mutex
	callIdx int
}

func (s *StubProvider) Name() string { return s.Name_ }

func (s *StubProvider) Chat(_ context.Context, _ llm.ChatRequest) (<-chan core.StreamEvent, error) {
	s.mu.Lock()
	idx := s.callIdx
	s.callIdx++
	s.mu.Unlock()

	ch := make(chan core.StreamEvent, 16)
	go func() {
		defer close(ch)
		if idx < len(s.Responses) {
			for _, ev := range s.Responses[idx] {
				ch <- ev
			}
		}
	}()
	return ch, nil
}

func (s *StubProvider) Embed(_ context.Context, _ string) ([]float32, error) {
	return nil, nil
}

func (s *StubProvider) Models() []string { return s.Models_ }

// StubTool returns canned output and records calls.
type StubTool struct {
	Name_        string
	Description_ string
	Schema_      json.RawMessage
	Output       json.RawMessage
	Err          error

	mu    sync.Mutex
	Calls []json.RawMessage // records inputs
}

func (s *StubTool) Name() string              { return s.Name_ }
func (s *StubTool) Description() string       { return s.Description_ }
func (s *StubTool) Schema() json.RawMessage   { return s.Schema_ }
func (s *StubTool) RiskLevel() core.RiskLevel { return core.RiskLow }

func (s *StubTool) Execute(_ context.Context, input json.RawMessage) (json.RawMessage, error) {
	s.mu.Lock()
	s.Calls = append(s.Calls, input)
	s.mu.Unlock()
	return s.Output, s.Err
}
