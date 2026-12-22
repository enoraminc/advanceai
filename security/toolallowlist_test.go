package security

import (
	"testing"

	"github.com/enoraminc/advanceai/core"
)

func TestNewToolAllowlist(t *testing.T) {
	a := NewToolAllowlist()
	if a == nil {
		t.Fatal("expected non-nil ToolAllowlist")
	}
	if len(a.policies) != 3 {
		t.Errorf("expected 3 default policies, got %d", len(a.policies))
	}
}

func TestCheck_AdminAllToolsAllowed(t *testing.T) {
	a := NewToolAllowlist()

	tools := []string{"web_search", "file_write", "database_query", "shell_exec", "api_call"}
	for _, tool := range tools {
		allowed, approval := a.Check(RoleAdmin, tool, core.RiskLow)
		if !allowed {
			t.Errorf("admin should be allowed tool %q at RiskLow", tool)
		}
		if approval {
			t.Errorf("admin should not require approval for tool %q at RiskLow", tool)
		}
	}
}

func TestCheck_AdminHighRisk(t *testing.T) {
	a := NewToolAllowlist()

	allowed, approval := a.Check(RoleAdmin, "dangerous_tool", core.RiskHigh)
	if !allowed {
		t.Error("admin should be allowed high-risk tools")
	}
	if approval {
		t.Error("admin should not require approval even for high-risk tools")
	}
}

func TestCheck_AdminMediumRisk(t *testing.T) {
	a := NewToolAllowlist()

	allowed, approval := a.Check(RoleAdmin, "some_tool", core.RiskMedium)
	if !allowed {
		t.Error("admin should be allowed medium-risk tools")
	}
	if approval {
		t.Error("admin should not require approval for medium-risk tools")
	}
}

func TestCheck_AdminProhibited(t *testing.T) {
	a := NewToolAllowlist()

	allowed, _ := a.Check(RoleAdmin, "prohibited_tool", core.RiskProhibited)
	if allowed {
		t.Error("prohibited tools should be blocked even for admin")
	}
}

func TestCheck_UserLowRisk(t *testing.T) {
	a := NewToolAllowlist()

	allowed, approval := a.Check(RoleUser, "web_search", core.RiskLow)
	if !allowed {
		t.Error("user should be allowed low-risk tools")
	}
	if approval {
		t.Error("user should not require approval for low-risk tools")
	}
}

func TestCheck_UserMediumRisk(t *testing.T) {
	a := NewToolAllowlist()

	allowed, approval := a.Check(RoleUser, "file_write", core.RiskMedium)
	if !allowed {
		t.Error("user should be allowed medium-risk tools")
	}
	if approval {
		t.Error("user should not require approval for medium-risk tools (at their max level)")
	}
}

func TestCheck_UserHighRisk(t *testing.T) {
	a := NewToolAllowlist()

	allowed, approval := a.Check(RoleUser, "shell_exec", core.RiskHigh)
	if !allowed {
		t.Error("user should be allowed high-risk tools (with approval)")
	}
	if !approval {
		t.Error("user should require HITL approval for high-risk tools")
	}
}

func TestCheck_UserProhibited(t *testing.T) {
	a := NewToolAllowlist()

	allowed, _ := a.Check(RoleUser, "prohibited_tool", core.RiskProhibited)
	if allowed {
		t.Error("prohibited tools should be blocked for user")
	}
}

func TestCheck_ViewerLowRisk(t *testing.T) {
	a := NewToolAllowlist()

	allowed, approval := a.Check(RoleViewer, "web_search", core.RiskLow)
	if !allowed {
		t.Error("viewer should be allowed low-risk tools")
	}
	if approval {
		t.Error("viewer should not require approval for low-risk tools")
	}
}

func TestCheck_ViewerMediumRisk(t *testing.T) {
	a := NewToolAllowlist()

	allowed, approval := a.Check(RoleViewer, "file_write", core.RiskMedium)
	if !allowed {
		t.Error("viewer should be allowed medium-risk tools (with approval)")
	}
	if !approval {
		t.Error("viewer should require HITL approval for medium-risk tools")
	}
}

func TestCheck_ViewerHighRisk(t *testing.T) {
	a := NewToolAllowlist()

	allowed, approval := a.Check(RoleViewer, "shell_exec", core.RiskHigh)
	if !allowed {
		t.Error("viewer should be allowed high-risk tools (with approval)")
	}
	if !approval {
		t.Error("viewer should require HITL approval for high-risk tools")
	}
}

