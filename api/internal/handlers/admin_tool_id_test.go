package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.uber.org/zap"
)

// Use case: the ID becomes part of an MCP tool name (ask_<id>, mcp_<id>__<tool>),
// so an ID that model providers reject is refused at creation, before anything
// is stored.
func TestCreateRejectsIDsThatBreakMCPToolNames(t *testing.T) {
	cases := []struct {
		name   string
		handle http.HandlerFunc
		body   string
		want   string
	}{
		{
			name:   "agent with a dot",
			handle: (&AdminAgentsHandler{logger: zap.NewNop()}).CreateAgent,
			body:   `{"id":"ilb.alerts","name":"ILB","protocol":"custom","endpoint":"https://agent.example.com"}`,
			want:   "agent id must",
		},
		{
			name:   "mcp server with the tool separator",
			handle: (&AdminMCPHandler{logger: zap.NewNop()}).CreateMCPServer,
			body:   `{"id":"jira__cloud","name":"Jira","transport":"http","url":"https://mcp.example.com"}`,
			want:   "mcp server id must",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.handle(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body)))
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), tc.want) {
				t.Fatalf("got %d %s, want 400 mentioning %q", rec.Code, rec.Body.String(), tc.want)
			}
		})
	}
}
