package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"

	"github.com/dfradehubs/agentgram-api/internal/auth"
	"github.com/dfradehubs/agentgram-api/internal/middleware"
	"github.com/dfradehubs/agentgram-api/internal/models"
	"github.com/dfradehubs/agentgram-api/internal/repository"
	appsettings "github.com/dfradehubs/agentgram-api/internal/settings"
)

// kubeMCP is an upstream with one read-only tool, one destructive tool and one
// tool without annotations, recording which tools were actually called.
type kubeMCP struct {
	url   string
	mu    sync.Mutex
	calls []string
}

func (k *kubeMCP) called() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]string(nil), k.calls...)
}

func newKubeMCP(t *testing.T) *kubeMCP {
	t.Helper()
	k := &kubeMCP{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     any             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{},
				"serverInfo": map[string]any{"name": "kube", "version": "1"}}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{
				{"name": "list_pods", "description": "List pods in a namespace", "inputSchema": map[string]any{"type": "object"},
					"annotations": map[string]any{"readOnlyHint": true}},
				{"name": "delete_pod", "description": "Delete a pod", "inputSchema": map[string]any{"type": "object"},
					"annotations": map[string]any{"readOnlyHint": false, "destructiveHint": true}},
				{"name": "exec_command", "description": "Run a command inside a container", "inputSchema": map[string]any{"type": "object"}},
			}}
		case "tools/call":
			var p struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(req.Params, &p)
			k.mu.Lock()
			k.calls = append(k.calls, p.Name)
			k.mu.Unlock()
			result = map[string]any{"content": []map[string]any{{"type": "text", "text": "done: " + p.Name}}}
		default:
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(srv.Close)
	k.url = srv.URL
	return k
}

// auditSink collects audit events (they are written asynchronously).
type auditSink struct {
	repository.AuditEventRepository
	mu     sync.Mutex
	events []*models.AuditEvent
}

func (a *auditSink) Insert(_ context.Context, ev *models.AuditEvent) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, ev)
	return nil
}

func (a *auditSink) waitFor(t *testing.T, match func(*models.AuditEvent) bool) *models.AuditEvent {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		for _, ev := range a.events {
			if match(ev) {
				a.mu.Unlock()
				return ev
			}
		}
		a.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("expected audit event was not recorded")
	return nil
}

type settingsRepoStub map[string]string

func (s settingsRepoStub) GetAll(context.Context) (map[string]string, error) { return s, nil }
func (s settingsRepoStub) SetMany(context.Context, map[string]string) error  { return nil }

type toolsetRepoStub struct {
	repository.ToolsetRepository
	toolsets map[string]*models.Toolset
}

func (r *toolsetRepoStub) Get(_ context.Context, id string) (*models.Toolset, error) {
	if t, ok := r.toolsets[id]; ok {
		return t, nil
	}
	return nil, repository.ErrNotFound
}

var kubePolicy = &models.MCPToolPolicy{
	Rules: []models.MCPToolRule{
		{Pattern: "delete_*", Effect: models.ToolRuleAllow, Groups: []string{"sre"}},
		{Pattern: "delete_*", Effect: models.ToolRuleDeny},
	},
	ReadOnlyGroups: []string{"viewers"},
}

type policyPod struct {
	h     *Handler
	kube  *kubeMCP
	audit *auditSink
}

func newPolicyPod(t *testing.T, policy *models.MCPToolPolicy, settings map[string]string) *policyPod {
	t.Helper()
	kube := newKubeMCP(t)
	h := newPodWithServer(t, &models.MCPServer{
		ID: "kube", Name: "Kubernetes", Transport: "http", URL: kube.url,
		AuthType: models.MCPAuthNone, AllowedUsers: []string{"*"}, ToolPolicy: policy,
	})
	sink := &auditSink{}
	h.auditRepo = sink
	h.settings = appsettings.New(settingsRepoStub(settings), zap.NewNop())
	h.toolsetRepo = &toolsetRepoStub{toolsets: map[string]*models.Toolset{
		"observability": {ID: "observability", Name: "Observability", Tools: []string{"mcp_kube__list_*", "list_agents"}},
	}}
	// Shared servers initialize on registry load in production; do it here.
	server, _ := h.mcpRegistry.Get("kube")
	if err := h.mcpRegistry.EnsureInitialized(server, nil); err != nil {
		t.Fatalf("init kube: %v", err)
	}
	return &policyPod{h: h, kube: kube, audit: sink}
}

