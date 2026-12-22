package xaa

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/lestrrat-go/jwx/v2/jwa"
	"github.com/lestrrat-go/jwx/v2/jwk"
	"github.com/lestrrat-go/jwx/v2/jws"
	"github.com/lestrrat-go/jwx/v2/jwt"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"github.com/dfradehubs/agentgram-api/internal/config"
)

const (
	testASIssuer   = "https://kc.example.com/realms/mcp-servers"
	testClientID   = "agentgram-xaa"
	testHost       = "agentgram.example.com"
	testSecret     = "s3cret"
	testUserID     = "8b6c1f6e-user"
	testUserEmail  = "alice@example.com"
	testAccessTok  = "kc-access-token"
	testIDJAGKid   = "idjag-1"
	testClientKid  = "client-1"
	testTokenPath  = "/realms/mcp-servers/protocol/openid-connect/token"
	testTokenAudie = testASIssuer + "/protocol/openid-connect/token"
)

var testNow = time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)

type fixture struct {
	h          *Handler
	claudeDown *bool
	issuer     string
	idjagKey   jwk.Key
	clientKey  jwk.Key
	ownPublic  jwk.Key
	redis      *miniredis.Miniredis
	kc         *fakeKeycloak
}

// fakeKeycloak plays the realm: service-account token, user search, IdP link
// and the JWT authorization grant, which only resolves linked users.
type fakeKeycloak struct {
	t        *testing.T
	ownKey   jwk.Key
	mu       sync.Mutex
	linked   map[string]bool
	users    []map[string]interface{}
	refuse   bool
	failLink bool
	// exchangeStatus, when set, is what the jwt-bearer exchange answers.
	exchangeStatus int
	// staleAdmin makes the next Admin API call answer 401 (cached token refused).
	staleAdmin bool
}

