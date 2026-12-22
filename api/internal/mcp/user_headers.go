package mcp

import (
	"context"

	"go.uber.org/zap"

	"github.com/dfradehubs/agentgram-api/internal/identity"
	"github.com/dfradehubs/agentgram-api/internal/middleware"
	"github.com/dfradehubs/agentgram-api/internal/repository"
)

// IsPerUser reports whether the server authenticates each caller separately
// (forward_auth, OAuth2 or per-user bearer keys). Such servers handshake lazily,
// with the first caller's credentials, on each replica.
func (c *MCPServerConfig) IsPerUser() bool {
	return c.ForwardAuth || c.IsOAuth2() || c.IsBearerPerUser()
}

// IsPerUser reports whether the server authenticates each caller separately.
func (s *ServerInfo) IsPerUser() bool {
	cfg := s.config()
	return cfg.IsPerUser()
}

// ID returns the server's ID.
func (s *ServerInfo) ID() string {
	return s.config().ID
}

// UserHeaderResolver builds the credential headers a per-user MCP server needs
// for one caller. It is shared by the web API and the MCP facade so both
// authenticate a server the same way.
type UserHeaderResolver struct {
	oauth2 *OAuth2Manager
	repo   repository.MCPServerRepository
	logger *zap.Logger
}

// NewUserHeaderResolver creates a resolver. oauth2 and repo may be nil, which
// disables OAuth2 servers.
func NewUserHeaderResolver(oauth2 *OAuth2Manager, repo repository.MCPServerRepository, logger *zap.Logger) *UserHeaderResolver {
	return &UserHeaderResolver{oauth2: oauth2, repo: repo, logger: logger}
}

// Resolve returns the caller's credential for the server, with the identity
// headers (X-User-Email / X-User-Groups) merged in so the initialize handshake,
// which runs on a background context, carries them too. It returns nil headers
// when there is no credential, and consentRequired when the user has to
// authorize an OAuth2 server first.
func (u *UserHeaderResolver) Resolve(ctx context.Context, server *ServerInfo, userEmail string, userGroups []string) (headers map[string]string, consentRequired bool) {
	cfg := server.config()
	switch {
	case cfg.ForwardAuth:
		authHeader := middleware.GetAuthHeaderFromContext(ctx)
		if authHeader == "" {
			return nil, false
		}
		return identity.Merge(ctx, map[string]string{"Authorization": authHeader}), false

	case cfg.IsBearerPerUser():
		name, value := ResolveBearerHeader(cfg, userEmail, userGroups)
		if value == "" {
			return nil, false
		}
		return identity.Merge(ctx, map[string]string{name: value}), false

	case cfg.IsOAuth2() && u.oauth2 != nil && u.repo != nil:
		mcpServer, err := u.repo.Get(ctx, cfg.ID)
		if err != nil {
			u.logger.Warn("failed to get MCP server config for OAuth2", zap.String("id", cfg.ID), zap.Error(err))
			return nil, false
		}
		token, err := u.oauth2.GetToken(ctx, mcpServer, userEmail)
		if err != nil {
			u.logger.Warn("MCP OAuth2 token error", zap.String("id", cfg.ID), zap.Error(err))
		}
		if token == nil {
			return nil, true
		}
		return identity.Merge(ctx, map[string]string{"Authorization": "Bearer " + token.AccessToken}), false
	}
	return nil, false
}