func TestCheck_ViewerProhibited(t *testing.T) {
	a := NewToolAllowlist()

	allowed, _ := a.Check(RoleViewer, "prohibited_tool", core.RiskProhibited)
	if allowed {
		t.Error("prohibited tools should be blocked for viewer")
	}
}

func TestCheck_ProhibitedAlwaysBlocked(t *testing.T) {
	a := NewToolAllowlist()

	roles := []Role{RoleAdmin, RoleUser, RoleViewer}
	for _, role := range roles {
		allowed, _ := a.Check(role, "any_tool", core.RiskProhibited)
		if allowed {
			t.Errorf("prohibited risk level should always block, role=%s", role)
		}
	}
}

func TestCheck_UnknownRole(t *testing.T) {
	a := NewToolAllowlist()

	allowed, approval := a.Check(Role("superuser"), "web_search", core.RiskLow)
	if allowed {
		t.Error("unknown role should be denied by default")
	}
	if approval {
		t.Error("unknown role should not require approval (just denied)")
	}
}

func TestSetPolicy_RestrictedToolList(t *testing.T) {
	a := NewToolAllowlist()

	// Set a custom policy that only allows specific tools for user role.
	a.SetPolicy(ToolPolicy{
		Role:         RoleUser,
		AllowedTools: []string{"web_search", "calculator"},
		MaxRiskLevel: core.RiskMedium,
	})

	// Allowed tool.
	allowed, _ := a.Check(RoleUser, "web_search", core.RiskLow)
	if !allowed {
		t.Error("web_search should be allowed in custom policy")
	}

	// Another allowed tool.
	allowed, _ = a.Check(RoleUser, "calculator", core.RiskLow)
	if !allowed {
		t.Error("calculator should be allowed in custom policy")
	}

	// Not in the allowed list.
	allowed, _ = a.Check(RoleUser, "shell_exec", core.RiskLow)
	if allowed {
		t.Error("shell_exec should be denied when not in allowed list")
	}

	// Not in the allowed list, even at low risk.
	allowed, _ = a.Check(RoleUser, "file_write", core.RiskLow)
	if allowed {
		t.Error("file_write should be denied when not in allowed list")
	}
}

func TestSetPolicy_RequireHITL(t *testing.T) {
	a := NewToolAllowlist()

	// Set a policy where specific tools always require HITL.
	a.SetPolicy(ToolPolicy{
		Role:         RoleUser,
		AllowedTools: nil, // All tools allowed.
		MaxRiskLevel: core.RiskMedium,
		RequireHITL:  []string{"database_delete", "send_email"},
	})

	// HITL-required tool at low risk still requires approval.
	allowed, approval := a.Check(RoleUser, "database_delete", core.RiskLow)
	if !allowed {
		t.Error("database_delete should be allowed (but require HITL)")
	}
	if !approval {
		t.Error("database_delete should require HITL approval")
	}

	// Another HITL-required tool.
	allowed, approval = a.Check(RoleUser, "send_email", core.RiskLow)
	if !allowed {
		t.Error("send_email should be allowed (but require HITL)")
	}
	if !approval {
		t.Error("send_email should require HITL approval")
	}

	// Non-HITL tool at low risk should not require approval.
	allowed, approval = a.Check(RoleUser, "web_search", core.RiskLow)
	if !allowed {
		t.Error("web_search should be allowed")
	}
	if approval {
		t.Error("web_search should not require HITL approval")
	}
}

func TestSetPolicy_OverridesDefault(t *testing.T) {
	a := NewToolAllowlist()

	// Default viewer can auto-execute low risk.
	allowed, approval := a.Check(RoleViewer, "web_search", core.RiskLow)
	if !allowed || approval {
		t.Error("default viewer should auto-execute low-risk tools")
	}

	// Override viewer to only allow reading tools.
	a.SetPolicy(ToolPolicy{
		Role:         RoleViewer,
		AllowedTools: []string{"read_only"},
		MaxRiskLevel: core.RiskLow,
	})

	// web_search is no longer in the allowed list.
	allowed, _ = a.Check(RoleViewer, "web_search", core.RiskLow)
	if allowed {
		t.Error("after policy override, web_search should be denied for viewer")
	}

	// read_only is still allowed.
	allowed, approval = a.Check(RoleViewer, "read_only", core.RiskLow)
	if !allowed {
		t.Error("read_only should be allowed after policy override")
	}
	if approval {
		t.Error("read_only at low risk should not need approval")
	}
}

