// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package middleware

import (
	"context"
	"strconv"
	"sync"

	"github.com/yanstd888/9routerx/internal/db"
	"time"
)

// tokenUsageCache is a very short-TTL cache of one API key's token spend for
// the quota check (BP-4). The SUM it caches used to scan a key's whole
// usageHistory row set on every request; arming a quota on a busy key turned
// that into three queries plus an O(rows-lifetime) scan per call.
//
// The reset mark is embedded in the key, so a key's window reset (which
// produces a new mark) invalidates the entry immediately instead of serving a
// pre-reset total for the TTL.
type tokenUsageCacheTTLCache struct {
	mu         sync.Mutex
	ttl        time.Duration
	entries    map[string]tokenUsageCacheEntry
	generation uint64
}

type tokenUsageCacheEntry struct {
	value int
	at    time.Time
}

const tokenUsageCacheTTL = 3 * time.Second

var tokenUsageCache = &tokenUsageCacheTTLCache{ttl: tokenUsageCacheTTL, entries: map[string]tokenUsageCacheEntry{}}

func init() {
	// Invalidate the spend cache whenever a usage row lands, so a request right
	// after a spend reads the new total instead of a pre-spend one (BP-4).
	db.SetUsageInsertHook(InvalidateTokenUsageCache)
}

// InvalidateTokenUsageCache drops every cached spend. Called after each usage
// insert and by the budget/reset paths.
func InvalidateTokenUsageCache() {
	tokenUsageCache.mu.Lock()
	tokenUsageCache.entries = map[string]tokenUsageCacheEntry{}
	// Bump the generation so a read already in flight cannot store a
	// pre-invalidation total after this point.
	tokenUsageCache.generation++
	tokenUsageCache.mu.Unlock()
}

// tokenUsageCacheResetMark is updated by the cache when it can cheaply read a
// reset id; a change invalidates every entry because the key contains it.
// The empty default means "no mark read this cycle" and is still safe: the
// entry simply lives for its short TTL.
var tokenUsageCacheResetMark string

// lookup returns the key's spend, serving a cached value inside the TTL and
// otherwise reading it once and caching the result.
func (c *tokenUsageCacheTTLCache) lookup(ctx context.Context, usage TokenUsageReader, keyID string) (int, error) {
	if usage == nil || keyID == "" {
		return 0, nil
	}
	mark := tokenUsageCacheResetMark
	if mark == "" {
		mark = tokenUsageCacheCurrentMark(ctx, usage, keyID)
	}
	cacheKey := keyID + "|" + mark
	c.mu.Lock()
	entry, ok := c.entries[cacheKey]
	generation := c.generation
	c.mu.Unlock()
	if ok && time.Since(entry.at) < c.ttl {
		return entry.value, nil
	}
	val, err := usage.GetApiKeyTokenUsageByID(ctx, keyID)
	if err != nil {
		return 0, err
	}
	c.putIfCurrent(cacheKey, val, generation)
	return val, nil
}

// putIfCurrent stores a freshly read spend only if no invalidation happened
// while the read was in flight. Otherwise a slow SUM could resurrect a
// pre-spend total for a full TTL right after the usage insert dropped it.
func (c *tokenUsageCacheTTLCache) putIfCurrent(cacheKey string, value int, generation uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.generation != generation {
		return
	}
	c.entries[cacheKey] = tokenUsageCacheEntry{value: value, at: time.Now()}
}

// tokenUsageCacheCurrentMark resolves a reset mark from the reader without
// paying the full history SUM: the reset id is a small keyed read. A reader
// that cannot expose one yields "" and the cache simply lives for its TTL.
func tokenUsageCacheCurrentMark(ctx context.Context, usage TokenUsageReader, keyID string) string {
	type resetMarker interface {
		QuotaResetID(context.Context, string) (int, error)
	}
	m, ok := usage.(resetMarker)
	if !ok {
		return ""
	}
	id, err := m.QuotaResetID(ctx, keyID)
	if err != nil {
		return ""
	}
	return strconv.Itoa(id)
}
