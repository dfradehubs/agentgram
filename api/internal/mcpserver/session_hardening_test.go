package mcpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/dfradehubs/agentgram-api/internal/mcp"
	"github.com/dfradehubs/agentgram-api/internal/models"
)

func TestSessionIDValidationWithRedisDown(t *testing.T) {
	mr := miniredis.RunT(t)
	h := newPod(t, mr, nil)
	mr.Close() // Redis unreachable from here on

	tests := []struct {
		name      string
		sessionID string
		want      int
	}{
		// A malformed ID can't be a session this server issued, so it is refused
		// without asking Redis and never reaches logs or traces.
		{"malformed id", "not-a-uuid\x00" + string(make([]byte, 512)), http.StatusNotFound},
		// A well-formed ID is let through: the session only carries continuity,
		// and a 404 would send the client into an initialize loop.
		{"well-formed id fails open", uuid.NewString(), http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.HandleMCP(rec, mcpRequest(http.MethodPost, toolsListBody, "u@example.com", tt.sessionID))
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}

func TestInitializeWithRedisDownContinuesWithoutSession(t *testing.T) {
	mr := miniredis.RunT(t)
	h := newPod(t, mr, nil)
	mr.Close()

	rec := httptest.NewRecorder()
	h.HandleMCP(rec, mcpRequest(http.MethodPost, initializeBody, "u@example.com", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("initialize must still succeed, got %d", rec.Code)
	}
	if id := rec.Header().Get("Mcp-Session-Id"); id != "" {
		t.Fatalf("no session can be stored, so none must be issued, got %q", id)
	}
}

func TestInitializeOpensNoSessionWhenInvalid(t *testing.T) {
	tests := []struct {
		name  string
		body  string
		email string
	}{
		{"invalid jsonrpc version", `{"jsonrpc":"1.0","id":1,"method":"initialize","params":{}}`, "u@example.com"},
		// Every email-less caller would share the empty owner.
		{"caller without email", initializeBody, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mr := miniredis.RunT(t)
			h := newPod(t, mr, nil)

			rec := httptest.NewRecorder()
			h.HandleMCP(rec, mcpRequest(http.MethodPost, tt.body, tt.email, ""))

			if id := rec.Header().Get("Mcp-Session-Id"); id != "" {
				t.Fatalf("no session must be issued, got %q", id)
			}
			if keys := mr.Keys(); len(keys) != 0 {
				t.Fatalf("no session must be stored, got %v", keys)
			}
		})
	}
}

// Repeated tools/list calls against a hanging backend must not pile up
// handshakes: one is in flight per server and replica, and its failure is
// followed by one retry at most, not one per waiting call.
func TestToolsListStartsOneHandshakePerServer(t *testing.T) {
	var handshakes atomic.Int32
	hanging := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handshakes.Add(1)
		time.Sleep(800 * time.Millisecond)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(hanging.Close)

	repo := &mcpRepoStub{servers: []*models.MCPServer{{
		ID: "slow", Name: "slow", Transport: "http", URL: hanging.URL,
		AuthType: models.MCPAuthForward, ForwardAuth: true, AllowedUsers: []string{"*"},
	}}}
	registry := mcp.NewDBRegistry(repo, func() time.Duration { return 5 * time.Second }, zap.NewNop())
	if err := registry.LoadFromDB(context.Background()); err != nil {
		t.Fatalf("load registry: %v", err)
	}
	h := newPod(t, miniredis.RunT(t), registry)
	h.warmTimeout = 20 * time.Millisecond

	// All five arrive while the first handshake is in flight. Handshakes run one
	// at a time, so each queued one would follow as soon as the previous failed.
	for i := 0; i < 5; i++ {
		h.HandleMCP(httptest.NewRecorder(), mcpRequest(http.MethodPost, toolsListBody, "u@example.com", ""))
	}
	// The first fails at 800ms and one waiter retries; it fails at 1600ms, when a
	// queued third one would start.
	time.Sleep(2600 * time.Millisecond)

	if got := handshakes.Load(); got != 2 {
		t.Fatalf("upstream handshakes = %d, want 2: the original and one retry, not one per waiting call", got)
	}
}

// A per-user backend that hangs must not hold every tools/list for the length
// of its handshake timeout.
func TestToolsListIsBoundedWhenBackendHangs(t *testing.T) {
	hanging := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(1500 * time.Millisecond)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(hanging.Close)

	repo := &mcpRepoStub{servers: []*models.MCPServer{{
		ID: "slow", Name: "slow", Transport: "http", URL: hanging.URL,
		AuthType: models.MCPAuthForward, ForwardAuth: true, AllowedUsers: []string{"*"},
	}}}
	registry := mcp.NewDBRegistry(repo, func() time.Duration { return 5 * time.Second }, zap.NewNop())
	if err := registry.LoadFromDB(context.Background()); err != nil {
		t.Fatalf("load registry: %v", err)
	}
	h := newPod(t, miniredis.RunT(t), registry)
	h.warmTimeout = 100 * time.Millisecond

	start := time.Now()
	rec := httptest.NewRecorder()
	h.HandleMCP(rec, mcpRequest(http.MethodPost, toolsListBody, "u@example.com", ""))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("tools/list waited %s for a hanging backend; want it bounded by the warm-up timeout", elapsed)
	}
}