func (k *fakeKeycloak) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	k.mu.Lock()
	defer k.mu.Unlock()

	switch {
	case r.URL.Path == testTokenPath:
		user, pass, ok := r.BasicAuth()
		if !ok || user != testClientID || pass != testSecret {
			http.Error(w, `{"error":"unauthorized_client"}`, http.StatusUnauthorized)
			return
		}
		_ = r.ParseForm()
		switch r.PostForm.Get("grant_type") {
		case "client_credentials":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"access_token": "admin-token", "expires_in": 300})
		case grantTypeJWTBearer:
			if k.exchangeStatus != 0 {
				http.Error(w, `{"error":"x"}`, k.exchangeStatus)
				return
			}
			tok, err := jwt.Parse([]byte(r.PostForm.Get("assertion")), jwt.WithKey(jwa.ES256, k.ownKey), jwt.WithValidate(false))
			if err != nil || tok.Issuer() != OwnIssuer(testHost) || !containsAudience(tok, testASIssuer) || !k.linked[tok.Subject()] || k.refuse {
				http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"access_token": testAccessTok, "token_type": "Bearer", "expires_in": 300,
				"refresh_token": "must-not-leak", "refresh_expires_in": 0, "scope": "openid email",
			})
		default:
			http.Error(w, `{"error":"unsupported_grant_type"}`, http.StatusBadRequest)
		}
	case strings.HasPrefix(r.URL.Path, "/admin/") && k.staleAdmin:
		k.staleAdmin = false
		w.WriteHeader(http.StatusUnauthorized)
	case r.URL.Path == "/admin/realms/mcp-servers/users":
		if r.Header.Get("Authorization") != "Bearer admin-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var out []map[string]interface{}
		for _, u := range k.users {
			if strings.EqualFold(u["email"].(string), r.URL.Query().Get("email")) {
				out = append(out, u)
			}
		}
		_ = json.NewEncoder(w).Encode(out)
	case strings.HasPrefix(r.URL.Path, "/admin/realms/mcp-servers/users/") && strings.HasSuffix(r.URL.Path, "/federated-identity/"+testClientID):
		if k.failLink {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		id := strings.Split(strings.TrimPrefix(r.URL.Path, "/admin/realms/mcp-servers/users/"), "/")[0]
		if body["userId"] != id || body["identityProvider"] != testClientID {
			k.t.Errorf("link payload = %v for user %s", body, id)
		}
		if k.linked[id] {
			w.WriteHeader(http.StatusConflict)
			return
		}
		k.linked[id] = true
		w.WriteHeader(http.StatusNoContent)
	default:
		k.t.Errorf("unexpected keycloak call %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}
}

func newECKey(t *testing.T, kid string) (jwk.Key, *ecdsa.PrivateKey) {
	t.Helper()
	raw, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := jwk.FromRaw(raw)
	if err != nil {
		t.Fatal(err)
	}
	_ = key.Set(jwk.KeyIDKey, kid)
	return key, raw
}

func publicSet(t *testing.T, keys ...jwk.Key) jwk.Set {
	t.Helper()
	set := jwk.NewSet()
	for _, k := range keys {
		pub, err := k.PublicKey()
		if err != nil {
			t.Fatal(err)
		}
		_ = set.AddKey(pub)
	}
	return set
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	claudeDown := new(bool)
	idjagKey, _ := newECKey(t, testIDJAGKid)
	rsaRaw, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	clientKey, _ := jwk.FromRaw(rsaRaw)
	_ = clientKey.Set(jwk.KeyIDKey, testClientKid)

	// Claude: issuer discovery + JWKS, and the confidential client's CIMD.
	var claude *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/issuers/org/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"issuer": claude.URL + "/issuers/org", "jwks_uri": claude.URL + "/issuers/org/jwks"})
	})
	mux.HandleFunc("/issuers/org/jwks", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(publicSet(t, idjagKey))
	})
	mux.HandleFunc("/cimd", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"client_id": ClaudeClientID, "jwks_uri": claude.URL + "/client-jwks"})
	})
	mux.HandleFunc("/client-jwks", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(publicSet(t, clientKey))
	})
	claude = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if *claudeDown {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(claude.Close)

	ownRaw, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalECPrivateKey(ownRaw)
	ownPEM := string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}))
	ownPublic, _ := jwk.FromRaw(&ownRaw.PublicKey)

	kc := &fakeKeycloak{
		t:      t,
		ownKey: ownPublic,
		linked: map[string]bool{},
		users: []map[string]interface{}{
			{"id": testUserID, "email": testUserEmail, "enabled": true},
			{"id": "disabled-user", "email": "bob@example.com", "enabled": false},
		},
	}
	kcServer := httptest.NewServer(kc)
	t.Cleanup(kcServer.Close)

	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	cfg := &config.Config{}
	cfg.Server.Host = testHost
	cfg.MCPServer.Issuer = testASIssuer
	cfg.MCPServer.XAA = config.XAAConfig{
		Issuer:              claude.URL + "/issuers/org",
		AllowedEmailDomains: []string{"example.com", "example.org"},
		KeycloakURL:         kcServer.URL,
		ClientID:            testClientID,
		ClientSecret:        testSecret,
		SigningKey:          ownPEM,
	}

	h, err := newHandler(cfg, rdb, claude.Client(), kcServer.Client(), zap.NewNop())
	if err != nil {
		t.Fatalf("newHandler: %v", err)
	}
	h.clientKeys = newKeySource(claude.URL+"/cimd", "client_id", ClaudeClientID, claude.Client())
	h.keycloak.exchangeURL = kcServer.URL + testTokenPath
	h.now = func() time.Time { return testNow }

	return &fixture{h: h, claudeDown: claudeDown, issuer: claude.URL + "/issuers/org", idjagKey: idjagKey, clientKey: clientKey, ownPublic: ownPublic, redis: mr, kc: kc}
}

func signJWT(t *testing.T, key jwk.Key, alg jwa.SignatureAlgorithm, typ string, claims map[string]interface{}) string {
	t.Helper()
	tok := jwt.New()
	for k, v := range claims {
		if err := tok.Set(k, v); err != nil {
			t.Fatalf("set %s: %v", k, err)
		}
	}
	hdr := jws.NewHeaders()
	if typ != "" {
		_ = hdr.Set(jws.TypeKey, typ)
	}
	signed, err := jwt.Sign(tok, jwt.WithKey(alg, key, jws.WithProtectedHeaders(hdr)))
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	return string(signed)
}

