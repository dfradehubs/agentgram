package models

import "testing"

func TestGlobMatchSpansSlash(t *testing.T) {
	cases := []struct {
		pattern, name string
		want          bool
	}{
		{"*", "admin/delete_namespace", true},
		{"delete_*", "delete_pod", true},
		{"*delete_*", "admin/delete_namespace", true},
		{"admin/*", "admin/delete_namespace", true},
		{"get_*", "admin/get_pod", false},
		{"mcp_kube__*", "mcp_kube__admin/delete", true},
		{"[", "x", false},
	}
	for _, c := range cases {
		if got := globMatch(c.pattern, c.name); got != c.want {
			t.Errorf("globMatch(%q, %q) = %v, want %v", c.pattern, c.name, got, c.want)
		}
	}
}

func TestToolPolicyCatchAllDenyCoversSlashNames(t *testing.T) {
	p := &MCPToolPolicy{Rules: []MCPToolRule{
		{Pattern: "get_*", Effect: "allow"},
		{Pattern: "*", Effect: "deny"},
	}}
	if d := p.Decide(ToolRequest{Tool: "admin/delete_namespace", Email: "a@example.com"}); d.Allowed {
		t.Fatalf("catch-all deny must cover tool names with '/': %+v", d)
	}
}
