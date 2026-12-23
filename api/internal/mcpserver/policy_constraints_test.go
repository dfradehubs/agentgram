package mcpserver

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/dfradehubs/agentgram-api/internal/repository"

	"github.com/dfradehubs/agentgram-api/internal/models"
)

// devOnlyDeletes: anyone may delete pods, but only in dev-* namespaces, and
// nobody may exec into kube-system.
var devOnlyDeletes = &models.MCPToolPolicy{Rules: []models.MCPToolRule{
	{
		Pattern: "delete_pod", Effect: models.ToolRuleAllow,
		Conditions: []models.MCPToolCondition{{Param: "namespace", Op: models.ToolCondRegex, Value: `^dev-`}},
		Message:    "pods can only be deleted in dev-* namespaces",
	},
	{Pattern: "exec_command", Effect: models.ToolRuleDeny, CEL: "args.namespace == 'kube-system'"},
}}

func TestToolConstraintsEnforcedOnEveryMCPPath(t *testing.T) {
	p := newPolicyPod(t, devOnlyDeletes, nil)

	// tools/list has no arguments: both tools stay visible.
	got := strings.Join(toolNames(t, p.post("/mcp", toolsListBody, "u@example.com").Body.String()), ",")
	if !strings.Contains(got, "mcp_kube__delete_pod") || !strings.Contains(got, "mcp_kube__exec_command") {
		t.Fatalf("constrained tools must stay listed, got %s", got)
	}

	denied := []struct{ path, body string }{
		{"/mcp", callBody("mcp_kube__delete_pod", `{"namespace":"prod","name":"web-1"}`)},
		{"/mcp", callBody("mcp_kube__delete_pod", `{"name":"web-1"}`)},
		{"/mcp?mode=search", callBody("call_tool", `{"name":"mcp_kube__delete_pod","arguments":{"namespace":"prod"}}`)},
		{"/mcp", callBody("mcp_kube__exec_command", `{"namespace":"kube-system","cmd":"sh"}`)},
	}
	for _, c := range denied {
		body := p.post(c.path, c.body, "u@example.com").Body.String()
		if !strings.Contains(body, `"isError":true`) || !strings.Contains(body, "Access denied to this tool") {
			t.Fatalf("%s %s must be refused, got %s", c.path, c.body, body)
		}
	}
	msg := p.post("/mcp", callBody("mcp_kube__delete_pod", `{"namespace":"prod"}`), "u@example.com").Body.String()
	if !strings.Contains(msg, "pods can only be deleted in dev-* namespaces") {
		t.Fatalf("the rule's message must reach the caller, got %s", msg)
	}
	if calls := p.kube.called(); len(calls) != 0 {
		t.Fatalf("upstream received %v, want no call", calls)
	}

	ev := p.audit.waitFor(t, func(ev *models.AuditEvent) bool {
		return ev.Status == models.AuditStatusDenied && ev.Prompt == "delete_pod" &&
			len(ev.ToolCalls) == 1 && strings.Contains(ev.ToolCalls[0].Arguments, `"prod"`)
	})
	if ev.ErrorType != models.AuditErrorToolPolicy || !strings.Contains(ev.ErrorMsg, "tool rule 1") {
		t.Fatalf("denied audit event = %+v", ev)
	}

	allowed := []struct{ path, body, want string }{
		{"/mcp", callBody("mcp_kube__delete_pod", `{"namespace":"dev-team","name":"web-1"}`), "done: delete_pod"},
		{"/mcp?mode=search", callBody("call_tool", `{"name":"mcp_kube__delete_pod","arguments":{"namespace":"dev-a"}}`), "done: delete_pod"},
		{"/mcp", callBody("mcp_kube__exec_command", `{"namespace":"default","cmd":"ls"}`), "done: exec_command"},
	}
	for _, c := range allowed {
		if body := p.post(c.path, c.body, "u@example.com").Body.String(); !strings.Contains(body, c.want) {
			t.Fatalf("%s %s must reach the tool, got %s", c.path, c.body, body)
		}
	}
}

func TestToolConstraintsEnforcedInsideToolsets(t *testing.T) {
	p := newPolicyPod(t, &models.MCPToolPolicy{Rules: []models.MCPToolRule{{
		Pattern: "list_pods", Effect: models.ToolRuleAllow, Groups: []string{"team-x"},
		Conditions: []models.MCPToolCondition{{Param: "namespace", Op: models.ToolCondIn, Values: []string{"team-x", "team-x-stg"}}},
	}}}, nil)

	refused := p.postToolset("observability", "", callBody("mcp_kube__list_pods", `{"namespace":"billing"}`), "ana@example.com", "team-x").Body.String()
	if !strings.Contains(refused, "Access denied to this tool") {
		t.Fatalf("constraint must apply inside a toolset, got %s", refused)
	}
	ok := p.postToolset("observability", "", callBody("mcp_kube__list_pods", `{"namespace":"team-x"}`), "ana@example.com", "team-x").Body.String()
	if !strings.Contains(ok, "done: list_pods") {
		t.Fatalf("a call that meets the constraint must pass, got %s", ok)
	}
	// The rule targets team-x only: others are not constrained by it.
	other := p.postToolset("observability", "", callBody("mcp_kube__list_pods", `{"namespace":"billing"}`), "bob@example.com", "team-y").Body.String()
	if !strings.Contains(other, "done: list_pods") {
		t.Fatalf("a caller outside the rule's subjects must pass, got %s", other)
	}
}

type failingToolsets struct{ repository.ToolsetRepository }

func (failingToolsets) Get(context.Context, string) (*models.Toolset, error) {
	return nil, errors.New("connection refused")
}

func TestToolsetLookupErrorIsNotA404(t *testing.T) {
	p := newPolicyPod(t, nil, nil)
	p.h.toolsetRepo = failingToolsets{}
	rec := p.postToolset("observability", "", toolsListBody, "u@example.com")
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "-32603") {
		t.Fatalf("db failure = %d %s, want 500 internal error", rec.Code, rec.Body)
	}
}
