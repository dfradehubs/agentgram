package mcp

import (
	"testing"

	"github.com/dfradehubs/agentgram-api/internal/models"
)

func ptr(b bool) *bool { return &b }

func policyServer() *ServerInfo {
	return &ServerInfo{
		Config: MCPServerConfig{ID: "kube", Name: "Kubernetes", ToolPolicy: &models.MCPToolPolicy{
			Rules:          []models.MCPToolRule{{Pattern: "delete_*", Effect: models.ToolRuleDeny, Users: []string{"dev@example.com"}}},
			ReadOnlyGroups: []string{"viewers"},
		}},
		Tools: []Tool{
			{Name: "list_pods", Annotations: &ToolAnnotations{ReadOnlyHint: ptr(true)}},
			{Name: "delete_pod", Annotations: &ToolAnnotations{DestructiveHint: ptr(true)}},
		},
	}
}

func names(tools []Tool) []string {
	var out []string
	for _, t := range tools {
		out = append(out, t.Name)
	}
	return out
}

func TestVisibleToolsAppliesPolicy(t *testing.T) {
	s := policyServer()
	if got := names(s.VisibleTools("dev@example.com", nil)); len(got) != 1 || got[0] != "list_pods" {
		t.Fatalf("dev sees %v", got)
	}
	if got := names(s.VisibleTools("v@example.com", []string{"viewers"})); len(got) != 1 || got[0] != "list_pods" {
		t.Fatalf("viewer sees %v", got)
	}
	if got := s.VisibleTools("ops@example.com", nil); len(got) != 2 {
		t.Fatalf("ops sees %v", names(got))
	}
	// A tool the upstream no longer lists is judged without annotations, so a
	// read-only caller cannot reach it by name.
	if s.ToolAccess("drop_namespace", nil, "v@example.com", []string{"viewers"}).Allowed {
		t.Fatal("unknown tool must not pass a read-only caller")
	}
}

// Use case: the model in a web chat names a tool it was never offered; the
// orchestrator must refuse it and report the denial.
func TestCallerGuardRefusesAndReports(t *testing.T) {
	s := policyServer()
	var reported []string
	caller := Caller{Email: "dev@example.com", OnDenied: func(server *ServerInfo, tool string, _ map[string]interface{}, reason string) {
		reported = append(reported, server.Config.ID+"/"+tool+": "+reason)
	}}
	if _, ok := caller.guard(s, "delete_pod", nil); ok {
		t.Fatal("delete_pod must be refused for dev")
	}
	if _, ok := caller.guard(s, "list_pods", nil); !ok {
		t.Fatal("list_pods must pass")
	}
	if len(reported) != 1 || reported[0][:15] != "kube/delete_pod" {
		t.Fatalf("reported %v", reported)
	}
}
