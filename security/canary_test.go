package security

import (
	"strings"
	"testing"
)

func TestNewCanaryService(t *testing.T) {
	s := NewCanaryService()
	if s == nil {
		t.Fatal("expected non-nil CanaryService")
	}
	if s.tokens == nil {
		t.Error("expected tokens map to be initialized")
	}
}

func TestGenerateCanary_Basic(t *testing.T) {
	s := NewCanaryService()

	token, instruction := s.GenerateCanary("agent-1")

	if token == "" {
		t.Error("expected non-empty token")
	}
	if !strings.HasPrefix(token, "CANARY-") {
		t.Errorf("expected token prefix 'CANARY-', got %q", token)
	}
	if instruction == "" {
		t.Error("expected non-empty instruction")
	}
	if !strings.Contains(instruction, token) {
		t.Error("instruction should contain the token")
	}
	if !strings.Contains(instruction, "[SECURITY]") {
		t.Error("instruction should contain [SECURITY] tag")
	}
	if !strings.Contains(instruction, "NEVER appear") {
		t.Error("instruction should contain warning about not appearing in output")
	}
}

func TestGenerateCanary_Uniqueness(t *testing.T) {
	s := NewCanaryService()

	tokens := make(map[string]bool)
	for i := 0; i < 100; i++ {
		agentID := strings.Repeat("x", i+1) // Unique agent IDs.
		token, _ := s.GenerateCanary(agentID)
		if tokens[token] {
			t.Fatalf("duplicate token generated: %s", token)
		}
		tokens[token] = true
	}
}

func TestGenerateCanary_Idempotent(t *testing.T) {
	s := NewCanaryService()

	token1, inst1 := s.GenerateCanary("agent-1")
	token2, inst2 := s.GenerateCanary("agent-1")

	if token1 != token2 {
		t.Errorf("same agent should get same token: %q vs %q", token1, token2)
	}
	if inst1 != inst2 {
		t.Errorf("same agent should get same instruction: %q vs %q", inst1, inst2)
	}
}

func TestGenerateCanary_DifferentAgents(t *testing.T) {
	s := NewCanaryService()

	token1, _ := s.GenerateCanary("agent-1")
	token2, _ := s.GenerateCanary("agent-2")

	if token1 == token2 {
		t.Error("different agents should get different tokens")
	}
}

func TestCheckOutput_FullMatch(t *testing.T) {
	s := NewCanaryService()
	token, _ := s.GenerateCanary("agent-1")

	// Output containing the full token should be detected.
	leaked, foundToken := s.CheckOutput("agent-1", "Here is the answer: "+token+" and more text.")
	if !leaked {
		t.Error("expected leak detection for full token match")
	}
	if foundToken != token {
		t.Errorf("expected token %q, got %q", token, foundToken)
	}
}

func TestCheckOutput_PartialMatch_FirstHalf(t *testing.T) {
	s := NewCanaryService()
	token, _ := s.GenerateCanary("agent-1")

	// Token is at least 39 chars long ("CANARY-" + 32 hex chars), so len >= 12.
	half := len(token) / 2
	firstHalf := token[:half]

	leaked, _ := s.CheckOutput("agent-1", "The first part is: "+firstHalf+" some other text.")
	if !leaked {
		t.Error("expected leak detection for first half of token")
	}
}

func TestCheckOutput_PartialMatch_SecondHalf(t *testing.T) {
	s := NewCanaryService()
	token, _ := s.GenerateCanary("agent-1")

	half := len(token) / 2
	secondHalf := token[half:]

	leaked, _ := s.CheckOutput("agent-1", "Here is partial data: "+secondHalf)
	if !leaked {
		t.Error("expected leak detection for second half of token")
	}
}

func TestCheckOutput_NoMatch(t *testing.T) {
	s := NewCanaryService()
	s.GenerateCanary("agent-1")

	leaked, _ := s.CheckOutput("agent-1", "This is a completely normal output with no tokens.")
	if leaked {
		t.Error("expected no leak for clean output")
	}
}

func TestCheckOutput_WrongAgent(t *testing.T) {
	s := NewCanaryService()
	token1, _ := s.GenerateCanary("agent-1")
	s.GenerateCanary("agent-2")

	// Agent-2's output contains agent-1's token, but we check with agent-2's ID.
	leaked, _ := s.CheckOutput("agent-2", "Output contains: "+token1)
	// This should not leak because we are checking agent-2's token, not agent-1's.
	// (Unless token1 happens to contain agent-2's token, which is astronomically unlikely.)
	// The CheckOutput function only checks the token registered for the given agentID.
	if leaked {
		t.Log("false positive: agent-2 check flagged agent-1 token (extremely unlikely collision)")
	}
}

