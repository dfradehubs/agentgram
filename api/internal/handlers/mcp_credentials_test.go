package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"

	"github.com/dfradehubs/agentgram-api/internal/audit"
	"github.com/dfradehubs/agentgram-api/internal/auth"
	"github.com/dfradehubs/agentgram-api/internal/llm"
	"github.com/dfradehubs/agentgram-api/internal/mcp"
	"github.com/dfradehubs/agentgram-api/internal/middleware"
	"github.com/dfradehubs/agentgram-api/internal/models"
	"github.com/dfradehubs/agentgram-api/internal/repository"
)

// recordingMCP is an upstream MCP server that records the Authorization
// header of every request it receives.
type recordingMCP struct {
	mu    sync.Mutex
	auths []string // one entry per request, all methods
	calls []string // Authorization seen on tools/call only
}

func newRecordingMCP(t *testing.T) (*recordingMCP, *httptest.Server) {
	t.Helper()
	rec := &recordingMCP{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		rec.mu.Lock()
		rec.auths = append(rec.auths, r.Header.Get("Authorization"))
		if req.Method == "tools/call" {
			rec.calls = append(rec.calls, r.Header.Get("Authorization"))
		}
		rec.mu.Unlock()

		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{},
				"serverInfo": map[string]any{"name": "fake", "version": "1"}}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{{"name": "whoami", "inputSchema": map[string]any{"type": "object"}}}}
		case "tools/call":
			result = map[string]any{"content": []map[string]any{{"type": "text", "text": "ok"}}}
		default:
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(srv.Close)
	return rec, srv
}

func (r *recordingMCP) requestCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.auths)
}

func (r *recordingMCP) toolCallAuths() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.calls...)
}

type credMCPRepo struct {
	repository.MCPServerRepository
	servers []*models.MCPServer
}

func (f *credMCPRepo) List(context.Context) ([]*models.MCPServer, error) { return f.servers, nil }

type credLLMRepo struct{ repository.LLMModelRepository }

func (credLLMRepo) Get(context.Context, string) (*models.LLMModel, error) {
	return nil, context.Canceled
}
func (credLLMRepo) ListByRole(context.Context, string) ([]*models.LLMModel, error) {
	return []*models.LLMModel{{ID: "m", Provider: "openai", Model: "fake", Enabled: true, ProviderEnabled: true}}, nil
}

// callEveryToolProvider asks for every tool once, then answers with text.
type callEveryToolProvider struct{ round int }

func (p *callEveryToolProvider) GenerateContent(_ context.Context, req *llm.Request) (*llm.Response, error) {
	p.round++
	if p.round > 1 {
		return &llm.Response{Text: "done"}, nil
	}
	var calls []llm.ToolCall
	for i, tool := range req.Tools {
		calls = append(calls, llm.ToolCall{ID: "c" + string(rune('0'+i)), Name: tool.Name, Arguments: map[string]interface{}{}})
	}
	return &llm.Response{ToolCalls: calls}, nil
}

func bearerPerUserServer(id, url, email, key string) *models.MCPServer {
	return &models.MCPServer{
		ID: id, Name: id, Transport: "http", URL: url, AuthType: models.MCPAuthBearer,
		AllowedUsers: []string{"*"},
		APIKeyRules:  []models.MCPAPIKeyRule{{SubjectType: "user", Subject: email, APIKey: key}},
	}
}

func newCredHandler(t *testing.T, servers ...*models.MCPServer) *MCPHandler {
	t.Helper()
	reg := mcp.NewDBRegistry(&credMCPRepo{servers: servers}, func() time.Duration { return 5 * time.Second }, zap.NewNop())
	if err := reg.LoadFromDB(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reg.Stop)
	h := NewMCPHandler(credLLMRepo{}, reg, newFakeSessionStore(), nil, audit.New(zap.NewNop()), zap.NewNop(), nil, nil, nil)
	h.orchestrator.SetProviderFactory(func(*models.LLMModel) (llm.Provider, error) {
		return &callEveryToolProvider{}, nil
	})
	return h
}

func credRequest(h *MCPHandler, handler http.HandlerFunc, email string, body any) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(raw))
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserContextKey, &auth.Claims{Email: email}))
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

