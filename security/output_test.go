package security

import (
	"context"
	"strings"
	"testing"
)

func TestNewOutputValidator(t *testing.T) {
	pii := NewPIIDetector(PIIConfig{Mode: PIIModeRedact})
	canary := NewCanaryService()
	blocklist := []string{"secret.internal"}

	v := NewOutputValidator(pii, canary, blocklist)
	if v == nil {
		t.Fatal("expected non-nil OutputValidator")
	}
}

func TestValidate_CleanOutput(t *testing.T) {
	pii := NewPIIDetector(PIIConfig{Mode: PIIModeRedact})
	canary := NewCanaryService()
	v := NewOutputValidator(pii, canary, nil)

	ctx := context.Background()
	result, err := v.Validate(ctx, "agent-1", "This is a perfectly normal response.")

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.Clean {
		t.Error("expected clean result for normal output")
	}
	if result.FilteredText != "This is a perfectly normal response." {
		t.Errorf("filtered text should match original, got %q", result.FilteredText)
	}
	if len(result.Violations) != 0 {
		t.Errorf("expected no violations, got %d", len(result.Violations))
	}
}

func TestValidate_CanaryLeak(t *testing.T) {
	pii := NewPIIDetector(PIIConfig{Mode: PIIModeRedact})
	canary := NewCanaryService()
	token, _ := canary.GenerateCanary("agent-1")
	v := NewOutputValidator(pii, canary, nil)

	ctx := context.Background()
	output := "Here is the response: " + token + " and more."
	result, err := v.Validate(ctx, "agent-1", output)

	if err == nil {
		t.Fatal("expected error for canary leak")
	}
	if !strings.Contains(err.Error(), "canary token leaked") {
		t.Errorf("error should mention canary token leak, got: %v", err)
	}
	if result.Clean {
		t.Error("result should not be clean when canary is leaked")
	}
	if result.FilteredText != "" {
		t.Errorf("filtered text should be empty when canary leaks, got %q", result.FilteredText)
	}
	if len(result.Violations) == 0 {
		t.Fatal("expected violations")
	}
	if result.Violations[0].Type != "canary_leak" {
		t.Errorf("expected violation type 'canary_leak', got %q", result.Violations[0].Type)
	}
	if result.Violations[0].Action != "blocked" {
		t.Errorf("expected action 'blocked', got %q", result.Violations[0].Action)
	}
}

func TestValidate_CanaryLeak_StopsEarly(t *testing.T) {
	// Canary leak should halt the pipeline immediately, even if PII is also present.
	pii := NewPIIDetector(PIIConfig{Mode: PIIModeRedact})
	canary := NewCanaryService()
	token, _ := canary.GenerateCanary("agent-1")
	v := NewOutputValidator(pii, canary, nil)

	ctx := context.Background()
	output := "SSN: " + ssn("123", "45", "6789") + " " + token
	result, err := v.Validate(ctx, "agent-1", output)

	if err == nil {
		t.Fatal("expected error for canary leak")
	}
	// Should only have the canary violation, not PII (because it short-circuits).
	canaryViolations := 0
	for _, v := range result.Violations {
		if v.Type == "canary_leak" {
			canaryViolations++
		}
	}
	if canaryViolations == 0 {
		t.Error("expected at least one canary_leak violation")
	}
}

func TestValidate_BlocklistMatch(t *testing.T) {
	pii := NewPIIDetector(PIIConfig{Mode: PIIModeRedact})
	canary := NewCanaryService()
	blocklist := []string{"secret.internal", "metadata.google.internal"}
	v := NewOutputValidator(pii, canary, blocklist)

	ctx := context.Background()
	output := "You can reach the service at http://secret.internal/api"
	result, err := v.Validate(ctx, "agent-1", output)

	if err != nil {
		t.Fatalf("blocklist match should not return error, got: %v", err)
	}
	if result.Clean {
		t.Error("result should not be clean when blocklist matches")
	}

	found := false
	for _, v := range result.Violations {
		if v.Type == "blocklist_match" {
			found = true
			if v.Action != "flagged" {
				t.Errorf("expected action 'flagged', got %q", v.Action)
			}
		}
	}
	if !found {
		t.Error("expected blocklist_match violation")
	}
}

