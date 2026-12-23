package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/dfradehubs/agentgram-api/internal/agents"
	"github.com/dfradehubs/agentgram-api/internal/audit"
	"github.com/dfradehubs/agentgram-api/internal/auth"
	"github.com/dfradehubs/agentgram-api/internal/config"
	lf "github.com/dfradehubs/agentgram-api/internal/langfuse"
	"github.com/dfradehubs/agentgram-api/internal/mcp"
	"github.com/dfradehubs/agentgram-api/internal/middleware"
	"github.com/dfradehubs/agentgram-api/internal/models"
	"github.com/dfradehubs/agentgram-api/internal/orchestrator"
	"github.com/dfradehubs/agentgram-api/internal/proxy"
	"github.com/dfradehubs/agentgram-api/internal/repository"
	"github.com/dfradehubs/agentgram-api/internal/service"
	appsettings "github.com/dfradehubs/agentgram-api/internal/settings"
	"github.com/dfradehubs/agentgram-api/internal/store"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

// Handler is the HTTP handler for MCP protocol requests
type Handler struct {
	server         *Server
	registry       *agents.Registry
	mcpRegistry    *mcp.Registry
	proxy          *proxy.Proxy
	sessionStore   store.SessionStore
	userService    *service.UserService
	groupRepo      repository.GroupRepository
	oidcClient     *auth.OIDCClient
	langfuseTracer *lf.Tracer
	cfg            *config.Config
	oauth2Mgr      *mcp.OAuth2Manager
	mcpRepo        repository.MCPServerRepository
	userHeaders    *mcp.UserHeaderResolver
	warmTimeout    time.Duration
	// warming maps each server with a tools/list handshake in flight to a
	// channel closed when it ends.
	warming           sync.Map
	moderator         *orchestrator.Moderator
	moderatorResolver *orchestrator.ModeratorResolver
	settings          *appsettings.Service
	auditRepo         repository.AuditEventRepository
	adminRouter       http.Handler
	toolsetRepo       repository.ToolsetRepository
	logger            *zap.Logger
}

// SetToolsetRepo enables the /mcp/t/<toolset> endpoints.
func (h *Handler) SetToolsetRepo(repo repository.ToolsetRepository) {
	h.toolsetRepo = repo
}

// HandleToolsetMCP handles POST /mcp/t/{toolset}: the MCP endpoint narrowed to
// an admin-defined toolset. Authentication, sessions and every permission are
// the same as /mcp; only the catalog is smaller.
func (h *Handler) HandleToolsetMCP(w http.ResponseWriter, r *http.Request) {
	toolset, ok := h.lookupToolset(w, r)
	if !ok {
		return
	}
	view := toolViewFrom(r.Context())
	view.Toolset = toolset
	h.HandleMCP(w, r.WithContext(withToolView(r.Context(), view)))
}

// lookupToolset resolves the {toolset} URL parameter, answering 404 itself.
func (h *Handler) lookupToolset(w http.ResponseWriter, r *http.Request) (*models.Toolset, bool) {
	id := chi.URLParam(r, "toolset")
	if h.toolsetRepo == nil || models.ValidateToolsetID(id) != nil {
		h.writeJSON(w, http.StatusNotFound, h.server.MarshalError(nil, errCodeInvalidRequest, "toolset not found"))
		return nil, false
	}
	toolset, err := h.toolsetRepo.Get(r.Context(), id)
	switch {
	case errors.Is(err, repository.ErrNotFound) || (err == nil && toolset == nil):
		h.writeJSON(w, http.StatusNotFound, h.server.MarshalError(nil, errCodeInvalidRequest, "toolset not found"))
		return nil, false
	case err != nil:
		h.logger.Error("toolset lookup failed", zap.String("toolset", id), zap.Error(err))
		h.writeJSON(w, http.StatusInternalServerError, h.server.MarshalError(nil, errCodeInternal, "toolset lookup failed"))
		return nil, false
	}
	return toolset, true
}

// searchThreshold is the mcp_search_mode_threshold runtime setting (0 = off).
func (h *Handler) searchThreshold() int {
	if h.settings == nil {
		return 0
	}
	return h.settings.Int(appsettings.KeyMCPSearchThreshold)
}

// SetAdminRouter wires the admin HTTP router so the administration tools can
// replay requests against it. Without it, no admin tool is advertised or served.
// Called from route setup once the admin router exists (the same pattern as
// SetAudit), because that happens after this handler is built.
func (h *Handler) SetAdminRouter(router http.Handler) {
	h.adminRouter = router
	h.server.adminEnabled = router != nil
}

// NewHandler creates a new MCP HTTP handler
func NewHandler(
	registry *agents.Registry,
	mcpRegistry *mcp.Registry,
	sessionStore store.SessionStore,
	userService *service.UserService,
	groupRepo repository.GroupRepository,
	skillRepo repository.SkillRepository,
	oidcClient *auth.OIDCClient,
	cfg *config.Config,
	logger *zap.Logger,
	lfTracer *lf.Tracer,
	oauth2Mgr *mcp.OAuth2Manager,
	mcpRepo repository.MCPServerRepository,
	llmRepo repository.LLMModelRepository,
	settingsService *appsettings.Service,
	auditRepo repository.AuditEventRepository,
	rdb *redis.Client,
) *Handler {
	srv := NewServer(registry, mcpRegistry, userService, groupRepo, skillRepo, logger)
	if rdb != nil {
		srv.sessions = NewSessionStore(rdb, logger)
	}
	return &Handler{
		server:            srv,
		registry:          registry,
		mcpRegistry:       mcpRegistry,
		proxy:             proxy.NewProxy(logger),
		sessionStore:      sessionStore,
		userService:       userService,
		groupRepo:         groupRepo,
		oidcClient:        oidcClient,
		langfuseTracer:    lfTracer,
		cfg:               cfg,
		oauth2Mgr:         oauth2Mgr,
		mcpRepo:           mcpRepo,
		userHeaders:       mcp.NewUserHeaderResolver(oauth2Mgr, mcpRepo, logger),
		moderatorResolver: orchestrator.NewModeratorResolver(llmRepo, lfTracer, logger),
		settings:          settingsService,
		auditRepo:         auditRepo,
		logger:            logger,
	}
}

