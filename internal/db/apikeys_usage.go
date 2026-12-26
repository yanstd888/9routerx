// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package db

import (
	"context"
	"fmt"
	"time"
)

// ApiKeyUsageFlushInterval bounds how long per-key usage increments are
// aggregated before the background ticker writes them. One second turns a
// burst of hundreds of requests per second into one UPDATE per key per second,
// while the shutdown hook still drains the last batch on exit.
const ApiKeyUsageFlushInterval = time.Second

// apiKeyUsageDelta is one key's unwritten usage: how many authenticated
// requests arrived and the newest of their timestamps.
type apiKeyUsageDelta struct {
	count    int
	lastUsed string
}

// RecordApiKeyUsage counts one authenticated request for keyID.
//
// The increment is aggregated in memory and written by the background ticker
// (internal/app/server.go) every ApiKeyUsageFlushInterval — one UPDATE per key
// per interval instead of one per request, which is what the auth middleware
// used to pay on every call. It never writes on the request path.
func (r *Repo) RecordApiKeyUsage(keyID string) error {
	if r == nil || keyID == "" {
		return nil
	}
	now := time.Now().UTC()
	r.apiKeyUsageMu.Lock()
	if r.apiKeyUsagePending == nil {
		r.apiKeyUsagePending = make(map[string]*apiKeyUsageDelta)
	}
	d := r.apiKeyUsagePending[keyID]
	if d == nil {
		d = &apiKeyUsageDelta{}
		r.apiKeyUsagePending[keyID] = d
	}
	d.count++
	d.lastUsed = now.Format(time.RFC3339)
	r.apiKeyUsageMu.Unlock()
	// F2: the request path only accumulates. Flushing happens on the background
	// ticker (internal/app/server.go) and on shutdown, so a request never pays a
	// SQLite write; the worst-case loss window is one flush interval (1 s).
	return nil
}

// FlushApiKeyUsage writes every pending increment as one UPDATE per key and
// clears the batch. A key whose write fails stays pending, so the next tick
// retries it.
func (r *Repo) FlushApiKeyUsage() error {
	if r == nil {
		return nil
	}
	r.apiKeyUsageMu.Lock()
	batch := r.apiKeyUsagePending
	r.apiKeyUsagePending = nil
	r.apiKeyUsageMu.Unlock()
	if len(batch) == 0 {
		return nil
	}

	var firstErr error
	var failed map[string]*apiKeyUsageDelta
	for keyID, d := range batch {
		if _, err := r.db.ExecContext(context.Background(),
			`UPDATE apiKeys SET lastUsedAt = ?, usedCount = usedCount + ? WHERE id = ?`,
			d.lastUsed, d.count, keyID); err != nil {
			if failed == nil {
				failed = make(map[string]*apiKeyUsageDelta)
			}
			failed[keyID] = d
			if firstErr == nil {
				firstErr = fmt.Errorf("flush api key usage %s: %w", keyID, err)
			}
		}
	}
	if len(failed) > 0 {
		r.apiKeyUsageMu.Lock()
		if r.apiKeyUsagePending == nil {
			r.apiKeyUsagePending = make(map[string]*apiKeyUsageDelta)
		}
		for keyID, d := range failed {
			if cur := r.apiKeyUsagePending[keyID]; cur != nil {
				cur.count += d.count
				if d.lastUsed > cur.lastUsed {
					cur.lastUsed = d.lastUsed
				}
				continue
			}
			cp := *d
			r.apiKeyUsagePending[keyID] = &cp
		}
		r.apiKeyUsageMu.Unlock()
	}
	return firstErr
}