func TestRiskLevelOrder(t *testing.T) {
	tests := []struct {
		level core.RiskLevel
		want  int
	}{
		{core.RiskLow, 1},
		{core.RiskMedium, 2},
		{core.RiskHigh, 3},
		{core.RiskProhibited, 4},
		{core.RiskLevel("unknown"), 5},
		{core.RiskLevel(""), 5},
	}

	for _, tt := range tests {
		t.Run(string(tt.level), func(t *testing.T) {
			got := riskLevelOrder(tt.level)
			if got != tt.want {
				t.Errorf("riskLevelOrder(%q) = %d, want %d", tt.level, got, tt.want)
			}
		})
	}
}

func TestRiskLevelOrder_Monotonic(t *testing.T) {
	levels := []core.RiskLevel{core.RiskLow, core.RiskMedium, core.RiskHigh, core.RiskProhibited}
	for i := 1; i < len(levels); i++ {
		prev := riskLevelOrder(levels[i-1])
		curr := riskLevelOrder(levels[i])
		if curr <= prev {
			t.Errorf("riskLevelOrder not monotonically increasing: %s(%d) <= %s(%d)",
				levels[i], curr, levels[i-1], prev)
		}
	}
}

func TestCheck_PermissionMatrix(t *testing.T) {
	a := NewToolAllowlist()

	tests := []struct {
		name         string
		role         Role
		tool         string
		risk         core.RiskLevel
		wantAllowed  bool
		wantApproval bool
	}{
		// Admin: all risk levels except prohibited.
		{"admin/low", RoleAdmin, "tool", core.RiskLow, true, false},
		{"admin/medium", RoleAdmin, "tool", core.RiskMedium, true, false},
		{"admin/high", RoleAdmin, "tool", core.RiskHigh, true, false},
		{"admin/prohibited", RoleAdmin, "tool", core.RiskProhibited, false, false},

		// User: auto-execute up to medium, approval for high.
		{"user/low", RoleUser, "tool", core.RiskLow, true, false},
		{"user/medium", RoleUser, "tool", core.RiskMedium, true, false},
		{"user/high", RoleUser, "tool", core.RiskHigh, true, true},
		{"user/prohibited", RoleUser, "tool", core.RiskProhibited, false, false},

		// Viewer: auto-execute only low, approval for medium and high.
		{"viewer/low", RoleViewer, "tool", core.RiskLow, true, false},
		{"viewer/medium", RoleViewer, "tool", core.RiskMedium, true, true},
		{"viewer/high", RoleViewer, "tool", core.RiskHigh, true, true},
		{"viewer/prohibited", RoleViewer, "tool", core.RiskProhibited, false, false},

		// Unknown risk level: never runs without approval.
		{"admin/unknown risk", RoleAdmin, "tool", core.RiskLevel("odd"), true, true},

		// Unknown role: always denied.
		{"unknown/low", Role("hacker"), "tool", core.RiskLow, false, false},
		{"unknown/medium", Role("hacker"), "tool", core.RiskMedium, false, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			allowed, approval := a.Check(tt.role, tt.tool, tt.risk)
			if allowed != tt.wantAllowed {
				t.Errorf("allowed = %v, want %v", allowed, tt.wantAllowed)
			}
			if approval != tt.wantApproval {
				t.Errorf("approval = %v, want %v", approval, tt.wantApproval)
			}
		})
	}
}

func TestCheck_EmptyToolName(t *testing.T) {
	a := NewToolAllowlist()

	// Empty tool name with default policy (no AllowedTools restriction).
	allowed, _ := a.Check(RoleUser, "", core.RiskLow)
	if !allowed {
		t.Error("empty tool name with no allowlist should be allowed")
	}
}

func TestSetPolicy_NewRole(t *testing.T) {
	a := NewToolAllowlist()

	// Add a policy for a custom role.
	customRole := Role("analyst")
	a.SetPolicy(ToolPolicy{
		Role:         customRole,
		AllowedTools: []string{"data_query", "chart_create"},
		MaxRiskLevel: core.RiskLow,
	})

	allowed, _ := a.Check(customRole, "data_query", core.RiskLow)
	if !allowed {
		t.Error("custom role should be allowed for its defined tools")
	}

	allowed, _ = a.Check(customRole, "shell_exec", core.RiskLow)
	if allowed {
		t.Error("custom role should be denied for tools not in its list")
	}
}
