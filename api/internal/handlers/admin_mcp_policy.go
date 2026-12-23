package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"

	"github.com/dfradehubs/agentgram-api/internal/models"
	"github.com/dfradehubs/agentgram-api/internal/repository"
)

// ToolPolicyEvaluateRequest is the body of the "test a rule" call.
type ToolPolicyEvaluateRequest struct {
	Tool      string                 `json:"tool"`
	Arguments map[string]interface{} `json:"arguments"`
	Email     string                 `json:"email"`
	Groups    []string               `json:"groups"`
	// ToolPolicy, when set, is evaluated instead of the stored one, so the
	// admin can test a policy before saving it.
	ToolPolicy *models.MCPToolPolicy `json:"tool_policy,omitempty"`
}

// ToolPolicyEvaluateResponse explains the decision.
type ToolPolicyEvaluateResponse struct {
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason"`
	Message string `json:"message,omitempty"`
	Rule    *int   `json:"rule"`
}

// EvaluateToolPolicy handles POST /api/admin/mcp/{id}/tool-policy/evaluate.
//
// @Summary Test an MCP server tool policy
// @Description Decides whether a caller (email + groups) may call a tool of the server with the given arguments, under the stored tool policy or the unsaved one in the body. Nothing is sent upstream.
// @Tags admin-mcp
// @Accept json
// @Produce json
// @Param id path string true "MCP server ID"
// @Param body body ToolPolicyEvaluateRequest true "Call to evaluate"
// @Success 200 {object} ToolPolicyEvaluateResponse
// @Failure 400 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Security BearerAuth
// @Router /api/admin/mcp/{id}/tool-policy/evaluate [post]
func (h *AdminMCPHandler) EvaluateToolPolicy(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	var req ToolPolicyEvaluateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, "invalid request body", http.StatusBadRequest)
		return
	}
	req.Tool = strings.TrimSpace(req.Tool)
	if req.Tool == "" {
		writeJSONError(w, "tool is required", http.StatusBadRequest)
		return
	}

	server, err := h.mcpRepo.Get(r.Context(), id)
	if err != nil && !errors.Is(err, repository.ErrNotFound) {
		h.logger.Error("evaluate tool policy: server lookup failed", zap.String("id", id), zap.Error(err))
		writeJSONError(w, "failed to load the mcp server", http.StatusInternalServerError)
		return
	}
	if err != nil || server == nil {
		writeJSONError(w, "mcp server not found", http.StatusNotFound)
		return
	}

	policy := server.ToolPolicy
	if req.ToolPolicy != nil {
		if err := req.ToolPolicy.Validate(); err != nil {
			writeJSONError(w, "invalid tool_policy: "+err.Error(), http.StatusBadRequest)
			return
		}
		policy = req.ToolPolicy
	}

	// The upstream read-only hint, when the registry has listed the tool.
	var upstreamReadOnly *bool
	listed := false
	if h.mcpRegistry != nil {
		if info, err := h.mcpRegistry.Get(id); err == nil && info != nil {
			for _, t := range info.GetTools() {
				if t.Name == req.Tool {
					upstreamReadOnly = t.ReadOnly()
					listed = true
					break
				}
			}
		}
	}

	args := req.Arguments
	if args == nil {
		args = map[string]interface{}{}
	}
	decision := policy.Decide(models.ToolRequest{
		Tool: req.Tool, Server: id, Email: strings.TrimSpace(req.Email), Groups: req.Groups,
		Args: args, UpstreamReadOnly: upstreamReadOnly,
	})

	resp := ToolPolicyEvaluateResponse{Allowed: decision.Allowed, Reason: decision.Reason, Message: decision.Message}
	if decision.Rule > 0 {
		n := decision.Rule
		resp.Rule = &n
	}
	if resp.Reason == "" {
		resp.Reason = "allowed: no rule denies this call"
	}
	// Rule 0 on a denial is the read-only check. A dry run never contacts the
	// upstream, so say so when the answer rests on a hint we don't have.
	if !decision.Allowed && decision.Rule == 0 && !listed && policy.AnnotationOverrides[req.Tool] == "" {
		resp.Reason += " (this replica has not listed the tool, so its readOnlyHint is unknown and a real call may be allowed)"
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}
