package mcpserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dfradehubs/agentgram-api/internal/config"
)

// TestSupportedScopes_AppendsExtraScopes guards the audience fix: deployments
// add a Keycloak client scope carrying an audience mapper (e.g. "mcp:custom-audience")
// via mcp_server.extra_scopes, and it MUST be advertised on top of the required
// base set so strict clients like Claude request it. Without the advertised
// scope the upstream agent (ADK) rejects the forwarded token with 401.
func TestSupportedScopes_AppendsExtraScopes(t *testing.T) {
	h := &Handler{cfg: &config.Config{}}
	h.cfg.MCPServer.ExtraScopes = []string{"mcp:custom-audience", "email"} // "email" is a dup of a base scope

	got := h.supportedScopes()

	// Base scopes are always present.
	for _, base := range mcpBaseScopes {
		if !contains(got, base) {
			t.Errorf("supportedScopes() = %v, missing required base scope %q", got, base)
		}
	}
	// The extra scope is advertised.
	if !contains(got, "mcp:custom-audience") {
		t.Errorf("supportedScopes() = %v, missing extra scope %q", got, "mcp:custom-audience")
	}
	// Duplicates are dropped: "email" must appear exactly once.
	if n := count(got, "email"); n != 1 {
		t.Errorf("scope %q appears %d times, want 1 (duplicates must be dropped)", "email", n)
	}
}

// TestSupportedScopes_NilConfig guards against a nil cfg (used by lightweight
// handler tests) panicking on the extra-scopes lookup.
func TestSupportedScopes_NilConfig(t *testing.T) {
	h := &Handler{}
	if got := h.supportedScopes(); len(got) != len(mcpBaseScopes) {
		t.Errorf("supportedScopes() with nil cfg = %v, want the base set %v", got, mcpBaseScopes)
	}
}

func contains(xs []string, x string) bool {
	return count(xs, x) > 0
}

func count(xs []string, x string) int {
	n := 0
	for _, v := range xs {
		if v == x {
			n++
		}
	}
	return n
}

const (
	testHost   = "agentgram.example.com"
	testIssuer = "https://idp.example.com/realms/mcp-servers"
)

// testHandler builds a Handler with just enough config for the OAuth metadata
// endpoints, which never touch the registry, Redis or the database.
func testHandler(issuer string) *Handler {
	cfg := &config.Config{}
	cfg.MCPServer.Issuer = issuer
	return &Handler{cfg: cfg}
}

func getResourceMetadata(t *testing.T, h *Handler) (int, map[string]interface{}) {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, "https://"+testHost+"/.well-known/oauth-protected-resource", nil)
	req.Host = testHost
	rec := httptest.NewRecorder()

	h.HandleResourceMetadata(rec, req)

	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v (raw: %s)", err, rec.Body.String())
	}
	return rec.Code, body
}

func authServers(t *testing.T, body map[string]interface{}) []string {
	t.Helper()

	raw, ok := body["authorization_servers"].([]interface{})
	if !ok {
		t.Fatalf("authorization_servers missing or not a list: %v", body["authorization_servers"])
	}
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		out = append(out, v.(string))
	}
	return out
}

// TestHandleResourceMetadata_AdvertisesRealIssuer is the regression for the
// Codex CLI discovery failure. oauth-protected-resource MUST point at the real
// authorization server: if it points at this host, clients fetch our RFC 8414
// document, find an `issuer` from another origin and MUST reject it (RFC 8414
// §3.3, mix-up defence §6.2) — Codex reports "OAuth authorization server issuer
// does not match authorization metadata origin" and never opens the browser.
func TestHandleResourceMetadata_AdvertisesRealIssuer(t *testing.T) {
	code, body := getResourceMetadata(t, testHandler(testIssuer))

	if code != http.StatusOK {
		t.Fatalf("status = %d, want %d", code, http.StatusOK)
	}

	// The resource identifier stays at the host root: tokens in the wild carry
	// this audience and would break if it moved.
	if got, want := body["resource"], "https://"+testHost; got != want {
		t.Errorf("resource = %q, want %q", got, want)
	}

	got := authServers(t, body)
	if len(got) != 1 || got[0] != testIssuer {
		t.Errorf("authorization_servers = %v, want [%q] (the real issuer, never self)", got, testIssuer)
	}

	if scopes, _ := body["scopes_supported"].([]interface{}); len(scopes) == 0 {
		t.Error("scopes_supported is empty, want the advertised MCP scope set")
	}
}

// TestHandleResourceMetadata_FallsBackToSelfWithoutIssuer: with no issuer
// configured there is nothing else to point at, and an empty list is something
// no client can act on.
func TestHandleResourceMetadata_FallsBackToSelfWithoutIssuer(t *testing.T) {
	code, body := getResourceMetadata(t, testHandler(""))

	if code != http.StatusOK {
		t.Fatalf("status = %d, want %d", code, http.StatusOK)
	}

	want := "https://" + testHost
	if got := authServers(t, body); len(got) != 1 || got[0] != want {
		t.Errorf("authorization_servers = %v, want [%q] as fallback", got, want)
	}
}

// TestHandleAuthServerMetadata_NotFoundForForeignIssuer: we must not publish
// another origin's issuer under our own well-known URI. The 404 names where the
// real document lives instead of proxying it.
func TestHandleAuthServerMetadata_NotFoundForForeignIssuer(t *testing.T) {
	h := testHandler(testIssuer)

	req := httptest.NewRequest(http.MethodGet, "https://"+testHost+"/.well-known/oauth-authorization-server", nil)
	req.Host = testHost
	rec := httptest.NewRecorder()

	h.HandleAuthServerMetadata(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d (serving a foreign issuer here is the mix-up shape)", rec.Code, http.StatusNotFound)
	}

	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v (raw: %s)", err, rec.Body.String())
	}

	want := "https://idp.example.com/.well-known/oauth-authorization-server/realms/mcp-servers"
	if got := body["authorization_server_metadata"]; got != want {
		t.Errorf("authorization_server_metadata = %v, want %q", got, want)
	}
}

// TestCanonicalAuthServerMetadataURL pins RFC 8414 §3.1 path insertion: the
// issuer's path goes AFTER the well-known segment, not before it.
func TestCanonicalAuthServerMetadataURL(t *testing.T) {
	cases := []struct{ issuer, want string }{
		{
			issuer: "https://idp.example.com/realms/mcp-servers",
			want:   "https://idp.example.com/.well-known/oauth-authorization-server/realms/mcp-servers",
		},
		{
			issuer: "https://idp.example.com",
			want:   "https://idp.example.com/.well-known/oauth-authorization-server",
		},
		{
			issuer: "://nonsense",
			want:   "",
		},
	}

	for _, c := range cases {
		if got := canonicalAuthServerMetadataURL(c.issuer); got != c.want {
			t.Errorf("canonicalAuthServerMetadataURL(%q) = %q, want %q", c.issuer, got, c.want)
		}
	}
}
