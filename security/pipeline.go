package security

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/enoraminc/advanceai/core"
)

// Pipeline orchestrates all security checks in the correct order.
// The host calls it around an agent run; the agent package does not call it.
type Pipeline struct {
	injectionClassifier *InjectionClassifier
	outputValidator     *OutputValidator
	canaryService       *CanaryService
	piiDetector         *PIIDetector
	toolAllowlist       *ToolAllowlist
}

// PipelineConfig holds configuration for creating a security pipeline.
type PipelineConfig struct {
	ClassifierConfig ClassifierConfig
	PIIConfig        PIIConfig
	OutputBlocklist  []string // Patterns to report in output (internal URLs, etc.); matches are logged, not removed
}

// DefaultPipelineConfig returns a sensible default configuration.
func DefaultPipelineConfig() PipelineConfig {
	return PipelineConfig{
		ClassifierConfig: DefaultClassifierConfig(),
		PIIConfig:        PIIConfig{Mode: PIIModeRedact},
		// Cloud metadata services.
		OutputBlocklist: []string{"metadata.google.internal", "169.254.169.254"},
	}
}

// NewPipeline creates a new security pipeline with the given configuration.
func NewPipeline(config PipelineConfig) *Pipeline {
	canary := NewCanaryService()
	pii := NewPIIDetector(config.PIIConfig)
	injection := NewInjectionClassifier(config.ClassifierConfig)
	output := NewOutputValidator(pii, canary, config.OutputBlocklist)
	allowlist := NewToolAllowlist()

	return &Pipeline{
		injectionClassifier: injection,
		outputValidator:     output,
		canaryService:       canary,
		piiDetector:         pii,
		toolAllowlist:       allowlist,
	}
}

// ValidateInput runs format validation and injection classification
// on user input. Returns an error if the input should be rejected.
func (p *Pipeline) ValidateInput(ctx context.Context, input string) error {
	// The caller goes on to use the original text, so it is checked both as
	// written and with its HTML decoded.
	if err := ValidateInput(input); err != nil {
		return fmt.Errorf("input validation: %w", err)
	}
	decoded := decodeInput(input)
	if err := ValidateInput(decoded); err != nil {
		return fmt.Errorf("input validation: %w", err)
	}
	if strings.TrimSpace(plainText(decoded, true)) == "" {
		return fmt.Errorf("input validation: input has no visible text")
	}

	// An invisible character can split a word or stand in for a space, so the
	// classifier reads the text both ways.
	var result ClassificationResult
	seen := map[string]bool{}
	for _, text := range []string{decoded, input} {
		for _, joined := range []bool{true, false} {
			plain := plainText(text, joined)
			if seen[plain] || result.IsInjection {
				continue
			}
			seen[plain] = true
			result = p.injectionClassifier.Classify(ctx, plain)
		}
	}
	if result.IsInjection {
		slog.Warn("prompt injection detected",
			"score", result.Score,
			"strategy", result.Strategy,
			"explanation", result.Explanation,
		)
		return fmt.Errorf("security: potential prompt injection detected (score=%.2f, strategy=%s)",
			result.Score, result.Strategy)
	}

	return nil
}

// ValidateOutput runs output validation on complete LLM-generated text.
// Returns the cleaned text (with PII redacted if applicable) or an error if
// blocked. Blocklist matches are only logged; use an OutputValidator directly
// to act on them.
func (p *Pipeline) ValidateOutput(ctx context.Context, agentID, output string) (string, error) {
	result, err := p.outputValidator.Validate(ctx, agentID, output)
	if err != nil {
		return "", err
	}

	if !result.Clean {
		for _, v := range result.Violations {
			slog.Warn("output violation",
				"type", v.Type,
				"detail", v.Detail,
				"action", v.Action,
			)
		}
	}

	return result.FilteredText, nil
}

// ValidateToolCall checks tool allowlists and risk levels for RBAC.
// Returns whether the tool is allowed and whether HITL approval is required.
func (p *Pipeline) ValidateToolCall(role Role, toolName string, riskLevel core.RiskLevel) (allowed bool, requiresApproval bool) {
	return p.toolAllowlist.Check(role, toolName, riskLevel)
}

// CanaryService returns the canary service for system prompt injection.
func (p *Pipeline) CanaryService() *CanaryService {
	return p.canaryService
}

// ToolAllowlist returns the tool allowlist for direct access.
func (p *Pipeline) ToolAllowlist() *ToolAllowlist {
	return p.toolAllowlist
}