// HandleMCP handles POST /mcp — the main MCP protocol endpoint
func (h *Handler) HandleMCP(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil {
		h.writeUnauthorized(w)
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		h.writeJSON(w, http.StatusBadRequest, h.server.MarshalError(nil, errCodeParse, "failed to read body"))
		return
	}

	userEmail := claims.GetEmail()
	userGroups := claims.GetGroups()

	// The catalog this request sees: an optional toolset (set by
	// HandleToolsetMCP) and an optional explicit tool mode (?mode= or header).
	view := toolViewFrom(r.Context())
	view.Mode = requestedToolMode(r)
	r = r.WithContext(withToolView(r.Context(), view))

	var req jsonRPCRequest
	if err := json.Unmarshal(body, &req); err != nil {
		h.writeJSON(w, http.StatusOK, h.server.MarshalError(nil, errCodeParse, "parse error"))
		return
	}
	if req.JSONRPC != "2.0" {
		h.writeJSON(w, http.StatusOK, h.server.MarshalError(req.ID, errCodeInvalidRequest, "invalid jsonrpc version"))
		return
	}

	if req.Method == "initialize" {
		h.handleInitialize(w, r, body, userEmail, userGroups)
		return
	}

	mcpSessionID := r.Header.Get("Mcp-Session-Id")
	if mcpSessionID != "" && !h.sessionKnown(r.Context(), mcpSessionID, userEmail) {
		// The spec's 404 makes the client open a new session on its own instead
		// of the user having to reconnect the server by hand.
		h.writeJSON(w, http.StatusNotFound, h.server.MarshalError(req.ID, errCodeInvalidRequest, "session not found"))
		return
	}

	if req.Method == "tools/call" {
		h.handleToolsCall(w, r, req, userEmail, userGroups, mcpSessionID)
		return
	}

	if req.Method == "tools/list" {
		h.warmPerUserServers(r.Context(), userEmail, userGroups)
		h.writeJSON(w, http.StatusOK, h.server.HandleToolsList(req.ID, userEmail, userGroups, view, h.searchThreshold()))
		return
	}

	resp, err := h.server.HandleMessage(body, userEmail, userGroups)
	if err != nil {
		h.logger.Error("MCP message handling error", zap.Error(err))
		h.writeJSON(w, http.StatusInternalServerError, h.server.MarshalError(nil, errCodeInternal, "internal error"))
		return
	}

	// Notifications don't get a response
	if resp == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	h.writeJSON(w, http.StatusOK, resp)
}

// handleInitialize answers the handshake and opens a session owned by the caller.
// Without Redis the server still works, only without conversation continuity.
func (h *Handler) handleInitialize(w http.ResponseWriter, r *http.Request, body []byte, userEmail string, userGroups []string) {
	resp, err := h.server.HandleMessage(body, userEmail, userGroups)
	if err != nil {
		h.logger.Error("MCP initialize error", zap.Error(err))
		h.writeJSON(w, http.StatusInternalServerError, h.server.MarshalError(nil, errCodeInternal, "internal error"))
		return
	}

	// A caller without an email would share the empty owner with every other one.
	var sessionID string
	if userEmail != "" {
		sessionID, err = h.server.sessions.Create(r.Context(), userEmail)
		if err != nil {
			h.logger.Warn("MCP session not created, continuing without one", zap.String("user_email", userEmail), zap.Error(err))
		}
	}
	if sessionID != "" {
		w.Header().Set("Mcp-Session-Id", sessionID)
		h.logger.Info("MCP session initialized", zap.String("mcp_session_id", sessionID), zap.String("user_email", userEmail))
	}
	h.writeJSON(w, http.StatusOK, resp)
}

// sessionKnown reports whether the session exists and belongs to the caller. A
// Redis error lets the request through: the session only carries continuity,
// and rejecting it would send the client into an initialize loop while Redis
// is down.
func (h *Handler) sessionKnown(ctx context.Context, sessionID, userEmail string) bool {
	if !isSessionID(sessionID) {
		return false
	}
	known, err := h.server.sessions.Lookup(ctx, sessionID, userEmail)
	if err != nil {
		h.logger.Warn("MCP session lookup failed, accepting the request", zap.String("mcp_session_id", sessionID), zap.Error(err))
		return true
	}
	return known
}

// defaultWarmTimeout bounds how long tools/list waits for per-user MCP servers
// to handshake. A server still initializing is listed on the next tools/list.
const defaultWarmTimeout = 3 * time.Second

