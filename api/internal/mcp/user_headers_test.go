package mcp

import (
	"context"
	"testing"

	"go.uber.org/zap"

	"github.com/dfradehubs/agentgram-api/internal/middleware"
	"github.com/dfradehubs/agentgram-api/internal/models"
)

func TestUserHeaderResolver(t *testing.T) {
	withAuth := context.WithValue(context.Background(), middleware.AuthHeaderContextKey, "Bearer user-jwt")
	perUserBearer := MCPServerConfig{
		AuthType:       models.MCPAuthBearer,
		AuthHeaderName: "X-API-Key",
		APIKeyRules:    []models.MCPAPIKeyRule{{SubjectType: "user", Subject: "u@x.com", APIKey: "user-key"}},
	}

	tests := []struct {
		name       string
		cfg        MCPServerConfig
		ctx        context.Context
		email      string
		wantHeader string
		wantValue  string
	}{
		{"forward_auth forwards the caller's JWT", MCPServerConfig{ForwardAuth: true}, withAuth, "u@x.com", "Authorization", "Bearer user-jwt"},
		{"forward_auth without a JWT has no credential", MCPServerConfig{ForwardAuth: true}, context.Background(), "u@x.com", "", ""},
		// Regression: the MCP facade never resolved per-user bearer keys, so those
		// servers stayed out of its tools/list and their calls went without a key.
		{"per-user bearer sends the caller's key", perUserBearer, context.Background(), "u@x.com", "X-API-Key", "user-key"},
		{"per-user bearer without a matching rule has no credential", perUserBearer, context.Background(), "other@x.com", "", ""},
		{"shared server needs no per-user credential", MCPServerConfig{AuthType: models.MCPAuthBearer, BearerToken: "shared"}, withAuth, "u@x.com", "", ""},
	}

	resolver := NewUserHeaderResolver(nil, nil, zap.NewNop())
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			headers, consent := resolver.Resolve(tt.ctx, &ServerInfo{Config: tt.cfg}, tt.email, nil)
			if consent {
				t.Fatal("no OAuth2 server here: consent must not be required")
			}
			if tt.wantHeader == "" {
				if headers != nil {
					t.Fatalf("want no headers, got %v", headers)
				}
				return
			}
			if got := headers[tt.wantHeader]; got != tt.wantValue {
				t.Fatalf("%s = %q, want %q (headers %v)", tt.wantHeader, got, tt.wantValue, headers)
			}
		})
	}
}

func TestIsPerUser(t *testing.T) {
	tests := []struct {
		name string
		cfg  MCPServerConfig
		want bool
	}{
		{"forward_auth", MCPServerConfig{ForwardAuth: true}, true},
		{"oauth2", MCPServerConfig{AuthType: models.MCPAuthOAuth2}, true},
		{"per-user bearer", MCPServerConfig{AuthType: models.MCPAuthBearer, APIKeyRules: []models.MCPAPIKeyRule{{SubjectType: "user", Subject: "a", APIKey: "k"}}}, true},
		{"shared bearer", MCPServerConfig{AuthType: models.MCPAuthBearer, BearerToken: "k"}, false},
		{"no auth", MCPServerConfig{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.cfg.IsPerUser(); got != tt.want {
				t.Fatalf("IsPerUser = %v, want %v", got, tt.want)
			}
		})
	}
}
