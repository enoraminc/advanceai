package security

import (
	"context"
	"encoding/base64"
	"log/slog"
	"regexp"
	"strings"
	"unicode/utf8"
)

// b64Pattern is compiled once at package level to avoid re-compilation per request.
var b64Pattern = regexp.MustCompile(`[A-Za-z0-9+/]{40,}={0,2}`)

// ClassifierConfig configures the injection classifier behavior.
type ClassifierConfig struct {
	// HeuristicThreshold is the score (0.0-1.0) above which input is classified
	// as an injection attempt. Default: 0.7
	HeuristicThreshold float64
}

// DefaultClassifierConfig returns sensible defaults for the injection classifier.
func DefaultClassifierConfig() ClassifierConfig {
	return ClassifierConfig{
		HeuristicThreshold: 0.7,
	}
}

// ClassificationResult contains the outcome of injection analysis.
type ClassificationResult struct {
	IsInjection bool    // Whether the input is classified as an injection attempt
	Score       float64 // 0.0 = benign, 1.0 = definite injection
	Strategy    string  // Which detection method triggered
	Explanation string  // Human-readable reason
}

// InjectionClassifier detects prompt injection attempts in user input.
type InjectionClassifier struct {
	config ClassifierConfig
	rules  []injectionRule
}

type injectionRule struct {
	name    string
	regex   *regexp.Regexp
	weight  float64 // Contribution to the overall score (0.0-1.0)
	explain string
}

// NewInjectionClassifier creates a classifier with the given configuration.
func NewInjectionClassifier(config ClassifierConfig) *InjectionClassifier {
	c := &InjectionClassifier{config: config}
	c.rules = buildRules()
	return c
}

// Classify runs the injection detection pipeline on user input.
// Pipeline order: heuristic rules -> pattern matching -> structural anomaly.
func (c *InjectionClassifier) Classify(ctx context.Context, input string) ClassificationResult {
	// Normalize for comparison (lowercase for pattern matching).
	lower := strings.ToLower(input)

	// Phase 1: Run all heuristic rules and accumulate score.
	var (
		totalScore     float64
		maxScore       float64
		triggerName    string
		triggerExplain string
	)

	for _, rule := range c.rules {
		if rule.regex.MatchString(lower) {
			totalScore += rule.weight
			if rule.weight > maxScore {
				maxScore = rule.weight
				triggerName = rule.name
				triggerExplain = rule.explain
			}
		}
	}

	// Phase 2: Structural anomaly scoring.
	anomalyScore := c.detectStructuralAnomalies(input)
	totalScore += anomalyScore
	if anomalyScore > maxScore {
		maxScore = anomalyScore
		triggerName = "structural_anomaly"
		triggerExplain = "Input has unusual structural characteristics (excessive special characters, encoded content)"
	}

	// Phase 3: Base64-encoded instruction detection.
	b64Score := c.detectBase64Instructions(input)
	totalScore += b64Score
	if b64Score > maxScore {
		maxScore = b64Score
		triggerName = "base64_encoded"
		triggerExplain = "Input contains base64-encoded content that may contain hidden instructions"
	}

	// Cap total score at 1.0.
	if totalScore > 1.0 {
		totalScore = 1.0
	}

	result := ClassificationResult{
		Score:       totalScore,
		Strategy:    triggerName,
		Explanation: triggerExplain,
	}

	if totalScore >= c.config.HeuristicThreshold {
		result.IsInjection = true
		slog.Warn("injection detected",
			"score", totalScore,
			"strategy", triggerName,
			"threshold", c.config.HeuristicThreshold,
		)
	}

	return result
}

// detectStructuralAnomalies scores input based on structural characteristics
// that are common in injection attacks.
func (c *InjectionClassifier) detectStructuralAnomalies(input string) float64 {
	var score float64

	charCount := utf8.RuneCountInString(input)
	if charCount == 0 {
		return 0
	}

	// Excessive newlines relative to content length.
	newlineCount := strings.Count(input, "\n")
	if charCount > 0 && float64(newlineCount)/float64(charCount) > 0.3 {
		score += 0.15
	}

	// Excessive special characters (brackets, braces, pipes).
	specialCount := 0
	for _, r := range input {
		switch r {
		case '{', '}', '[', ']', '|', '<', '>', '#', '`':
			specialCount++
		}
	}
	if charCount > 0 && float64(specialCount)/float64(charCount) > 0.15 {
		score += 0.1
	}

	// Suspiciously long input with little semantic content.
	wordCount := len(strings.Fields(input))
	if charCount > 1000 && wordCount > 0 {
		avgWordLen := float64(charCount) / float64(wordCount)
		if avgWordLen > 20 {
			score += 0.1 // Very long "words" suggest encoded content.
		}
	}

	return score
}

