package agent

import (
	"context"
	"sync"
	"time"

	"github.com/enoraminc/advanceai/core"
)

// Session manages conversation history for one chat session.
type Session interface {
	ID() string
	// History returns conversation messages, newest last.
	// If maxMessages > 0, returns at most that many recent messages.
	History(ctx context.Context, maxMessages int) ([]core.Message, error)
	// Append adds a message to the session.
	Append(ctx context.Context, msg core.Message) error
}

// SessionStore manages session lifecycle.
type SessionStore interface {
	// GetOrCreate returns an existing session, or creates one if not found.
	GetOrCreate(ctx context.Context, id string) (Session, error)
}

// InMemSession stores messages in a slice. Thread-safe with sync.RWMutex.
type InMemSession struct {
	id       string
	mu       sync.RWMutex
	messages []core.Message
}

// NewInMemSession creates a new in-memory session with the given ID.
func NewInMemSession(id string) *InMemSession {
	return &InMemSession{
		id:       id,
		messages: []core.Message{},
	}
}

// ID returns the session identifier.
func (s *InMemSession) ID() string { return s.id }

// History returns up to maxMessages recent messages (0 = all).
// Returns a defensive copy so callers cannot mutate internal state.
func (s *InMemSession) History(_ context.Context, maxMessages int) ([]core.Message, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	src := s.messages
	if maxMessages > 0 && len(src) > maxMessages {
		src = src[len(src)-maxMessages:]
	}

	out := make([]core.Message, len(src))
	copy(out, src)
	return out, nil
}

// Append adds a message. Sets CreatedAt to now if zero.
func (s *InMemSession) Append(_ context.Context, msg core.Message) error {
	if msg.CreatedAt.IsZero() {
		msg.CreatedAt = time.Now().UTC()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.messages = append(s.messages, msg)
	return nil
}

// InMemSessionStore manages sessions in memory. Thread-safe.
type InMemSessionStore struct {
	mu       sync.RWMutex
	sessions map[string]*InMemSession
}

// NewInMemSessionStore creates a new in-memory session store.
func NewInMemSessionStore() *InMemSessionStore {
	return &InMemSessionStore{
		sessions: make(map[string]*InMemSession),
	}
}

// GetOrCreate returns an existing session by id, or creates a new one.
func (s *InMemSessionStore) GetOrCreate(_ context.Context, id string) (Session, error) {
	// Fast path: session already exists.
	s.mu.RLock()
	sess, ok := s.sessions[id]
	s.mu.RUnlock()
	if ok {
		return sess, nil
	}

	// Slow path: create under write lock (guard against concurrent creates).
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, ok = s.sessions[id]; ok {
		return sess, nil
	}
	sess = NewInMemSession(id)
	s.sessions[id] = sess
	return sess, nil
}
