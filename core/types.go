// Package core holds the types shared by every other package: messages, tool
// calls, stream events and risk levels.
package core

import (
	"strings"
	"time"
)

// Role represents the sender of a message.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleSystem    Role = "system"
	RoleTool      Role = "tool"
)

// Message is a single message in a conversation.
type Message struct {
	ID          string       `json:"id"`
	Role        Role         `json:"role"`
	Content     string       `json:"content"`
	ToolCalls   []ToolCall   `json:"tool_calls,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
	TokenCount  int          `json:"token_count"`
	CreatedAt   time.Time    `json:"created_at"`
}

// Attachment is an inline file attached to a message. The bundled providers
// forward images only; other content types are ignored.
type Attachment struct {
	InlineData  string `json:"inline_data,omitempty"` // base64
	ContentType string `json:"content_type"`
	Filename    string `json:"filename"`
}

// ToolCall represents an agent's invocation of a tool. Input and Output are
// JSON documents carried as strings.
type ToolCall struct {
	ID         string `json:"id"`
	ToolName   string `json:"tool_name"`
	Input      string `json:"input"`
	Output     string `json:"output"`
	Status     string `json:"status"`
	DurationMs int64  `json:"duration_ms"`
}

// StreamEventType identifies the kind of streaming event.
type StreamEventType string

const (
	EventToken          StreamEventType = "token"
	EventToolCallStart  StreamEventType = "tool_call_start"
	EventToolCallResult StreamEventType = "tool_call_result"
	EventThinking       StreamEventType = "thinking"
	EventDone           StreamEventType = "done"
	EventError          StreamEventType = "error"
)

// StreamEvent is a real-time event sent during agent execution.
type StreamEvent struct {
	Type    StreamEventType `json:"type"`
	Payload any             `json:"payload"`
}

// RiskLevel categorizes the danger level of a tool action.
type RiskLevel string

const (
	RiskLow        RiskLevel = "low"
	RiskMedium     RiskLevel = "medium"
	RiskHigh       RiskLevel = "high"
	RiskProhibited RiskLevel = "prohibited"
)

// Normalize returns r in lower case without surrounding space, so that
// "Prohibited" compares equal to RiskProhibited.
func (r RiskLevel) Normalize() RiskLevel {
	return RiskLevel(strings.ToLower(strings.TrimSpace(string(r))))
}
