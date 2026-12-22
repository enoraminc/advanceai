package agent

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/enoraminc/advanceai/core"
)

// helpers

func makeMsg(role core.Role, content string) core.Message {
	return core.Message{Role: role, Content: content}
}

func TestInMemSession_AppendAndHistory(t *testing.T) {
	ctx := context.Background()
	sess := NewInMemSession("s1")

	roles := []core.Role{core.RoleUser, core.RoleAssistant, core.RoleUser, core.RoleAssistant, core.RoleUser}
	for i, r := range roles {
		if err := sess.Append(ctx, makeMsg(r, string(rune('a'+i)))); err != nil {
			t.Fatalf("Append[%d]: %v", i, err)
		}
	}

	all, err := sess.History(ctx, 0)
	if err != nil {
		t.Fatalf("History(0): %v", err)
	}
	if len(all) != 5 {
		t.Fatalf("want 5 messages, got %d", len(all))
	}

	last3, err := sess.History(ctx, 3)
	if err != nil {
		t.Fatalf("History(3): %v", err)
	}
	if len(last3) != 3 {
		t.Fatalf("want 3 messages, got %d", len(last3))
	}
	// last 3 should be messages at index 2, 3, 4
	for i, msg := range last3 {
		want := string(rune('a' + 2 + i))
		if msg.Content != want {
			t.Errorf("last3[%d]: want content %q, got %q", i, want, msg.Content)
		}
	}
}

func TestInMemSession_HistoryDefensiveCopy(t *testing.T) {
	ctx := context.Background()
	sess := NewInMemSession("s2")

	_ = sess.Append(ctx, makeMsg(core.RoleUser, "hello"))
	_ = sess.Append(ctx, makeMsg(core.RoleAssistant, "world"))

	msgs, _ := sess.History(ctx, 0)
	// Mutate the returned slice.
	msgs[0].Content = "MUTATED"

	// Internal state must be unchanged.
	again, _ := sess.History(ctx, 0)
	if again[0].Content == "MUTATED" {
		t.Fatal("History returned a reference to internal slice — defensive copy failed")
	}
}

func TestInMemSession_EmptyHistory(t *testing.T) {
	ctx := context.Background()
	sess := NewInMemSession("s3")

	msgs, err := sess.History(ctx, 0)
	if err != nil {
		t.Fatalf("History on empty session: %v", err)
	}
	if msgs == nil {
		t.Fatal("want empty slice, got nil")
	}
	if len(msgs) != 0 {
		t.Fatalf("want 0 messages, got %d", len(msgs))
	}
}

func TestInMemSession_AppendSetsCreatedAt(t *testing.T) {
	ctx := context.Background()
	sess := NewInMemSession("s4")

	before := time.Now().UTC()
	msg := makeMsg(core.RoleUser, "ts-test")
	// CreatedAt is zero — Append should set it.
	_ = sess.Append(ctx, msg)
	after := time.Now().UTC()

	msgs, _ := sess.History(ctx, 0)
	got := msgs[0].CreatedAt
	if got.Before(before) || got.After(after) {
		t.Errorf("CreatedAt %v not between %v and %v", got, before, after)
	}
}

func TestInMemSessionStore_GetOrCreate(t *testing.T) {
	ctx := context.Background()
	store := NewInMemSessionStore()

	s1, err := store.GetOrCreate(ctx, "abc")
	if err != nil {
		t.Fatalf("first GetOrCreate: %v", err)
	}
	if s1.ID() != "abc" {
		t.Fatalf("want id=abc, got %q", s1.ID())
	}

	s2, err := store.GetOrCreate(ctx, "abc")
	if err != nil {
		t.Fatalf("second GetOrCreate: %v", err)
	}
	// Must be the exact same underlying session.
	if s1 != s2 {
		t.Fatal("second GetOrCreate returned a different session instance")
	}

	// Different ID → different session.
	s3, _ := store.GetOrCreate(ctx, "xyz")
	if s3.ID() != "xyz" {
		t.Fatalf("want id=xyz, got %q", s3.ID())
	}
	if s1 == s3 {
		t.Fatal("different IDs should not return the same session")
	}
}

func TestInMemSessionStore_Concurrent(t *testing.T) {
	ctx := context.Background()
	store := NewInMemSessionStore()

	const goroutines = 50
	var wg sync.WaitGroup
	wg.Add(goroutines)

	results := make([]Session, goroutines)
	for i := range goroutines {
		go func(i int) {
			defer wg.Done()
			// All goroutines race for the same id.
			s, err := store.GetOrCreate(ctx, "shared")
			if err != nil {
				t.Errorf("goroutine %d: GetOrCreate error: %v", i, err)
				return
			}
			results[i] = s
		}(i)
	}
	wg.Wait()

	// All results must be the same session pointer.
	first := results[0]
	for i, s := range results {
		if s == nil {
			t.Errorf("goroutine %d returned nil session", i)
			continue
		}
		if s != first {
			t.Errorf("goroutine %d returned a different session instance", i)
		}
	}
}