// warmPerUserServers handshakes, with the caller's credentials, the per-user MCP
// servers this replica has not made ready yet. They start disconnected on every
// pod, so without it tools/list would depend on which replica answered. It
// waits at most warmTimeout, so a hanging backend can't hold every tools/list;
// the handshakes it leaves running finish in the background.
func (h *Handler) warmPerUserServers(ctx context.Context, userEmail string, userGroups []string) {
	if h.mcpRegistry == nil || h.userHeaders == nil {
		return
	}
	// The handshakes may outlive the request; they keep its identity values.
	ctx = context.WithoutCancel(ctx)
	var wg sync.WaitGroup
	for _, server := range h.mcpRegistry.List() {
		if !server.IsPerUser() || server.IsReady() || !mcp.HasAccess(server, userEmail, userGroups) {
			continue
		}
		wg.Add(1)
		go func(info *mcp.ServerInfo) {
			defer wg.Done()
			headers, _ := h.userHeaders.Resolve(ctx, info, userEmail, userGroups)
			if headers == nil {
				return
			}
			h.warmServer(info, headers)
		}(server)
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	timeout := h.warmTimeout
	if timeout == 0 {
		timeout = defaultWarmTimeout
	}
	select {
	case <-done:
	case <-time.After(timeout):
		h.logger.Warn("tools/list stopped waiting for per-user MCP servers", zap.Duration("timeout", timeout))
	}
}

// warmServer makes one server ready. A call that finds a handshake in flight
// waits for it instead of queuing another against a backend that may be
// hanging. If that handshake failed, possibly on its caller's credentials, the
// waiter tries once with its own: each failure costs one more handshake at
// most, not one per waiting caller.
func (h *Handler) warmServer(info *mcp.ServerInfo, headers map[string]string) {
	const maxAttempts = 2
	for attempt := 0; attempt < maxAttempts && !info.IsReady(); attempt++ {
		done := make(chan struct{})
		// Keyed by the ServerInfo, not its ID: a config change replaces it, and the
		// new one must not wait on the old one's handshake.
		if inFlight, loaded := h.warming.LoadOrStore(info, done); loaded {
			<-inFlight.(chan struct{})
			continue
		}
		h.initialize(info, headers, done)
		return
	}
}

func (h *Handler) initialize(info *mcp.ServerInfo, headers map[string]string, done chan struct{}) {
	defer close(done)
	defer h.warming.Delete(info)
	if err := h.mcpRegistry.EnsureInitialized(info, headers); err != nil {
		h.logger.Warn("per-user MCP server init on tools/list failed",
			zap.String("server_id", info.ID()), zap.Error(err))
	}
}

// HandleGet answers GET /mcp. The server sends no server-initiated messages, so
// it offers no standalone SSE stream: the spec's 405 tells the client so, and no
// idle connection is left open for a pod rotation to cut.
func (h *Handler) HandleGet(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Allow", "POST, DELETE")
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
}

// HandleSessionTerminate handles DELETE /mcp: the client ends its session.
func (h *Handler) HandleSessionTerminate(w http.ResponseWriter, r *http.Request) {
	sessionID := r.Header.Get("Mcp-Session-Id")
	claims := middleware.GetUserFromContext(r.Context())
	if sessionID != "" && claims != nil {
		if err := h.server.sessions.Delete(r.Context(), sessionID, claims.GetEmail()); err != nil {
			h.logger.Warn("failed to delete MCP session", zap.String("mcp_session_id", sessionID), zap.Error(err))
		}
	}
	w.WriteHeader(http.StatusOK)
}

// mcpBaseScopes is the scope set always advertised to MCP clients via both
// oauth-protected-resource (RFC 9728) and oauth-authorization-server (RFC 8414).
// Kept in one place so both metadata endpoints stay in sync — clients rely on
// the AS metadata for scopes_supported, so any drift breaks authorization UX.
// These are required for the gateway to work: groups drives permissions and
// email drives identity. Deployments add their own scopes via
// mcp_server.extra_scopes (see supportedScopes).
var mcpBaseScopes = []string{"openid", "profile", "email", "groups", "offline_access"}

// supportedScopes returns the scopes advertised to MCP clients: the required
// base set plus any deployment-specific extras from mcp_server.extra_scopes.
// The common extra is a Keycloak client scope carrying an audience mapper
// (e.g. "mcp:custom-audience") so that strict clients like Claude — which only
// request scopes advertised in the metadata — get a token whose `aud` the
// upstream agent (ADK) accepts. Duplicates are dropped so a redundant base
// scope in config doesn't appear twice.
func (h *Handler) supportedScopes() []string {
	var extra []string
	if h.cfg != nil {
		extra = h.cfg.MCPServer.ExtraScopes
	}
	scopes := make([]string, 0, len(mcpBaseScopes)+len(extra))
	seen := make(map[string]struct{}, len(mcpBaseScopes)+len(extra))
	for _, s := range append(append([]string{}, mcpBaseScopes...), extra...) {
		if s == "" {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		scopes = append(scopes, s)
	}
	return scopes
}

// authServerMetadataTimeout bounds the upstream fetch to the Keycloak openid-configuration.
const authServerMetadataTimeout = 5 * time.Second

func (h *Handler) getIssuer() string {
	if h.cfg == nil {
		return ""
	}

	issuer := h.cfg.MCPServer.Issuer
	if issuer == "" {
		issuer = h.cfg.Auth.Keycloak.Issuer
	}

	if issuer == "" {
		return ""
	}

	// Ensure the issuer has an absolute scheme to pass SDK URL parsing checks
	if !strings.HasPrefix(issuer, "http://") && !strings.HasPrefix(issuer, "https://") {
		if strings.Contains(issuer, "localhost") || strings.Contains(issuer, "127.0.0.1") {
			issuer = "http://" + issuer
		} else {
			issuer = "https://" + issuer
		}
	}

	return issuer
}

// HandleResourceMetadata handles GET /.well-known/oauth-protected-resource and the
// path-based variants (e.g. /.well-known/oauth-protected-resource/mcp) per RFC 9728.
// The resource identifier stays at the host root for backwards compatibility:
// existing clients have tokens whose audience matches "https://host" and would
// break if we started advertising a path-suffixed resource.
func (h *Handler) HandleResourceMetadata(w http.ResponseWriter, r *http.Request) {
	// Advertise the REAL authorization server (the configured issuer), not this
	// host. Clients follow authorization_servers[0] to fetch the AS metadata
	// (RFC 8414); if we point them at ourselves they get a document whose
	// "issuer" belongs to the IdP, and RFC 8414 §3.3 requires the issuer to be
	// identical to the one the well-known URI was built from — precisely to
	// stop authorization-server mix-up and impersonation (§6.2). Spec-strict
	// clients MUST reject it: Codex CLI fails with "OAuth authorization server
	// issuer does not match authorization metadata origin" before the browser
	// ever opens.
	//
	// Client registration (pre-registered client, CIMD, DCR) is entirely the
	// authorization server's business: clients read its RFC 8414 document.
	resource := fmt.Sprintf("https://%s", r.Host)

	authServer := strings.TrimRight(h.getIssuer(), "/")
	if authServer == "" {
		// No issuer configured: nothing else we could point at.
		authServer = resource
	}

	metadata := map[string]interface{}{
		"resource":              resource,
		"authorization_servers": []string{authServer},
		"scopes_supported":      h.supportedScopes(),
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	json.NewEncoder(w).Encode(metadata)
}

// HandleAuthServerMetadata handles GET /.well-known/oauth-authorization-server and
// its path-based variants per RFC 8414 Section 3. Some MCP clients probe this
// location on the resource server host rather than following the
// authorization_servers pointer from oauth-protected-resource, and ignore the
// protected-resource scopes_supported if they can't find an AS metadata
// document locally. We proxy Keycloak's openid-configuration so clients get
// the real authorization/token endpoints, and override scopes_supported with
// our advertised list to keep both metadata documents aligned.
func (h *Handler) HandleAuthServerMetadata(w http.ResponseWriter, r *http.Request) {
	issuer := strings.TrimRight(h.getIssuer(), "/")
	if issuer == "" {
		http.Error(w, "authorization server not configured", http.StatusServiceUnavailable)
		return
	}

	// Never publish someone else's issuer under our origin. Serving it makes
	// this endpoint indistinguishable from an authorization-server mix-up
	// attack (RFC 8414 §3.3, §6.2), and strict clients abort discovery instead
	// of following the document. A 404 is the honest answer: we are a resource
	// server, and oauth-protected-resource already names the real AS.
	if !issuerServedByHost(issuer, r.Host) {
		h.writeAuthServerMetadataNotFound(w, issuer)
		return
	}

	metadata, err := h.fetchIssuerMetadata(r.Context(), issuer)
	if err != nil {
		h.logger.Warn("failed to fetch issuer metadata, serving minimal fallback",
			zap.String("issuer", issuer),
			zap.Error(err))
		metadata = map[string]interface{}{
			"issuer":                                issuer,
			"authorization_endpoint":                issuer + "/protocol/openid-connect/auth",
			"token_endpoint":                        issuer + "/protocol/openid-connect/token",
			"response_types_supported":              []string{"code"},
			"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
			"token_endpoint_auth_methods_supported": []string{"none", "client_secret_post", "client_secret_basic"},
			"code_challenge_methods_supported":      []string{"S256"},
		}
	}

	metadata["scopes_supported"] = h.supportedScopes()

	// We don't offer mTLS-bound endpoints, so the field is misleading.
	delete(metadata, "mtls_endpoint_aliases")

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	json.NewEncoder(w).Encode(metadata)
}

// issuerServedByHost reports whether the configured issuer lives on this host,
// i.e. whether we may legitimately publish RFC 8414 metadata for it under our
// own origin. Only the host is compared: the scheme is fixed by the well-known
// URL and the path is what RFC 8414 §3 turns into the well-known path.
func issuerServedByHost(issuer, host string) bool {
	if host == "" {
		return false
	}

	u, err := url.Parse(issuer)
	if err != nil {
		return false
	}

	return strings.EqualFold(u.Host, host)
}

// canonicalAuthServerMetadataURL builds the RFC 8414 §3.1 well-known URL for an
// issuer: the path component is inserted between /.well-known/<type> and the
// rest, so https://idp/realms/x becomes
// https://idp/.well-known/oauth-authorization-server/realms/x.
func canonicalAuthServerMetadataURL(issuer string) string {
	u, err := url.Parse(issuer)
	if err != nil || u.Host == "" {
		return ""
	}

	path := strings.Trim(u.Path, "/")
	metadataPath := "/.well-known/oauth-authorization-server"
	if path != "" {
		metadataPath += "/" + path
	}

	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: metadataPath}).String()
}

// writeAuthServerMetadataNotFound answers a probe for AS metadata we must not
// serve, naming where the real document lives so a client (or a human reading
// curl output) can follow it.
func (h *Handler) writeAuthServerMetadataNotFound(w http.ResponseWriter, issuer string) {
	body := map[string]interface{}{
		"error":             "not_found",
		"error_description": "this host is a protected resource, not an authorization server; see the authorization_servers entry in /.well-known/oauth-protected-resource",
		"issuer":            issuer,
	}
	if canonical := canonicalAuthServerMetadataURL(issuer); canonical != "" {
		body["authorization_server_metadata"] = canonical
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.WriteHeader(http.StatusNotFound)
	json.NewEncoder(w).Encode(body)
}

// fetchIssuerMetadata retrieves the raw openid-configuration JSON from the
// authorization server and decodes it into a generic map to preserve every
// field the upstream advertises (jwks_uri, grant_types_supported, etc.).
func (h *Handler) fetchIssuerMetadata(ctx context.Context, issuer string) (map[string]interface{}, error) {
	metadataURL := issuer + "/.well-known/openid-configuration"

	fetchCtx, cancel := context.WithTimeout(ctx, authServerMetadataTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, metadataURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build metadata request: %w", err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %w", metadataURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, metadataURL)
	}

	var metadata map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&metadata); err != nil {
		return nil, fmt.Errorf("decode metadata: %w", err)
	}
	return metadata, nil
}

