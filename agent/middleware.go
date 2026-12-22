package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/enoraminc/advanceai/core"
	"github.com/enoraminc/advanceai/tools"
)

// ToolMiddleware wraps a Tool to add behavior around Execute.
type ToolMiddleware = tools.Middleware

// wrappedTool embeds the original tool and overrides only Execute.
type wrappedTool struct {
	tools.Tool // delegates Name, Description, Schema, RiskLevel
	executeFn  func(ctx context.Context, input json.RawMessage) (json.RawMessage, error)
}

func (w *wrappedTool) Execute(ctx context.Context, input json.RawMessage) (json.RawMessage, error) {
	return w.executeFn(ctx, input)
}

// ApplyMiddleware returns a new ToolSet with all tools wrapped by the given middleware.
// Middleware is applied in order: first middleware is the outermost wrapper.
func ApplyMiddleware(ts *ToolSet, mw ...ToolMiddleware) *ToolSet {
	if len(mw) == 0 {
		return NewToolSet(ts.List()...)
	}
	wrapped := make([]tools.Tool, 0, len(ts.tools))
	for _, t := range ts.tools {
		// Apply middleware right-to-left so first middleware is outermost.
		cur := t
		for i := len(mw) - 1; i >= 0; i-- {
			cur = mw[i](cur)
		}
		wrapped = append(wrapped, cur)
	}
	return NewToolSet(wrapped...)
}

// AuditEntry records a tool execution.
type AuditEntry struct {
	ToolName  string
	Input     json.RawMessage
	Output    json.RawMessage
	Error     error
	Duration  time.Duration
	Timestamp time.Time
}

// AuditSink receives audit entries.
type AuditSink interface {
	LogToolCall(ctx context.Context, entry AuditEntry)
}

// WithAudit wraps tools to log executions to a sink.
func WithAudit(sink AuditSink) ToolMiddleware {
	return func(t tools.Tool) tools.Tool {
		return &wrappedTool{
			Tool: t,
			executeFn: func(ctx context.Context, input json.RawMessage) (json.RawMessage, error) {
				start := time.Now()
				out, err := t.Execute(ctx, input)
				entry := AuditEntry{
					ToolName:  t.Name(),
					Input:     input,
					Output:    out,
					Error:     err,
					Duration:  time.Since(start),
					Timestamp: start,
				}
				sink.LogToolCall(ctx, entry)
				return out, err
			},
		}
	}
}

// ToolPolicy decides whether a tool may be called at all, and if so whether a
// person has to approve the call first. risk arrives normalized.
// security.Pipeline.ValidateToolCall gives this answer for a role.
type ToolPolicy func(ctx context.Context, tool string, risk core.RiskLevel) (allowed, needsApproval bool)

// Approver asks a person about one call. It sees the exact input the tool would
// receive. An error counts as a refusal.
type Approver func(ctx context.Context, tool string, input json.RawMessage) (bool, error)

// WithToolPolicy checks every call against policy and, where the policy asks
// for it, approve. With a nil approve, calls that need approval are refused. A
// refusal is an error that wraps tools.ErrRefused.
func WithToolPolicy(policy ToolPolicy, approve Approver) ToolMiddleware {
	return func(t tools.Tool) tools.Tool {
		return &wrappedTool{
			Tool: t,
			executeFn: func(ctx context.Context, input json.RawMessage) (json.RawMessage, error) {
				allowed, needsApproval := policy(ctx, t.Name(), t.RiskLevel().Normalize())
				if !allowed {
					return nil, fmt.Errorf("%w: %s is not allowed", tools.ErrRefused, t.Name())
				}
				if needsApproval {
					ok := false
					if approve != nil {
						var err error
						if ok, err = approve(ctx, t.Name(), input); err != nil {
							return nil, fmt.Errorf("%w: could not get approval for %s: %w", tools.ErrRefused, t.Name(), err)
						}
					}
					if !ok {
						return nil, fmt.Errorf("%w: %s was not approved", tools.ErrRefused, t.Name())
					}
				}
				return t.Execute(ctx, input)
			},
		}
	}
}
