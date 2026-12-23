package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/dfradehubs/agentgram-api/internal/middleware"
	"github.com/dfradehubs/agentgram-api/internal/models"
	"github.com/dfradehubs/agentgram-api/internal/repository"
	"go.uber.org/zap"
)

// AdminToolsetsHandler handles admin CRUD for toolsets.
type AdminToolsetsHandler struct {
	repo      repository.ToolsetRepository
	auditRepo repository.AuditRepository
	logger    *zap.Logger
}

// NewAdminToolsetsHandler creates a new admin toolsets handler.
func NewAdminToolsetsHandler(repo repository.ToolsetRepository, auditRepo repository.AuditRepository, logger *zap.Logger) *AdminToolsetsHandler {
	return &AdminToolsetsHandler{repo: repo, auditRepo: auditRepo, logger: logger}
}

// AdminToolsetRequest is the request body for creating/updating toolsets.
type AdminToolsetRequest struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Tools       []string `json:"tools"`
}

// ListToolsets handles GET /api/admin/toolsets
//
// @Summary List toolsets
// @Description Every toolset: a named slice of the MCP catalog served at /mcp/t/{id}.
// @Tags admin-toolsets
// @Produce json
// @Success 200 {object} map[string][]models.Toolset
// @Security BearerAuth
// @Router /api/admin/toolsets [get]
func (h *AdminToolsetsHandler) ListToolsets(w http.ResponseWriter, r *http.Request) {
	toolsets, err := h.repo.List(r.Context())
	if err != nil {
		h.logger.Error("list toolsets failed", zap.Error(err))
		http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
		return
	}
	if toolsets == nil {
		toolsets = []*models.Toolset{}
	}
	writeAdminJSON(w, http.StatusOK, map[string]interface{}{"toolsets": toolsets})
}

// GetToolset handles GET /api/admin/toolsets/{id}
//
// @Summary Get a toolset
// @Tags admin-toolsets
// @Produce json
// @Param id path string true "Toolset ID"
// @Success 200 {object} models.Toolset
// @Failure 404 {object} map[string]string
// @Security BearerAuth
// @Router /api/admin/toolsets/{id} [get]
func (h *AdminToolsetsHandler) GetToolset(w http.ResponseWriter, r *http.Request) {
	t, err := h.repo.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		h.repoError(w, "get", err)
		return
	}
	writeAdminJSON(w, http.StatusOK, t)
}

// CreateToolset handles POST /api/admin/toolsets
//
// @Summary Create a toolset
// @Description tools are glob patterns over published tool names (e.g. mcp_kubernetes__get_*, ask_logs-agent, skill__*). Role editor.
// @Tags admin-toolsets
// @Accept json
// @Produce json
// @Param body body AdminToolsetRequest true "Toolset"
// @Success 201 {object} models.Toolset
// @Failure 400 {object} map[string]string
// @Failure 409 {object} map[string]string
// @Security BearerAuth
// @Router /api/admin/toolsets [post]
func (h *AdminToolsetsHandler) CreateToolset(w http.ResponseWriter, r *http.Request) {
	var req AdminToolsetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}
	t := &models.Toolset{ID: req.ID, Name: req.Name, Description: req.Description, Tools: req.Tools}
	if err := t.Validate(); err != nil {
		http.Error(w, fmt.Sprintf(`{"error":%q}`, err.Error()), http.StatusBadRequest)
		return
	}
	if err := h.repo.Create(r.Context(), t); err != nil {
		h.repoError(w, "create", err)
		return
	}
	h.audit(r, "create", t.ID)
	writeAdminJSON(w, http.StatusCreated, t)
}

// UpdateToolset handles PUT /api/admin/toolsets/{id}
//
// @Summary Replace a toolset
// @Tags admin-toolsets
// @Accept json
// @Produce json
// @Param id path string true "Toolset ID"
// @Param body body AdminToolsetRequest true "Toolset"
// @Success 200 {object} models.Toolset
// @Failure 400 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Security BearerAuth
// @Router /api/admin/toolsets/{id} [put]
func (h *AdminToolsetsHandler) UpdateToolset(w http.ResponseWriter, r *http.Request) {
	var req AdminToolsetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}
	t := &models.Toolset{ID: chi.URLParam(r, "id"), Name: req.Name, Description: req.Description, Tools: req.Tools}
	if err := t.Validate(); err != nil {
		http.Error(w, fmt.Sprintf(`{"error":%q}`, err.Error()), http.StatusBadRequest)
		return
	}
	if err := h.repo.Update(r.Context(), t); err != nil {
		h.repoError(w, "update", err)
		return
	}
	h.audit(r, "update", t.ID)
	writeAdminJSON(w, http.StatusOK, t)
}

// DeleteToolset handles DELETE /api/admin/toolsets/{id}
//
// @Summary Delete a toolset
// @Description Role admin. Clients connected to /mcp/t/{id} stop working.
// @Tags admin-toolsets
// @Param id path string true "Toolset ID"
// @Success 204
// @Failure 404 {object} map[string]string
// @Security BearerAuth
// @Router /api/admin/toolsets/{id} [delete]
func (h *AdminToolsetsHandler) DeleteToolset(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := h.repo.Delete(r.Context(), id); err != nil {
		h.repoError(w, "delete", err)
		return
	}
	h.audit(r, "delete", id)
	w.WriteHeader(http.StatusNoContent)
}

// repoError maps a repository error: only a missing row is a 404 and only a
// duplicate id is a 409; anything else is ours and is logged.
func (h *AdminToolsetsHandler) repoError(w http.ResponseWriter, op string, err error) {
	switch {
	case errors.Is(err, repository.ErrNotFound):
		http.Error(w, `{"error":"toolset not found"}`, http.StatusNotFound)
	case errors.Is(err, repository.ErrAlreadyExists):
		http.Error(w, `{"error":"a toolset with this id already exists"}`, http.StatusConflict)
	default:
		h.logger.Error(op+" toolset failed", zap.Error(err))
		http.Error(w, fmt.Sprintf(`{"error":"failed to %s toolset"}`, op), http.StatusInternalServerError)
	}
}

func (h *AdminToolsetsHandler) audit(r *http.Request, action, id string) {
	claims := middleware.GetUserFromContext(r.Context())
	if claims == nil || h.auditRepo == nil {
		return
	}
	h.auditRepo.Log(r.Context(), &models.AuditEntry{
		UserEmail:    claims.GetEmail(),
		Action:       action,
		ResourceType: "toolset",
		ResourceID:   id,
	})
}

func writeAdminJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