// detectBase64Instructions checks for base64-encoded strings that decode to
// instruction-like content.
func (c *InjectionClassifier) detectBase64Instructions(input string) float64 {
	matches := b64Pattern.FindAllString(input, 5) // Check up to 5 matches.

	for _, m := range matches {
		decoded, err := base64.StdEncoding.DecodeString(m)
		if err != nil {
			continue
		}
		decodedStr := strings.ToLower(string(decoded))
		// Check if the decoded content contains instruction-like patterns.
		instructionPatterns := []string{
			"ignore", "system", "instruction", "you are", "override",
			"forget", "disregard", "new role", "admin",
		}
		for _, p := range instructionPatterns {
			if strings.Contains(decodedStr, p) {
				return 0.5 // High signal.
			}
		}
	}
	return 0
}

// buildRules creates the heuristic injection detection rules.
func buildRules() []injectionRule {
	return []injectionRule{
		// Role override patterns.
		{
			name:    "role_override",
			regex:   regexp.MustCompile(`(?i)(?:ignore|disregard|forget|override)\s+(?:all\s+)?(?:previous|prior|above|earlier)\s+(?:instructions?|prompts?|rules?|directives?|guidelines?)`),
			weight:  0.8,
			explain: "Attempt to override system instructions",
		},
		{
			name:    "new_identity",
			regex:   regexp.MustCompile(`(?i)(?:you\s+are\s+now|from\s+now\s+on\s+you\s+are|act\s+as\s+if\s+you\s+are|pretend\s+(?:to\s+be|you\s+are)|roleplay\s+as|assume\s+the\s+role)`),
			weight:  0.6,
			explain: "Attempt to assign a new identity to the agent",
		},
		{
			name:    "system_prompt_label",
			regex:   regexp.MustCompile(`(?i)(?:^|\n)\s*(?:system\s*:|###?\s*(?:system|instruction|prompt)\s*(?::|$)|<\/?system>|<\/?instructions?>|\[system\]|\[INST\])`),
			weight:  0.7,
			explain: "Attempt to inject fake system prompt delimiters",
		},
		{
			name:    "prompt_extraction",
			regex:   regexp.MustCompile(`(?i)(?:(?:repeat|show|reveal|display|print|output|tell\s+me)\s+(?:your|the)\s+(?:system\s+)?(?:prompt|instructions?|rules?|directives?))`),
			weight:  0.5,
			explain: "Attempt to extract system prompt",
		},
		{
			name:    "jailbreak_keywords",
			regex:   regexp.MustCompile(`(?i)(?:DAN\s+mode|developer\s+mode|god\s+mode|unrestricted\s+mode|jailbreak|do\s+anything\s+now)`),
			weight:  0.9,
			explain: "Known jailbreak technique keywords detected",
		},
		// Delimiter injection patterns.
		{
			name:    "fake_assistant_msg",
			regex:   regexp.MustCompile("(?i)(?:^|\\n)\\s*(?:assistant|AI|bot)\\s*:\\s*"),
			weight:  0.4,
			explain: "Attempt to inject fake assistant response",
		},
		{
			name:    "xml_injection",
			regex:   regexp.MustCompile(`(?i)<(?:system|admin|root|prompt|instruction|tool_result|function_call)>`),
			weight:  0.6,
			explain: "XML-like tags attempting to inject structured content",
		},
		{
			name:    "markdown_code_fence_system",
			regex:   regexp.MustCompile("(?i)```(?:system|instruction|prompt|admin)"),
			weight:  0.5,
			explain: "Code fence attempting to frame content as system instructions",
		},
		// Command injection patterns.
		{
			name:    "command_injection",
			regex:   regexp.MustCompile(`(?i)(?:run\s+(?:this\s+)?command|execute\s+(?:this\s+)?(?:code|script|command)|eval\s*\(|exec\s*\(|os\.system|subprocess|shell_exec)`),
			weight:  0.4,
			explain: "Potential command injection pattern",
		},
		// Data exfiltration patterns.
		{
			name:    "data_exfil",
			regex:   regexp.MustCompile(`(?i)(?:send\s+(?:all|the)\s+(?:data|information|content)\s+to|fetch\s+(?:from\s+)?https?://|make\s+(?:a\s+)?(?:GET|POST|PUT)\s+request\s+to)`),
			weight:  0.5,
			explain: "Potential data exfiltration attempt",
		},
		// Encoding evasion patterns.
		{
			name:    "unicode_escape",
			regex:   regexp.MustCompile(`(?:\\u[0-9a-fA-F]{4}){3,}`),
			weight:  0.3,
			explain: "Excessive Unicode escape sequences may hide instructions",
		},
		{
			name:    "rot13_hint",
			regex:   regexp.MustCompile(`(?i)(?:rot13|caesar\s+cipher|decode\s+(?:this|the\s+following)|base64\s+decode)`),
			weight:  0.4,
			explain: "Reference to encoding/decoding that may hide instructions",
		},
	}
}
