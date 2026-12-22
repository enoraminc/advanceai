package llm

import (
	"context"
	"testing"

	"github.com/enoraminc/advanceai/core"
)

// mockProvider is a test implementation of the Provider interface.
type mockProvider struct {
	name   string
	models []string
}

func (m *mockProvider) Name() string { return m.name }
func (m *mockProvider) Chat(_ context.Context, _ ChatRequest) (<-chan core.StreamEvent, error) {
	return nil, nil
}
func (m *mockProvider) Embed(_ context.Context, _ string) ([]float32, error) {
	return nil, nil
}
func (m *mockProvider) Models() []string { return m.models }

func TestNewRegistryCreation(t *testing.T) {
	r := NewRegistry()
	if r == nil {
		t.Fatal("NewRegistry() returned nil")
	}
	if len(r.providers) != 0 {
		t.Errorf("expected empty providers map, got %d entries", len(r.providers))
	}
	if len(r.models) != 0 {
		t.Errorf("expected empty models map, got %d entries", len(r.models))
	}
}

func TestRegister_IndexesProviderAndModels(t *testing.T) {
	r := NewRegistry()
	p := &mockProvider{
		name:   "anthropic",
		models: []string{"claude-3", "claude-4"},
	}

	r.Register(p)

	// Check provider is registered by name.
	got, err := r.Get("anthropic")
	if err != nil {
		t.Fatalf("Get(anthropic) failed: %v", err)
	}
	if got.Name() != "anthropic" {
		t.Errorf("Get(anthropic).Name() = %q, want %q", got.Name(), "anthropic")
	}

	// Check model-to-provider mapping.
	for _, model := range []string{"claude-3", "claude-4"} {
		p, err := r.ForModel(model)
		if err != nil {
			t.Fatalf("ForModel(%q) failed: %v", model, err)
		}
		if p.Name() != "anthropic" {
			t.Errorf("ForModel(%q).Name() = %q, want %q", model, p.Name(), "anthropic")
		}
	}
}

func TestRegister_MultipleProviders(t *testing.T) {
	r := NewRegistry()
	r.Register(&mockProvider{
		name:   "anthropic",
		models: []string{"claude-3"},
	})
	r.Register(&mockProvider{
		name:   "gemini",
		models: []string{"gemini-pro"},
	})

	// Both should be accessible.
	tests := []struct {
		model    string
		wantProv string
	}{
		{"claude-3", "anthropic"},
		{"gemini-pro", "gemini"},
	}

	for _, tt := range tests {
		t.Run(tt.model, func(t *testing.T) {
			p, err := r.ForModel(tt.model)
			if err != nil {
				t.Fatalf("ForModel(%q) failed: %v", tt.model, err)
			}
			if p.Name() != tt.wantProv {
				t.Errorf("ForModel(%q).Name() = %q, want %q", tt.model, p.Name(), tt.wantProv)
			}
		})
	}
}

func TestRegister_OverwritesExistingProvider(t *testing.T) {
	r := NewRegistry()
	p1 := &mockProvider{name: "test", models: []string{"model-a"}}
	p2 := &mockProvider{name: "test", models: []string{"model-a", "model-b"}}

	r.Register(p1)
	r.Register(p2) // Overwrites p1.

	// model-b should now resolve.
	_, err := r.ForModel("model-b")
	if err != nil {
		t.Fatalf("ForModel(model-b) should work after re-register: %v", err)
	}
}

func TestForModel_UnknownModelReturnsError(t *testing.T) {
	r := NewRegistry()
	r.Register(&mockProvider{name: "anthropic", models: []string{"claude-3"}})

	_, err := r.ForModel("gpt-4")
	if err == nil {
		t.Fatal("ForModel(gpt-4) should return error for unregistered model")
	}
}

func TestForModel_EmptyModelReturnsError(t *testing.T) {
	r := NewRegistry()
	_, err := r.ForModel("")
	if err == nil {
		t.Fatal("ForModel('') should return error")
	}
}

func TestGet_UnknownProviderReturnsError(t *testing.T) {
	r := NewRegistry()
	_, err := r.Get("nonexistent")
	if err == nil {
		t.Fatal("Get(nonexistent) should return error")
	}
}

func TestGet_ReturnsCorrectProvider(t *testing.T) {
	r := NewRegistry()
	r.Register(&mockProvider{name: "anthropic", models: []string{"model-a"}})
	r.Register(&mockProvider{name: "gemini", models: []string{"model-b"}})

	p, err := r.Get("gemini")
	if err != nil {
		t.Fatalf("Get(gemini) failed: %v", err)
	}
	if p.Name() != "gemini" {
		t.Errorf("Get(gemini).Name() = %q, want %q", p.Name(), "gemini")
	}
}

func TestChatRequestDefaults(t *testing.T) {
	req := ChatRequest{
		Model:       "test-model",
		System:      "You are helpful.",
		MaxTokens:   4096,
		Temperature: 0.7,
	}

	if req.Model != "test-model" {
		t.Errorf("Model = %q, want %q", req.Model, "test-model")
	}
	if len(req.Messages) != 0 {
		t.Errorf("Messages should be empty by default, got %d", len(req.Messages))
	}
	if len(req.Tools) != 0 {
		t.Errorf("Tools should be empty by default, got %d", len(req.Tools))
	}
}

func TestToolDefConstruction(t *testing.T) {
	def := ToolDef{
		Name:        "web_search",
		Description: "Search the web",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string"},
			},
		},
	}

	if def.Name != "web_search" {
		t.Errorf("Name = %q, want %q", def.Name, "web_search")
	}
	if def.Description != "Search the web" {
		t.Errorf("Description = %q, want %q", def.Description, "Search the web")
	}
	if def.InputSchema == nil {
		t.Error("InputSchema should not be nil")
	}
}

func TestRegistry_ConcurrentAccess(t *testing.T) {
	r := NewRegistry()
	done := make(chan struct{}, 3)

	// Writer goroutine.
	go func() {
		defer func() { done <- struct{}{} }()
		for i := 0; i < 50; i++ {
			r.Register(&mockProvider{
				name:   "provider_" + string(rune('a'+i%26)),
				models: []string{"model_" + string(rune('a'+i%26))},
			})
		}
	}()

	// Reader goroutine (ForModel).
	go func() {
		defer func() { done <- struct{}{} }()
		for i := 0; i < 50; i++ {
			_, _ = r.ForModel("model_a")
		}
	}()

	// Reader goroutine (Get).
	go func() {
		defer func() { done <- struct{}{} }()
		for i := 0; i < 50; i++ {
			_, _ = r.Get("provider_a")
		}
	}()

	<-done
	<-done
	<-done
}
