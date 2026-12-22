package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dfradehubs/agentgram-api/internal/auth"
	"github.com/dfradehubs/agentgram-api/internal/llm"
	"github.com/dfradehubs/agentgram-api/internal/middleware"
	"github.com/dfradehubs/agentgram-api/internal/models"
)

// scriptedCalls asks for the given tool calls once, then answers.
type scriptedCalls struct {
	calls []llm.ToolCall
	round int
}

func (p *scriptedCalls) GenerateContent(_ context.Context, _ *llm.Request) (*llm.Response, error) {
	p.round++
	if p.round > 1 {
		return &llm.Response{Text: "done"}, nil
	}
	return &llm.Response{ToolCalls: p.calls}, nil
}

// selfOnlyServer lets alice call whoami only with scope=self.
func selfOnlyServer(id, url string) *models.MCPServer {
	return &models.MCPServer{
		ID: id, Name: id, Transport: "http", URL: url, AuthType: models.MCPAuthNone,
		AllowedUsers: []string{"*"},
		ToolPolicy: &models.MCPToolPolicy{Rules: []models.MCPToolRule{{
			Pattern: "whoami", Effect: models.ToolRuleAllow, Users: []string{"alice@x.com"},
			Conditions: []models.MCPToolCondition{{Param: "scope", Op: models.ToolCondEquals, Value: "self"}},
			Message:    "alice may only ask about herself",
		}}},
	}
}

func waitDenied(t *testing.T, sink *auditCollector, n int) []*models.AuditEvent {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for len(sink.denied()) < n && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	return sink.denied()
}

func TestWebChat_ToolConstraintsCheckArguments(t *testing.T) {
	for _, tc := range []struct {
		name      string
		args      map[string]interface{}
		wantCalls int
	}{
		{"meets the constraint", map[string]interface{}{"scope": "self"}, 1},
		{"fails the constraint", map[string]interface{}{"scope": "all"}, 0},
		{"missing the param", map[string]interface{}{}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up, srv := newRecordingMCP(t)
			h := newCredHandler(t, selfOnlyServer("srv-a", srv.URL))
			sink := &auditCollector{}
			h.SetAudit(sink, nil)
			provider := &scriptedCalls{calls: []llm.ToolCall{{ID: "c1", Name: "whoami", Arguments: tc.args}}}
			h.orchestrator.SetProviderFactory(func(*models.LLMModel) (llm.Provider, error) { return provider, nil })
			waitConnected(t, h, "srv-a")

			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"messages":[{"role":"user","content":"hi"}]}`))
			req = req.WithContext(context.WithValue(req.Context(), middleware.UserContextKey, &auth.Claims{Email: "alice@x.com"}))
			req = withURLParam(req, "id", "srv-a")
			rec := httptest.NewRecorder()
			h.Chat(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d; body = %s", rec.Code, rec.Body.String())
			}
			if got := len(up.toolCallAuths()); got != tc.wantCalls {
				t.Fatalf("upstream tool calls = %d, want %d", got, tc.wantCalls)
			}
			if tc.wantCalls == 0 {
				denied := waitDenied(t, sink, 1)
				if len(denied) != 1 || denied[0].Source != models.AuditSourceWeb || !strings.Contains(denied[0].ErrorMsg, "scope") {
					t.Fatalf("denied audit events = %+v", denied)
				}
				if len(tc.args) > 0 && !strings.Contains(denied[0].ToolCalls[0].Arguments, `"all"`) {
					t.Fatalf("the audit event must carry the refused arguments, got %+v", denied[0].ToolCalls)
				}
			}
		})
	}
}

func TestWebChatMulti_ToolConstraintsPerServer(t *testing.T) {
	upA, srvA := newRecordingMCP(t)
	upB, srvB := newRecordingMCP(t)
	h := newCredHandler(t, selfOnlyServer("srv-a", srvA.URL),
		&models.MCPServer{ID: "srv-b", Name: "srv-b", Transport: "http", URL: srvB.URL, AuthType: models.MCPAuthNone, AllowedUsers: []string{"*"}})
	provider := &scriptedCalls{calls: []llm.ToolCall{
		{ID: "c1", Name: "srv-a__whoami", Arguments: map[string]interface{}{"scope": "all"}},
		{ID: "c2", Name: "srv-b__whoami", Arguments: map[string]interface{}{"scope": "all"}},
	}}
	h.orchestrator.SetProviderFactory(func(*models.LLMModel) (llm.Provider, error) { return provider, nil })
	waitConnected(t, h, "srv-a")
	waitConnected(t, h, "srv-b")

	rec := credRequest(h, h.ChatMulti, "alice@x.com", map[string]any{
		"messages":   []map[string]string{{"role": "user", "content": "hi"}},
		"server_ids": []string{"srv-a", "srv-b"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body = %s", rec.Code, rec.Body.String())
	}
	if got := len(upA.toolCallAuths()); got != 0 {
		t.Errorf("srv-a constrains whoami: tool calls = %d, want 0", got)
	}
	if got := len(upB.toolCallAuths()); got != 1 {
		t.Errorf("srv-b has no policy: tool calls = %d, want 1", got)
	}
}
