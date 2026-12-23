package repository

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dfradehubs/agentgram-api/internal/models"
)

type countingToolsets struct {
	ToolsetRepository
	gets    int
	toolset *models.Toolset
	err     error
}

func (c *countingToolsets) Get(context.Context, string) (*models.Toolset, error) {
	c.gets++
	if c.err != nil {
		return nil, c.err
	}
	if c.toolset == nil {
		return nil, ErrNotFound
	}
	cp := *c.toolset
	return &cp, nil
}
func (c *countingToolsets) Update(context.Context, *models.Toolset) error { return nil }
func (c *countingToolsets) Create(context.Context, *models.Toolset) error { return nil }
func (c *countingToolsets) Delete(context.Context, string) error          { return nil }

func TestCachedToolsetRepository(t *testing.T) {
	inner := &countingToolsets{toolset: &models.Toolset{ID: "obs", Name: "Obs"}}
	c := NewCachedToolsetRepository(inner, 30*time.Second)
	now := time.Unix(1000, 0)
	c.now = func() time.Time { return now }
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		if ts, err := c.Get(ctx, "obs"); err != nil || ts.Name != "Obs" {
			t.Fatalf("get: %v %v", ts, err)
		}
	}
	if inner.gets != 1 {
		t.Fatalf("inner gets = %d, want 1 (cached)", inner.gets)
	}

	// A local write drops the entry at once.
	inner.toolset.Name = "Observability"
	_ = c.Update(ctx, &models.Toolset{ID: "obs"})
	if ts, _ := c.Get(ctx, "obs"); ts.Name != "Observability" || inner.gets != 2 {
		t.Fatalf("after update: %v gets=%d", ts, inner.gets)
	}

	// Expiry re-reads.
	now = now.Add(31 * time.Second)
	_, _ = c.Get(ctx, "obs")
	if inner.gets != 3 {
		t.Fatalf("after TTL: gets = %d, want 3", inner.gets)
	}

	// Not found is cached; a create clears it.
	missing := &countingToolsets{}
	mc := NewCachedToolsetRepository(missing, time.Minute)
	for i := 0; i < 2; i++ {
		if _, err := mc.Get(ctx, "x"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("want ErrNotFound, got %v", err)
		}
	}
	if missing.gets != 1 {
		t.Fatalf("not-found must be cached, gets = %d", missing.gets)
	}
	missing.toolset = &models.Toolset{ID: "x", Name: "X"}
	_ = mc.Create(ctx, missing.toolset)
	if ts, err := mc.Get(ctx, "x"); err != nil || ts.Name != "X" {
		t.Fatalf("after create: %v %v", ts, err)
	}

	// Lookup errors pass through and are not cached.
	broken := &countingToolsets{err: errors.New("db down")}
	bc := NewCachedToolsetRepository(broken, time.Minute)
	for i := 0; i < 2; i++ {
		if _, err := bc.Get(ctx, "x"); err == nil || errors.Is(err, ErrNotFound) {
			t.Fatalf("want the db error, got %v", err)
		}
	}
	if broken.gets != 2 {
		t.Fatalf("errors must not be cached, gets = %d", broken.gets)
	}

	// Callers get copies: mutating a result does not poison the cache.
	ts, _ := c.Get(ctx, "obs")
	ts.Name = "mutated"
	if again, _ := c.Get(ctx, "obs"); again.Name == "mutated" {
		t.Fatal("cache returned a shared pointer")
	}
}

// racingToolsets runs during between reading the row and returning it.
type racingToolsets struct {
	countingToolsets
	during func()
}

func (r *racingToolsets) Get(ctx context.Context, id string) (*models.Toolset, error) {
	t, err := r.countingToolsets.Get(ctx, id)
	if f := r.during; f != nil {
		r.during = nil
		f()
	}
	return t, err
}

// A lookup that started before a write must not cache what it read.
func TestCachedToolsetRepository_StaleReadIsNotCached(t *testing.T) {
	ctx := context.Background()
	inner := &racingToolsets{countingToolsets: countingToolsets{toolset: &models.Toolset{ID: "obs", Name: "old"}}}
	c := NewCachedToolsetRepository(inner, time.Minute)
	inner.during = func() {
		inner.toolset = nil
		_ = c.Delete(ctx, "obs")
	}
	_, _ = c.Get(ctx, "obs")
	if ts, err := c.Get(ctx, "obs"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a deleted toolset came back from the cache: %v %v", ts, err)
	}
}
