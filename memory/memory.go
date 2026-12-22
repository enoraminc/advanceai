// Package memory stores conversation history and searchable notes for agents.
//
// The windowing helpers (EstimateTokens, SelectWithinBudget, ReverseMessages)
// are storage independent. InMem is a process-local implementation of Memory
// for tests, examples and single-user tools; nothing survives a restart.
package memory

import (
	"context"
	"time"

	"github.com/enoraminc/advanceai/core"
)

// Memory provides short-term and long-term storage for agent conversations.
type Memory interface {
	// AddShortTerm adds a message to a session's history.
	AddShortTerm(ctx context.Context, sessionID string, msg core.Message) error

	// GetShortTerm returns the most recent messages that fit in maxTokens, in
	// chronological order.
	GetShortTerm(ctx context.Context, sessionID string, maxTokens int) ([]core.Message, error)

	// QueryLongTerm returns the topK entries most similar to queryEmbedding,
	// restricted to scope.
	QueryLongTerm(ctx context.Context, scope Scope, queryEmbedding []float32, topK int) ([]Entry, error)

	// Store persists an entry with its embedding vector.
	Store(ctx context.Context, entry Entry) error
}

// Scope restricts a long-term query to one user and, optionally, one agent.
type Scope struct {
	UserID  string // required
	AgentID string // empty = every agent of the user
}

// Entry is one long-term memory entry with its embedding.
type Entry struct {
	ID        string         `json:"id"`
	AgentID   string         `json:"agent_id"`
	UserID    string         `json:"user_id"`
	Content   string         `json:"content"`
	Embedding []float32      `json:"embedding"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
}
