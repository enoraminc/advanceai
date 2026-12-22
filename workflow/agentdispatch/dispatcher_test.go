package agentdispatch

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/enoraminc/advanceai/agent"
	"github.com/enoraminc/advanceai/agent/agenttest"
	"github.com/enoraminc/advanceai/core"
	"github.com/enoraminc/advanceai/llm"
	"github.com/enoraminc/advanceai/workflow"
)

func call(id, tool string) core.StreamEvent {
	return core.StreamEvent{Type: core.EventToolCallStart, Payload: map[string]string{"id": id, "tool_name": tool, "input": "{}"}}
}

func TestDispatch_RoutesThroughAgentAndTracesTools(t *testing.T) {
	provider := &agenttest.StubProvider{Name_: "stub", Models_: []string{"m"}, Responses: [][]core.StreamEvent{
		{call("1", "good"), call("2", "bad"), {Type: core.EventDone}},
		{{Type: core.EventToken, Payload: map[string]string{"text": "finished"}}, {Type: core.EventDone}},
	}}
	providers := llm.NewRegistry()
	providers.Register(provider)
	runner := &agent.Runner{DefaultModel: "m", ToolBuilder: agent.NewPerAgentToolBuilder(map[string]*agent.ToolSet{
		"helper": agent.NewToolSet(
			&agenttest.StubTool{Name_: "good", Output: json.RawMessage(`{}`)},
			&agenttest.StubTool{Name_: "bad", Err: errors.New("boom")},
		),
	})}

	router := workflow.NewRouter()
	d := NewReactIntentDispatcher(runner, providers)
	router.Register(workflow.NewRoutingRunner(d))
	res, err := router.Dispatch(context.Background(), &workflow.Invocation{
		AgentID: "helper", Item: map[string]any{"key": "T-1"},
		Preset: &workflow.Preset{Intent: "look at {item.key}"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var out struct{ Text string }
	if err := json.Unmarshal(res.Output, &out); err != nil || out.Text != "finished" {
		t.Errorf("output = %s (%v), want text finished", res.Output, err)
	}

	provider2 := &agenttest.StubProvider{Name_: "stub", Models_: []string{"m"}, Responses: provider.Responses}
	providers.Register(provider2)
	got, err := d.DispatchIntent(context.Background(), workflow.IntentRequest{AgentID: "helper", Intent: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.ToolCalls) != 2 || got.ToolCalls[0].Name != "good" || !got.ToolCalls[0].OK ||
		got.ToolCalls[1].Name != "bad" || got.ToolCalls[1].OK || got.ToolCalls[1].Error == "" {
		t.Errorf("tool trace = %+v, want good ok, bad failed", got.ToolCalls)
	}
}

func TestDispatch_ProviderErrorIsReturned(t *testing.T) {
	providers := llm.NewRegistry()
	providers.Register(&agenttest.StubProvider{Name_: "stub", Models_: []string{"m"}, Responses: [][]core.StreamEvent{
		{{Type: core.EventError, Payload: map[string]string{"error": "down"}}},
	}})
	d := NewReactIntentDispatcher(&agent.Runner{DefaultModel: "m", ToolBuilder: &agent.StaticToolBuilder{Tools: agent.NewToolSet()}}, providers)
	if _, err := d.DispatchIntent(context.Background(), workflow.IntentRequest{AgentID: "a", Intent: "x"}); err == nil {
		t.Error("expected an error")
	}
}

// stall sends half an answer and then waits for the request to be cancelled.
type stall struct{ agenttest.StubProvider }

func (*stall) Models() []string { return []string{"m"} }
func (*stall) Chat(ctx context.Context, _ llm.ChatRequest) (<-chan core.StreamEvent, error) {
	ch := make(chan core.StreamEvent, 1)
	ch <- core.StreamEvent{Type: core.EventToken, Payload: map[string]string{"text": "half"}}
	go func() {
		<-ctx.Done()
		close(ch)
	}()
	return ch, nil
}

func TestDispatch_TimeoutIsAnError(t *testing.T) {
	providers := llm.NewRegistry()
	providers.Register(&stall{})
	d := NewReactIntentDispatcher(&agent.Runner{DefaultModel: "m", ToolBuilder: &agent.StaticToolBuilder{Tools: agent.NewToolSet()}}, providers)
	for range 100 {
		ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		res, err := d.DispatchIntent(ctx, workflow.IntentRequest{AgentID: "a", Intent: "x"})
		cancel()
		if err == nil {
			t.Fatalf("a run that timed out returned %+v", res)
		}
	}
}

func TestDrain_CloseWithoutDoneIsAnError(t *testing.T) {
	ch := make(chan core.StreamEvent, 1)
	ch <- core.StreamEvent{Type: core.EventToken, Payload: map[string]string{"text": "half"}}
	close(ch)
	if res, err := drainReActChannel(ch); err == nil {
		t.Errorf("got %+v, want an error", res)
	}
}
