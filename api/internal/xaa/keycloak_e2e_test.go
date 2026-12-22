package xaa

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/lestrrat-go/jwx/v2/jwt"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"github.com/dfradehubs/agentgram-api/internal/config"
)

// TestE2E_KeycloakExchange runs agentgram's half of XAA against a real Keycloak
// configured for XAA (see the "Claude Enterprise-Managed Authorization" section
// of docs/MCP.md): point XAA_E2E_KEYCLOAK, XAA_E2E_SECRET and XAA_E2E_KEY at it.
// Skipped otherwise.
func TestE2E_KeycloakExchange(t *testing.T) {
	base := os.Getenv("XAA_E2E_KEYCLOAK")
	if base == "" {
		t.Skip("XAA_E2E_KEYCLOAK not set")
	}

	cfg := &config.Config{}
	cfg.Server.Host = "agentgram.example.com"
	cfg.MCPServer.Issuer = base + "/realms/mcp-servers"
	cfg.MCPServer.XAA = config.XAAConfig{
		Issuer:              "https://identity.anthropic.com/issuers/e2e",
		AllowedEmailDomains: []string{"example.com"},
		KeycloakURL:         base,
		ClientID:            "agentgram-xaa",
		ClientSecret:        os.Getenv("XAA_E2E_SECRET"),
		SigningKey:          os.Getenv("XAA_E2E_KEY"),
	}
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer rdb.Close()

	h, err := newHandler(cfg, rdb, http.DefaultClient, &http.Client{Timeout: keycloakTimeout}, zap.NewNop())
	if err != nil {
		t.Fatalf("newHandler: %v", err)
	}
	ctx := context.Background()

	userID, err := h.keycloak.userIDByEmail(ctx, "alice@example.com")
	if err != nil {
		t.Fatalf("user lookup: %v", err)
	}
	for i := 0; i < 2; i++ { // the second link answers 409 and must still succeed
		if err := h.keycloak.link(ctx, userID, "alice@example.com"); err != nil {
			t.Fatalf("link #%d: %v", i+1, err)
		}
	}

	assertion, err := h.sign(userID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	tok, err := h.keycloak.exchange(ctx, assertion)
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}

	access, err := jwt.ParseInsecure([]byte(tok.AccessToken))
	if err != nil {
		t.Fatalf("access token: %v", err)
	}
	if got := stringClaim(access, "email"); got != "alice@example.com" {
		t.Errorf("email = %q", got)
	}
	if got := stringClaim(access, "azp"); got != "agentgram-xaa" {
		t.Errorf("azp = %q", got)
	}
	if !containsAudience(access, "https://agentgram.example.com") {
		t.Errorf("aud = %v, want agentgram's audience (scope mcp:agentgram)", access.Audience())
	}
	groups, _ := access.Get("groups")
	if !strings.Contains(strings.Join(toStrings(groups), ","), "/google-workspace") {
		t.Errorf("groups = %v", groups)
	}
	t.Logf("token: expires_in=%d scope=%q aud=%v", tok.ExpiresIn, tok.Scope, access.Audience())

	var kcErr *keycloakError
	if _, err := h.keycloak.exchange(ctx, assertion); !errors.As(err, &kcErr) {
		t.Errorf("replayed assertion: err = %v, want Keycloak to refuse it", err)
	}
	notLinked, _ := h.sign("00000000-0000-0000-0000-000000000000", time.Now())
	if _, err := h.keycloak.exchange(ctx, notLinked); !errors.As(err, &kcErr) {
		t.Errorf("unlinked subject: err = %v, want Keycloak to refuse it", err)
	}
	if _, err := h.keycloak.userIDByEmail(ctx, "nobody@example.com"); !errors.Is(err, errUnknownUser) {
		t.Errorf("unknown email: err = %v", err)
	}
}

func toStrings(v interface{}) []string {
	list, _ := v.([]interface{})
	out := make([]string, 0, len(list))
	for _, x := range list {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
