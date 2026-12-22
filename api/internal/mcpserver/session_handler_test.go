package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"github.com/dfradehubs/agentgram-api/internal/agents"
	"github.com/dfradehubs/agentgram-api/internal/auth"
	"github.com/dfradehubs/agentgram-api/internal/mcp"
	"github.com/dfradehubs/agentgram-api/internal/middleware"
	"github.com/dfradehubs/agentgram-api/internal/models"
	"github.com/dfradehubs/agentgram-api/internal/repository"
)

// newPod builds an MCP facade handler as one API replica would, sharing Redis
// (and optionally an MCP registry) with the other replicas of a test.
func newPod(t *testing.T, mr *miniredis.Miniredis, mcpRegistry *mcp.Registry) *Handler {
	t.Helper()
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	srv := NewServer(agents.NewRegistry(), mcpRegistry, nil, nil, nil, zap.NewNop())
	srv.sessions = NewSessionStore(rdb, zap.NewNop())
	return &Handler{
		server:      srv,
		mcpRegistry: mcpRegistry,
		userHeaders: mcp.NewUserHeaderResolver(nil, nil, zap.NewNop()),
		logger:      zap.NewNop(),
	}
}

func mcpRequest(method, body, email, sessionID string) *http.Request {
	req := httptest.NewRequest(method, "/mcp", strings.NewReader(body))
	if sessionID != "" {
		req.Header.Set("Mcp-Session-Id", sessionID)
	}
	ctx := context.WithValue(req.Context(), middleware.UserContextKey, &auth.Claims{Email: email})
	ctx = context.WithValue(ctx, middleware.AuthHeaderContextKey, "Bearer user-jwt")
	return req.WithContext(ctx)
}

const (
	initializeBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`
	toolsListBody  = `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`
)

func initialize(t *testing.T, h *Handler, email string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	h.HandleMCP(rec, mcpRequest(http.MethodPost, initializeBody, email, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("initialize status = %d", rec.Code)
	}
	id := rec.Header().Get("Mcp-Session-Id")
	if id == "" {
		t.Fatal("initialize must return an Mcp-Session-Id")
	}
	return id
}

// Regression: after a rollout the client's session lived only in the dead pod,
// so the user had to reconnect the MCP server by hand.
func TestSessionSurvivesPodRotation(t *testing.T) {
	mr := miniredis.RunT(t)
	podA, podB := newPod(t, mr, nil), newPod(t, mr, nil)

	id := initialize(t, podA, "u@example.com")

	rec := httptest.NewRecorder()
	podB.HandleMCP(rec, mcpRequest(http.MethodPost, toolsListBody, "u@example.com", id))
	if rec.Code != http.StatusOK {
		t.Fatalf("another replica must accept the session, got %d: %s", rec.Code, rec.Body)
	}
}

func TestSessionRejection(t *testing.T) {
	mr := miniredis.RunT(t)
	h := newPod(t, mr, nil)
	owned := initialize(t, h, "owner@example.com")

	tests := []struct {
		name      string
		email     string
		sessionID string
		want      int
	}{
		// The spec's 404 makes the client open a new session by itself.
		{"unknown session", "owner@example.com", "expired-or-unknown", http.StatusNotFound},
		{"another user's session", "intruder@example.com", owned, http.StatusNotFound},
		{"own session", "owner@example.com", owned, http.StatusOK},
		{"no session header", "owner@example.com", "", http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.HandleMCP(rec, mcpRequest(http.MethodPost, toolsListBody, tt.email, tt.sessionID))
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.want, rec.Body)
			}
		})
	}
}

func TestInitializeDoesNotAdvertiseListChanged(t *testing.T) {
	h := newPod(t, miniredis.RunT(t), nil)
	rec := httptest.NewRecorder()
	h.HandleMCP(rec, mcpRequest(http.MethodPost, initializeBody, "u@example.com", ""))

	var resp struct {
		Result struct {
			Capabilities struct {
				Tools struct {
					ListChanged bool `json:"listChanged"`
				} `json:"tools"`
			} `json:"capabilities"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Result.Capabilities.Tools.ListChanged {
		t.Fatal("listChanged must be false: the server never sends list_changed")
	}
}

// The GET stream carried nothing and was cut on every rollout.
func TestGetStreamIsNotOffered(t *testing.T) {
	h := newPod(t, miniredis.RunT(t), nil)
	rec := httptest.NewRecorder()
	h.HandleGet(rec, mcpRequest(http.MethodGet, "", "u@example.com", ""))

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /mcp status = %d, want 405", rec.Code)
	}
	if allow := rec.Header().Get("Allow"); !strings.Contains(allow, http.MethodPost) {
		t.Fatalf("Allow = %q, want it to list POST", allow)
	}
}

func TestDeleteEndsSession(t *testing.T) {
	mr := miniredis.RunT(t)
	h := newPod(t, mr, nil)
	id := initialize(t, h, "u@example.com")

	rec := httptest.NewRecorder()
	h.HandleSessionTerminate(rec, mcpRequest(http.MethodDelete, "", "u@example.com", id))
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE status = %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.HandleMCP(rec, mcpRequest(http.MethodPost, toolsListBody, "u@example.com", id))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("a terminated session must be unknown, got %d", rec.Code)
	}
}

// mcpRepoStub serves a fixed list of MCP servers to the registry.
type mcpRepoStub struct {
	repository.MCPServerRepository
	servers []*models.MCPServer
}

func (r *mcpRepoStub) List(context.Context) ([]*models.MCPServer, error) { return r.servers, nil }

// newAuthenticatedMCP is an upstream MCP server that only answers callers
// presenting the user's JWT, like a forward_auth server.
func newAuthenticatedMCP(t *testing.T, tool string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer user-jwt" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{},
				"serverInfo": map[string]any{"name": "upstream", "version": "1"}}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{{"name": tool, "inputSchema": map[string]any{"type": "object"}}}}
		default:
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Regression: a fresh replica had not handshaken the per-user MCP servers yet,
// so its tools/list left them out until some tools/call warmed it up, and the
// catalog depended on which pod answered.
func TestToolsListIncludesPerUserServersOnFreshPod(t *testing.T) {
	upstream := newAuthenticatedMCP(t, "list_pods")
	repo := &mcpRepoStub{servers: []*models.MCPServer{{
		ID: "kube", Name: "kube", Transport: "http", URL: upstream.URL,
		AuthType: models.MCPAuthForward, ForwardAuth: true, AllowedUsers: []string{"*"},
	}}}
	registry := mcp.NewDBRegistry(repo, func() time.Duration { return 5 * time.Second }, zap.NewNop())
	if err := registry.LoadFromDB(context.Background()); err != nil {
		t.Fatalf("load registry: %v", err)
	}
	h := newPod(t, miniredis.RunT(t), registry)

	rec := httptest.NewRecorder()
	h.HandleMCP(rec, mcpRequest(http.MethodPost, toolsListBody, "u@example.com", ""))

	if !strings.Contains(rec.Body.String(), `"mcp_kube__list_pods"`) {
		t.Fatalf("tools/list on a fresh pod must include the per-user server's tools, got %s", rec.Body)
	}
}
