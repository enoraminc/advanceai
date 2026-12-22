package memory

import (
	"testing"
	"time"

	"github.com/enoraminc/advanceai/core"
)

func TestEstimateTokens_EmptyContent(t *testing.T) {
	if got := EstimateTokens(""); got != 0 {
		t.Errorf("EstimateTokens(\"\") = %d, want 0", got)
	}
}

func TestEstimateTokens_ShortContent(t *testing.T) {
	// "Hi" = 2 chars -> 2/4 = 0 (integer division)
	if got := EstimateTokens("Hi"); got != 0 {
		t.Errorf("EstimateTokens(\"Hi\") = %d, want 0", got)
	}
}

func TestEstimateTokens_ExactMultiple(t *testing.T) {
	// 8 chars -> 8/4 = 2
	content := "abcdefgh"
	if got := EstimateTokens(content); got != 2 {
		t.Errorf("EstimateTokens(%q) = %d, want 2", content, got)
	}
}

func TestEstimateTokens_NonMultiple(t *testing.T) {
	// 10 chars -> 10/4 = 2 (truncated)
	content := "0123456789"
	if got := EstimateTokens(content); got != 2 {
		t.Errorf("EstimateTokens(%q) = %d, want 2", content, got)
	}
}

func TestEstimateTokens_LargeContent(t *testing.T) {
	// 4000 chars -> 4000/4 = 1000
	content := make([]byte, 4000)
	for i := range content {
		content[i] = 'x'
	}
	if got := EstimateTokens(string(content)); got != 1000 {
		t.Errorf("EstimateTokens(4000 chars) = %d, want 1000", got)
	}
}

func TestEstimateTokens_SingleChar(t *testing.T) {
	// 1 char -> 1/4 = 0
	if got := EstimateTokens("a"); got != 0 {
		t.Errorf("EstimateTokens(\"a\") = %d, want 0", got)
	}
}

func TestEstimateTokens_FourChars(t *testing.T) {
	// 4 chars -> 4/4 = 1
	if got := EstimateTokens("abcd"); got != 1 {
		t.Errorf("EstimateTokens(\"abcd\") = %d, want 1", got)
	}
}

func TestEstimateTokens_UnicodeContent(t *testing.T) {
	// Unicode: "Hello, 世界!" = 13 bytes in UTF-8
	content := "Hello, 世界!"
	expected := len(content) / 4
	if got := EstimateTokens(content); got != expected {
		t.Errorf("EstimateTokens(%q) = %d, want %d (len=%d)", content, got, expected, len(content))
	}
}

func makeMessages(tokenCounts ...int) []core.Message {
	msgs := make([]core.Message, len(tokenCounts))
	for i, tc := range tokenCounts {
		msgs[i] = core.Message{
			ID:         "msg-" + string(rune('A'+i)),
			Role:       core.RoleUser,
			Content:    "content",
			TokenCount: tc,
		}
	}
	return msgs
}

func TestSelectWithinBudget_AllFit(t *testing.T) {
	msgs := makeMessages(10, 20, 30) // total 60
	result := SelectWithinBudget(msgs, 100)
	if len(result) != 3 {
		t.Errorf("SelectWithinBudget: got %d messages, want 3", len(result))
	}
}

func TestSelectWithinBudget_ExactBudget(t *testing.T) {
	msgs := makeMessages(10, 20, 30) // total 60
	result := SelectWithinBudget(msgs, 60)
	if len(result) != 3 {
		t.Errorf("SelectWithinBudget: got %d messages, want 3 (exact budget)", len(result))
	}
}

func TestSelectWithinBudget_BudgetExceededOnSecond(t *testing.T) {
	msgs := makeMessages(50, 60, 10)
	result := SelectWithinBudget(msgs, 100)
	// First message (50) fits, second (50+60=110) exceeds budget, stops.
	if len(result) != 1 {
		t.Errorf("SelectWithinBudget: got %d messages, want 1", len(result))
	}
	if result[0].TokenCount != 50 {
		t.Errorf("first message token count = %d, want 50", result[0].TokenCount)
	}
}