func (f *fixture) idjagClaims() map[string]interface{} {
	return map[string]interface{}{
		"iss":       f.issuer,
		"sub":       "claude-user-123",
		"email":     testUserEmail,
		"aud":       []string{testASIssuer},
		"client_id": ClaudeClientID,
		"iat":       testNow.Add(-5 * time.Second),
		"exp":       testNow.Add(40 * time.Second),
		"jti":       uuid.NewString(),
	}
}

func (f *fixture) clientClaims() map[string]interface{} {
	return map[string]interface{}{
		"iss": ClaudeClientID,
		"sub": ClaudeClientID,
		"aud": testTokenAudie,
		"iat": testNow,
		"exp": testNow.Add(60 * time.Second),
		"jti": uuid.NewString(),
	}
}

func (f *fixture) form(t *testing.T, idjag, client map[string]interface{}) url.Values {
	return url.Values{
		"grant_type":            {grantTypeJWTBearer},
		"client_id":             {ClaudeClientID},
		"client_assertion_type": {clientAssertionType},
		"client_assertion":      {signJWT(t, f.clientKey, jwa.RS256, "", client)},
		"assertion":             {signJWT(t, f.idjagKey, jwa.ES256, idJAGType, idjag)},
		"resource":              {"https://agentgram.example.com"},
	}
}

