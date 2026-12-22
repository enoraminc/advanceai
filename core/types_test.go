package core

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestSendEvent_ReturnsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		SendEvent(ctx, make(chan StreamEvent), StreamEvent{Type: EventToken}) // nobody reads
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("SendEvent is still blocked after the context was cancelled")
	}
}

func TestSendEvent_Delivers(t *testing.T) {
	ch := make(chan StreamEvent, 1)
	SendEvent(context.Background(), ch, StreamEvent{Type: EventDone})
	if ev := <-ch; ev.Type != EventDone {
		t.Errorf("got %q, want %q", ev.Type, EventDone)
	}
}

// The JSON names are what HTTP clients and stored sessions rely on.
func TestMessage_JSON(t *testing.T) {
	in := `{"id":"1","role":"assistant","content":"hi","tool_calls":[{"id":"c","tool_name":"look","input":"{}","output":"","status":"pending","duration_ms":7}],"token_count":2,"created_at":"2026-01-02T03:04:05Z"}`
	var m Message
	if err := json.Unmarshal([]byte(in), &m); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != in {
		t.Errorf("round trip changed the message:\n got %s\nwant %s", out, in)
	}
}