func TestSelectWithinBudget_BudgetExceededOnFirst(t *testing.T) {
	msgs := makeMessages(200, 10)
	result := SelectWithinBudget(msgs, 100)
	// First message alone exceeds budget.
	if len(result) != 0 {
		t.Errorf("SelectWithinBudget: got %d messages, want 0", len(result))
	}
}

func TestSelectWithinBudget_ZeroBudget(t *testing.T) {
	msgs := makeMessages(10, 20)
	result := SelectWithinBudget(msgs, 0)
	if len(result) != 0 {
		t.Errorf("SelectWithinBudget(budget=0): got %d messages, want 0", len(result))
	}
}

func TestSelectWithinBudget_EmptyMessages(t *testing.T) {
	result := SelectWithinBudget(nil, 100)
	if len(result) != 0 {
		t.Errorf("SelectWithinBudget(nil): got %d messages, want 0", len(result))
	}
}

func TestSelectWithinBudget_SingleMessageExactlyAtBudget(t *testing.T) {
	msgs := makeMessages(100)
	result := SelectWithinBudget(msgs, 100)
	if len(result) != 1 {
		t.Errorf("SelectWithinBudget: got %d messages, want 1", len(result))
	}
}

func TestSelectWithinBudget_SingleMessageOneOverBudget(t *testing.T) {
	msgs := makeMessages(101)
	result := SelectWithinBudget(msgs, 100)
	if len(result) != 0 {
		t.Errorf("SelectWithinBudget: got %d messages, want 0", len(result))
	}
}

func TestSelectWithinBudget_ManySmallMessages(t *testing.T) {
	// 20 messages with 5 tokens each = 100 total; budget 50 should get 10.
	counts := make([]int, 20)
	for i := range counts {
		counts[i] = 5
	}
	msgs := makeMessages(counts...)
	result := SelectWithinBudget(msgs, 50)
	if len(result) != 10 {
		t.Errorf("SelectWithinBudget: got %d messages, want 10", len(result))
	}
}

func TestSelectWithinBudget_PreservesOrder(t *testing.T) {
	msgs := []core.Message{
		{ID: "newest", TokenCount: 10},
		{ID: "middle", TokenCount: 10},
		{ID: "oldest", TokenCount: 10},
	}
	result := SelectWithinBudget(msgs, 100)
	if len(result) != 3 {
		t.Fatalf("SelectWithinBudget: got %d messages, want 3", len(result))
	}
	if result[0].ID != "newest" || result[1].ID != "middle" || result[2].ID != "oldest" {
		t.Errorf("order not preserved: got [%s, %s, %s]", result[0].ID, result[1].ID, result[2].ID)
	}
}

func TestSelectWithinBudget_ZeroTokenMessages(t *testing.T) {
	// Messages with 0 tokens should be included (they cost nothing).
	msgs := makeMessages(0, 0, 0)
	result := SelectWithinBudget(msgs, 0)
	if len(result) != 3 {
		t.Errorf("SelectWithinBudget(zero-token msgs, budget=0): got %d messages, want 3", len(result))
	}
}

func TestReverseMessages_Empty(t *testing.T) {
	var msgs []core.Message
	ReverseMessages(msgs)
	if len(msgs) != 0 {
		t.Errorf("ReverseMessages(nil): got %d messages, want 0", len(msgs))
	}
}

func TestReverseMessages_Single(t *testing.T) {
	msgs := []core.Message{{ID: "a"}}
	ReverseMessages(msgs)
	if msgs[0].ID != "a" {
		t.Errorf("ReverseMessages single element: got ID %q, want %q", msgs[0].ID, "a")
	}
}

func TestReverseMessages_Two(t *testing.T) {
	msgs := []core.Message{{ID: "a"}, {ID: "b"}}
	ReverseMessages(msgs)
	if msgs[0].ID != "b" || msgs[1].ID != "a" {
		t.Errorf("ReverseMessages [a,b]: got [%s,%s], want [b,a]", msgs[0].ID, msgs[1].ID)
	}
}

