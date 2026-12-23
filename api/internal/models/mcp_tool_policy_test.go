package models

import "testing"

func boolPtr(b bool) *bool { return &b }

func TestToolPolicyEvaluate(t *testing.T) {
	policy := &MCPToolPolicy{
		Rules: []MCPToolRule{
			{Pattern: "delete_*", Effect: ToolRuleAllow, Groups: []string{"SRE-Oncall"}},
			{Pattern: "delete_*", Effect: ToolRuleDeny},
			{Pattern: "exec_command", Effect: ToolRuleDeny, Users: []string{"intern@example.com"}},
		},
		ReadOnlyGroups:      []string{"viewers"},
		AnnotationOverrides: map[string]string{"restart_rollout": ToolAnnotationReadOnly, "get_secret": ToolAnnotationDestructive},
	}

	cases := []struct {
		name     string
		tool     string
		readOnly *bool
		email    string
		groups   []string
		want     bool
	}{
		{"no rule matches: allowed", "list_pods", nil, "dev@example.com", nil, true},
		{"first matching rule wins (allow for the group, case-insensitive)", "delete_pod", nil, "a@example.com", []string{"sre-oncall"}, true},
		{"catch-all deny after the group allow", "delete_pod", nil, "dev@example.com", []string{"devs"}, false},
		{"user-scoped deny", "exec_command", nil, "Intern@Example.com", nil, false},
		{"user-scoped deny does not hit others", "exec_command", nil, "dev@example.com", nil, true},
		{"read-only caller: upstream readOnlyHint=true stays", "list_pods", boolPtr(true), "v@example.com", []string{"viewers"}, true},
		{"read-only caller: no annotations counts as destructive", "list_pods", nil, "v@example.com", []string{"viewers"}, false},
		{"read-only caller: readOnlyHint=false hidden", "scale", boolPtr(false), "v@example.com", []string{"viewers"}, false},
		{"override marks a tool read-only", "restart_rollout", nil, "v@example.com", []string{"viewers"}, true},
		{"override marks a read-only-hinted tool destructive", "get_secret", boolPtr(true), "v@example.com", []string{"viewers"}, false},
		{"read-only caps an explicit allow", "delete_pod", nil, "v@example.com", []string{"viewers", "sre-oncall"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := policy.Evaluate(tc.tool, tc.readOnly, tc.email, tc.groups)
			if got.Allowed != tc.want {
				t.Fatalf("Evaluate(%s) = %+v, want allowed=%v", tc.tool, got, tc.want)
			}
			if !got.Allowed && got.Reason == "" {
				t.Fatal("a denial must carry a reason for the audit log")
			}
		})
	}
}

func TestToolPolicyNilAndEmptyAllowEverything(t *testing.T) {
	var nilPolicy *MCPToolPolicy
	if !nilPolicy.Evaluate("anything", nil, "a@example.com", nil).Allowed {
		t.Fatal("nil policy must allow")
	}
	if !nilPolicy.IsEmpty() || !(&MCPToolPolicy{}).IsEmpty() {
		t.Fatal("nil and zero policies are empty")
	}
	overridesOnly := &MCPToolPolicy{AnnotationOverrides: map[string]string{"x": ToolAnnotationDestructive}}
	if !overridesOnly.IsEmpty() {
		t.Fatal("annotation overrides alone restrict nobody")
	}
}

func TestToolPolicyValidate(t *testing.T) {
	bad := []*MCPToolPolicy{
		{Rules: []MCPToolRule{{Pattern: "", Effect: ToolRuleDeny}}},
		{Rules: []MCPToolRule{{Pattern: "[", Effect: ToolRuleDeny}}},
		{Rules: []MCPToolRule{{Pattern: "x", Effect: "maybe"}}},
		{AnnotationOverrides: map[string]string{"x": "safe"}},
		{AnnotationOverrides: map[string]string{" ": ToolAnnotationReadOnly}},
	}
	for i, p := range bad {
		if p.Validate() == nil {
			t.Errorf("policy %d should be invalid: %+v", i, p)
		}
	}
	good := &MCPToolPolicy{
		Rules:               []MCPToolRule{{Pattern: "get_*", Effect: ToolRuleAllow, Users: []string{"*"}}},
		ReadOnlyGroups:      []string{"viewers"},
		AnnotationOverrides: map[string]string{"x": ToolAnnotationReadOnly},
	}
	if err := good.Validate(); err != nil {
		t.Fatalf("valid policy rejected: %v", err)
	}
	var nilPolicy *MCPToolPolicy
	if err := nilPolicy.Validate(); err != nil {
		t.Fatalf("nil policy rejected: %v", err)
	}
}

func TestToolsetValidateAndAllows(t *testing.T) {
	ts := &Toolset{ID: "observability", Name: "Observability", Tools: []string{"ask_logs-agent", "mcp_prometheus__*", "skill__runbook-*"}}
	if err := ts.Validate(); err != nil {
		t.Fatalf("valid toolset rejected: %v", err)
	}
	for name, want := range map[string]bool{
		"ask_logs-agent":            true,
		"mcp_prometheus__query":     true,
		"skill__runbook-db":         true,
		"ask_kube-agent":            false,
		"mcp_kubernetes__list_pods": false,
		"list_agents":               false,
	} {
		if got := ts.Allows(name); got != want {
			t.Errorf("Allows(%s) = %v, want %v", name, got, want)
		}
	}
	var nilToolset *Toolset
	if !nilToolset.Allows("anything") {
		t.Fatal("no toolset means the whole catalog")
	}

	for _, bad := range []*Toolset{
		{ID: "bad id", Name: "x", Tools: []string{"*"}},
		{ID: "ok", Name: "", Tools: []string{"*"}},
		{ID: "ok", Name: "x"},
		{ID: "ok", Name: "x", Tools: []string{"["}},
	} {
		if bad.Validate() == nil {
			t.Errorf("toolset should be invalid: %+v", bad)
		}
	}
}