func callerRequest(path, body, email string, groups ...string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	ctx := context.WithValue(req.Context(), middleware.UserContextKey, &auth.Claims{Email: email, Groups: groups})
	return req.WithContext(ctx)
}

func (p *policyPod) post(path, body, email string, groups ...string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	p.h.HandleMCP(rec, callerRequest(path, body, email, groups...))
	return rec
}

func (p *policyPod) postToolset(toolset, query, body, email string, groups ...string) *httptest.ResponseRecorder {
	req := callerRequest("/mcp/t/"+toolset+query, body, email, groups...)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("toolset", toolset)
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	rec := httptest.NewRecorder()
	p.h.HandleToolsetMCP(rec, req)
	return rec
}

type listedTool struct {
	Name        string         `json:"name"`
	Annotations map[string]any `json:"annotations"`
}

func toolNames(t *testing.T, body string) []string {
	t.Helper()
	var env struct {
		Result struct {
			Tools []listedTool `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(body), &env); err != nil {
		t.Fatalf("decode tools/list: %v (%s)", err, body)
	}
	var names []string
	for _, tool := range env.Result.Tools {
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	return names
}

func callBody(name string, args string) string {
	return `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"` + name + `","arguments":` + args + `}}`
}

func TestToolPolicyFiltersToolsListPerCaller(t *testing.T) {
	p := newPolicyPod(t, kubePolicy, nil)
	cases := map[string]struct {
		groups []string
		want   []string
	}{
		"dev: delete_* denied":         {nil, []string{"list_agents", "mcp_kube__exec_command", "mcp_kube__list_pods"}},
		"sre: allow rule comes first":  {[]string{"sre"}, []string{"list_agents", "mcp_kube__delete_pod", "mcp_kube__exec_command", "mcp_kube__list_pods"}},
		"viewer: read-only tools only": {[]string{"viewers"}, []string{"list_agents", "mcp_kube__list_pods"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := toolNames(t, p.post("/mcp", toolsListBody, "u@example.com", tc.groups...).Body.String())
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("tools/list = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestToolsListPublishesUpstreamAnnotations(t *testing.T) {
	p := newPolicyPod(t, &models.MCPToolPolicy{AnnotationOverrides: map[string]string{"exec_command": models.ToolAnnotationDestructive}}, nil)
	var env struct {
		Result struct {
			Tools []listedTool `json:"tools"`
		} `json:"result"`
	}
	_ = json.Unmarshal(p.post("/mcp", toolsListBody, "u@example.com").Body.Bytes(), &env)
	byName := map[string]map[string]any{}
	for _, tool := range env.Result.Tools {
		byName[tool.Name] = tool.Annotations
	}
	if byName["mcp_kube__list_pods"]["readOnlyHint"] != true {
		t.Errorf("list_pods must keep readOnlyHint=true, got %v", byName["mcp_kube__list_pods"])
	}
	if byName["mcp_kube__exec_command"]["destructiveHint"] != true {
		t.Errorf("the destructive override must be published, got %v", byName["mcp_kube__exec_command"])
	}
}

func TestToolPolicyRefusesCallByNameAndAudits(t *testing.T) {
	p := newPolicyPod(t, kubePolicy, nil)

	for _, body := range []string{
		callBody("mcp_kube__delete_pod", `{"name":"web-1"}`),
		callBody("call_tool", `{"name":"mcp_kube__delete_pod","arguments":{"name":"web-1"}}`),
	} {
		rec := p.post("/mcp", body, "dev@example.com", "devs")
		if !strings.Contains(rec.Body.String(), `"isError":true`) || !strings.Contains(rec.Body.String(), "Access denied to this tool") {
			t.Fatalf("a hidden tool must be refused, got %s", rec.Body)
		}
	}
	if calls := p.kube.called(); len(calls) != 0 {
		t.Fatalf("upstream received %v, want no call", calls)
	}
	ev := p.audit.waitFor(t, func(ev *models.AuditEvent) bool { return ev.Status == models.AuditStatusDenied })
	if ev.ErrorType != models.AuditErrorToolPolicy || ev.ResourceID != "kube" || ev.Prompt != "delete_pod" || ev.UserEmail != "dev@example.com" {
		t.Fatalf("denied audit event = %+v", ev)
	}

	rec := p.post("/mcp", callBody("mcp_kube__delete_pod", `{}`), "oncall@example.com", "sre")
	if !strings.Contains(rec.Body.String(), "done: delete_pod") {
		t.Fatalf("an allowed caller must reach the tool, got %s", rec.Body)
	}
}

func TestSearchModeListsMetaTools(t *testing.T) {
	p := newPolicyPod(t, nil, map[string]string{appsettings.KeyMCPSearchThreshold: "3"})

	full := []string{"list_agents", "mcp_kube__delete_pod", "mcp_kube__exec_command", "mcp_kube__list_pods"}
	meta := []string{"call_tool", "search_tools"}
	for name, tc := range map[string]struct {
		path   string
		header string
		want   []string
	}{
		"above the threshold switches":    {"/mcp", "", meta},
		"?mode=full opts out":             {"/mcp?mode=full", "", full},
		"header opts out":                 {"/mcp", "full", full},
		"explicit search below threshold": {"/mcp?mode=search", "", meta},
	} {
		t.Run(name, func(t *testing.T) {
			req := callerRequest(tc.path, toolsListBody, "u@example.com")
			if tc.header != "" {
				req.Header.Set(toolModeHeader, tc.header)
			}
			rec := httptest.NewRecorder()
			p.h.HandleMCP(rec, req)
			if got := toolNames(t, rec.Body.String()); strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("tools/list = %v, want %v", got, tc.want)
			}
		})
	}
}

func searchResult(t *testing.T, body string) SearchResult {
	t.Helper()
	var env struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(body), &env); err != nil || len(env.Result.Content) == 0 || env.Result.IsError {
		t.Fatalf("search_tools failed: %s", body)
	}
	var res SearchResult
	if err := json.Unmarshal([]byte(env.Result.Content[0].Text), &res); err != nil {
		t.Fatalf("decode search result: %v", err)
	}
	return res
}

func TestSearchToolsRanksOnlyWhatTheCallerMayUse(t *testing.T) {
	p := newPolicyPod(t, kubePolicy, nil)
	search := callBody("search_tools", `{"query":"delete pod"}`)

	sre := searchResult(t, p.post("/mcp?mode=search", search, "o@example.com", "sre").Body.String())
	if len(sre.Tools) == 0 || toolName(sre.Tools[0]) != "mcp_kube__delete_pod" {
		t.Fatalf("delete_pod must rank first for an SRE, got %+v", sre.Tools)
	}
	first := sre.Tools[0].(map[string]interface{})
	if first["inputSchema"] == nil {
		t.Fatal("search results must carry the input schema")
	}

	dev := searchResult(t, p.post("/mcp?mode=search", search, "d@example.com").Body.String())
	for _, tool := range dev.Tools {
		if toolName(tool) == "mcp_kube__delete_pod" {
			t.Fatal("search must not reveal tools the policy hides")
		}
	}

	rec := p.post("/mcp?mode=search", callBody("call_tool", `{"name":"mcp_kube__list_pods","arguments":{}}`), "d@example.com")
	if !strings.Contains(rec.Body.String(), "done: list_pods") {
		t.Fatalf("call_tool must run the tool, got %s", rec.Body)
	}
	rec = p.post("/mcp", callBody("call_tool", `{"name":"call_tool","arguments":{}}`), "d@example.com")
	if !strings.Contains(rec.Body.String(), `"error"`) {
		t.Fatalf("call_tool must not call itself, got %s", rec.Body)
	}
}

func TestRankToolsOrdersByRelevance(t *testing.T) {
	catalog := []interface{}{
		map[string]interface{}{"name": "mcp_jira__create_issue", "description": "Create a Jira issue"},
		map[string]interface{}{"name": "ask_logs-agent", "description": "Search logs and errors"},
		map[string]interface{}{"name": "mcp_kube__get_logs", "description": "Get pod logs"},
	}
	got := rankTools(catalog, "pod logs")
	if len(got) != 2 || toolName(got[0]) != "mcp_kube__get_logs" || toolName(got[1]) != "ask_logs-agent" {
		t.Fatalf("rank = %v", got)
	}
	if all := rankTools(catalog, ""); len(all) != 3 || toolName(all[0]) != "ask_logs-agent" {
		t.Fatalf("an empty query lists everything by name, got %v", all)
	}
	catalog = append(catalog, map[string]interface{}{"name": "mcp_lint__check", "description": "Lint C# code"})
	for _, q := range []string{"C", "C#"} {
		if got := rankTools(catalog, q); len(got) != 1 || toolName(got[0]) != "mcp_lint__check" {
			t.Fatalf("search %q = %v", q, got)
		}
	}
	if got := rankTools(catalog, "#"); len(got) != 0 {
		t.Fatalf("a query without words matches nothing, got %v", got)
	}
}

func TestToolsetNarrowsListAndCalls(t *testing.T) {
	p := newPolicyPod(t, nil, nil)

	got := toolNames(t, p.postToolset("observability", "", toolsListBody, "u@example.com").Body.String())
	if strings.Join(got, ",") != "list_agents,mcp_kube__list_pods" {
		t.Fatalf("toolset tools/list = %v", got)
	}

	for _, body := range []string{
		callBody("mcp_kube__delete_pod", `{}`),
		callBody("call_tool", `{"name":"mcp_kube__delete_pod","arguments":{}}`),
	} {
		rec := p.postToolset("observability", "", body, "u@example.com")
		if !strings.Contains(rec.Body.String(), "unknown tool") {
			t.Fatalf("a tool outside the toolset must be unknown there, got %s", rec.Body)
		}
	}
	if calls := p.kube.called(); len(calls) != 0 {
		t.Fatalf("upstream received %v", calls)
	}

	search := searchResult(t, p.postToolset("observability", "?mode=search", callBody("search_tools", `{"query":"pod"}`), "u@example.com").Body.String())
	if search.TotalMatches != 1 || toolName(search.Tools[0]) != "mcp_kube__list_pods" {
		t.Fatalf("search inside a toolset must stay inside it, got %+v", search)
	}

	if rec := p.postToolset("nope", "", toolsListBody, "u@example.com"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown toolset status = %d, want 404", rec.Code)
	}
}

// Guard: the in-process view must not leak between requests of the same pod.
func TestToolViewIsPerRequest(t *testing.T) {
	p := newPolicyPod(t, nil, nil)
	_ = p.post("/mcp?mode=search", toolsListBody, "u@example.com")
	got := toolNames(t, p.post("/mcp", toolsListBody, "u@example.com").Body.String())
	if len(got) != 4 {
		t.Fatalf("a later request without ?mode must get the full list, got %v", got)
	}
}

// The first call on a replica reaches a per-user server before its tools are
// listed: a read-only caller must still be allowed its read-only tools.
func TestReadOnlyCallerFirstCallOnPerUserServer(t *testing.T) {
	for tool, want := range map[string]string{"list_pods": "done: list_pods", "delete_pod": "Access denied to this tool"} {
		t.Run(tool, func(t *testing.T) {
			kube := newKubeMCP(t)
			server := forwardAuthServer(kube.url)
			server.ToolPolicy = &models.MCPToolPolicy{ReadOnlyGroups: []string{"viewers"}}
			h := newPodWithServer(t, server)
			req := callerRequest("/mcp", callBody("mcp_kube__"+tool, `{}`), "v@example.com", "viewers")
			req = req.WithContext(context.WithValue(req.Context(), middleware.AuthHeaderContextKey, "Bearer user-jwt"))
			rec := httptest.NewRecorder()
			h.HandleMCP(rec, req)
			if !strings.Contains(rec.Body.String(), want) {
				t.Fatalf("got %s, want %q", rec.Body, want)
			}
		})
	}
}
