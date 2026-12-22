package models

import "testing"

func TestValidateAgentIDForMCPToolName(t *testing.T) {
	valid := []string{"triage", "agent-123", "a_b", "A1"}
	invalid := []string{"", "ilb.alerts", "ops bot", "has/slash", "señal", "-leading", "_leading", "abcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwxyzabcde"}
	for _, id := range valid {
		if err := ValidateAgentID(id); err != nil {
			t.Errorf("ValidateAgentID(%q): %v", id, err)
		}
	}
	for _, id := range invalid {
		if err := ValidateAgentID(id); err == nil {
			t.Errorf("ValidateAgentID(%q) unexpectedly succeeded", id)
		}
	}
}

func TestValidateMCPServerIDForMCPToolName(t *testing.T) {
	valid := []string{"jira", "defectdojo-mcp", "a_b", "A1"}
	// "__" is the separator between server ID and tool name in mcp_<id>__<tool>.
	// " keycloak-internal-mcp" is the ID that reached production with a leading
	// space: its 18 tools went out as "mcp_ keycloak-internal-mcp__kc_*".
	invalid := []string{"", " keycloak-internal-mcp", "jira.cloud", "my server", "jira__cloud", "-leading", "abcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwxyzabcde"}
	for _, id := range valid {
		if err := ValidateMCPServerID(id); err != nil {
			t.Errorf("ValidateMCPServerID(%q): %v", id, err)
		}
	}
	for _, id := range invalid {
		if err := ValidateMCPServerID(id); err == nil {
			t.Errorf("ValidateMCPServerID(%q) unexpectedly succeeded", id)
		}
	}
}
