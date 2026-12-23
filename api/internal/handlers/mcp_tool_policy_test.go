package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dfradehubs/agentgram-api/internal/auth"
	"github.com/dfradehubs/agentgram-api/internal/llm"
	"github.com/dfradehubs/agentgram-api/internal/middleware"
	"github.com/dfradehubs/agentgram-api/internal/models"
	"github.com/dfradehubs/agentgram-api/internal/repository"
)

// namedToolProvider asks for one tool by name whether or not it was offered,
// the way a model can hallucinate a tool it saw in an earlier turn.
type namedToolProvider struct {
	name    string
	round   int
	offered []string
}

func (p *namedToolProvider) GenerateContent(_ context.Context, req *llm.Request) (*llm.Response, error) {
	p.round++
	if p.round > 1 {
		return &llm.Response{Text: "done"}, nil
	}
	for _, t := range req.Tools {
		p.offered = append(p.offered, t.Name)
	}
	return &llm.Response{ToolCalls: []llm.ToolCall{{ID: "c1", Name: p.name, Arguments: map[string]interface{}{}}}}, nil
}

type auditCollector struct {
	repository.AuditEventRepository
	mu     sync.Mutex
	events []*models.AuditEvent
}

func (a *auditCollector) Insert(_ context.Context, ev *models.AuditEvent) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, ev)
	return nil
}

func (a *auditCollector) denied() []*models.AuditEvent {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []*models.AuditEvent
	for _, ev := range a.events {
		if ev.Status == models.AuditStatusDenied {
			out = append(out, ev)
		}
	}
	return out
}

func policyServer(url string) *models.MCPServer {
	return &models.MCPServer{
		ID: "srv-a", Name: "srv-a", Transport: "http", URL: url, AuthType: models.MCPAuthNone,
		AllowedUsers: []string{"*"},
		ToolPolicy: &models.MCPToolPolicy{Rules: []models.MCPToolRule{
			{Pattern: "who*", Effect: models.ToolRuleDeny, Users: []string{"alice@x.com"}},
		}},
	}
}

func TestWebChat_ToolPolicyHidesAndRefusesTools(t *testing.T) {
	up, srv := newRecordingMCP(t)
	h := newCredHandler(t, policyServer(srv.URL))
	sink := &auditCollector{}
	h.SetAudit(sink, nil)
	provider := &namedToolProvider{name: "whoami"}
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
	if len(provider.offered) != 0 {
		t.Errorf("the model was offered %v, want no tools", provider.offered)
	}
	if calls := up.toolCallAuths(); len(calls) != 0 {
		t.Fatalf("upstream received %d tool calls, want 0", len(calls))
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(sink.denied()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	denied := sink.denied()
	if len(denied) != 1 || denied[0].Prompt != "whoami" || denied[0].Source != models.AuditSourceWeb || denied[0].ErrorType != models.AuditErrorToolPolicy {
		t.Fatalf("denied audit events = %+v", denied)
	}

	// ListTools reflects the same policy.
	list := httptest.NewRequest(http.MethodGet, "/", nil)
	list = list.WithContext(context.WithValue(list.Context(), middleware.UserContextKey, &auth.Claims{Email: "alice@x.com"}))
	list = withURLParam(list, "id", "srv-a")
	listRec := httptest.NewRecorder()
	h.ListTools(listRec, list)
	if strings.Contains(listRec.Body.String(), "whoami") {
		t.Fatalf("ListTools must hide the denied tool, got %s", listRec.Body)
	}
}

func TestWebChatMulti_ToolPolicyFiltersPerServerAndCaller(t *testing.T) {
	for _, tc := range []struct {
		email      string
		wantACalls int
	}{{"alice@x.com", 0}, {"bob@x.com", 1}} {
		t.Run(tc.email, func(t *testing.T) {
			upA, srvA := newRecordingMCP(t)
			upB, srvB := newRecordingMCP(t)
			open := &models.MCPServer{ID: "srv-b", Name: "srv-b", Transport: "http", URL: srvB.URL, AuthType: models.MCPAuthNone, AllowedUsers: []string{"*"}}
			h := newCredHandler(t, policyServer(srvA.URL), open)
			waitConnected(t, h, "srv-a")
			waitConnected(t, h, "srv-b")

			rec := credRequest(h, h.ChatMulti, tc.email, map[string]any{
				"messages":   []map[string]string{{"role": "user", "content": "hi"}},
				"server_ids": []string{"srv-a", "srv-b"},
			})
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d; body = %s", rec.Code, rec.Body.String())
			}
			if got := len(upA.toolCallAuths()); got != tc.wantACalls {
				t.Errorf("srv-a tool calls = %d, want %d", got, tc.wantACalls)
			}
			if got := len(upB.toolCallAuths()); got != 1 {
				t.Errorf("srv-b has no policy: tool calls = %d, want 1", got)
			}
		})
	}
}

// A tool hidden by policy is refused and audited in the multi-server chat too.
func TestWebChatMulti_HiddenToolIsAudited(t *testing.T) {
	up, srv := newRecordingMCP(t)
	_, srvB := newRecordingMCP(t)
	h := newCredHandler(t, policyServer(srv.URL),
		&models.MCPServer{ID: "srv-b", Name: "srv-b", Transport: "http", URL: srvB.URL, AuthType: models.MCPAuthNone, AllowedUsers: []string{"*"}})
	sink := &auditCollector{}
	h.SetAudit(sink, nil)
	provider := &namedToolProvider{name: "srv-a__whoami"}
	h.orchestrator.SetProviderFactory(func(*models.LLMModel) (llm.Provider, error) { return provider, nil })
	waitConnected(t, h, "srv-a")
	waitConnected(t, h, "srv-b")

	rec := credRequest(h, h.ChatMulti, "alice@x.com", map[string]any{
		"messages":   []map[string]string{{"role": "user", "content": "hi"}},
		"server_ids": []string{"srv-a", "srv-b"},
	})
	if rec.Code != http.StatusOK || strings.Join(provider.offered, ",") != "srv-b__whoami" || len(up.toolCallAuths()) != 0 {
		t.Fatalf("status = %d, offered = %v, upstream calls = %d", rec.Code, provider.offered, len(up.toolCallAuths()))
	}
	denied := waitDenied(t, sink, 1)
	if len(denied) != 1 || denied[0].Prompt != "whoami" || denied[0].ResourceID != "srv-a" || denied[0].ErrorType != models.AuditErrorToolPolicy {
		t.Fatalf("denied audit events = %+v", denied)
	}
}
