// Package xaa implements Claude's Enterprise-Managed Authorization (Cross App
// Access, ID-JAG) for the MCP endpoint, in Claude-issued mode.
//
// Claude posts a jwt-bearer grant to Keycloak's token endpoint; a proxy in
// front of Keycloak hands those requests (client_id of Claude) to Handler.
// Keycloak cannot take them itself: its JWT authorization grant needs a user
// already linked to the assertion's IdP, and Claude identifies users by email.
// So agentgram:
//
//  1. authenticates Claude's confidential CIMD client (private_key_jwt),
//  2. validates the ID-JAG of the one trusted issuer (your Claude org),
//  3. finds the Keycloak user by email and links it to agentgram's IdP,
//  4. signs its own assertion for that user and exchanges it with Keycloak.
//
// The token Claude gets is a regular Keycloak token of the user, with the
// groups and audience the MCP endpoint and the agents already expect.
package xaa

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lestrrat-go/jwx/v2/jwa"
	"github.com/lestrrat-go/jwx/v2/jwk"
	"github.com/lestrrat-go/jwx/v2/jwt"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"github.com/dfradehubs/agentgram-api/internal/config"
)

const (
	grantTypeJWTBearer  = "urn:ietf:params:oauth:grant-type:jwt-bearer"
	clientAssertionType = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"
	idJAGType           = "oauth-id-jag+jwt"

	// ClaudeClientID is Claude's confidential CIMD client. Claude uses it for
	// Enterprise-Managed Authorization when the authorization server lists
	// private_key_jwt, which Keycloak does.
	ClaudeClientID = "https://claude.ai/oauth/mcp-oauth-client-metadata/confidential_client"

	// ownAssertionLifetime is how long agentgram's assertion to Keycloak lives;
	// it is used once, immediately.
	ownAssertionLifetime = time.Minute
	maxFormSize          = 64 << 10
)

// Handler serves POST /oauth/xaa/token.
type Handler struct {
	asIssuer      string // Keycloak realm issuer: the ID-JAG aud
	tokenEndpoint string // public token endpoint: the client assertion aud
	trustedIssuer string
	emailDomains  []string
	clientID      string // ours, at Keycloak; also the alias of its IdP
	ownIssuer     string // iss of our assertions: https://<server.host>/oauth/xaa
	resources     []string

	issuerKeys *keySource
	clientKeys *keySource
	replay     replayCache
	keycloak   *keycloak
	signer     jwk.Key
	now        func() time.Time
	logger     *zap.Logger
}

// New builds the handler, or returns (nil, nil) when XAA is not configured.
func New(cfg *config.Config, rdb *redis.Client, logger *zap.Logger) (*Handler, error) {
	x := cfg.MCPServer.XAA
	if strings.TrimSpace(x.Issuer) == "" {
		return nil, nil
	}
	return newHandler(cfg, rdb, newPublicHTTPClient(), &http.Client{Timeout: keycloakTimeout}, logger)
}

