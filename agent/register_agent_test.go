package agent

import (
	"testing"
)

func TestRunner_RegisterAgent_PopulatesMaps(t *testing.T) {
	r := &Runner{DefaultModel: "gemini-2.5-flash", DefaultSystemPrompt: "default"}
	r.RegisterAgent(AgentConfig{
		ID:           "project-agent",
		Model:        "gemini-2.5-pro",
		SystemPrompt: "You are the project agent.",
	})

	if got := r.ModelForAgent["project-agent"]; got != "gemini-2.5-pro" {
		t.Errorf("ModelForAgent = %q, want \"gemini-2.5-pro\"", got)
	}
	if got := r.SystemPromptForAgent["project-agent"]; got != "You are the project agent." {
		t.Errorf("SystemPromptForAgent = %q", got)
	}
}

func TestRunner_RegisterAgent_EmptyModelDoesNotOverrideDefault(t *testing.T) {
	// If cfg.Model is empty, don't write to ModelForAgent — invocation
	// will fall back to Runner.DefaultModel. Writing "" would force a
	// later model lookup to blow up.
	r := &Runner{DefaultModel: "gemini-2.5-flash"}
	r.RegisterAgent(AgentConfig{
		ID:           "a",
		SystemPrompt: "x",
		// Model: empty
	})
	if _, present := r.ModelForAgent["a"]; present {
		t.Errorf("empty cfg.Model should NOT populate ModelForAgent; got %q", r.ModelForAgent["a"])
	}
	if got := r.SystemPromptForAgent["a"]; got != "x" {
		t.Errorf("SystemPromptForAgent should still be set, got %q", got)
	}
}

func TestRunner_RegisterAgent_NilMapsInitializedOnFirstCall(t *testing.T) {
	// Runner may be constructed with nil ModelForAgent / SystemPromptForAgent
	// maps. RegisterAgent must initialize them on demand.
	r := &Runner{}
	r.RegisterAgent(AgentConfig{
		ID:           "a",
		Model:        "m",
		SystemPrompt: "p",
	})
	if r.ModelForAgent["a"] != "m" || r.SystemPromptForAgent["a"] != "p" {
		t.Errorf("first call didn't initialize maps: %+v / %+v",
			r.ModelForAgent, r.SystemPromptForAgent)
	}
}

func TestRunner_RegisterAgent_ReregisterIsLastWins(t *testing.T) {
	r := &Runner{}
	r.RegisterAgent(AgentConfig{ID: "a", Model: "m1", SystemPrompt: "p1"})
	r.RegisterAgent(AgentConfig{ID: "a", Model: "m2", SystemPrompt: "p2"})
	if r.ModelForAgent["a"] != "m2" {
		t.Errorf("expected last-wins Model, got %q", r.ModelForAgent["a"])
	}
	if r.SystemPromptForAgent["a"] != "p2" {
		t.Errorf("expected last-wins SystemPrompt, got %q", r.SystemPromptForAgent["a"])
	}
}

func TestRunner_RegisterAgent_EmptyIDIsNoOp(t *testing.T) {
	// A malformed registration must not panic or pollute the maps.
	r := &Runner{}
	r.RegisterAgent(AgentConfig{ID: "", Model: "m", SystemPrompt: "p"})
	if len(r.ModelForAgent) != 0 || len(r.SystemPromptForAgent) != 0 {
		t.Errorf("empty id should be a no-op, got %+v / %+v",
			r.ModelForAgent, r.SystemPromptForAgent)
	}
}
