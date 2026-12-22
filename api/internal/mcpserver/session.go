package mcpserver

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

const (
	sessionKeyPrefix = "mcp:session:"
	// sessionTTL is an idle timeout: every request that carries the session renews it.
	sessionTTL       = 7 * 24 * time.Hour
	ownerField       = "owner"
	agentFieldPrefix = "agent:"
)

// The scripts check and write in one step, so a session that expires between
// the two is never renewed or resurrected without an owner, and only its owner
// can renew or end it.
var (
	renewIfOwnerScript = redis.NewScript(`
if redis.call('HGET', KEYS[1], 'owner') == ARGV[1] then
  redis.call('EXPIRE', KEYS[1], ARGV[2])
  return 1
end
return 0`)
	setIfOwnerScript = redis.NewScript(`
if redis.call('HGET', KEYS[1], 'owner') == ARGV[1] then
  redis.call('HSET', KEYS[1], ARGV[2], ARGV[3])
  return 1
end
return 0`)
	deleteIfOwnerScript = redis.NewScript(`
if redis.call('HGET', KEYS[1], 'owner') == ARGV[1] then
  return redis.call('DEL', KEYS[1])
end
return 0`)
)

// SessionStore keeps MCP sessions in Redis so every replica recognises them and
// a client keeps its Mcp-Session-Id across pod rotations. A session belongs to
// the user who opened it and maps agent IDs to Agentgram session IDs, so calls
// to the same agent continue one conversation.
//
// A nil *SessionStore is a stateless server: it issues no session IDs and
// accepts any it is given.
type SessionStore struct {
	rdb    *redis.Client
	logger *zap.Logger
}

// NewSessionStore creates a Redis-backed MCP session store.
func NewSessionStore(rdb *redis.Client, logger *zap.Logger) *SessionStore {
	return &SessionStore{rdb: rdb, logger: logger}
}

func sessionKey(id string) string { return sessionKeyPrefix + id }

// isSessionID reports whether id has the canonical UUID form Create issues.
// Anything else is client noise and must not reach Redis, logs or traces.
func isSessionID(id string) bool {
	if len(id) != len("00000000-0000-0000-0000-000000000000") {
		return false
	}
	_, err := uuid.Parse(id)
	return err == nil
}

// Create opens a session owned by owner and returns its ID.
func (s *SessionStore) Create(ctx context.Context, owner string) (string, error) {
	if s == nil {
		return "", nil
	}
	id := uuid.New().String()
	key := sessionKey(id)
	_, err := s.rdb.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.HSet(ctx, key, ownerField, owner)
		p.Expire(ctx, key, sessionTTL)
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("create MCP session: %w", err)
	}
	return id, nil
}

// Lookup reports whether the session exists and belongs to owner, renewing its
// TTL when it does. A session of another user is reported as unknown, so its
// existence is not disclosed.
func (s *SessionStore) Lookup(ctx context.Context, id, owner string) (bool, error) {
	if s == nil {
		return true, nil
	}
	renewed, err := renewIfOwnerScript.Run(ctx, s.rdb, []string{sessionKey(id)}, owner, int(sessionTTL.Seconds())).Int()
	if err != nil {
		return false, fmt.Errorf("look up MCP session: %w", err)
	}
	return renewed == 1, nil
}

// Delete ends the session if it belongs to owner.
func (s *SessionStore) Delete(ctx context.Context, id, owner string) error {
	if s == nil {
		return nil
	}
	if err := deleteIfOwnerScript.Run(ctx, s.rdb, []string{sessionKey(id)}, owner).Err(); err != nil {
		return fmt.Errorf("delete MCP session: %w", err)
	}
	return nil
}

// SetAgentSession records, in owner's session, the Agentgram session that
// continues agentID's conversation. Failures only cost continuity, so they are
// logged, not returned.
func (s *SessionStore) SetAgentSession(ctx context.Context, id, owner, agentID, agentgramSessionID string) {
	if s == nil || id == "" {
		return
	}
	err := setIfOwnerScript.Run(ctx, s.rdb, []string{sessionKey(id)}, owner, agentFieldPrefix+agentID, agentgramSessionID).Err()
	if err != nil {
		s.logger.Warn("failed to store MCP agent session",
			zap.String("mcp_session_id", id), zap.String("agent_id", agentID), zap.Error(err))
	}
}

// GetAgentSession returns the Agentgram session recorded for agentID in
// owner's session, if any.
func (s *SessionStore) GetAgentSession(ctx context.Context, id, owner, agentID string) (string, bool) {
	if s == nil || id == "" {
		return "", false
	}
	vals, err := s.rdb.HMGet(ctx, sessionKey(id), ownerField, agentFieldPrefix+agentID).Result()
	if err != nil {
		s.logger.Warn("failed to read MCP agent session",
			zap.String("mcp_session_id", id), zap.String("agent_id", agentID), zap.Error(err))
		return "", false
	}
	if gotOwner, _ := vals[0].(string); gotOwner != owner {
		return "", false
	}
	sid, ok := vals[1].(string)
	return sid, ok
}
