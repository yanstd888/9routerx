package executor

import (
	"context"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"9routerx/proxy/internal/providers/freemilk"
)

type freeMilkEntry struct {
	models  []freemilk.Model
	expires time.Time
}

type freeMilkCache struct {
	mu      sync.Mutex
	entries map[string]freeMilkEntry
	loads   singleflight.Group
}

func (c *freeMilkCache) get(id string, now time.Time) []freemilk.Model {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[id]
	if !ok || !now.Before(entry.expires) {
		delete(c.entries, id)
		return nil
	}
	return entry.models
}

func (c *freeMilkCache) put(id string, models []freemilk.Model, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]freeMilkEntry)
	}
	if len(c.entries) >= 128 {
		var oldest string
		for key, e := range c.entries {
			if oldest == "" || e.expires.Before(c.entries[oldest].expires) {
				oldest = key
			}
		}
		delete(c.entries, oldest)
	}
	c.entries[id] = freeMilkEntry{models, now.Add(10 * time.Minute)}
}

func (c *freeMilkCache) catalog(ctx context.Context, client freemilk.Client, id string, cred freemilk.Credential) ([]freemilk.Model, error) {
	if id == "" {
		return client.HostedCatalog(ctx, cred)
	}
	if models := c.get(id, time.Now()); models != nil {
		return models, nil
	}
	pending := c.loads.DoChan(id, func() (any, error) {
		if models := c.get(id, time.Now()); models != nil {
			return models, nil
		}
		models, err := client.HostedCatalog(ctx, cred)
		if err == nil && len(models) > 0 {
			c.put(id, models, time.Now())
		}
		return models, err
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-pending:
		models, _ := result.Val.([]freemilk.Model)
		return models, result.Err
	}
}