func newHandler(cfg *config.Config, rdb *redis.Client, public, internal *http.Client, logger *zap.Logger) (*Handler, error) {
	x := cfg.MCPServer.XAA
	trusted := strings.TrimRight(strings.TrimSpace(x.Issuer), "/")
	asIssuer := strings.TrimRight(cfg.MCPServer.Issuer, "/")

	switch {
	case !strings.HasPrefix(trusted, "https://"):
		return nil, errors.New("mcp_server.xaa.issuer must be an https URL")
	case asIssuer == "":
		return nil, errors.New("mcp_server.issuer is required for XAA")
	case x.ClientID == "" || x.ClientSecret == "":
		return nil, errors.New("mcp_server.xaa.client_id and client_secret are required")
	case len(x.AllowedEmailDomains) == 0:
		return nil, errors.New("mcp_server.xaa.allowed_email_domains is required")
	case strings.TrimSpace(cfg.Server.Host) == "":
		return nil, errors.New("server.host is required for XAA (it names the issuer of agentgram's assertions)")
	case rdb == nil:
		return nil, errors.New("redis is required for the single-use check")
	}

	issuerURL, err := url.Parse(asIssuer)
	if err != nil || issuerURL.Host == "" {
		return nil, fmt.Errorf("mcp_server.issuer %q is not a URL", asIssuer)
	}
	realm, ok := strings.CutPrefix(issuerURL.Path, "/realms/")
	if !ok || realm == "" || strings.Contains(realm, "/") {
		return nil, fmt.Errorf("mcp_server.issuer %q is not a Keycloak realm issuer", asIssuer)
	}

	signer, err := parseSigningKey(x.SigningKey)
	if err != nil {
		return nil, err
	}

	baseURL := strings.TrimRight(x.KeycloakURL, "/")
	if baseURL == "" {
		baseURL = issuerURL.Scheme + "://" + issuerURL.Host
	}

	return &Handler{
		asIssuer:      asIssuer,
		tokenEndpoint: asIssuer + "/protocol/openid-connect/token",
		trustedIssuer: trusted,
		emailDomains:  x.AllowedEmailDomains,
		clientID:      x.ClientID,
		ownIssuer:     OwnIssuer(cfg.Server.Host),
		// The protected resource (RFC 9728 metadata) and the endpoint itself.
		resources: []string{
			"https://" + strings.TrimSpace(cfg.Server.Host),
			"https://" + strings.TrimSpace(cfg.Server.Host) + "/mcp",
		},
		issuerKeys: newKeySource(strings.TrimRight(trusted, "/")+"/.well-known/openid-configuration", "issuer", trusted, public),
		clientKeys: newKeySource(ClaudeClientID, "client_id", ClaudeClientID, public),
		replay:     replayCache{rdb: rdb},
		keycloak: &keycloak{
			baseURL:      baseURL,
			exchangeURL:  asIssuer + "/protocol/openid-connect/token",
			realm:        realm,
			clientID:     x.ClientID,
			clientSecret: x.ClientSecret,
			http:         internal,
		},
		signer: signer,
		now:    time.Now,
		logger: logger,
	}, nil
}

// parseSigningKey accepts a PEM key or, for values that travel through
// ${ENV:...} (where a quoted YAML string folds newlines into spaces), the
// single-line base64 of its DER (SEC 1 or PKCS #8).
// OwnIssuer is the iss of agentgram's assertions, which Keycloak's identity
// provider must have as its issuer (it requires a URL).
func OwnIssuer(host string) string {
	return "https://" + strings.TrimSpace(host) + "/oauth/xaa"
}

func parseSigningKey(value string) (jwk.Key, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, errors.New("mcp_server.xaa.signing_key is required")
	}

	var raw interface{}
	if block, _ := pem.Decode([]byte(value)); block != nil {
		raw = parsePrivateDER(block.Bytes)
	} else if der, err := base64.StdEncoding.DecodeString(value); err == nil {
		raw = parsePrivateDER(der)
	}

	ec, ok := raw.(*ecdsa.PrivateKey)
	if !ok || ec.Curve != elliptic.P256() {
		return nil, errors.New("mcp_server.xaa.signing_key must be an EC P-256 private key (PEM or base64 DER)")
	}
	key, err := jwk.FromRaw(ec)
	if err != nil {
		return nil, err
	}
	// Keycloak's hardcoded-key loader files the configured public key under
	// the kid of the assertion, so the assertion must carry one. The RFC 7638
	// thumbprint changes with the key, which also refreshes Keycloak's cache
	// on rotation.
	thumb, err := key.Thumbprint(crypto.SHA256)
	if err != nil {
		return nil, err
	}
	if err := key.Set(jwk.KeyIDKey, base64.RawURLEncoding.EncodeToString(thumb)); err != nil {
		return nil, err
	}
	return key, nil
}

func parsePrivateDER(der []byte) interface{} {
	if k, err := x509.ParseECPrivateKey(der); err == nil {
		return k
	}
	if k, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		return k
	}
	return nil
}

// oauthError is an RFC 6749 §5.2 error answer. reason is only logged.
type oauthError struct {
	status int
	code   string
	reason string
	err    error
}

func (e *oauthError) Error() string { return e.code + ": " + e.reason }

func reject(status int, code, reason string, err error) *oauthError {
	return &oauthError{status: status, code: code, reason: reason, err: err}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, reject(http.StatusMethodNotAllowed, "invalid_request", "method", nil))
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxFormSize)
	if err := r.ParseForm(); err != nil {
		h.fail(w, reject(http.StatusBadRequest, "invalid_request", "form", err), "")
		return
	}

	tok, subject, err := h.exchange(r.Context(), r.PostForm)
	if err != nil {
		var oe *oauthError
		if !errors.As(err, &oe) {
			oe = reject(http.StatusServiceUnavailable, "temporarily_unavailable", "internal", err)
		}
		h.fail(w, oe, subject)
		return
	}

	h.logger.Info("xaa: token issued", zap.String("result", "issued"), zap.String("email", subject))
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	_ = json.NewEncoder(w).Encode(tok)
}

