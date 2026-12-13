// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package keikey

import (
	"sync"
	"time"

	"9routerx/proxy/internal/models"
)

// Auth cache tuning (F-6). Argon2id at 64 MiB is far too expensive to run on
// every single request, so verified keys are cached for a short window.
const (
	// CacheCapacity bounds the number of cached verifications.
	CacheCapacity = 256
	// CacheTTL is how long a verification stays valid.
	CacheTTL = 5 * time.Second
)

// entry is one cached verification result.
type entry struct {
	key     any
	expires time.Time
}

// Cache is a bounded, TTL'd verification cache keyed by LookupHash.
// It is safe for concurrent use.
type Cache struct {
	mu      sync.Mutex
	entries map[string]entry
	ttl     time.Duration
	max     int
	// order preserves insertion order so eviction drops the oldest entry.
	order []string
	// gen counts invalidations. A caller snapshots it before resolving a key
	// and hands it back to SetIfGeneration, so a write-back that started
	// before InvalidateByID cannot resurrect the row it read.
	gen uint64
}

// NewCache returns a cache with the given TTL and capacity. Non-positive
// arguments fall back to the package defaults.
func NewCache(ttl time.Duration, capacity int) *Cache {
	if ttl <= 0 {
		ttl = CacheTTL
	}
	if capacity <= 0 {
		capacity = CacheCapacity
	}
	return &Cache{
		entries: make(map[string]entry, capacity),
		ttl:     ttl,
		max:     capacity,
		order:   make([]string, 0, capacity),
	}
}

// Get returns the cached value for lookupHash when present and unexpired.
func (c *Cache) Get(lookupHash string) (any, bool) {
	if c == nil || lookupHash == "" {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[lookupHash]
	if !ok {
		return nil, false
	}
	if time.Now().After(e.expires) {
		c.removeLocked(lookupHash)
		return nil, false
	}
	return e.key, true
}

// Set stores key under lookupHash, dropping expired entries and, when still
// over capacity, the oldest entries.
func (c *Cache) Set(lookupHash string, key any) {
	if c == nil || lookupHash == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.setLocked(lookupHash, key)
}

// SetIfGeneration is Set for a caller that snapshotted Generation before it
// resolved the key: the write is dropped when an invalidation happened in
// between, so a row read before a revocation cannot re-enter the cache after
// it. Every later request then reads the revoked row from the database.
func (c *Cache) SetIfGeneration(lookupHash string, key any, gen uint64) {
	if c == nil || lookupHash == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen != gen {
		return
	}
	c.setLocked(lookupHash, key)
}

// Generation returns the current invalidation generation. It is opaque: pass
// it back to SetIfGeneration.
func (c *Cache) Generation() uint64 {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gen
}

// setLocked stores one entry; the caller holds c.mu.
func (c *Cache) setLocked(lookupHash string, key any) {
	if _, exists := c.entries[lookupHash]; !exists {
		c.order = append(c.order, lookupHash)
	}
	c.entries[lookupHash] = entry{key: key, expires: time.Now().Add(c.ttl)}
	c.evictLocked()
}

// Len returns the number of entries currently held, expired ones included.
func (c *Cache) Len() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// evictLocked drops expired entries first, then the oldest ones until the
// cache is back within capacity.
func (c *Cache) evictLocked() {
	now := time.Now()
	live := c.order[:0]
	for _, k := range c.order {
		e, ok := c.entries[k]
		if !ok {
			continue
		}
		if now.After(e.expires) {
			delete(c.entries, k)
			continue
		}
		live = append(live, k)
	}
	c.order = live
	for len(c.entries) > c.max && len(c.order) > 0 {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, oldest)
	}
}

// removeLocked deletes a single entry.
func (c *Cache) removeLocked(lookupHash string) {
	delete(c.entries, lookupHash)
	for i, k := range c.order {
		if k == lookupHash {
			c.order = append(c.order[:i], c.order[i+1:]...)
			break
		}
	}
}

// defaultAuthCache backs RequireApiKey. A package-level cache avoids
// threading another constructor parameter through every middleware caller;
// its TTL bounds how long a revoked key can still authenticate.
var defaultAuthCache = NewCache(CacheTTL, CacheCapacity)

// DefaultAuthCache returns the process-wide verification cache.
func DefaultAuthCache() *Cache { return defaultAuthCache }

// InvalidateByID drops every cached row belonging to one API key id.
//
// The cache is keyed by the secret's lookup hash, which the dashboard cannot
// compute, so invalidation matches on the row id instead. A policy write calls
// this because a stale cached row would keep an expired or newly limited key
// authenticating for the rest of its TTL — a governance change has to take
// effect now, not in a few seconds.
func (c *Cache) InvalidateByID(apiKeyID string) {
	if c == nil || apiKeyID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// Bumped even when no entry matches: the row may be resolved by an
	// in-flight request that has not written it back yet.
	c.gen++
	for lookup, e := range c.entries {
		row, ok := e.key.(*models.APIKey)
		if ok && row.ID == apiKeyID {
			c.removeLocked(lookup)
		}
	}
}

// Clear drops every cached verification.
//
// A database restore rewrites apiKeys wholesale, so there is no id list to
// invalidate against: any entry may belong to a key the restore deleted,
// disabled or replaced. The generation is bumped too, so a request already
// holding a pre-restore row cannot write it back.
func (c *Cache) Clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	c.entries = make(map[string]entry, c.max)
	c.order = c.order[:0]
}
