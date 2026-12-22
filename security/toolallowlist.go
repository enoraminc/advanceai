package security

import (
	"sync"

	"github.com/enoraminc/advanceai/core"
)

// ToolPolicy defines which tools a role can access and at what risk level.
type ToolPolicy struct {
	Role         Role           // The role this policy applies to
	AllowedTools []string       // Tool names allowed; nil allows all, an empty list none
	MaxRiskLevel core.RiskLevel // Highest risk that runs without approval; empty or invalid: every call needs approval
	RequireHITL  []string       // Tool names that always require HITL for this role
}

// ToolAllowlist manages per-role tool access restrictions.
type ToolAllowlist struct {
	mu       sync.RWMutex
	policies map[Role]ToolPolicy
}

// NewToolAllowlist creates a new tool allowlist with default policies.
func NewToolAllowlist() *ToolAllowlist {
	return &ToolAllowlist{
		policies: map[Role]ToolPolicy{
			RoleAdmin: {
				Role:         RoleAdmin,
				AllowedTools: nil, // All tools allowed
				MaxRiskLevel: core.RiskHigh,
				RequireHITL:  nil, // Admin can auto-execute even high-risk
			},
			RoleUser: {
				Role:         RoleUser,
				AllowedTools: nil, // All tools allowed
				MaxRiskLevel: core.RiskMedium,
				RequireHITL:  nil, // Will require HITL for anything above MaxRiskLevel
			},
			RoleViewer: {
				Role:         RoleViewer,
				AllowedTools: nil,
				MaxRiskLevel: core.RiskLow,
				RequireHITL:  nil,
			},
		},
	}
}

// SetPolicy sets or updates the tool policy for a specific role.
func (a *ToolAllowlist) SetPolicy(policy ToolPolicy) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.policies[policy.Role] = policy
}

// Check validates whether a role is allowed to execute a specific tool.
// Returns:
//   - allowed: whether the tool can be executed at all
//   - requiresApproval: whether HITL approval is needed before execution
func (a *ToolAllowlist) Check(role Role, toolName string, riskLevel core.RiskLevel) (allowed bool, requiresApproval bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()

	policy, ok := a.policies[role]
	if !ok {
		// Unknown role: deny by default.
		return false, false
	}

	// Check if the tool is in the allowed list (if a list is specified).
	if policy.AllowedTools != nil {
		found := false
		for _, t := range policy.AllowedTools {
			if t == toolName {
				found = true
				break
			}
		}
		if !found {
			return false, false
		}
	}

	// Prohibited tools are always blocked regardless of role.
	if riskLevel.Normalize() == core.RiskProhibited {
		return false, false
	}

	// Check if this specific tool always requires HITL for this role.
	for _, t := range policy.RequireHITL {
		if t == toolName {
			return true, true
		}
	}

	// Check risk level against the role's maximum auto-execute level.
	limit := riskLevelOrder(policy.MaxRiskLevel)
	if limit == unknownRisk {
		limit = 0
	}
	if riskLevelOrder(riskLevel) > limit {
		// Risk exceeds auto-execute threshold: requires approval.
		return true, true
	}

	return true, false
}

// unknownRisk is the rank of a level that is not one of the constants.
const unknownRisk = 5

// riskLevelOrder ranks risk levels for comparison. An unknown level ranks above
// all others.
func riskLevelOrder(level core.RiskLevel) int {
	switch level.Normalize() {
	case core.RiskLow:
		return 1
	case core.RiskMedium:
		return 2
	case core.RiskHigh:
		return 3
	case core.RiskProhibited:
		return 4
	default:
		return unknownRisk
	}
}