// handleToolsCall handles the tools/call MCP method
func (h *Handler) handleToolsCall(w http.ResponseWriter, r *http.Request, req jsonRPCRequest, userEmail string, userGroups []string, mcpSessionID string) {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		h.writeJSON(w, http.StatusOK, h.server.MarshalError(req.ID, errCodeInvalidParams, "invalid params"))
		return
	}

	// Meta tools of progressive discovery. Always callable: they only ever
	// reach tools the caller could call directly.
	switch params.Name {
	case searchToolName:
		h.handleSearchTools(w, r, req, params.Arguments, userEmail, userGroups)
		return
	case callToolName:
		h.handleCallTool(w, r, req, params.Arguments, userEmail, userGroups, mcpSessionID)
		return
	}

	// A toolset endpoint serves only its own tools, by name too.
	if view := toolViewFrom(r.Context()); view.Toolset != nil && !view.Toolset.Allows(params.Name) {
		h.writeJSON(w, http.StatusOK, h.server.MarshalError(req.ID, errCodeInvalidParams, fmt.Sprintf("unknown tool: %s", params.Name)))
		return
	}

	// Handle list_agents utility tool
	if params.Name == "list_agents" {
		agentsList := h.server.ListAccessibleAgents(userEmail, userGroups)
		data, _ := json.MarshalIndent(agentsList, "", "  ")
		h.writeJSON(w, http.StatusOK, h.server.MarshalToolResult(req.ID, string(data), false))
		return
	}

	// Handle MCP server tool calls (mcp_{serverID}__{toolName})
	if serverID, mcpToolName, ok := GetMCPToolFromName(params.Name); ok {
		h.handleMCPToolCall(w, r, req, serverID, mcpToolName, params.Arguments, userEmail, userGroups, mcpSessionID)
		return
	}

	// Group tools have a namespace disjoint from ask_<agentID>, so routing does
	// not depend on database existence or precedence tricks.
	if groupID, ok := GetGroupIDFromToolName(params.Name); ok {
		h.handleGroupToolCall(w, r, req, groupID, params.Arguments, userEmail, userGroups, mcpSessionID)
		return
	}

	// Skill tools return the skill's instruction content directly (no proxy).
	if skillID, ok := GetSkillIDFromToolName(params.Name); ok {
		h.handleSkillToolCall(w, r, req, skillID, userEmail, userGroups)
		return
	}

	// Administration tools replay the request against the admin HTTP router, which
	// keeps validation, role gating and auditing in one place.
	if strings.HasPrefix(params.Name, adminToolPrefix) {
		h.handleAdminToolCall(w, r, req, params.Name, params.Arguments)
		return
	}

	// Extract agent ID from tool name
	agentID, ok := GetAgentIDFromToolName(params.Name)
	if !ok {
		h.writeJSON(w, http.StatusOK, h.server.MarshalError(req.ID, errCodeInvalidParams, fmt.Sprintf("unknown tool: %s", params.Name)))
		return
	}

	// Parse tool arguments
	var args struct {
		Question  string `json:"question"`
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(params.Arguments, &args); err != nil {
		h.writeJSON(w, http.StatusOK, h.server.MarshalError(req.ID, errCodeInvalidParams, "invalid arguments"))
		return
	}

	if args.Question == "" {
		h.writeJSON(w, http.StatusOK, h.server.MarshalError(req.ID, errCodeInvalidParams, "question is required"))
		return
	}

	// Look up the agent
	agent, err := h.registry.Get(agentID)
	if err != nil {
		h.writeJSON(w, http.StatusOK, h.server.MarshalError(req.ID, errCodeInvalidParams, fmt.Sprintf("agent not found: %s", agentID)))
		return
	}

	// Verify permissions
	isAdmin, _ := h.userService.IsAdmin(r.Context(), userEmail, userGroups)
	if !isAdmin {
		inheritedMap, _ := h.groupRepo.GetAllInheritedPermissions(r.Context())
		inherited := inheritedMap[agentID]
		if !agents.HasAccessWithInherited(agent, userEmail, userGroups, inherited) {
			h.writeJSON(w, http.StatusOK, h.server.MarshalToolResult(req.ID, "Access denied to this agent", true))
			return
		}
	}

	// Resolve session: use provided session_id, or look up from MCP session mapping
	sessionID := args.SessionID
	if sessionID == "" && mcpSessionID != "" {
		if sid, ok := h.server.sessions.GetAgentSession(r.Context(), mcpSessionID, userEmail, agentID); ok {
			sessionID = sid
		}
	}

	// Start Langfuse trace for the MCP agent call
	var lfTrace *lf.Trace
	if h.langfuseTracer != nil && h.langfuseTracer.Enabled() {
		lfTrace = h.langfuseTracer.StartTrace(r.Context(), "mcp:chat", userEmail, sessionID, map[string]interface{}{
			"agent_id":       agentID,
			"agent_name":     agent.Name,
			"agent_protocol": agent.Protocol,
			"source":         "mcp",
			"mcp_session_id": mcpSessionID,
		})
		lfTrace.SetInput(truncateString(args.Question, 1000))
	}

	// Start Langfuse span for the agent proxy call
	var agentSpan *lf.Span
	if lfTrace != nil && lfTrace.IsEnabled() {
		agentSpan = lfTrace.StartToolCall(fmt.Sprintf("proxy:%s", agentID), map[string]interface{}{
			"agent_name":     agent.Name,
			"agent_protocol": agent.Protocol,
			"question":       truncateString(args.Question, 1000),
		})
	}

	// Use SSE streaming response to send progress notifications while the agent works.
	// This prevents MCP client timeouts (default 60s) on long-running agent calls.
	// The MCP SDK resets its timeout when it receives notifications/progress events.
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	flusher, _ := w.(http.Flusher)
	flushSSE := func(data []byte) {
		fmt.Fprintf(w, "event: message\ndata: %s\n\n", data)
		if flusher != nil {
			flusher.Flush()
		}
	}

	// Run the agent call in a goroutine so we can send progress notifications
	type callResult struct {
		text      string
		sessionID string
		err       error
	}
	auditStart := time.Now()
	done := make(chan callResult, 1)
	go func() {
		result, resultSessionID, err := h.callAgent(r.Context(), agent, args.Question, sessionID, userEmail, userGroups)
		done <- callResult{text: result, sessionID: resultSessionID, err: err}
	}()

	// Send progress notifications every 15s to keep the MCP client timeout alive
	progressTicker := time.NewTicker(15 * time.Second)
	defer progressTicker.Stop()
	elapsedSeconds := 0

	var cr callResult
	waiting := true
	for waiting {
		select {
		case cr = <-done:
			waiting = false
		case <-progressTicker.C:
			elapsedSeconds += 15
			progressNotification := fmt.Sprintf(
				`{"jsonrpc":"2.0","method":"notifications/progress","params":{"progressToken":%s,"progress":%d,"message":"Agent %s is working... %ds elapsed"}}`,
				string(req.ID), elapsedSeconds, agentID, elapsedSeconds)
			flushSSE([]byte(progressNotification))
			h.logger.Debug("MCP progress notification sent",
				zap.String("agent_id", agentID),
				zap.Int("elapsed_seconds", elapsedSeconds))
		case <-r.Context().Done():
			// Client disconnected
			h.logger.Warn("MCP client disconnected during agent call",
				zap.String("agent_id", agentID))
			if agentSpan != nil {
				agentSpan.EndWithError(fmt.Errorf("client disconnected"))
			}
			if lfTrace != nil {
				lfTrace.End(false, "client disconnected")
			}
			return
		}
	}

	if cr.err != nil {
		h.logger.Error("MCP tools/call agent error",
			zap.String("agent_id", agentID),
			zap.String("user_email", userEmail),
			zap.Error(cr.err))
		if agentSpan != nil {
			agentSpan.EndWithError(cr.err)
		}
		if lfTrace != nil {
			lfTrace.End(false, cr.err.Error())
		}
		responseText := cr.text
		if responseText == "" {
			responseText = "Agent call failed. Please try again."
		} else {
			responseText += "\n\n---\n_Error: the agent response could not be completed._"
		}
		if cr.sessionID != "" {
			responseText += fmt.Sprintf("\n\n---\n[session_id: %s]", cr.sessionID)
		}
		if cr.sessionID != "" {
			h.server.sessions.SetAgentSession(r.Context(), mcpSessionID, userEmail, agentID, cr.sessionID)
		}
		h.recordAudit(&models.AuditEvent{
			UserEmail: userEmail, UserGroups: userGroups,
			ResourceType: models.AuditResourceAgent, ResourceID: agentID, ResourceName: agent.Name,
			Source: models.AuditSourceMCP, Client: r.UserAgent(), SessionID: cr.sessionID,
			Action: models.AuditActionChat,
			Prompt: args.Question, Response: cr.text,
			Status: "error", ErrorMsg: cr.err.Error(),
			DurationMs: int(time.Since(auditStart).Milliseconds()),
		})
		flushSSE(h.server.MarshalToolResult(req.ID, responseText, true))
		return
	}

	// End Langfuse agent span with response
	if agentSpan != nil {
		agentSpan.End(truncateString(cr.text, 2000))
	}

	// Store the agent session mapping for future calls
	if cr.sessionID != "" {
		h.server.sessions.SetAgentSession(r.Context(), mcpSessionID, userEmail, agentID, cr.sessionID)
	}

	// Build response text with session context
	responseText := cr.text
	if cr.sessionID != "" {
		responseText += fmt.Sprintf("\n\n---\n[session_id: %s]", cr.sessionID)
	}

	// End Langfuse trace with output
	if lfTrace != nil {
		lfTrace.End(true, truncateString(responseText, 2000))
	}

	h.recordAudit(&models.AuditEvent{
		UserEmail: userEmail, UserGroups: userGroups,
		ResourceType: models.AuditResourceAgent, ResourceID: agentID, ResourceName: agent.Name,
		Source: models.AuditSourceMCP, Client: r.UserAgent(), SessionID: cr.sessionID,
		Action: models.AuditActionChat,
		Prompt: args.Question, Response: cr.text, Status: "ok",
		DurationMs: int(time.Since(auditStart).Milliseconds()),
	})
	jsonResponse := h.server.MarshalToolResult(req.ID, responseText, false)
	h.logger.Info("MCP tools/call response",
		zap.String("agent_id", agentID),
		zap.Int("response_text_len", len(responseText)),
		zap.Int("json_response_bytes", len(jsonResponse)),
		zap.Int("elapsed_seconds", elapsedSeconds))
	flushSSE(jsonResponse)
}

