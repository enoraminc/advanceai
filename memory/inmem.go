package memory

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/enoraminc/advanceai/core"
)

// InMem implements Memory in process memory. Safe for concurrent use.
type InMem struct {
	mu       sync.RWMutex
	sessions map[string][]core.Message // oldest first
	entries  []Entry
}

// NewInMem creates an empty in-memory store.
func NewInMem() *InMem {
	return &InMem{sessions: map[string][]core.Message{}}
}

// AddShortTerm implements Memory. Missing token counts are estimated.
func (m *InMem) AddShortTerm(_ context.Context, sessionID string, msg core.Message) error {
	if sessionID == "" {
		return errors.New("memory: session ID is required")
	}
	if msg.TokenCount == 0 {
		msg.TokenCount = EstimateTokens(msg.Content)
	}
	if msg.CreatedAt.IsZero() {
		msg.CreatedAt = time.Now().UTC()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[sessionID] = append(m.sessions[sessionID], msg)
	return nil
}

// GetShortTerm implements Memory.
func (m *InMem) GetShortTerm(_ context.Context, sessionID string, maxTokens int) ([]core.Message, error) {
	m.mu.RLock()
	newestFirst := append([]core.Message(nil), m.sessions[sessionID]...)
	m.mu.RUnlock()

	ReverseMessages(newestFirst)
	selected := SelectWithinBudget(newestFirst, maxTokens)
	ReverseMessages(selected)
	return selected, nil
}

// Store implements Memory. An entry must belong to a user and carry an
// embedding; without either it could never be returned by a query.
func (m *InMem) Store(_ context.Context, entry Entry) error {
	if entry.UserID == "" {
		return errors.New("memory: entry has no user ID")
	}
	if len(entry.Embedding) == 0 {
		return errors.New("memory: entry has no embedding")
	}
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now().UTC()
	}
	entry.Embedding = append([]float32(nil), entry.Embedding...)

	m.mu.Lock()
	defer m.mu.Unlock()
	if entry.ID == "" {
		entry.ID = fmt.Sprintf("mem-%d", len(m.entries)+1)
	}
	m.entries = append(m.entries, entry)
	return nil
}

// QueryLongTerm implements Memory with an exhaustive cosine-similarity scan.
// Entries whose embedding has a different dimension are skipped.
func (m *InMem) QueryLongTerm(_ context.Context, scope Scope, query []float32, topK int) ([]Entry, error) {
	if scope.UserID == "" {
		return nil, errors.New("memory: query scope has no user ID")
	}
	type scored struct {
		entry Entry
		score float64
	}
	var hits []scored

	m.mu.RLock()
	for _, e := range m.entries {
		if e.UserID != scope.UserID || (scope.AgentID != "" && e.AgentID != scope.AgentID) {
			continue
		}
		if s, ok := cosine(query, e.Embedding); ok {
			e.Embedding = append([]float32(nil), e.Embedding...)
			hits = append(hits, scored{e, s})
		}
	}
	m.mu.RUnlock()

	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	if topK < 0 {
		topK = 0
	}
	if len(hits) > topK {
		hits = hits[:topK]
	}
	out := make([]Entry, len(hits))
	for i, h := range hits {
		out[i] = h.entry
	}
	return out, nil
}

// cosine reports the cosine similarity of a and b, or false when they are not
// comparable (different length, empty, or a zero vector).
func cosine(a, b []float32) (float64, bool) {
	if len(a) != len(b) || len(a) == 0 {
		return 0, false
	}
	var dot, na, nb float64
	for i := range a {
		x, y := float64(a[i]), float64(b[i])
		dot += x * y
		na += x * x
		nb += y * y
	}
	if na == 0 || nb == 0 {
		return 0, false
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb)), true
}

var _ Memory = (*InMem)(nil)
