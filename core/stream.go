package core

import "context"

// SendEvent sends a StreamEvent to a channel, respecting context cancellation.
// Use this as the canonical helper for all streaming producers.
func SendEvent(ctx context.Context, ch chan<- StreamEvent, event StreamEvent) {
	select {
	case ch <- event:
	case <-ctx.Done():
	}
}