// recordAudit truncates content per the runtime setting and records the audit
// event asynchronously. No-op when auditing isn't wired.
func (h *Handler) recordAudit(ev *models.AuditEvent) {
	if h.auditRepo == nil {
		return
	}
	audit.RecordEvent(h.auditRepo, ev, h.settings.Int(appsettings.KeyAuditMaxContentChars), h.logger)
}

// handleSearchTools answers search_tools over the caller's catalog in this view.
func (h *Handler) handleSearchTools(w http.ResponseWriter, r *http.Request, req jsonRPCRequest, arguments json.RawMessage, userEmail string, userGroups []string) {
	var args struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	if len(arguments) > 0 {
		if err := json.Unmarshal(arguments, &args); err != nil {
			h.writeJSON(w, http.StatusOK, h.server.MarshalError(req.ID, errCodeInvalidParams, "invalid arguments"))
			return
		}
	}
	h.warmPerUserServers(r.Context(), userEmail, userGroups)
	result := h.server.SearchTools(userEmail, userGroups, toolViewFrom(r.Context()), args.Query, args.Limit)
	data, _ := json.MarshalIndent(result, "", "  ")
	h.writeJSON(w, http.StatusOK, h.server.MarshalToolResult(req.ID, string(data), false))
}

// handleCallTool runs call_tool(name, arguments) as a regular tools/call of
// name, so every routing, permission, tool-policy and audit rule applies.
func (h *Handler) handleCallTool(w http.ResponseWriter, r *http.Request, req jsonRPCRequest, arguments json.RawMessage, userEmail string, userGroups []string, mcpSessionID string) {
	var args struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(arguments, &args); err != nil || args.Name == "" {
		h.writeJSON(w, http.StatusOK, h.server.MarshalError(req.ID, errCodeInvalidParams, "call_tool needs a tool name"))
		return
	}
	if isMetaTool(args.Name) {
		h.writeJSON(w, http.StatusOK, h.server.MarshalError(req.ID, errCodeInvalidParams, fmt.Sprintf("%s cannot be called through call_tool", args.Name)))
		return
	}
	if len(args.Arguments) == 0 || string(args.Arguments) == "null" {
		args.Arguments = json.RawMessage(`{}`)
	}
	inner, _ := json.Marshal(map[string]interface{}{"name": args.Name, "arguments": args.Arguments})
	h.handleToolsCall(w, r, jsonRPCRequest{JSONRPC: req.JSONRPC, ID: req.ID, Method: "tools/call", Params: inner}, userEmail, userGroups, mcpSessionID)
}