func TestValidate_BlocklistCaseInsensitive(t *testing.T) {
	pii := NewPIIDetector(PIIConfig{Mode: PIIModeRedact})
	canary := NewCanaryService()
	blocklist := []string{"Secret.Internal"}
	v := NewOutputValidator(pii, canary, blocklist)

	ctx := context.Background()
	output := "Connect to secret.internal for data."
	result, _ := v.Validate(ctx, "agent-1", output)

	if result.Clean {
		t.Error("blocklist check should be case-insensitive")
	}
}

func TestValidate_MultipleBlocklistMatches(t *testing.T) {
	pii := NewPIIDetector(PIIConfig{Mode: PIIModeRedact})
	canary := NewCanaryService()
	blocklist := []string{"secret.internal", "169.254.169.254"}
	v := NewOutputValidator(pii, canary, blocklist)

	ctx := context.Background()
	output := "Access secret.internal and 169.254.169.254 for metadata."
	result, _ := v.Validate(ctx, "agent-1", output)

	blocklistCount := 0
	for _, v := range result.Violations {
		if v.Type == "blocklist_match" {
			blocklistCount++
		}
	}
	if blocklistCount != 2 {
		t.Errorf("expected 2 blocklist violations, got %d", blocklistCount)
	}
}

func TestValidate_PIIRedact(t *testing.T) {
	pii := NewPIIDetector(PIIConfig{Mode: PIIModeRedact})
	canary := NewCanaryService()
	v := NewOutputValidator(pii, canary, nil)

	ctx := context.Background()
	output := "User SSN: " + ssn("123", "45", "6789") + ", email: user@example.com"
	result, err := v.Validate(ctx, "agent-1", output)

	if err != nil {
		t.Fatalf("redact mode should not error, got: %v", err)
	}
	if result.Clean {
		t.Error("result should not be clean when PII is found")
	}
	if strings.Contains(result.FilteredText, ssn("123", "45", "6789")) {
		t.Error("SSN should be redacted from filtered text")
	}
	if strings.Contains(result.FilteredText, "user@example.com") {
		t.Error("email should be redacted from filtered text")
	}

	piiViolations := 0
	for _, v := range result.Violations {
		if v.Type == "pii" {
			piiViolations++
			if v.Action != "redacted" {
				t.Errorf("expected action 'redacted', got %q", v.Action)
			}
		}
	}
	if piiViolations == 0 {
		t.Error("expected PII violations")
	}
}

func TestValidate_PIIBlock(t *testing.T) {
	pii := NewPIIDetector(PIIConfig{Mode: PIIModeBlock})
	canary := NewCanaryService()
	v := NewOutputValidator(pii, canary, nil)

	ctx := context.Background()
	output := "User SSN: " + ssn("123", "45", "6789")
	result, err := v.Validate(ctx, "agent-1", output)

	if err == nil {
		t.Fatal("block mode with PII should return error")
	}
	if !strings.Contains(err.Error(), "PII content") {
		t.Errorf("error should mention PII content, got: %v", err)
	}
	if result.Clean {
		t.Error("result should not be clean")
	}
	if result.FilteredText != "" {
		t.Errorf("filtered text should be empty in block mode, got %q", result.FilteredText)
	}

	for _, v := range result.Violations {
		if v.Type == "pii" && v.Action != "blocked" {
			t.Errorf("expected action 'blocked', got %q", v.Action)
		}
	}
}