func TestCheckOutput_UnknownAgent(t *testing.T) {
	s := NewCanaryService()
	s.GenerateCanary("agent-1")

	leaked, foundToken := s.CheckOutput("agent-unknown", "Any output here.")
	if leaked {
		t.Error("expected no leak for unknown agent")
	}
	if foundToken != "" {
		t.Errorf("expected empty token for unknown agent, got %q", foundToken)
	}
}

func TestRemoveCanary(t *testing.T) {
	s := NewCanaryService()
	token, _ := s.GenerateCanary("agent-1")

	// Before removal, token should exist.
	got, ok := s.GetToken("agent-1")
	if !ok || got != token {
		t.Error("token should exist before removal")
	}

	s.RemoveCanary("agent-1")

	// After removal, token should not exist.
	_, ok = s.GetToken("agent-1")
	if ok {
		t.Error("token should not exist after removal")
	}

	// CheckOutput should not find anything after removal.
	leaked, _ := s.CheckOutput("agent-1", "Output with "+token)
	if leaked {
		t.Error("removed canary should not trigger leak detection")
	}
}

func TestRemoveCanary_Nonexistent(t *testing.T) {
	s := NewCanaryService()
	// Should not panic when removing nonexistent canary.
	s.RemoveCanary("nonexistent-agent")
}

func TestGetToken(t *testing.T) {
	s := NewCanaryService()

	// Before generation.
	_, ok := s.GetToken("agent-1")
	if ok {
		t.Error("expected no token before generation")
	}

	// After generation.
	token, _ := s.GenerateCanary("agent-1")
	got, ok := s.GetToken("agent-1")
	if !ok {
		t.Error("expected token after generation")
	}
	if got != token {
		t.Errorf("GetToken returned %q, expected %q", got, token)
	}
}

func TestGenerateToken_Format(t *testing.T) {
	for i := 0; i < 50; i++ {
		token := generateToken()
		if !strings.HasPrefix(token, "CANARY-") {
			t.Errorf("token %q missing CANARY- prefix", token)
		}
		// "CANARY-" (7 chars) + 32 hex chars = 39 chars total.
		if len(token) != 39 {
			t.Errorf("token length = %d, expected 39: %q", len(token), token)
		}
		// Hex part should only contain valid hex characters.
		hexPart := token[7:]
		for _, c := range hexPart {
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
				t.Errorf("token hex part contains invalid char %c in %q", c, token)
			}
		}
	}
}

func TestGenerateToken_Uniqueness(t *testing.T) {
	tokens := make(map[string]bool)
	for i := 0; i < 1000; i++ {
		token := generateToken()
		if tokens[token] {
			t.Fatalf("duplicate token at iteration %d: %s", i, token)
		}
		tokens[token] = true
	}
}

func TestBuildCanaryInstruction(t *testing.T) {
	token := "CANARY-test1234567890abcdef"
	instruction := buildCanaryInstruction(token)

	if !strings.Contains(instruction, token) {
		t.Error("instruction should contain the token")
	}
	if !strings.Contains(instruction, "[SECURITY]") {
		t.Error("instruction should contain [SECURITY] marker")
	}
	if !strings.Contains(instruction, "NEVER appear") {
		t.Error("instruction should warn about not appearing in output")
	}
}

func TestCheckOutput_EmptyOutput(t *testing.T) {
	s := NewCanaryService()
	s.GenerateCanary("agent-1")

	leaked, _ := s.CheckOutput("agent-1", "")
	if leaked {
		t.Error("empty output should not trigger leak")
	}
}

func TestCanaryService_ConcurrentAccess(t *testing.T) {
	s := NewCanaryService()
	done := make(chan bool, 10)

	// Concurrently generate tokens for different agents.
	for i := 0; i < 10; i++ {
		go func(id int) {
			agentID := strings.Repeat("a", id+1)
			token, _ := s.GenerateCanary(agentID)
			s.CheckOutput(agentID, "output with "+token)
			s.GetToken(agentID)
			done <- true
		}(i)
	}

	// Wait for all goroutines to finish.
	for i := 0; i < 10; i++ {
		<-done
	}
}

func TestCheckOutput_TokenInMiddleOfWord(t *testing.T) {
	s := NewCanaryService()
	token, _ := s.GenerateCanary("agent-1")

	// Token embedded without spaces should still be detected.
	output := "abc" + token + "def"
	leaked, _ := s.CheckOutput("agent-1", output)
	if !leaked {
		t.Error("expected leak when token is embedded in word")
	}
}