func waitConnected(t *testing.T, h *MCPHandler, id string) {
	t.Helper()
	info, err := h.registry.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if s, _ := info.GetStatus(); s == "connected" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("server %s never connected", id)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestChatMulti_SendsEachServerItsOwnCredential(t *testing.T) {
	recA, srvA := newRecordingMCP(t)
	recB, srvB := newRecordingMCP(t)
	recC, srvC := newRecordingMCP(t)
	serverC := &models.MCPServer{
		ID: "srv-c", Name: "srv-c", Transport: "http", URL: srvC.URL, AuthType: models.MCPAuthNone,
		AllowedUsers: []string{"*"}, Headers: map[string]string{"Authorization": "static-C"},
	}
	h := newCredHandler(t,
		bearerPerUserServer("srv-a", srvA.URL, "alice@x.com", "token-A"),
		bearerPerUserServer("srv-b", srvB.URL, "alice@x.com", "token-B"),
		serverC,
	)
	waitConnected(t, h, "srv-c")

	rec := credRequest(h, h.ChatMulti, "alice@x.com", map[string]any{
		"messages":   []map[string]string{{"role": "user", "content": "hi"}},
		"server_ids": []string{"srv-a", "srv-b", "srv-c"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	assertCalls := func(name string, up *recordingMCP, want string) {
		t.Helper()
		got := up.toolCallAuths()
		if len(got) != 1 || got[0] != want {
			t.Errorf("%s tool-call Authorization = %q, want exactly [%q]", name, got, want)
		}
	}
	assertCalls("A", recA, "Bearer token-A")
	assertCalls("B", recB, "Bearer token-B")
	assertCalls("C (static)", recC, "static-C")
}

func TestChatMulti_UserWithoutCredentialGets403AndUpstreamUntouched(t *testing.T) {
	recA, srvA := newRecordingMCP(t)
	recB, srvB := newRecordingMCP(t)
	h := newCredHandler(t,
		bearerPerUserServer("srv-a", srvA.URL, "alice@x.com", "token-A"),
		bearerPerUserServer("srv-b", srvB.URL, "bob@x.com", "token-B"),
	)

	rec := credRequest(h, h.ChatMulti, "alice@x.com", map[string]any{
		"messages":   []map[string]string{{"role": "user", "content": "hi"}},
		"server_ids": []string{"srv-a", "srv-b"},
	})

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "no credential for this MCP server") {
		t.Errorf("body = %s, want credential error", rec.Body.String())
	}
	if n := recB.requestCount(); n != 0 {
		t.Errorf("srv-b received %d requests, want 0", n)
	}
	if n := recA.requestCount(); n != 0 && len(recA.toolCallAuths()) != 0 {
		t.Errorf("srv-a received tool calls, want none")
	}
}

func TestChat_UserWithoutCredentialGets403AndUpstreamUntouched(t *testing.T) {
	rec1, srv := newRecordingMCP(t)
	h := newCredHandler(t, bearerPerUserServer("srv-a", srv.URL, "bob@x.com", "token-B"))

	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"messages":[{"role":"user","content":"hi"}]}`))
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserContextKey, &auth.Claims{Email: "alice@x.com"}))
	req = withURLParam(req, "id", "srv-a")
	rec := httptest.NewRecorder()
	h.Chat(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body = %s", rec.Code, rec.Body.String())
	}
	if n := rec1.requestCount(); n != 0 {
		t.Errorf("upstream received %d requests, want 0", n)
	}
}

func TestChat_UserWithCredentialStillWorks(t *testing.T) {
	up, srv := newRecordingMCP(t)
	h := newCredHandler(t, bearerPerUserServer("srv-a", srv.URL, "alice@x.com", "token-A"))

	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"messages":[{"role":"user","content":"hi"}]}`))
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserContextKey, &auth.Claims{Email: "alice@x.com"}))
	req = withURLParam(req, "id", "srv-a")
	rec := httptest.NewRecorder()
	h.Chat(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body = %s", rec.Code, rec.Body.String())
	}
	if got := up.toolCallAuths(); len(got) != 1 || got[0] != "Bearer token-A" {
		t.Errorf("tool-call Authorization = %q, want [Bearer token-A]", got)
	}
}

func withURLParam(r *http.Request, key, value string) *http.Request {
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add(key, value)
	return r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
}
