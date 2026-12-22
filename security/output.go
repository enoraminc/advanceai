package security

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
)

// OutputValidationResult contains the outcome of output validation.
type OutputValidationResult struct {
	Clean        bool        // Whether the output passed all checks
	FilteredText string      // Text after PII redaction (if applicable)
	Violations   []Violation // List of detected violations
}

// Violation represents a single security violation in the output.
type Violation struct {
	Type   string // pii, canary_leak, blocklist_match, system_prompt_leak
	Detail string // Description of the violation
	Action string // redacted, blocked, flagged, warned
}

// OutputValidator validates and filters LLM output before streaming to the user.
type OutputValidator struct {
	piiDetector   *PIIDetector
	canaryService *CanaryService
	blocklist     []string // Flagged patterns (internal URLs, system prompt fragments)
}

// NewOutputValidator creates a new output validator with the given components.
func NewOutputValidator(pii *PIIDetector, canary *CanaryService, blocklist []string) *OutputValidator {
	return &OutputValidator{
		piiDetector:   pii,
		canaryService: canary,
		blocklist:     blocklist,
	}
}

// Validate runs the full output validation pipeline on LLM-generated text.
// Pipeline order: canary check (halt if leaked) -> blocklist check -> PII filter.
// Returns the validated (and potentially filtered) result.
func (v *OutputValidator) Validate(ctx context.Context, agentID, output string) (OutputValidationResult, error) {
	result := OutputValidationResult{
		Clean:        true,
		FilteredText: output,
	}

	// Step 1: Canary token check — this is critical and blocks immediately.
	if v.canaryService != nil {
		if leaked, token := v.canaryService.CheckOutput(agentID, output); leaked {
			result.Clean = false
			result.FilteredText = ""
			result.Violations = append(result.Violations, Violation{
				Type:   "canary_leak",
				Detail: fmt.Sprintf("System prompt canary token detected in output (token: %s...)", token[:min(10, len(token))]),
				Action: "blocked",
			})
			slog.Error("canary token leaked in output",
				"agent_id", agentID,
				"token_prefix", token[:min(10, len(token))],
			)
			return result, fmt.Errorf("security: system prompt canary token leaked in output")
		}
	}

	// Step 2: Blocklist check — flag output containing forbidden patterns.
	for _, pattern := range v.blocklist {
		if strings.Contains(strings.ToLower(output), strings.ToLower(pattern)) {
			result.Clean = false
			result.Violations = append(result.Violations, Violation{
				Type:   "blocklist_match",
				Detail: fmt.Sprintf("Output contains blocklisted pattern: %s", pattern),
				Action: "flagged",
			})
			slog.Warn("blocklist match in output",
				"agent_id", agentID,
				"pattern", pattern,
			)
			// Not an error: mark as unclean and continue.
			// The caller decides whether to block or redact.
		}
	}

	// Step 3: PII detection and filtering.
	if v.piiDetector != nil {
		filtered, matches, blocked := v.piiDetector.Filter(output)
		if blocked {
			result.Clean = false
			result.FilteredText = ""
			for _, m := range matches {
				result.Violations = append(result.Violations, Violation{
					Type:   "pii",
					Detail: fmt.Sprintf("PII detected: %s (confidence: %.2f)", m.Type, m.Confidence),
					Action: "blocked",
				})
			}
			return result, fmt.Errorf("security: output blocked due to PII content")
		}

		if len(matches) > 0 {
			result.Clean = false
			result.FilteredText = filtered
			for _, m := range matches {
				action := "redacted"
				if v.piiDetector.config.Mode == PIIModeWarn {
					action = "warned"
				}
				result.Violations = append(result.Violations, Violation{
					Type:   "pii",
					Detail: fmt.Sprintf("PII detected: %s (confidence: %.2f)", m.Type, m.Confidence),
					Action: action,
				})
			}
			slog.Warn("PII detected in output",
				"agent_id", agentID,
				"pii_count", len(matches),
			)
		}
	}

	return result, nil
}
