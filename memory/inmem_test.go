package memory

import (
	"context"
	"sync"
	"testing"

	"github.com/enoraminc/advanceai/core"
)

func TestInMem_ShortTermKeepsNewestInOrder(t *testing.T) {
	ctx := context.Background()
	m := NewInMem()
	for _, id := range []string{"1", "2", "3"} {
		if err := m.AddShortTerm(ctx, "s", core.Message{ID: id, TokenCount: 10}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := m.GetShortTerm(ctx, "s", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "2" || got[1].ID != "3" {
		t.Fatalf("got %+v, want messages 2 then 3", got)
	}
	if other, _ := m.GetShortTerm(ctx, "other", 100); len(other) != 0 {
		t.Errorf("another session sees %d messages, want 0", len(other))
	}
}

func TestInMem_ShortTermEstimatesTokens(t *testing.T) {
	ctx := context.Background()
	m := NewInMem()
	if err := m.AddShortTerm(ctx, "s", core.Message{Content: "abcdefgh"}); err != nil {
		t.Fatal(err)
	}
	got, _ := m.GetShortTerm(ctx, "s", 100)
	if len(got) != 1 || got[0].TokenCount != 2 {
		t.Fatalf("got %+v, want one message of 2 tokens", got)
	}
}

func TestInMem_QueryRanksAndIsolatesUsers(t *testing.T) {
	ctx := context.Background()
	m := NewInMem()
	for _, e := range []Entry{
		{ID: "far", UserID: "alice", AgentID: "a", Embedding: []float32{0, 1}},
		{ID: "near", UserID: "alice", AgentID: "a", Embedding: []float32{1, 0.1}},
		{ID: "other-agent", UserID: "alice", AgentID: "b", Embedding: []float32{1, 0}},
		{ID: "other-user", UserID: "bob", AgentID: "a", Embedding: []float32{1, 0}},
		{ID: "wrong-dim", UserID: "alice", AgentID: "a", Embedding: []float32{1}},
	} {
		if err := m.Store(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	got, err := m.QueryLongTerm(ctx, Scope{UserID: "alice", AgentID: "a"}, []float32{1, 0}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "near" || got[1].ID != "far" {
		t.Fatalf("got %+v, want near then far", got)
	}
	if got, _ = m.QueryLongTerm(ctx, Scope{UserID: "alice"}, []float32{1, 0}, 1); len(got) != 1 || got[0].ID != "other-agent" {
		t.Fatalf("got %+v, want other-agent only", got)
	}
}

func TestInMem_RefusesUnscopedData(t *testing.T) {
	ctx := context.Background()
	m := NewInMem()
	if err := m.Store(ctx, Entry{Embedding: []float32{1}}); err == nil {
		t.Error("Store accepted an entry with no user")
	}
	if err := m.Store(ctx, Entry{UserID: "alice"}); err == nil {
		t.Error("Store accepted an entry with no embedding")
	}
	if _, err := m.QueryLongTerm(ctx, Scope{}, []float32{1}, 1); err == nil {
		t.Error("QueryLongTerm accepted an empty scope")
	}
	if err := m.AddShortTerm(ctx, "", core.Message{}); err == nil {
		t.Error("AddShortTerm accepted an empty session ID")
	}
}

func TestInMem_ConcurrentUse(t *testing.T) {
	ctx := context.Background()
	m := NewInMem()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = m.AddShortTerm(ctx, "s", core.Message{TokenCount: 1})
			_ = m.Store(ctx, Entry{UserID: "u", Embedding: []float32{1}})
			_, _ = m.GetShortTerm(ctx, "s", 100)
			_, _ = m.QueryLongTerm(ctx, Scope{UserID: "u"}, []float32{1}, 3)
		}()
	}
	wg.Wait()
	if got, _ := m.GetShortTerm(ctx, "s", 100); len(got) != 20 {
		t.Errorf("stored %d messages, want 20", len(got))
	}
}