// exchange runs the whole grant. The returned subject (email) is for logs.
func (h *Handler) exchange(ctx context.Context, form url.Values) (tokenResponse, string, error) {
	var none tokenResponse
	now := h.now()

	if form.Get("grant_type") != grantTypeJWTBearer {
		return none, "", reject(http.StatusBadRequest, "unsupported_grant_type", "grant_type", nil)
	}

	clientID := form.Get("client_id")
	if clientID != ClaudeClientID {
		return none, "", reject(http.StatusUnauthorized, "invalid_client", "unknown client_id", nil)
	}
	if resource := form.Get("resource"); resource != "" && !h.isOurResource(resource) {
		return none, "", reject(http.StatusBadRequest, "invalid_target", "resource is not agentgram", nil)
	}
	releaseClient, err := h.authenticateClient(ctx, form, clientID, now)
	if err != nil {
		return none, "", err
	}

	email, releaseIDJAG, err := h.verifyIDJAG(ctx, form.Get("assertion"), clientID, now)
	if err != nil {
		releaseClient()
		return none, email, err
	}

	tok, err := h.issue(ctx, email, now)
	var oe *oauthError
	if errors.As(err, &oe) && oe.status >= 500 {
		// Our failure, not the assertions': let Claude retry with them.
		releaseClient()
		releaseIDJAG()
	}
	return tok, email, err
}

func (h *Handler) isOurResource(resource string) bool {
	resource = strings.TrimRight(resource, "/")
	for _, r := range h.resources {
		if resource == r {
			return true
		}
	}
	return false
}

// issue finds the user, links it and trades agentgram's assertion for a token.
func (h *Handler) issue(ctx context.Context, email string, now time.Time) (tokenResponse, error) {
	var none tokenResponse

	userID, err := h.keycloak.userIDByEmail(ctx, email)
	if errors.Is(err, errUnknownUser) {
		return none, reject(http.StatusBadRequest, "invalid_grant", "unknown user", err)
	}
	if err != nil {
		return none, reject(http.StatusServiceUnavailable, "temporarily_unavailable", "user lookup", err)
	}
	if err := h.keycloak.link(ctx, userID, email); err != nil {
		return none, reject(http.StatusServiceUnavailable, "temporarily_unavailable", "link user", err)
	}

	assertion, err := h.sign(userID, now)
	if err != nil {
		return none, reject(http.StatusServiceUnavailable, "temporarily_unavailable", "sign assertion", err)
	}

	tok, err := h.keycloak.exchange(ctx, assertion)
	var kcErr *keycloakError
	// A 400 is Keycloak refusing this user's grant; 401/403/429 are about our
	// client or load, which Claude should not take as permanent.
	if errors.As(err, &kcErr) && kcErr.status == http.StatusBadRequest {
		return none, reject(http.StatusBadRequest, "invalid_grant", "keycloak refused the exchange", err)
	}
	if err != nil {
		return none, reject(http.StatusServiceUnavailable, "temporarily_unavailable", "keycloak exchange", err)
	}

	// Claude does not use refresh tokens for this grant; never pass one on.
	return tokenResponse{AccessToken: tok.AccessToken, TokenType: tok.TokenType, ExpiresIn: tok.ExpiresIn, Scope: tok.Scope}, nil
}

// authenticateClient checks private_key_jwt (RFC 7523 §2.2) with the keys of
// Claude's CIMD document.
func (h *Handler) authenticateClient(ctx context.Context, form url.Values, clientID string, now time.Time) (func(), error) {
	if form.Get("client_assertion_type") != clientAssertionType || form.Get("client_assertion") == "" {
		return nil, reject(http.StatusUnauthorized, "invalid_client", "client authentication missing", nil)
	}

	tok, err := verifySigned(ctx, form.Get("client_assertion"), h.clientKeys, "", now,
		jwt.WithIssuer(clientID), jwt.WithSubject(clientID))
	if errors.Is(err, errKeysUnavailable) {
		return nil, reject(http.StatusServiceUnavailable, "temporarily_unavailable", "client keys", err)
	}
	if err != nil {
		return nil, reject(http.StatusUnauthorized, "invalid_client", "client assertion", err)
	}
	if !containsAudience(tok, h.tokenEndpoint, h.asIssuer) {
		return nil, reject(http.StatusUnauthorized, "invalid_client", "client assertion audience", nil)
	}
	release, err := h.replay.firstUse(ctx, "client", clientID, tok.JwtID(), tok.Expiration(), now)
	if err != nil {
		if errors.Is(err, errReplayUnavailable) {
			return nil, reject(http.StatusServiceUnavailable, "temporarily_unavailable", "replay check", err)
		}
		return nil, reject(http.StatusUnauthorized, "invalid_client", "client assertion replayed", err)
	}
	return release, nil
}

