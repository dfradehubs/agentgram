package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.uber.org/zap"

	"github.com/dfradehubs/agentgram-api/internal/models"
	"github.com/dfradehubs/agentgram-api/internal/repository"
)

type failingToolsetRepo struct {
	repository.ToolsetRepository
	err error
}

func (r failingToolsetRepo) Get(context.Context, string) (*models.Toolset, error) { return nil, r.err }
func (r failingToolsetRepo) Create(context.Context, *models.Toolset) error        { return r.err }
func (r failingToolsetRepo) Update(context.Context, *models.Toolset) error        { return r.err }
func (r failingToolsetRepo) Delete(context.Context, string) error                 { return r.err }

func TestAdminToolsets_RepositoryErrors(t *testing.T) {
	for _, tc := range []struct {
		op   string
		err  error
		want int
	}{
		{"get", repository.ErrNotFound, http.StatusNotFound},
		{"update", repository.ErrNotFound, http.StatusNotFound},
		{"delete", repository.ErrNotFound, http.StatusNotFound},
		{"create", repository.ErrAlreadyExists, http.StatusConflict},
		{"get", errors.New("db down"), http.StatusInternalServerError},
		{"create", errors.New("db down"), http.StatusInternalServerError},
		{"update", errors.New("db down"), http.StatusInternalServerError},
		{"delete", errors.New("db down"), http.StatusInternalServerError},
	} {
		t.Run(tc.op+" "+tc.err.Error(), func(t *testing.T) {
			h := NewAdminToolsetsHandler(failingToolsetRepo{err: tc.err}, nil, zap.NewNop())
			fn := map[string]http.HandlerFunc{"get": h.GetToolset, "create": h.CreateToolset, "update": h.UpdateToolset, "delete": h.DeleteToolset}[tc.op]
			req := withURLParam(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"id":"obs","name":"Obs","tools":["ask_*"]}`)), "id", "obs")
			rec := httptest.NewRecorder()
			fn(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.want, rec.Body)
			}
			if strings.Contains(rec.Body.String(), "db down") {
				t.Fatalf("internal error leaked: %s", rec.Body)
			}
		})
	}
}
