package agent

import "strings"

// RegisterAgent adds or replaces per-agent settings on the Runner.
//
//   - An empty cfg.ID is a no-op.
//   - An empty cfg.Model keeps the Runner's default model.
//   - Registering the same ID again replaces the earlier settings.
//
// Register agents before serving requests: the maps are read without locking.
func (r *Runner) RegisterAgent(cfg AgentConfig) {
	id := strings.TrimSpace(cfg.ID)
	if id == "" {
		return
	}
	if cfg.Model != "" {
		if r.ModelForAgent == nil {
			r.ModelForAgent = make(map[string]string)
		}
		r.ModelForAgent[id] = cfg.Model
	} else {
		delete(r.ModelForAgent, id)
	}
	if r.SystemPromptForAgent == nil {
		r.SystemPromptForAgent = make(map[string]string)
	}
	r.SystemPromptForAgent[id] = cfg.SystemPrompt
}
