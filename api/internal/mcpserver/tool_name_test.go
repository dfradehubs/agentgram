package mcpserver

import (
	"encoding/json"
	"strings"
	"testing"

	"go.uber.org/zap"

	"github.com/dfradehubs/agentgram-api/internal/agents"
	"github.com/dfradehubs/agentgram-api/internal/mcp"
	"github.com/dfradehubs/agentgram-api/internal/models"
)

// Use case: Anthropic rejects the whole tools array when one name breaks
// ^[a-zA-Z0-9_-]{1,128}$, so a single agent ID with a dot, a space or a
// non-ASCII letter cost every turn of a client that forwards this catalog to a
// model. Only the offending tools drop out; the rest of the catalog stays.
func TestToolsListDropsNamesProvidersReject(t *testing.T) {
	longest := strings.Repeat("a", 124) // "ask_" + 124 = 128 characters
	registry := agents.NewRegistry()
	var loaded []models.Agent
	for _, id := range []string{"triage", "ilb.alerts", "ops bot", "señal", longest, longest + "a"} {
		loaded = append(loaded, models.Agent{ID: id, Name: id, Protocol: "custom", Endpoint: "http://127.0.0.1:1", AllowedUsers: []string{"*"}})
	}
	if err := registry.LoadAgents(loaded); err != nil {
		t.Fatalf("LoadAgents: %v", err)
	}
	server := NewServer(registry, nil, nil, nil, nil, zap.NewNop())

	resp, err := server.HandleMessage([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), "user@example.com", nil)
	if err != nil {
		t.Fatalf("HandleMessage: %v", err)
	}
	var envelope struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(resp, &envelope); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	got := map[string]bool{}
	for _, tool := range envelope.Result.Tools {
		got[tool.Name] = true
	}
	want := map[string]bool{"ask_triage": true, "ask_" + longest: true, "list_agents": true}
	if len(got) != len(want) {
		t.Errorf("tools/list returned %d tools, want %d: %v", len(got), len(want), got)
	}
	for name := range want {
		if !got[name] {
			t.Errorf("tools/list is missing the valid tool %q", name)
		}
	}
}

// Use case: upstream MCP servers may use "." or "/" in tool names (the MCP spec
// allows them); the re-exported mcp_<server>__<tool> must not carry them out.
func TestDropUnnamableToolsCoversUpstreamMCPTools(t *testing.T) {
	server := NewServer(agents.NewRegistry(), nil, nil, nil, nil, zap.NewNop())
	jira := &mcp.ServerInfo{Config: mcp.MCPServerConfig{ID: "jira", Name: "Jira"}}
	// The ID that reached production with a leading space (9 Oct 2026).
	keycloak := &mcp.ServerInfo{Config: mcp.MCPServerConfig{ID: " keycloak-internal-mcp", Name: "Keycloak"}}
	kept := server.dropUnnamableTools([]interface{}{
		buildMCPServerTool(jira, mcp.Tool{Name: "search_issues"}),
		buildMCPServerTool(jira, mcp.Tool{Name: "issues.get"}),
		buildMCPServerTool(jira, mcp.Tool{Name: "repos/list"}),
		buildMCPServerTool(keycloak, mcp.Tool{Name: "kc_users_search"}),
	})
	if len(kept) != 1 || kept[0].(map[string]interface{})["name"] != "mcp_jira__search_issues" {
		t.Fatalf("kept %v, want only mcp_jira__search_issues", kept)
	}
}
