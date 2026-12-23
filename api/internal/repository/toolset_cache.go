package repository

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/dfradehubs/agentgram-api/internal/models"
)

// CachedToolsetRepository serves Get from memory for a short TTL, because every
// /mcp/t/<id> request resolves its toolset. Writes through this repository
// drop the entry at once; writes from other replicas show up within the TTL.
// Not-found results are cached too, so probing unknown ids stays cheap.
type CachedToolsetRepository struct {
	inner ToolsetRepository
	ttl   time.Duration
	now   func() time.Time

	mu      sync.Mutex
	entries map[string]toolsetCacheEntry
	gen     uint64 // bumped by every write, so an older read is not cached
}

type toolsetCacheEntry struct {
	toolset *models.Toolset // nil: not found
	expires time.Time
}

const maxToolsetCacheEntries = 1024

// NewCachedToolsetRepository wraps inner with a Get cache of the given TTL.
func NewCachedToolsetRepository(inner ToolsetRepository, ttl time.Duration) *CachedToolsetRepository {
	return &CachedToolsetRepository{inner: inner, ttl: ttl, now: time.Now, entries: map[string]toolsetCacheEntry{}}
}

// Get returns the toolset, ErrNotFound when it does not exist, or the
// underlying error (not cached) when the lookup failed.
func (c *CachedToolsetRepository) Get(ctx context.Context, id string) (*models.Toolset, error) {
	c.mu.Lock()
	e, ok := c.entries[id]
	gen := c.gen
	c.mu.Unlock()
	if ok && c.now().Before(e.expires) {
		if e.toolset == nil {
			return nil, ErrNotFound
		}
		cp := *e.toolset
		return &cp, nil
	}

	t, err := c.inner.Get(ctx, id)
	switch {
	case errors.Is(err, ErrNotFound) || (err == nil && t == nil):
		c.store(id, nil, gen)
		return nil, ErrNotFound
	case err != nil:
		return nil, err
	}
	c.store(id, t, gen)
	cp := *t
	return &cp, nil
}

// store caches a lookup result, unless a write went through since the lookup
// started (gen): the result may predate it.
func (c *CachedToolsetRepository) store(id string, t *models.Toolset, gen uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if gen != c.gen {
		return
	}
	if len(c.entries) >= maxToolsetCacheEntries {
		c.entries = map[string]toolsetCacheEntry{}
	}
	var stored *models.Toolset
	if t != nil {
		cp := *t
		stored = &cp
	}
	c.entries[id] = toolsetCacheEntry{toolset: stored, expires: c.now().Add(c.ttl)}
}

func (c *CachedToolsetRepository) invalidate(id string) {
	c.mu.Lock()
	delete(c.entries, id)
	c.gen++
	c.mu.Unlock()
}

// List always reads through.
func (c *CachedToolsetRepository) List(ctx context.Context) ([]*models.Toolset, error) {
	return c.inner.List(ctx)
}

// Create writes through and drops any cached not-found entry.
func (c *CachedToolsetRepository) Create(ctx context.Context, t *models.Toolset) error {
	err := c.inner.Create(ctx, t)
	c.invalidate(t.ID)
	return err
}

// Update writes through and drops the cached entry.
func (c *CachedToolsetRepository) Update(ctx context.Context, t *models.Toolset) error {
	err := c.inner.Update(ctx, t)
	c.invalidate(t.ID)
	return err
}

// Delete writes through and drops the cached entry.
func (c *CachedToolsetRepository) Delete(ctx context.Context, id string) error {
	err := c.inner.Delete(ctx, id)
	c.invalidate(id)
	return err
}