func post(h http.Handler, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/oauth/xaa/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestExchange_IssuesKeycloakToken(t *testing.T) {
	f := newFixture(t)

	rec := post(f.h, f.form(t, f.idjagClaims(), f.clientClaims()))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["access_token"] != testAccessTok || body["token_type"] != "Bearer" || body["expires_in"] != float64(300) {
		t.Errorf("body = %v", body)
	}
	if _, ok := body["refresh_token"]; ok {
		t.Error("refresh_token must not be returned for this grant")
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("token response must be no-store")
	}
	if !f.kc.linked[testUserID] {
		t.Error("user was not linked to the identity provider")
	}

	// A second exchange (fresh assertions) works with the link already there (409).
	if rec := post(f.h, f.form(t, f.idjagClaims(), f.clientClaims())); rec.Code != http.StatusOK {
		t.Fatalf("second exchange status = %d, body %s", rec.Code, rec.Body)
	}
}

func TestExchange_Rejections(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, f *fixture, form url.Values)
		status int
		code   string
	}{
		{"wrong grant type", func(t *testing.T, f *fixture, form url.Values) {
			form.Set("grant_type", "authorization_code")
		}, 400, "unsupported_grant_type"},
		{"unknown client", func(t *testing.T, f *fixture, form url.Values) {
			form.Set("client_id", "https://evil.example/cimd")
		}, 401, "invalid_client"},
		{"no client authentication", func(t *testing.T, f *fixture, form url.Values) {
			form.Del("client_assertion")
		}, 401, "invalid_client"},
		{"client assertion signed by another key", func(t *testing.T, f *fixture, form url.Values) {
			other, _ := newECKey(t, testClientKid)
			form.Set("client_assertion", signJWT(t, other, jwa.ES256, "", f.clientClaims()))
		}, 401, "invalid_client"},
		{"client assertion for another audience", func(t *testing.T, f *fixture, form url.Values) {
			c := f.clientClaims()
			c["aud"] = "https://other.example/token"
			form.Set("client_assertion", signJWT(t, f.clientKey, jwa.RS256, "", c))
		}, 401, "invalid_client"},
		{"client assertion about another client", func(t *testing.T, f *fixture, form url.Values) {
			c := f.clientClaims()
			c["sub"] = "someone-else"
			form.Set("client_assertion", signJWT(t, f.clientKey, jwa.RS256, "", c))
		}, 401, "invalid_client"},
		{"ID-JAG signed by another key under the published kid", func(t *testing.T, f *fixture, form url.Values) {
			impostor, _ := newECKey(t, testIDJAGKid)
			form.Set("assertion", signJWT(t, impostor, jwa.ES256, idJAGType, f.idjagClaims()))
		}, 400, "invalid_grant"},
		{"client assertion signed by another RSA key under the published kid", func(t *testing.T, f *fixture, form url.Values) {
			raw, _ := rsa.GenerateKey(rand.Reader, 2048)
			impostor, _ := jwk.FromRaw(raw)
			_ = impostor.Set(jwk.KeyIDKey, testClientKid)
			form.Set("client_assertion", signJWT(t, impostor, jwa.RS256, "", f.clientClaims()))
		}, 401, "invalid_client"},
		{"ID-JAG with alg none", func(t *testing.T, f *fixture, form url.Values) {
			form.Set("assertion", unsigned(t, f.idjagClaims()))
		}, 400, "invalid_grant"},
		{"ID-JAG with a tampered payload", func(t *testing.T, f *fixture, form url.Values) {
			form.Set("assertion", tamper(t, form.Get("assertion"), "email", "mallory@example.com"))
		}, 400, "invalid_grant"},
		{"resource is not agentgram", func(t *testing.T, f *fixture, form url.Values) {
			form.Set("resource", "https://prometheus-mcp.example.com")
		}, 400, "invalid_target"},
		{"resource claim is not agentgram", func(t *testing.T, f *fixture, form url.Values) {
			c := f.idjagClaims()
			c["resource"] = "https://prometheus-mcp.example.com"
			form.Set("assertion", signJWT(t, f.idjagKey, jwa.ES256, idJAGType, c))
		}, 400, "invalid_target"},
		{"resource claim as an array", func(t *testing.T, f *fixture, form url.Values) {
			c := f.idjagClaims()
			c["resource"] = []string{"https://prometheus-mcp.example.com"}
			form.Set("assertion", signJWT(t, f.idjagKey, jwa.ES256, idJAGType, c))
		}, 400, "invalid_target"},
		{"resource claim as a number", func(t *testing.T, f *fixture, form url.Values) {
			c := f.idjagClaims()
			c["resource"] = 42
			form.Set("assertion", signJWT(t, f.idjagKey, jwa.ES256, idJAGType, c))
		}, 400, "invalid_target"},
		{"Claude's keys unreachable", func(t *testing.T, f *fixture, form url.Values) {
			*f.claudeDown = true
		}, 503, "temporarily_unavailable"},
		{"keycloak refuses our client (401)", func(t *testing.T, f *fixture, form url.Values) {
			f.kc.exchangeStatus = http.StatusUnauthorized
		}, 503, "temporarily_unavailable"},
		{"keycloak rate-limits us (429)", func(t *testing.T, f *fixture, form url.Values) {
			f.kc.exchangeStatus = http.StatusTooManyRequests
		}, 503, "temporarily_unavailable"},
		{"assertion missing", func(t *testing.T, f *fixture, form url.Values) {
			form.Del("assertion")
		}, 400, "invalid_request"},
		{"untrusted issuer", func(t *testing.T, f *fixture, form url.Values) {
			c := f.idjagClaims()
			c["iss"] = "https://identity.anthropic.com/issuers/someone-else"
			form.Set("assertion", signJWT(t, f.idjagKey, jwa.ES256, idJAGType, c))
		}, 400, "invalid_grant"},
		{"wrong typ", func(t *testing.T, f *fixture, form url.Values) {
			form.Set("assertion", signJWT(t, f.idjagKey, jwa.ES256, "JWT", f.idjagClaims()))
		}, 400, "invalid_grant"},
		{"HMAC algorithm", func(t *testing.T, f *fixture, form url.Values) {
			sym, _ := jwk.FromRaw([]byte("0123456789abcdef0123456789abcdef"))
			_ = sym.Set(jwk.KeyIDKey, testIDJAGKid)
			form.Set("assertion", signJWT(t, sym, jwa.HS256, idJAGType, f.idjagClaims()))
		}, 400, "invalid_grant"},
		{"signed by an unknown key", func(t *testing.T, f *fixture, form url.Values) {
			other, _ := newECKey(t, "not-published")
			form.Set("assertion", signJWT(t, other, jwa.ES256, idJAGType, f.idjagClaims()))
		}, 400, "invalid_grant"},
		{"audience is not the authorization server", func(t *testing.T, f *fixture, form url.Values) {
			c := f.idjagClaims()
			c["aud"] = []string{"https://agentgram.example.com"}
			form.Set("assertion", signJWT(t, f.idjagKey, jwa.ES256, idJAGType, c))
		}, 400, "invalid_grant"},
		{"several audiences", func(t *testing.T, f *fixture, form url.Values) {
			c := f.idjagClaims()
			c["aud"] = []string{testASIssuer, "https://other.example"}
			form.Set("assertion", signJWT(t, f.idjagKey, jwa.ES256, idJAGType, c))
		}, 400, "invalid_grant"},
		{"client_id claim mismatch", func(t *testing.T, f *fixture, form url.Values) {
			c := f.idjagClaims()
			c["client_id"] = "https://claude.ai/oauth/mcp-oauth-client-metadata"
			form.Set("assertion", signJWT(t, f.idjagKey, jwa.ES256, idJAGType, c))
		}, 400, "invalid_grant"},
		{"expired", func(t *testing.T, f *fixture, form url.Values) {
			c := f.idjagClaims()
			c["exp"] = testNow.Add(-2 * time.Minute)
			form.Set("assertion", signJWT(t, f.idjagKey, jwa.ES256, idJAGType, c))
		}, 400, "invalid_grant"},
		{"issued in the future", func(t *testing.T, f *fixture, form url.Values) {
			c := f.idjagClaims()
			c["iat"] = testNow.Add(5 * time.Minute)
			c["exp"] = testNow.Add(6 * time.Minute)
			form.Set("assertion", signJWT(t, f.idjagKey, jwa.ES256, idJAGType, c))
		}, 400, "invalid_grant"},
		{"lifetime over the limit", func(t *testing.T, f *fixture, form url.Values) {
			c := f.idjagClaims()
			c["exp"] = testNow.Add(time.Hour)
			form.Set("assertion", signJWT(t, f.idjagKey, jwa.ES256, idJAGType, c))
		}, 400, "invalid_grant"},
		{"no jti", func(t *testing.T, f *fixture, form url.Values) {
			c := f.idjagClaims()
			delete(c, "jti")
			form.Set("assertion", signJWT(t, f.idjagKey, jwa.ES256, idJAGType, c))
		}, 400, "invalid_grant"},
		{"no sub", func(t *testing.T, f *fixture, form url.Values) {
			c := f.idjagClaims()
			delete(c, "sub")
			form.Set("assertion", signJWT(t, f.idjagKey, jwa.ES256, idJAGType, c))
		}, 400, "invalid_grant"},
		{"email outside our domains", func(t *testing.T, f *fixture, form url.Values) {
			c := f.idjagClaims()
			c["email"] = "mallory@example.com.evil.example"
			form.Set("assertion", signJWT(t, f.idjagKey, jwa.ES256, idJAGType, c))
		}, 400, "invalid_grant"},
		{"unknown user", func(t *testing.T, f *fixture, form url.Values) {
			c := f.idjagClaims()
			c["email"] = "nobody@example.com"
			form.Set("assertion", signJWT(t, f.idjagKey, jwa.ES256, idJAGType, c))
		}, 400, "invalid_grant"},
		{"disabled user", func(t *testing.T, f *fixture, form url.Values) {
			c := f.idjagClaims()
			c["email"] = "bob@example.com"
			form.Set("assertion", signJWT(t, f.idjagKey, jwa.ES256, idJAGType, c))
		}, 400, "invalid_grant"},
		{"keycloak refuses the exchange", func(t *testing.T, f *fixture, form url.Values) {
			f.kc.refuse = true
		}, 400, "invalid_grant"},
		{"link fails", func(t *testing.T, f *fixture, form url.Values) {
			f.kc.failLink = true
		}, 503, "temporarily_unavailable"},
		{"replay store down", func(t *testing.T, f *fixture, form url.Values) {
			f.redis.Close()
		}, 503, "temporarily_unavailable"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			form := f.form(t, f.idjagClaims(), f.clientClaims())
			tc.mutate(t, f, form)

			rec := post(f.h, form)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d (body %s)", rec.Code, tc.status, rec.Body)
			}
			var body map[string]string
			_ = json.Unmarshal(rec.Body.Bytes(), &body)
			if body["error"] != tc.code {
				t.Errorf("error = %q, want %q", body["error"], tc.code)
			}
			if strings.Contains(rec.Body.String(), testAccessTok) {
				t.Error("rejected exchange leaked a token")
			}
		})
	}
}