// handleSkillToolCall handles a tools/call for a skill tool. It returns the
// skill's stored instruction content verbatim after re-checking access.
func (h *Handler) handleSkillToolCall(w http.ResponseWriter, r *http.Request, req jsonRPCRequest, skillID, userEmail string, userGroups []string) {
	if h.server.skillRepo == nil {
		h.writeJSON(w, http.StatusOK, h.server.MarshalToolResult(req.ID, "Skills not available", true))
		return
	}

	skill, err := h.server.skillRepo.Get(r.Context(), skillID)
	if err != nil {
		h.writeJSON(w, http.StatusOK, h.server.MarshalError(req.ID, errCodeInvalidParams, fmt.Sprintf("skill not found: %s", skillID)))
		return
	}

	if !skill.HasAccess(userEmail, userGroups) {
		h.writeJSON(w, http.StatusOK, h.server.MarshalToolResult(req.ID, "Access denied to this skill", true))
		return
	}

	h.recordAudit(&models.AuditEvent{
		UserEmail:    userEmail,
		UserGroups:   userGroups,
		ResourceType: models.AuditResourceSkill,
		ResourceID:   skill.ID,
		ResourceName: skill.Name,
		Source:       models.AuditSourceMCP,
		Client:       r.UserAgent(),
		Action:       models.AuditActionSkillRead,
		Response:     skill.Content,
		Status:       "ok",
	})

	h.writeJSON(w, http.StatusOK, h.server.MarshalToolResult(req.ID, skill.Content, false))
}

// handleAdminToolCall handles a tools/call for an administration tool by
// replaying it against the admin HTTP router in-process. Authorization is the
// admin router's RoleGate, and its middleware records the operation in the audit
// log tagged as MCP-originated — nothing is re-implemented here.
func (h *Handler) handleAdminToolCall(w http.ResponseWriter, r *http.Request, req jsonRPCRequest, toolName string, arguments json.RawMessage) {
	tool, ok := lookupAdminTool(toolName)
	if !ok {
		h.writeJSON(w, http.StatusOK, h.server.MarshalError(req.ID, errCodeInvalidParams, fmt.Sprintf("unknown tool: %s", toolName)))
		return
	}

	args := map[string]interface{}{}
	if len(arguments) > 0 {
		if err := json.Unmarshal(arguments, &args); err != nil {
			h.writeJSON(w, http.StatusOK, h.server.MarshalError(req.ID, errCodeInvalidParams, "invalid arguments"))
			return
		}
	}

	text, isError := h.adminToolResult(r.Context(), tool, args, r.UserAgent())
	h.writeJSON(w, http.StatusOK, h.server.MarshalToolResult(req.ID, text, isError))
}

