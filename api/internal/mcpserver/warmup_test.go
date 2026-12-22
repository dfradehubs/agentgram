package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"go.uber.org/zap"

	"github.com/dfradehubs/agentgram-api/internal/mcp"
	"github.com/dfradehubs/agentgram-api/internal/models"
)

// scriptedMCP is an upstream MCP server whose behaviour each test tunes.
type scriptedMCP struct {
	url string
	// slow names the method that takes slowFor to answer.
	slow    string
	slowFor time.Duration
	// failLists is how many tools/list calls answer 500 before one succeeds.
	failLists atomic.Int32
	// toolCalls counts every tools/call that reaches the server, authorized or not.
	toolCalls atomic.Int32
	// acceptAuth, when set, is the only Authorization value the server accepts.
	acceptAuth string
}

func newScriptedMCP(t *testing.T, configure func(*scriptedMCP)) *scriptedMCP {
	t.Helper()
	s := &scriptedMCP{}
	if configure != nil {
		configure(s)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Method == "tools/call" {
			s.toolCalls.Add(1)
		}
		if req.Method == s.slow {
			time.Sleep(s.slowFor)
		}
		if s.acceptAuth != "" && r.Header.Get("Authorization") != s.acceptAuth {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{},
				"serverInfo": map[string]any{"name": "upstream", "version": "1"}}
		case "tools/list":
			if s.failLists.Add(-1) >= 0 {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			result = map[string]any{"tools": []map[string]any{{"name": "list_pods", "inputSchema": map[string]any{"type": "object"}}}}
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
	s.url = srv.URL
	return s
}

func newPodWithServer(t *testing.T, server *models.MCPServer) *Handler {
	t.Helper()
	registry := mcp.NewDBRegistry(&mcpRepoStub{servers: []*models.MCPServer{server}},
		func() time.Duration { return 5 * time.Second }, zap.NewNop())
	if err := registry.LoadFromDB(context.Background()); err != nil {
		t.Fatalf("load registry: %v", err)
	}
	return newPod(t, miniredis.RunT(t), registry)
}

func forwardAuthServer(url string) *models.MCPServer {
	return &models.MCPServer{
		ID: "kube", Name: "kube", Transport: "http", URL: url,
		AuthType: models.MCPAuthForward, ForwardAuth: true, AllowedUsers: []string{"*"},
	}
}

func listTools(h *Handler, email string) string {
	rec := httptest.NewRecorder()
	h.HandleMCP(rec, mcpRequest(http.MethodPost, toolsListBody, email, ""))
	return rec.Body.String()
}

// Regression: a tools/list that arrived while another caller's handshake was in
// flight skipped the warm-up and listed without the server, both while the
// initialize was pending and once it had returned but the tool listing hadn't.
func TestConcurrentToolsListWaitsForInFlightHandshake(t *testing.T) {
	for _, slow := range []string{"initialize", "tools/list"} {
		t.Run(slow, func(t *testing.T) {
			upstream := newScriptedMCP(t, func(s *scriptedMCP) {
				s.slow, s.slowFor = slow, 300*time.Millisecond
			})
			h := newPodWithServer(t, forwardAuthServer(upstream.url))

			var wg sync.WaitGroup
			bodies := make([]string, 2)
			for i, email := range []string{"a@example.com", "b@example.com"} {
				wg.Add(1)
				go func(i int, email string) {
					defer wg.Done()
					bodies[i] = listTools(h, email)
				}(i, email)
				time.Sleep(50 * time.Millisecond) // the second arrives mid-handshake
			}
			wg.Wait()

			for i, body := range bodies {
				if !strings.Contains(body, `"mcp_kube__list_pods"`) {
					t.Fatalf("caller %d listed without the per-user server: %s", i, body)
				}
			}
		})
	}
}

// Regression: when the handshake succeeded but the tool listing failed, the
// client stayed initialized, so the warm-up never retried and the server was
// missing from that replica's catalog until a reconnect or a restart.
func TestToolsListRetriesListingAfterFailedList(t *testing.T) {
	upstream := newScriptedMCP(t, func(s *scriptedMCP) { s.failLists.Store(1) })
	h := newPodWithServer(t, forwardAuthServer(upstream.url))

	if body := listTools(h, "a@example.com"); strings.Contains(body, `"mcp_kube__list_pods"`) {
		t.Fatalf("the first listing fails upstream, so the tools can't be listed yet: %s", body)
	}
	if body := listTools(h, "a@example.com"); !strings.Contains(body, `"mcp_kube__list_pods"`) {
		t.Fatalf("the next tools/list must retry the listing, got %s", body)
	}
}

// Regression: a caller with access to a per-user bearer server but no key of
// their own ran their tools/call, without credentials, on the client another
// user had initialized.
func TestToolCallWithoutOwnCredentialIsRejected(t *testing.T) {
	upstream := newScriptedMCP(t, func(s *scriptedMCP) { s.acceptAuth = "Bearer key-a" })
	h := newPodWithServer(t, &models.MCPServer{
		ID: "kube", Name: "kube", Transport: "http", URL: upstream.url,
		AuthType: models.MCPAuthBearer, AllowedUsers: []string{"*"},
		APIKeyRules: []models.MCPAPIKeyRule{{SubjectType: "user", Subject: "a@example.com", APIKey: "key-a"}},
	})
	if body := listTools(h, "a@example.com"); !strings.Contains(body, `"mcp_kube__list_pods"`) {
		t.Fatalf("user A's tools/list must initialize the server, got %s", body)
	}

	rec := httptest.NewRecorder()
	call := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"mcp_kube__list_pods","arguments":{}}}`
	h.HandleMCP(rec, mcpRequest(http.MethodPost, call, "b@example.com", ""))

	if got := upstream.toolCalls.Load(); got != 0 {
		t.Fatalf("upstream received %d tools/call from a user without a credential, want 0", got)
	}
	if !strings.Contains(rec.Body.String(), `"isError":true`) {
		t.Fatalf("the call must fail with a tool error, got %s", rec.Body)
	}
}

// Regression: a tools/list that waited on another user's handshake returned when
// it ended, even if it failed for that user's credentials, so the caller listed
// without a server their own credentials could have reached.
func TestWaiterRetriesWithOwnCredentialAfterFailedHandshake(t *testing.T) {
	upstream := newScriptedMCP(t, func(s *scriptedMCP) {
		s.acceptAuth = "Bearer key-b"
		s.slow, s.slowFor = "initialize", 300*time.Millisecond
	})
	h := newPodWithServer(t, &models.MCPServer{
		ID: "kube", Name: "kube", Transport: "http", URL: upstream.url,
		AuthType: models.MCPAuthBearer, AllowedUsers: []string{"*"},
		APIKeyRules: []models.MCPAPIKeyRule{
			{SubjectType: "user", Subject: "a@example.com", APIKey: "key-a-revoked"},
			{SubjectType: "user", Subject: "b@example.com", APIKey: "key-b"},
		},
	})

	go listTools(h, "a@example.com")
	time.Sleep(50 * time.Millisecond) // B arrives while A's handshake is in flight

	if body := listTools(h, "b@example.com"); !strings.Contains(body, `"mcp_kube__list_pods"`) {
		t.Fatalf("B must list the server with its own credential after A's handshake failed, got %s", body)
	}
}
