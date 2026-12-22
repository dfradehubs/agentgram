package mcpserver

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

func newTestSessionStore(t *testing.T) (*SessionStore, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return NewSessionStore(rdb, zap.NewNop()), mr
}

// Regression: sessions lived in each pod's memory, so after a rollout the
// client's Mcp-Session-Id pointed at nothing. Two stores sharing Redis stand in
// for two replicas.
func TestSessionStoreIsSharedAcrossReplicas(t *testing.T) {
	ctx := context.Background()
	podA, mr := newTestSessionStore(t)
	rdbB := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdbB.Close() })
	podB := NewSessionStore(rdbB, zap.NewNop())

	id, err := podA.Create(ctx, "user@example.com")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	podA.SetAgentSession(ctx, id, "user@example.com", "kube-agent", "sess-1")

	known, err := podB.Lookup(ctx, id, "user@example.com")
	if err != nil || !known {
		t.Fatalf("replica B should know the session: known=%v err=%v", known, err)
	}
	if sid, ok := podB.GetAgentSession(ctx, id, "user@example.com", "kube-agent"); !ok || sid != "sess-1" {
		t.Fatalf("replica B agent session = %q, %v; want sess-1", sid, ok)
	}
}

func TestSessionStoreLookup(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestSessionStore(t)
	id, err := s.Create(ctx, "owner@example.com")
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	tests := []struct {
		name  string
		id    string
		owner string
		want  bool
	}{
		{"owner", id, "owner@example.com", true},
		{"another user cannot reuse it", id, "intruder@example.com", false},
		{"unknown id", "does-not-exist", "owner@example.com", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := s.Lookup(ctx, tt.id, tt.owner)
			if err != nil {
				t.Fatalf("lookup: %v", err)
			}
			if got != tt.want {
				t.Fatalf("Lookup = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSessionStoreLookupRenewsTTL(t *testing.T) {
	ctx := context.Background()
	s, mr := newTestSessionStore(t)
	id, _ := s.Create(ctx, "u@example.com")

	mr.FastForward(sessionTTL - time.Hour)
	if known, _ := s.Lookup(ctx, id, "u@example.com"); !known {
		t.Fatal("session should still exist before its TTL")
	}
	mr.FastForward(2 * time.Hour)
	if known, _ := s.Lookup(ctx, id, "u@example.com"); !known {
		t.Fatal("an active session must not expire: Lookup renews the TTL")
	}

	mr.FastForward(sessionTTL + time.Second)
	if known, _ := s.Lookup(ctx, id, "u@example.com"); known {
		t.Fatal("an idle session must expire")
	}
}

func TestSessionStoreDeleteOnlyByOwner(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestSessionStore(t)
	id, _ := s.Create(ctx, "owner@example.com")

	if err := s.Delete(ctx, id, "intruder@example.com"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if known, _ := s.Lookup(ctx, id, "owner@example.com"); !known {
		t.Fatal("another user must not be able to delete the session")
	}

	if err := s.Delete(ctx, id, "owner@example.com"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if known, _ := s.Lookup(ctx, id, "owner@example.com"); known {
		t.Fatal("the owner's DELETE must end the session")
	}
}

func TestSessionStoreSetAgentSessionIgnoresUnknownSession(t *testing.T) {
	ctx := context.Background()
	s, mr := newTestSessionStore(t)

	s.SetAgentSession(ctx, "ghost", "u@example.com", "kube-agent", "sess-1")

	if mr.Exists(sessionKeyPrefix + "ghost") {
		t.Fatal("SetAgentSession must not resurrect a session without an owner")
	}
}

// Regression: the agent mapping was read and written on the session ID alone, so
// a request let through by the Redis fail-open in sessionKnown could overwrite
// or read another user's mapping.
func TestSessionStoreAgentSessionOnlyForOwner(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestSessionStore(t)
	id, _ := s.Create(ctx, "owner@example.com")
	s.SetAgentSession(ctx, id, "owner@example.com", "kube-agent", "owner-sess")

	s.SetAgentSession(ctx, id, "intruder@example.com", "kube-agent", "intruder-sess")
	if sid, ok := s.GetAgentSession(ctx, id, "owner@example.com", "kube-agent"); !ok || sid != "owner-sess" {
		t.Fatalf("owner's mapping = %q, %v; another user must not overwrite it", sid, ok)
	}
	if sid, ok := s.GetAgentSession(ctx, id, "intruder@example.com", "kube-agent"); ok {
		t.Fatalf("another user read the owner's mapping: %q", sid)
	}
}

func TestNilSessionStoreIsStateless(t *testing.T) {
	ctx := context.Background()
	var s *SessionStore

	id, err := s.Create(ctx, "u@example.com")
	if err != nil || id != "" {
		t.Fatalf("nil store Create = %q, %v; want no session", id, err)
	}
	if known, err := s.Lookup(ctx, "x", "u@example.com"); err != nil || !known {
		t.Fatalf("nil store must accept any session id: known=%v err=%v", known, err)
	}
	s.SetAgentSession(ctx, "x", "u@example.com", "a", "b")
	if _, ok := s.GetAgentSession(ctx, "x", "u@example.com", "a"); ok {
		t.Fatal("nil store keeps nothing")
	}
}