// verifyIDJAG applies Claude's validation list for an ID-JAG and returns the
// user's email.
func (h *Handler) verifyIDJAG(ctx context.Context, raw, clientID string, now time.Time) (string, func(), error) {
	if raw == "" {
		return "", nil, reject(http.StatusBadRequest, "invalid_request", "assertion missing", nil)
	}

	// The issuer is checked before any key is fetched.
	unverified, err := jwt.ParseInsecure([]byte(raw))
	if err != nil || !sameIdentifier(unverified.Issuer(), h.trustedIssuer) {
		return "", nil, reject(http.StatusBadRequest, "invalid_grant", "untrusted issuer", err)
	}

	tok, err := verifySigned(ctx, raw, h.issuerKeys, idJAGType, now,
		jwt.WithRequiredClaim(jwt.SubjectKey))
	if errors.Is(err, errKeysUnavailable) {
		return "", nil, reject(http.StatusServiceUnavailable, "temporarily_unavailable", "issuer keys", err)
	}
	if err != nil {
		return "", nil, reject(http.StatusBadRequest, "invalid_grant", "assertion", err)
	}

	if aud, ok := singleAudience(tok); !ok || aud != h.asIssuer {
		return "", nil, reject(http.StatusBadRequest, "invalid_grant", "audience", nil)
	}
	if stringClaim(tok, "client_id") != clientID {
		return "", nil, reject(http.StatusBadRequest, "invalid_grant", "client_id claim", nil)
	}
	// Optional, but when present it must be one string naming agentgram: any
	// other shape (an array, a number) is refused rather than skipped.
	if raw, ok := tok.Get("resource"); ok {
		if resource, isString := raw.(string); !isString || !h.isOurResource(resource) {
			return "", nil, reject(http.StatusBadRequest, "invalid_target", "resource claim is not agentgram", nil)
		}
	}

	email := stringClaim(tok, "email")
	if !emailAllowed(email, h.emailDomains) {
		return email, nil, reject(http.StatusBadRequest, "invalid_grant", "email domain", nil)
	}

	release, err := h.replay.firstUse(ctx, "idjag", h.trustedIssuer, tok.JwtID(), tok.Expiration(), now)
	if err != nil {
		if errors.Is(err, errReplayUnavailable) {
			return email, nil, reject(http.StatusServiceUnavailable, "temporarily_unavailable", "replay check", err)
		}
		return email, nil, reject(http.StatusBadRequest, "invalid_grant", "assertion replayed", err)
	}
	return email, release, nil
}

// sign builds agentgram's assertion for Keycloak's JWT authorization grant.
func (h *Handler) sign(userID string, now time.Time) (string, error) {
	tok, err := jwt.NewBuilder().
		Issuer(h.ownIssuer).
		Subject(userID).
		Audience([]string{h.asIssuer}).
		IssuedAt(now).
		Expiration(now.Add(ownAssertionLifetime)).
		JwtID(uuid.NewString()).
		Build()
	if err != nil {
		return "", err
	}
	signed, err := jwt.Sign(tok, jwt.WithKey(jwa.ES256, h.signer))
	if err != nil {
		return "", err
	}
	return string(signed), nil
}

func (h *Handler) fail(w http.ResponseWriter, e *oauthError, email string) {
	fields := []zap.Field{zap.String("result", "rejected"), zap.String("error", e.code), zap.String("reason", e.reason)}
	if email != "" {
		fields = append(fields, zap.String("email", email))
	}
	if e.err != nil {
		fields = append(fields, zap.Error(e.err))
	}
	if e.status >= 500 {
		h.logger.Error("xaa: exchange failed", fields...)
	} else {
		h.logger.Warn("xaa: exchange rejected", fields...)
	}
	writeError(w, e)
}

func writeError(w http.ResponseWriter, e *oauthError) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(e.status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": e.code})
}