func TestExchange_AcceptsOurResource(t *testing.T) {
	for _, resource := range []string{"https://agentgram.example.com", "https://agentgram.example.com/", "https://agentgram.example.com/mcp"} {
		f := newFixture(t)
		form := f.form(t, f.idjagClaims(), f.clientClaims())
		form.Set("resource", resource)
		if rec := post(f.h, form); rec.Code != http.StatusOK {
			t.Errorf("resource %q: status %d, body %s", resource, rec.Code, rec.Body)
		}
	}
}

func TestExchange_IssuerTrailingSlashInConfig(t *testing.T) {
	f := newFixture(t)
	cfg := &config.Config{}
	cfg.Server.Host = testHost
	cfg.MCPServer.Issuer = testASIssuer
	cfg.MCPServer.XAA = config.XAAConfig{
		Issuer: f.issuer + "/", AllowedEmailDomains: []string{"example.com"},
		ClientID: testClientID, ClientSecret: testSecret, SigningKey: ecPrivatePEM(t),
	}
	rdb := redis.NewClient(&redis.Options{Addr: f.redis.Addr()})
	defer rdb.Close()
	h, err := newHandler(cfg, rdb, http.DefaultClient, http.DefaultClient, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	if h.trustedIssuer != f.issuer {
		t.Fatalf("trustedIssuer = %q, want %q", h.trustedIssuer, f.issuer)
	}
	if !strings.HasSuffix(h.issuerKeys.docURL, "/issuers/org/.well-known/openid-configuration") {
		t.Errorf("discovery URL = %q", h.issuerKeys.docURL)
	}
	if !sameIdentifier(f.issuer, f.issuer+"/") || sameIdentifier(f.issuer, f.issuer+"x") {
		t.Error("sameIdentifier must ignore only a trailing slash")
	}
}

func ecPrivatePEM(t *testing.T) string {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalECPrivateKey(k)
	return string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}))
}

