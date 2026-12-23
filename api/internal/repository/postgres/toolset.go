package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dfradehubs/agentgram-api/internal/models"
	"github.com/dfradehubs/agentgram-api/internal/repository"
)

// ToolsetRepository implements repository.ToolsetRepository with PostgreSQL.
type ToolsetRepository struct {
	pool *pgxpool.Pool
}

// NewToolsetRepository creates a new PostgreSQL toolset repository.
func NewToolsetRepository(pool *pgxpool.Pool) *ToolsetRepository {
	return &ToolsetRepository{pool: pool}
}

// Create inserts t and fills in its timestamps.
func (r *ToolsetRepository) Create(ctx context.Context, t *models.Toolset) error {
	tools, _ := json.Marshal(t.Tools)
	err := r.pool.QueryRow(ctx,
		`INSERT INTO toolsets (id, name, description, tools) VALUES ($1,$2,$3,$4) RETURNING created_at, updated_at`,
		t.ID, t.Name, t.Description, tools).Scan(&t.CreatedAt, &t.UpdatedAt)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" { // unique_violation
		return repository.ErrAlreadyExists
	}
	if err != nil {
		return fmt.Errorf("insert toolset: %w", err)
	}
	return nil
}

func (r *ToolsetRepository) Get(ctx context.Context, id string) (*models.Toolset, error) {
	row := r.pool.QueryRow(ctx,
		`SELECT id, name, description, tools, created_at, updated_at FROM toolsets WHERE id = $1`, id)
	t, err := scanToolset(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, repository.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get toolset: %w", err)
	}
	return t, nil
}

func (r *ToolsetRepository) List(ctx context.Context) ([]*models.Toolset, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT id, name, description, tools, created_at, updated_at FROM toolsets ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list toolsets: %w", err)
	}
	defer rows.Close()
	var out []*models.Toolset
	for rows.Next() {
		t, err := scanToolset(rows)
		if err != nil {
			return nil, fmt.Errorf("scan toolset: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Update replaces the stored toolset and fills in t's timestamps.
func (r *ToolsetRepository) Update(ctx context.Context, t *models.Toolset) error {
	tools, _ := json.Marshal(t.Tools)
	err := r.pool.QueryRow(ctx,
		`UPDATE toolsets SET name=$2, description=$3, tools=$4, updated_at=NOW() WHERE id=$1 RETURNING created_at, updated_at`,
		t.ID, t.Name, t.Description, tools).Scan(&t.CreatedAt, &t.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return repository.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("update toolset: %w", err)
	}
	return nil
}

func (r *ToolsetRepository) Delete(ctx context.Context, id string) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM toolsets WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete toolset: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return repository.ErrNotFound
	}
	return nil
}

func scanToolset(row pgx.Row) (*models.Toolset, error) {
	var t models.Toolset
	var tools []byte
	if err := row.Scan(&t.ID, &t.Name, &t.Description, &tools, &t.CreatedAt, &t.UpdatedAt); err != nil {
		return nil, err
	}
	_ = json.Unmarshal(tools, &t.Tools)
	if t.Tools == nil {
		t.Tools = []string{}
	}
	return &t, nil
}