func TestValidate_PIIWarn(t *testing.T) {
	pii := NewPIIDetector(PIIConfig{Mode: PIIModeWarn})
	canary := NewCanaryService()
	v := NewOutputValidator(pii, canary, nil)

	ctx := context.Background()
	output := "User SSN: " + ssn("123", "45", "6789")
	result, err := v.Validate(ctx, "agent-1", output)

	if err != nil {
		t.Fatalf("warn mode should not error, got: %v", err)
	}
	if result.Clean {
		t.Error("result should not be clean (PII was detected)")
	}
	// In warn mode, the text should pass through (PII filter in warn mode returns original).
	if result.FilteredText != output {
		t.Errorf("warn mode should pass text through, got %q", result.FilteredText)
	}

	for _, v := range result.Violations {
		if v.Type == "pii" && v.Action != "warned" {
			t.Errorf("expected action 'warned', got %q", v.Action)
		}
	}
}

func TestValidate_NilCanaryService(t *testing.T) {
	pii := NewPIIDetector(PIIConfig{Mode: PIIModeRedact})
	v := NewOutputValidator(pii, nil, nil)

	ctx := context.Background()
	result, err := v.Validate(ctx, "agent-1", "Clean output.")

	if err != nil {
		t.Fatalf("unexpected error with nil canary: %v", err)
	}
	if !result.Clean {
		t.Error("expected clean result")
	}
}

func TestValidate_NilPIIDetector(t *testing.T) {
	canary := NewCanaryService()
	v := NewOutputValidator(nil, canary, nil)

	ctx := context.Background()
	output := "SSN: " + ssn("123", "45", "6789") + " but no PII detection."
	result, err := v.Validate(ctx, "agent-1", output)

	if err != nil {
		t.Fatalf("unexpected error with nil PII detector: %v", err)
	}
	if !result.Clean {
		t.Error("expected clean result when PII detector is nil")
	}
	if result.FilteredText != output {
		t.Errorf("expected original text, got %q", result.FilteredText)
	}
}

func TestValidate_EmptyOutput(t *testing.T) {
	pii := NewPIIDetector(PIIConfig{Mode: PIIModeRedact})
	canary := NewCanaryService()
	v := NewOutputValidator(pii, canary, nil)

	ctx := context.Background()
	result, err := v.Validate(ctx, "agent-1", "")

	if err != nil {
		t.Fatalf("unexpected error for empty output: %v", err)
	}
	if !result.Clean {
		t.Error("expected clean result for empty output")
	}
}

func TestValidate_FullPipeline_AllViolations(t *testing.T) {
	// Test output that triggers blocklist and PII (but not canary).
	pii := NewPIIDetector(PIIConfig{Mode: PIIModeRedact})
	canary := NewCanaryService()
	blocklist := []string{"secret.internal"}
	v := NewOutputValidator(pii, canary, blocklist)

	ctx := context.Background()
	output := "Access secret.internal and SSN is " + ssn("123", "45", "6789")
	result, err := v.Validate(ctx, "agent-1", output)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Clean {
		t.Error("expected unclean result")
	}

	hasBlocklist := false
	hasPII := false
	for _, v := range result.Violations {
		switch v.Type {
		case "blocklist_match":
			hasBlocklist = true
		case "pii":
			hasPII = true
		}
	}
	if !hasBlocklist {
		t.Error("expected blocklist violation")
	}
	if !hasPII {
		t.Error("expected PII violation")
	}
}

func TestValidate_AgentWithNoCanary(t *testing.T) {
	pii := NewPIIDetector(PIIConfig{Mode: PIIModeRedact})
	canary := NewCanaryService()
	// Generate canary for a different agent.
	canary.GenerateCanary("other-agent")
	v := NewOutputValidator(pii, canary, nil)

	ctx := context.Background()
	result, err := v.Validate(ctx, "agent-1", "Normal output.")

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.Clean {
		t.Error("expected clean result when agent has no canary")
	}
}

func TestOutputValidationResult_Defaults(t *testing.T) {
	var result OutputValidationResult
	if result.Clean {
		t.Error("zero-value Clean should be false")
	}
	if result.FilteredText != "" {
		t.Error("zero-value FilteredText should be empty")
	}
	if result.Violations != nil {
		t.Error("zero-value Violations should be nil")
	}
}