func TestReverseMessages_Three(t *testing.T) {
	msgs := []core.Message{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	ReverseMessages(msgs)
	if msgs[0].ID != "c" || msgs[1].ID != "b" || msgs[2].ID != "a" {
		t.Errorf("ReverseMessages [a,b,c]: got [%s,%s,%s], want [c,b,a]",
			msgs[0].ID, msgs[1].ID, msgs[2].ID)
	}
}

func TestReverseMessages_Even(t *testing.T) {
	msgs := []core.Message{{ID: "1"}, {ID: "2"}, {ID: "3"}, {ID: "4"}}
	ReverseMessages(msgs)
	want := []string{"4", "3", "2", "1"}
	for i, w := range want {
		if msgs[i].ID != w {
			t.Errorf("ReverseMessages[%d].ID = %q, want %q", i, msgs[i].ID, w)
		}
	}
}

func TestReverseMessages_PreservesAllFields(t *testing.T) {
	now := time.Now()
	msgs := []core.Message{
		{
			ID:         "first",
			Role:       core.RoleUser,
			Content:    "Hello",
			TokenCount: 5,
			CreatedAt:  now.Add(-1 * time.Minute),
		},
		{
			ID:         "second",
			Role:       core.RoleAssistant,
			Content:    "World",
			TokenCount: 10,
			CreatedAt:  now,
		},
	}
	ReverseMessages(msgs)

	if msgs[0].ID != "second" {
		t.Errorf("msgs[0].ID = %q, want %q", msgs[0].ID, "second")
	}
	if msgs[0].Role != core.RoleAssistant {
		t.Errorf("msgs[0].Role = %q, want %q", msgs[0].Role, core.RoleAssistant)
	}
	if msgs[0].Content != "World" {
		t.Errorf("msgs[0].Content = %q, want %q", msgs[0].Content, "World")
	}
	if msgs[0].TokenCount != 10 {
		t.Errorf("msgs[0].TokenCount = %d, want 10", msgs[0].TokenCount)
	}
	if msgs[1].ID != "first" {
		t.Errorf("msgs[1].ID = %q, want %q", msgs[1].ID, "first")
	}
	if msgs[1].Role != core.RoleUser {
		t.Errorf("msgs[1].Role = %q, want %q", msgs[1].Role, core.RoleUser)
	}
}

func TestEntryConstruction(t *testing.T) {
	now := time.Now()
	entry := Entry{
		ID:        "entry-1",
		AgentID:   "agent-001",
		UserID:    "user-abc",
		Content:   "The user prefers dark mode.",
		Embedding: []float32{0.1, 0.2, 0.3},
		Metadata: map[string]any{
			"source": "conversation",
			"turn":   42,
		},
		CreatedAt: now,
	}

	if entry.ID != "entry-1" {
		t.Errorf("Entry.ID = %q, want %q", entry.ID, "entry-1")
	}
	if entry.AgentID != "agent-001" {
		t.Errorf("Entry.AgentID = %q, want %q", entry.AgentID, "agent-001")
	}
	if entry.UserID != "user-abc" {
		t.Errorf("Entry.UserID = %q, want %q", entry.UserID, "user-abc")
	}
	if entry.Content != "The user prefers dark mode." {
		t.Errorf("Entry.Content = %q, want expected content", entry.Content)
	}
	if len(entry.Embedding) != 3 {
		t.Errorf("Entry.Embedding length = %d, want 3", len(entry.Embedding))
	}
	if entry.Embedding[0] != 0.1 {
		t.Errorf("Entry.Embedding[0] = %f, want 0.1", entry.Embedding[0])
	}
	if entry.Metadata["source"] != "conversation" {
		t.Errorf("Entry.Metadata[source] = %v, want %q", entry.Metadata["source"], "conversation")
	}
	if entry.Metadata["turn"] != 42 {
		t.Errorf("Entry.Metadata[turn] = %v, want 42", entry.Metadata["turn"])
	}
	if !entry.CreatedAt.Equal(now) {
		t.Errorf("Entry.CreatedAt = %v, want %v", entry.CreatedAt, now)
	}
}

func TestEntryZeroValue(t *testing.T) {
	var entry Entry
	if entry.ID != "" {
		t.Errorf("zero-value Entry.ID = %q, want empty", entry.ID)
	}
	if entry.AgentID != "" {
		t.Errorf("zero-value Entry.AgentID = %q, want empty", entry.AgentID)
	}
	if entry.UserID != "" {
		t.Errorf("zero-value Entry.UserID = %q, want empty", entry.UserID)
	}
	if entry.Content != "" {
		t.Errorf("zero-value Entry.Content = %q, want empty", entry.Content)
	}
	if entry.Embedding != nil {
		t.Errorf("zero-value Entry.Embedding = %v, want nil", entry.Embedding)
	}
	if entry.Metadata != nil {
		t.Errorf("zero-value Entry.Metadata = %v, want nil", entry.Metadata)
	}
	if !entry.CreatedAt.IsZero() {
		t.Errorf("zero-value Entry.CreatedAt = %v, want zero", entry.CreatedAt)
	}
}

func TestEntryWithNilEmbedding(t *testing.T) {
	entry := Entry{
		ID:        "entry-nil-emb",
		Content:   "some content",
		Embedding: nil,
	}
	if entry.Embedding != nil {
		t.Errorf("Entry.Embedding = %v, want nil", entry.Embedding)
	}
}

func TestEntryWithEmptyEmbedding(t *testing.T) {
	entry := Entry{
		ID:        "entry-empty-emb",
		Content:   "some content",
		Embedding: []float32{},
	}
	if len(entry.Embedding) != 0 {
		t.Errorf("Entry.Embedding length = %d, want 0", len(entry.Embedding))
	}
}

func TestEntryWithLargeEmbedding(t *testing.T) {
	emb := make([]float32, 2048)
	for i := range emb {
		emb[i] = float32(i) / 2048.0
	}
	entry := Entry{
		ID:        "entry-large",
		Embedding: emb,
	}
	if len(entry.Embedding) != 2048 {
		t.Errorf("Entry.Embedding length = %d, want 2048", len(entry.Embedding))
	}
}

// TestSlidingWindowThenReverse simulates what a store does:
// 1. Messages arrive newest-first.
// 2. SelectWithinBudget picks those that fit the token budget.
// 3. ReverseMessages restores chronological order.
func TestSlidingWindowThenReverse(t *testing.T) {
	// Simulate 5 messages, newest first, each with 100 tokens.
	newestFirst := []core.Message{
		{ID: "msg5", Content: "fifth", TokenCount: 100, CreatedAt: time.Now()},
		{ID: "msg4", Content: "fourth", TokenCount: 100, CreatedAt: time.Now().Add(-1 * time.Minute)},
		{ID: "msg3", Content: "third", TokenCount: 100, CreatedAt: time.Now().Add(-2 * time.Minute)},
		{ID: "msg2", Content: "second", TokenCount: 100, CreatedAt: time.Now().Add(-3 * time.Minute)},
		{ID: "msg1", Content: "first", TokenCount: 100, CreatedAt: time.Now().Add(-4 * time.Minute)},
	}

	// Budget of 300 tokens: should keep the 3 most recent.
	selected := SelectWithinBudget(newestFirst, 300)
	if len(selected) != 3 {
		t.Fatalf("SelectWithinBudget: got %d messages, want 3", len(selected))
	}
	if selected[0].ID != "msg5" {
		t.Errorf("selected[0].ID = %q, want %q", selected[0].ID, "msg5")
	}
	if selected[2].ID != "msg3" {
		t.Errorf("selected[2].ID = %q, want %q", selected[2].ID, "msg3")
	}

	// Reverse to chronological order.
	ReverseMessages(selected)
	if selected[0].ID != "msg3" {
		t.Errorf("after reverse: selected[0].ID = %q, want %q (oldest of selected)", selected[0].ID, "msg3")
	}
	if selected[1].ID != "msg4" {
		t.Errorf("after reverse: selected[1].ID = %q, want %q", selected[1].ID, "msg4")
	}
	if selected[2].ID != "msg5" {
		t.Errorf("after reverse: selected[2].ID = %q, want %q (newest)", selected[2].ID, "msg5")
	}
}

// TestSlidingWindowThenReverse_BudgetExceedsTotal ensures that when the
// budget is larger than all messages combined, all messages are returned
// in chronological order after reversal.
func TestSlidingWindowThenReverse_BudgetExceedsTotal(t *testing.T) {
	newestFirst := []core.Message{
		{ID: "c", TokenCount: 10},
		{ID: "b", TokenCount: 20},
		{ID: "a", TokenCount: 30},
	}

	selected := SelectWithinBudget(newestFirst, 1000)
	ReverseMessages(selected)

	if len(selected) != 3 {
		t.Fatalf("got %d messages, want 3", len(selected))
	}
	if selected[0].ID != "a" || selected[1].ID != "b" || selected[2].ID != "c" {
		t.Errorf("chronological order: got [%s, %s, %s], want [a, b, c]",
			selected[0].ID, selected[1].ID, selected[2].ID)
	}
}

// TestSlidingWindowThenReverse_SingleMessage verifies that a single
// message is handled correctly through the full pipeline.
func TestSlidingWindowThenReverse_SingleMessage(t *testing.T) {
	msgs := []core.Message{{ID: "only", TokenCount: 50}}
	selected := SelectWithinBudget(msgs, 100)
	ReverseMessages(selected)

	if len(selected) != 1 {
		t.Fatalf("got %d messages, want 1", len(selected))
	}
	if selected[0].ID != "only" {
		t.Errorf("selected[0].ID = %q, want %q", selected[0].ID, "only")
	}
}

// TestSlidingWindowThenReverse_NoneSelected verifies that reversing
// an empty result does not panic.
func TestSlidingWindowThenReverse_NoneSelected(t *testing.T) {
	msgs := []core.Message{{ID: "big", TokenCount: 500}}
	selected := SelectWithinBudget(msgs, 100)
	ReverseMessages(selected) // should not panic

	if len(selected) != 0 {
		t.Errorf("got %d messages, want 0", len(selected))
	}
}

func TestSelectWithinBudget_BoundaryExactlyOneOver(t *testing.T) {
	// Budget 99, first message costs 100 -- should not fit.
	msgs := makeMessages(100, 10)
	result := SelectWithinBudget(msgs, 99)
	if len(result) != 0 {
		t.Errorf("SelectWithinBudget: got %d messages, want 0 (first msg 100 > budget 99)", len(result))
	}
}

func TestSelectWithinBudget_BoundaryExactlyOneUnder(t *testing.T) {
	// Budget 101, first message costs 100, second costs 10 -- first fits, second exceeds.
	msgs := makeMessages(100, 10)
	result := SelectWithinBudget(msgs, 101)
	if len(result) != 1 {
		t.Errorf("SelectWithinBudget: got %d messages, want 1", len(result))
	}
}

func TestSelectWithinBudget_BoundarySecondExactlyFits(t *testing.T) {
	// Budget 110, msg1=100, msg2=10 -> total 110 = budget, both fit.
	msgs := makeMessages(100, 10)
	result := SelectWithinBudget(msgs, 110)
	if len(result) != 2 {
		t.Errorf("SelectWithinBudget: got %d messages, want 2", len(result))
	}
}

func TestRoleConstants(t *testing.T) {
	// Verify the memory package works with all Role values.
	roles := []core.Role{core.RoleUser, core.RoleAssistant, core.RoleSystem, core.RoleTool}
	for _, role := range roles {
		msg := core.Message{Role: role, Content: "test"}
		if msg.Role != role {
			t.Errorf("Message.Role = %q, want %q", msg.Role, role)
		}
	}
}