func TestExchange_TransientFailureLetsClaudeRetry(t *testing.T) {
	f := newFixture(t)
	form := f.form(t, f.idjagClaims(), f.clientClaims())

	f.kc.failLink = true
	if rec := post(f.h, form); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("first attempt: %d %s", rec.Code, rec.Body)
	}
	f.kc.failLink = false
	if rec := post(f.h, form); rec.Code != http.StatusOK {
		t.Fatalf("retry with the same assertions: %d %s", rec.Code, rec.Body)
	}
	if rec := post(f.h, form); rec.Code == http.StatusOK {
		t.Fatal("a third use of the same assertions was accepted")
	}
}

func TestExchange_RefreshesAStaleAdminToken(t *testing.T) {
	f := newFixture(t)
	if rec := post(f.h, f.form(t, f.idjagClaims(), f.clientClaims())); rec.Code != http.StatusOK {
		t.Fatalf("warm-up: %d", rec.Code)
	}
	f.kc.staleAdmin = true
	if rec := post(f.h, f.form(t, f.idjagClaims(), f.clientClaims())); rec.Code != http.StatusOK {
		t.Fatalf("with a refused cached admin token: %d %s", rec.Code, rec.Body)
	}
}

func unsigned(t *testing.T, claims map[string]interface{}) string {
	t.Helper()
	tok := jwt.New()
	for k, v := range claims {
		_ = tok.Set(k, v)
	}
	payload, err := json.Marshal(tok)
	if err != nil {
		t.Fatal(err)
	}
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"oauth-id-jag+jwt","kid":"` + testIDJAGKid + `"}`))
	return header + "." + base64.RawURLEncoding.EncodeToString(payload) + "."
}

// tamper rewrites one claim of a signed JWT, keeping its signature.
func tamper(t *testing.T, raw, claim, value string) string {
	t.Helper()
	parts := strings.Split(raw, ".")
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	_ = json.Unmarshal(payload, &m)
	m[claim] = value
	payload, _ = json.Marshal(m)
	parts[1] = base64.RawURLEncoding.EncodeToString(payload)
	return strings.Join(parts, ".")
}

func TestExchange_ReplayedAssertionsAreRejected(t *testing.T) {
	f := newFixture(t)
	idjag, client := f.idjagClaims(), f.clientClaims()

	if rec := post(f.h, f.form(t, idjag, client)); rec.Code != http.StatusOK {
		t.Fatalf("first use: %d %s", rec.Code, rec.Body)
	}

	// Same ID-JAG with a fresh client assertion.
	if rec := post(f.h, f.form(t, idjag, f.clientClaims())); rec.Code != http.StatusBadRequest {
		t.Errorf("replayed ID-JAG: status %d, want 400", rec.Code)
	}
	// Same client assertion with a fresh ID-JAG.
	if rec := post(f.h, f.form(t, f.idjagClaims(), client)); rec.Code != http.StatusUnauthorized {
		t.Errorf("replayed client assertion: status %d, want 401", rec.Code)
	}
}

func TestExchange_OwnAssertionIsBoundToTheUser(t *testing.T) {
	f := newFixture(t)
	signed, err := f.h.sign(testUserID, testNow)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := jwt.Parse([]byte(signed), jwt.WithKey(jwa.ES256, f.ownPublic), jwt.WithValidate(false))
	if err != nil {
		t.Fatalf("own assertion does not verify with the public key: %v", err)
	}
	if tok.Issuer() != "https://agentgram.example.com/oauth/xaa" || tok.Subject() != testUserID || !containsAudience(tok, testASIssuer) {
		t.Errorf("iss=%s sub=%s aud=%v", tok.Issuer(), tok.Subject(), tok.Audience())
	}
	if got := tok.Expiration().Sub(testNow); got != ownAssertionLifetime || tok.JwtID() == "" {
		t.Errorf("lifetime %s, jti %q", got, tok.JwtID())
	}

	msg, _ := jws.Parse([]byte(signed))
	thumb, _ := f.ownPublic.Thumbprint(crypto.SHA256)
	if kid := msg.Signatures()[0].ProtectedHeaders().KeyID(); kid != base64.RawURLEncoding.EncodeToString(thumb) {
		t.Errorf("kid = %q, want the RFC 7638 thumbprint of the public key", kid)
	}
}

func TestNew_DisabledWithoutIssuer(t *testing.T) {
	h, err := New(&config.Config{}, nil, zap.NewNop())
	if h != nil || err != nil {
		t.Fatalf("New = %v, %v; want nil, nil", h, err)
	}
}

func TestNew_RejectsIncompleteConfig(t *testing.T) {
	base := func() *config.Config {
		cfg := &config.Config{}
		cfg.Server.Host = testHost
		cfg.MCPServer.Issuer = testASIssuer
		cfg.MCPServer.XAA = config.XAAConfig{
			Issuer: "https://identity.anthropic.com/issuers/org", AllowedEmailDomains: []string{"example.com"},
			ClientID: testClientID, ClientSecret: testSecret, SigningKey: "not a key",
		}
		return cfg
	}
	rdb := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1"})
	defer rdb.Close()

	cases := map[string]func(*config.Config){
		"http issuer":       func(c *config.Config) { c.MCPServer.XAA.Issuer = "http://identity.anthropic.com/x" },
		"no realm issuer":   func(c *config.Config) { c.MCPServer.Issuer = "https://kc.example.com" },
		"no secret":         func(c *config.Config) { c.MCPServer.XAA.ClientSecret = "" },
		"no server host":    func(c *config.Config) { c.Server.Host = "" },
		"no email domains":  func(c *config.Config) { c.MCPServer.XAA.AllowedEmailDomains = nil },
		"bad signing key":   func(c *config.Config) {},
		"RSA signing key":   func(c *config.Config) { c.MCPServer.XAA.SigningKey = rsaPEM(t) },
		"public key as key": func(c *config.Config) { c.MCPServer.XAA.SigningKey = ecPublicPEM(t) },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := base()
			mutate(cfg)
			if _, err := New(cfg, rdb, zap.NewNop()); err == nil {
				t.Error("New accepted an incomplete configuration")
			}
		})
	}
}

func TestParseSigningKey_AcceptsPEMAndBase64DER(t *testing.T) {
	raw, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	sec1, _ := x509.MarshalECPrivateKey(raw)
	pkcs8, _ := x509.MarshalPKCS8PrivateKey(raw)

	for name, value := range map[string]string{
		"SEC 1 PEM":    string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: sec1})),
		"PKCS #8 PEM":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})),
		"base64 SEC 1": base64.StdEncoding.EncodeToString(sec1),
		"base64 PKCS8": base64.StdEncoding.EncodeToString(pkcs8) + "\n",
	} {
		if _, err := parseSigningKey(value); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	p384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	der384, _ := x509.MarshalECPrivateKey(p384)
	if _, err := parseSigningKey(base64.StdEncoding.EncodeToString(der384)); err == nil {
		t.Error("accepted a P-384 key")
	}
}

func rsaPEM(t *testing.T) string {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))
}

func ecPublicPEM(t *testing.T) string {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func TestKeySource_FetchesAtMostOncePerMinute(t *testing.T) {
	key, _ := newECKey(t, "k1")
	var hits int
	up := true
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if !up {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if r.URL.Path == "/jwks" {
			_ = json.NewEncoder(w).Encode(publicSet(t, key))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"issuer": "iss", "jwks_uri": srv.URL + "/jwks"})
	}))
	defer srv.Close()
	src := newKeySource(srv.URL+"/doc", "issuer", "iss", srv.Client())
	ctx := t.Context()

	// IdP down: one attempt, then the error is served from memory for a minute.
	up = false
	for i := 0; i < 5; i++ {
		if _, err := src.key(ctx, "k1", testNow); err == nil {
			t.Fatal("got a key from an unreachable IdP")
		}
	}
	if hits != 1 {
		t.Fatalf("failed fetches = %d, want 1 within the minute", hits)
	}

	// Back up after the minute: one fetch (document + JWKS) serves known kids...
	up, hits = true, 0
	later := testNow.Add(minKeysRefresh)
	if _, err := src.key(ctx, "k1", later); err != nil {
		t.Fatalf("key after recovery: %v", err)
	}
	// ...and a stream of unknown kids does not refetch within the minute.
	for i := 0; i < 5; i++ {
		if _, err := src.key(ctx, "bogus", later.Add(time.Second)); err != errUnknownKey {
			t.Fatalf("unknown kid: %v", err)
		}
	}
	if hits != 2 {
		t.Fatalf("fetches = %d, want 2 (document + JWKS)", hits)
	}

	// After the TTL with the IdP down again, the known key keeps working.
	up = false
	if _, err := src.key(ctx, "k1", later.Add(keysTTL)); err != nil {
		t.Fatalf("known key during an outage: %v", err)
	}
	// A kid we do not have, while the last refresh failed, is transient (a rotated
	// key we could not fetch), not an unknown key.
	if _, err := src.key(ctx, "rotated", later.Add(keysTTL+time.Second)); !errors.Is(err, errKeysUnavailable) {
		t.Fatalf("unknown kid after a failed refresh: %v, want errKeysUnavailable", err)
	}

	// ...but not forever.
	if _, err := src.key(ctx, "k1", later.Add(maxStaleKeys)); err == nil {
		t.Fatal("a key past maxStaleKeys was served during an outage")
	}
}

func TestIsPublicIP(t *testing.T) {
	for addr, want := range map[string]bool{
		"8.8.8.8":         true,
		"2606:4700::1111": true,
		"127.0.0.1":       false,
		"10.1.2.3":        false,
		"172.16.0.1":      false,
		"192.168.1.1":     false,
		"169.254.169.254": false,
		"100.64.1.1":      false,
		"0.0.0.0":         false,
		"::1":             false,
		"fd00::1":         false,
		"fe80::1":         false,
	} {
		if got := isPublicIP(net.ParseIP(addr)); got != want {
			t.Errorf("isPublicIP(%s) = %v, want %v", addr, got, want)
		}
	}
}

func TestPublicHTTPClient_RefusesLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	if _, err := newPublicHTTPClient().Get(srv.URL); err == nil {
		t.Fatal("the public client reached a loopback address")
	}
}

func TestEmailAllowed(t *testing.T) {
	domains := []string{"example.com", " example.org "}
	for email, want := range map[string]bool{
		"a@example.com":          true,
		"A@EXAMPLE.COM":          true,
		"a@example.org":          true,
		"a@sub.example.com":      false,
		"a@example.com.evil.com": false,
		"example.com":            false,
		"@example.com":           false,
		"a@":                     false,
		"":                       false,
	} {
		if got := emailAllowed(email, domains); got != want {
			t.Errorf("emailAllowed(%q) = %v, want %v", email, got, want)
		}
	}
}