// handleMCPToolCall handles a tools/call for an MCP server tool.
// It forwards the call to the remote MCP server via the MCP client.
func (h *Handler) handleMCPToolCall(w http.ResponseWriter, r *http.Request, req jsonRPCRequest, serverID, toolName string, arguments json.RawMessage, userEmail string, userGroups []string, mcpSessionID string) {
	if h.mcpRegistry == nil {
		h.writeJSON(w, http.StatusOK, h.server.MarshalToolResult(req.ID, "MCP servers not available", true))
		return
	}

	server, err := h.mcpRegistry.Get(serverID)
	if err != nil || server == nil {
		h.writeJSON(w, http.StatusOK, h.server.MarshalError(req.ID, errCodeInvalidParams, fmt.Sprintf("MCP server not found: %s", serverID)))
		return
	}

	// Verify permissions
	if !mcp.HasAccess(server, userEmail, userGroups) {
		h.writeJSON(w, http.StatusOK, h.server.MarshalToolResult(req.ID, "Access denied to this MCP server", true))
		return
	}

	// Parse arguments into map
	var args map[string]interface{}
	if len(arguments) > 0 {
		if err := json.Unmarshal(arguments, &args); err != nil {
			h.writeJSON(w, http.StatusOK, h.server.MarshalError(req.ID, errCodeInvalidParams, "invalid arguments"))
			return
		}
	}

	extraHeaders, consentRequired := h.userHeaders.Resolve(r.Context(), server, userEmail, userGroups)
	if consentRequired {
		h.writeJSON(w, http.StatusOK, h.server.MarshalToolResult(req.ID, "OAuth2 authorization required. Please connect via the Agentgram web UI first.", true))
		return
	}

	// Lazy-initialize server if needed. Without the caller's own credential the
	// call would run on the client another user initialized.
	if server.GetConfig().IsPerUser() {
		if extraHeaders == nil {
			h.writeJSON(w, http.StatusOK, h.server.MarshalToolResult(req.ID, "No credential for this MCP server is configured for your user.", true))
			return
		}
		if err := h.mcpRegistry.EnsureInitialized(server, extraHeaders); err != nil {
			h.logger.Error("failed to initialize MCP server",
				zap.String("server_id", serverID),
				zap.Error(err))
			h.writeJSON(w, http.StatusOK, h.server.MarshalToolResult(req.ID, "MCP server initialization failed", true))
			return
		}
	}

	// The server's tool policy: a tool hidden from tools/list must not be
	// callable by name either, and argument constraints apply to the call. It
	// runs after the lazy initialization because the read-only check needs the
	// upstream readOnlyHint, which is unknown until the tools are listed.
	if decision := server.ToolAccess(toolName, args, userEmail, userGroups); !decision.Allowed {
		h.logger.Warn("MCP tool call denied by tool policy",
			zap.String("server_id", serverID),
			zap.String("tool", toolName),
			zap.String("user_email", userEmail),
			zap.String("reason", decision.Reason))
		h.recordAudit(&models.AuditEvent{
			UserEmail: userEmail, UserGroups: userGroups,
			ResourceType: models.AuditResourceMCP, ResourceID: serverID, ResourceName: server.GetConfig().Name,
			Source: models.AuditSourceMCP, Client: r.UserAgent(), SessionID: mcpSessionID,
			Action: models.AuditActionMCPTool, Prompt: toolName,
			ToolCalls: []models.AuditToolCall{{Name: toolName, Arguments: string(arguments)}},
			Status:    models.AuditStatusDenied, ErrorType: models.AuditErrorToolPolicy, ErrorMsg: decision.Reason,
		})
		text := "Access denied to this tool"
		if msg := decision.CallerReason(); msg != "" {
			text += ": " + msg
		}
		h.writeJSON(w, http.StatusOK, h.server.MarshalToolResult(req.ID, text, true))
		return
	}

	// Start Langfuse trace for the MCP tool call
	var lfTrace *lf.Trace
	if h.langfuseTracer != nil && h.langfuseTracer.Enabled() {
		lfTrace = h.langfuseTracer.StartTrace(r.Context(), "mcp:tool", userEmail, "", map[string]interface{}{
			"server_id":      serverID,
			"server_name":    server.GetConfig().Name,
			"tool_name":      toolName,
			"source":         "mcp",
			"mcp_session_id": mcpSessionID,
		})
		lfTrace.SetInput(args)
	}

	var toolSpan *lf.Span
	if lfTrace != nil && lfTrace.IsEnabled() {
		toolSpan = lfTrace.StartToolCall(fmt.Sprintf("mcp:%s/%s", serverID, toolName), args)
	}

	// Use SSE streaming with progress notifications (same pattern as agent calls)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	flusher, _ := w.(http.Flusher)
	flushSSE := func(data []byte) {
		fmt.Fprintf(w, "event: message\ndata: %s\n\n", data)
		if flusher != nil {
			flusher.Flush()
		}
	}

	type callResult struct {
		result *mcp.ToolResult
		err    error
	}
	auditStart := time.Now()
	done := make(chan callResult, 1)
	go func() {
		result, err := server.Client.CallToolWithHeaders(r.Context(), toolName, args, extraHeaders)
		done <- callResult{result: result, err: err}
	}()

	progressTicker := time.NewTicker(15 * time.Second)
	defer progressTicker.Stop()
	elapsedSeconds := 0

	var cr callResult
	waiting := true
	for waiting {
		select {
		case cr = <-done:
			waiting = false
		case <-progressTicker.C:
			elapsedSeconds += 15
			progressNotification := fmt.Sprintf(
				`{"jsonrpc":"2.0","method":"notifications/progress","params":{"progressToken":%s,"progress":%d,"message":"MCP %s: %s is working... %ds elapsed"}}`,
				string(req.ID), elapsedSeconds, serverID, toolName, elapsedSeconds)
			flushSSE([]byte(progressNotification))
		case <-r.Context().Done():
			h.logger.Warn("MCP client disconnected during MCP tool call",
				zap.String("server_id", serverID),
				zap.String("tool_name", toolName))
			if toolSpan != nil {
				toolSpan.EndWithError(fmt.Errorf("client disconnected"))
			}
			if lfTrace != nil {
				lfTrace.End(false, "client disconnected")
			}
			return
		}
	}

	if cr.err != nil {
		h.logger.Error("MCP tool call error",
			zap.String("server_id", serverID),
			zap.String("tool_name", toolName),
			zap.Error(cr.err))
		if toolSpan != nil {
			toolSpan.EndWithError(cr.err)
		}
		if lfTrace != nil {
			lfTrace.End(false, cr.err.Error())
		}
		flushSSE(h.server.MarshalToolResult(req.ID, "MCP tool call failed. Please try again.", true))
		return
	}

	// Extract text from tool result
	var resultText strings.Builder
	if cr.result != nil {
		for _, content := range cr.result.Content {
			if content.Type == "text" {
				resultText.WriteString(content.Text)
			}
		}
	}

	text := resultText.String()
	if text == "" {
		text = "(no output)"
	}

	toolIsError := cr.result != nil && cr.result.IsError
	auditStatus := "ok"
	if toolIsError {
		auditStatus = "error"
	}
	argsJSON, _ := json.Marshal(args)
	h.recordAudit(&models.AuditEvent{
		UserEmail: userEmail, UserGroups: userGroups,
		ResourceType: models.AuditResourceMCP, ResourceID: serverID, ResourceName: server.GetConfig().Name,
		Source: models.AuditSourceMCP, Client: r.UserAgent(), Action: models.AuditActionMCPTool,
		Prompt: fmt.Sprintf("%s %s", toolName, string(argsJSON)), Response: text, Status: auditStatus,
		ToolCalls:  []models.AuditToolCall{{Name: toolName, Arguments: string(argsJSON), Result: text}},
		DurationMs: int(time.Since(auditStart).Milliseconds()),
	})

	// End Langfuse spans
	if toolSpan != nil {
		toolSpan.End(truncateString(text, 2000))
	}
	if lfTrace != nil {
		lfTrace.End(true, truncateString(text, 2000))
	}

	jsonResponse := h.server.MarshalToolResult(req.ID, text, cr.result != nil && cr.result.IsError)
	h.logger.Info("MCP tools/call response (MCP server)",
		zap.String("server_id", serverID),
		zap.String("tool_name", toolName),
		zap.Int("response_text_len", len(text)),
		zap.Int("json_response_bytes", len(jsonResponse)),
		zap.Int("elapsed_seconds", elapsedSeconds))
	flushSSE(jsonResponse)
}

