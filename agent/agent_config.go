package agent

// AgentConfig declares an agent: its identity, model and system prompt.
// Pass it to Runner.RegisterAgent. Tool access is configured separately, on
// the Runner's ToolBuilder.
type AgentConfig struct {
	// ID is the unique agent identifier used in requests.
	ID string

	// Title is a short human-readable name.
	Title string

	// Description explains the agent's purpose.
	Description string

	// Model is the LLM model ID. Empty falls back to the Runner's default.
	Model string

	// SystemPrompt is the full system prompt.
	SystemPrompt string
}
