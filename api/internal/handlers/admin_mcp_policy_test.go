package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.uber.org/zap"

	"github.com/dfradehubs/agentgram-api/internal/models"
	"github.com/dfradehubs/agentgram-api/internal/repository"
)

type evalMCPRepo struct {
	repository.MCPServerRepository
	servers map[string]*models.MCPServer
	err     error
}

func (r *evalMCPRepo) Get(_ context.Context, id string) (*models.MCPServer, error) {
	if r.err != nil {
		return nil, r.err
	}
	if s, ok := r.servers[id]; ok {
		return s, nil
	}
	return nil, repository.ErrNotFound
}

func evaluate(t *testing.T, h *AdminMCPHandler, id, body string) (*httptest.ResponseRecorder, ToolPolicyEvaluateResponse) {
	t.Helper()
	req := withURLParam(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)), "id", id)
	rec := httptest.NewRecorder()
	h.EvaluateToolPolicy(rec, req)
	var resp ToolPolicyEvaluateResponse
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode: %v (%s)", err, rec.Body)
		}
	}
	return rec, resp
}

func TestEvaluateToolPolicy(t *testing.T) {
	logs := &models.MCPServer{ID: "logs", Name: "Logs", ToolPolicy: &models.MCPToolPolicy{Rules: []models.MCPToolRule{{
		Pattern: "search_logs", Effect: models.ToolRuleAllow, Groups: []string{"team-x"},
		Conditions: []models.MCPToolCondition{{Param: "index", Op: models.ToolCondRegex, Value: `^logs-team-x(-[A-Za-z0-9_.*-]+)?$`}},
		Message:    "team-x may only search logs-team-x-* indices",
	}}}}
	h := NewAdminMCPHandler(&evalMCPRepo{servers: map[string]*models.MCPServer{"logs": logs}}, nil, nil, nil, zap.NewNop())

	rec, resp := evaluate(t, h, "logs", `{"tool":"search_logs","arguments":{"index":"logs-billing"},"email":"ana@example.com","groups":["team-x"]}`)
	if rec.Code != http.StatusOK || resp.Allowed || resp.Rule == nil || *resp.Rule != 1 || resp.Message != "team-x may only search logs-team-x-* indices" {
		t.Fatalf("stored policy, failing call: %d %+v", rec.Code, resp)
	}

	_, resp = evaluate(t, h, "logs", `{"tool":"search_logs","arguments":{"index":"logs-team-x-api"},"email":"ana@example.com","groups":["team-x"]}`)
	if !resp.Allowed || resp.Rule == nil || *resp.Rule != 1 {
		t.Fatalf("stored policy, passing call: %+v", resp)
	}

	_, resp = evaluate(t, h, "logs", `{"tool":"search_logs","arguments":{"index":"logs-billing"},"email":"bob@example.com","groups":["team-y"]}`)
	if !resp.Allowed || resp.Rule != nil || resp.Reason == "" {
		t.Fatalf("no rule applies: %+v", resp)
	}

	// An unsaved policy in the body replaces the stored one.
	_, resp = evaluate(t, h, "logs", `{"tool":"search_logs","arguments":{"index":"logs-team-x"},"groups":["team-x"],
		"tool_policy":{"rules":[{"pattern":"*","effect":"deny","cel":"args.index.startsWith('logs-team-x')"}]}}`)
	if resp.Allowed || resp.Rule == nil || *resp.Rule != 1 {
		t.Fatalf("unsaved policy: %+v", resp)
	}

	for name, c := range map[string]struct {
		id, body string
		want     int
	}{
		"unknown server": {"nope", `{"tool":"x"}`, http.StatusNotFound},
		"missing tool":   {"logs", `{"arguments":{}}`, http.StatusBadRequest},
		"bad json":       {"logs", `{`, http.StatusBadRequest},
		"invalid policy": {"logs", `{"tool":"x","tool_policy":{"rules":[{"pattern":"*","effect":"allow","cel":"args.("}]}}`, http.StatusBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			if rec, _ := evaluate(t, h, c.id, c.body); rec.Code != c.want {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, c.want, rec.Body)
			}
		})
	}
}

// A dry run does not contact the upstream: a read-only denial that rests on an
// unknown readOnlyHint must say so.
func TestEvaluateToolPolicy_UnknownReadOnlyHint(t *testing.T) {
	logs := &models.MCPServer{ID: "logs", Name: "Logs", ToolPolicy: &models.MCPToolPolicy{
		ReadOnlyGroups:      []string{"viewers"},
		AnnotationOverrides: map[string]string{"drop_index": models.ToolAnnotationDestructive},
	}}
	h := NewAdminMCPHandler(&evalMCPRepo{servers: map[string]*models.MCPServer{"logs": logs}}, nil, nil, nil, zap.NewNop())
	for tool, wantNote := range map[string]bool{"search_logs": true, "drop_index": false} {
		_, resp := evaluate(t, h, "logs", `{"tool":"`+tool+`","groups":["viewers"]}`)
		if resp.Allowed || strings.Contains(resp.Reason, "readOnlyHint is unknown") != wantNote {
			t.Errorf("%s: %+v, want note = %v", tool, resp, wantNote)
		}
	}
}

func TestEvaluateToolPolicyReportsLookupFailures(t *testing.T) {
	h := NewAdminMCPHandler(&evalMCPRepo{err: errors.New("db down")}, nil, nil, nil, zap.NewNop())
	if rec, _ := evaluate(t, h, "logs", `{"tool":"search_logs"}`); rec.Code != http.StatusInternalServerError {
		t.Fatalf("a failed lookup must not look like a missing server: %d %s", rec.Code, rec.Body)
	}
}