// callAgent invokes an agent via the Agentgram proxy and returns the full text response.
// This consumes the SSE stream internally and accumulates the response.
func (h *Handler) callAgent(ctx context.Context, agent *models.Agent, question string, sessionID string, userEmail string, userGroups []string) (string, string, error) {
	// Create Agentgram session for message persistence
	session, err := h.sessionStore.CreateSession(ctx, userEmail, agent.ID, truncateString(question, 50))
	if err != nil {
		return "", "", fmt.Errorf("failed to create session: %w", err)
	}
	agentgramSessionID := session.SessionID
	userSaveCtx, userSaveCancel := context.WithTimeout(context.Background(), 10*time.Second)
	err = h.sessionStore.AddMessage(userSaveCtx, agentgramSessionID, models.ChatMessage{
		Role: "user", Content: question, UserEmail: userEmail,
	})
	userSaveCancel()
	if err != nil {
		h.logger.Error("failed to persist user message", zap.String("session_id", agentgramSessionID), zap.Error(err))
		deleteCtx, deleteCancel := context.WithTimeout(context.Background(), 10*time.Second)
		deleteErr := h.sessionStore.DeleteSession(deleteCtx, agentgramSessionID, userEmail, agent.ID)
		deleteCancel()
		if deleteErr != nil {
			h.logger.Warn("failed to clean up MCP session after persistence failure", zap.String("session_id", agentgramSessionID), zap.Error(deleteErr))
		}
		return "", agentgramSessionID, fmt.Errorf("persist user message: %w", err)
	}

	// Build chat request — don't pass sessionID so the agent creates its own session.
	// The proxy handles agent-side session mapping via store.SetAgentSessionID.
	chatReq := &models.ChatRequest{
		Messages: []models.ChatMessage{
			{
				Role:      "user",
				Content:   question,
				UserEmail: userEmail,
			},
		},
	}

	// Use a buffer to capture the SSE response instead of writing to http.ResponseWriter
	buf := &sseCapture{}

	// The MCP user's JWT, used only when the agent's auth method is "forward".
	// In bearer mode the proxy resolves a per-user/group API key instead.
	authHeader := middleware.GetAuthHeaderFromContext(ctx)

	reqIDSuffix := agentgramSessionID
	if len(reqIDSuffix) > 8 {
		reqIDSuffix = reqIDSuffix[:8]
	}
	// UserEmail/UserGroups travel as explicit options (not via context):
	// the proxy call below runs on a detached context.Background().
	opts := proxy.HandleOptions{
		ThreadID:     agentgramSessionID,
		RequestID:    fmt.Sprintf("mcp-%s", reqIDSuffix),
		UserEmail:    userEmail,
		UserGroups:   userGroups,
		AgentTimeout: h.settings.Duration(appsettings.KeyMCPToolCallTimeout),
	}

	// Call the proxy with its own context, independent of the HTTP request.
	// This prevents the proxy call from being canceled if the HTTP client
	// disconnects or the gateway times out — we need the full response.
	callCtx, cancel := context.WithTimeout(context.Background(), h.settings.Duration(appsettings.KeyMCPToolCallTimeout))
	defer cancel()
	// Preserve the GitHub token so require_github_token / forward-auth agents
	// still receive X-GitHub-Token (the detached context would otherwise drop it).
	if tok := middleware.GetGitHubTokenFromContext(ctx); tok != "" {
		callCtx = context.WithValue(callCtx, middleware.GitHubTokenContextKey, tok)
	}
	// Carry the caller's identity claims so the proxy emits X-User-* downstream.
	if claims := middleware.GetUserFromContext(ctx); claims != nil {
		callCtx = context.WithValue(callCtx, middleware.UserContextKey, claims)
	}

	proxyResult, proxyErr := h.proxy.Handle(callCtx, buf, agent, chatReq, authHeader, opts)

	var persistenceErr error
	if proxyResult.HasPersistableContent() {
		rawResultErr := proxyErr
		if proxyResult.Error != "" {
			rawResultErr = errors.Join(rawResultErr, errors.New(proxyResult.Error))
		}
		assistantMsg := proxyResult.ToChatMessage(agent.ID, proxy.PublicErrorMessage(rawResultErr))
		assistantSaveCtx, assistantSaveCancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := h.sessionStore.AddMessage(assistantSaveCtx, agentgramSessionID, assistantMsg)
		assistantSaveCancel()
		if err != nil {
			h.logger.Error("failed to persist assistant message", zap.String("session_id", agentgramSessionID), zap.Error(err))
			persistenceErr = fmt.Errorf("persist assistant message: %w", err)
		}
	}

	text := ""
	if proxyResult != nil {
		text = proxy.TranscriptText(proxyResult)
		logLevel := h.logger.Info
		if text == "" {
			logLevel = h.logger.Warn
		}
		logLevel("MCP callAgent result",
			zap.String("agent_id", agent.ID),
			zap.Int("text_len", len(text)),
			zap.Int("text_bytes", len([]byte(text))),
			zap.String("error", proxyResult.Error),
			zap.Int("sse_buf_len", buf.buf.Len()),
			zap.String("session_id", agentgramSessionID))
		if text == "" && proxyResult.Error == "" {
			// Log the raw SSE buffer for debugging empty responses
			rawSSE := buf.buf.String()
			if len(rawSSE) > 2000 {
				rawSSE = rawSSE[:2000] + "...[truncated]"
			}
			h.logger.Warn("MCP callAgent: empty text with no error, raw SSE buffer",
				zap.String("agent_id", agent.ID),
				zap.String("sse_buffer_preview", rawSSE))
		}
	} else {
		h.logger.Warn("MCP callAgent: nil proxyResult", zap.String("agent_id", agent.ID))
	}

	if err := errors.Join(proxyErr, persistenceErr); err != nil {
		return text, agentgramSessionID, err
	}
	if proxyResult != nil && proxyResult.Error != "" {
		return text, agentgramSessionID, fmt.Errorf("agent error: %s", proxyResult.Error)
	}

	return text, agentgramSessionID, nil
}

// writeJSON writes a JSON-RPC response
func (h *Handler) writeJSON(w http.ResponseWriter, status int, data []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(data)
}

// writeUnauthorized writes a 401 with the MCP-required WWW-Authenticate header.
// The body uses the JSON-RPC 2.0 error shape to satisfy MCP clients (e.g. Cursor
// 2.6.x) that parse the body with a strict JSON-RPC schema before reacting to
// the HTTP status; a plain {"error":"unauthorized"} makes them abort with a Zod
// validation error and never trigger the OAuth flow.
func (h *Handler) writeUnauthorized(w http.ResponseWriter) {
	resourceMetadataURL := fmt.Sprintf("https://%s/.well-known/oauth-protected-resource", h.cfg.Server.Host)
	w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s"`, resourceMetadataURL))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	w.Write([]byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32001,"message":"Unauthorized"}}`))
}

// truncateString truncates a string to max length
func truncateString(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

// sseCapture implements http.ResponseWriter to capture SSE output without sending it
type sseCapture struct {
	buf     bytes.Buffer
	headers http.Header
	status  int
}

func (s *sseCapture) Header() http.Header {
	if s.headers == nil {
		s.headers = make(http.Header)
	}
	return s.headers
}

func (s *sseCapture) Write(b []byte) (int, error) {
	return s.buf.Write(b)
}

func (s *sseCapture) WriteHeader(statusCode int) {
	s.status = statusCode
}

func (s *sseCapture) Flush() {
	// no-op for capture
}

// String returns the captured SSE body (useful for debugging)
func (s *sseCapture) String() string {
	return s.buf.String()
}
