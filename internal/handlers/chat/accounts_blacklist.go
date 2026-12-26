// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/log"
)

// accountsBlacklistTTLMins is how long a connection that answered 401/403/402
// stays blacklisted from rotation, in minutes. 0 (the default) keeps the old
// behavior — the classification cooldown alone; a positive value overrides
// the computed cooldown for those credential-failure statuses so a dead key
// is out of the pool for the operator's stated TTL.
var accountsBlacklistTTL = atomic.Int64{}

// SetAccountsBlacklistTTL applies the stored setting (minutes). Zero or
// negative restores the classification-driven cooldown.
func SetAccountsBlacklistTTL(minutes int) {
	if minutes > 0 {
		accountsBlacklistTTL.Store(int64(minutes))
		return
	}
	accountsBlacklistTTL.Store(0)
}

func accountsBlacklistTTLActive() bool {
	return accountsBlacklistTTL.Load() > 0
}

func accountsBlacklistUntil(now time.Time) time.Time {
	return now.Add(time.Duration(accountsBlacklistTTL.Load()) * time.Minute)
}

// keysAutopruneTTLMins is the auto-prune sweep interval input: connections
// deactivated for a credential failure longer than this are dropped from the
// active pool by the sweep. 0 (default) disables the sweep entirely.
var keysAutopruneTTLMins = atomic.Int64{}

// SetKeysAutopruneTTL applies the stored setting (minutes); 0 disables.
func SetKeysAutopruneTTL(minutes int) {
	if minutes > 0 {
		keysAutopruneTTLMins.Store(int64(minutes))
		return
	}
	keysAutopruneTTLMins.Store(0)
}

func keysAutopruneTTL() time.Duration {
	return time.Duration(keysAutopruneTTLMins.Load()) * time.Minute
}

// keysAutopruneSweepOnce guards the sweep so the multiple construction sites
// for ChatHandler (router + jailbreak handler) do not each spawn their own
// never-ending ticker goroutine. A second call is a no-op: the first caller's
// context — `shutdown.Context()` — is the one that lives for the process.
var keysAutopruneSweepOnce sync.Once

// keysAutopruneSpawn is the goroutine launcher, a var so a test can observe how
// many sweeps were started without running a real ticker.
var keysAutopruneSpawn = func(fn func()) { go fn() }

// resetKeysAutopruneSweepForTest clears the once-guard and restores the real
// launcher, so tests can drive StartKeysAutopruneSweep deterministically.
func resetKeysAutopruneSweepForTest() {
	keysAutopruneSweepOnce = sync.Once{}
	keysAutopruneSpawn = func(fn func()) { go fn() }
}

// StartKeysAutopruneSweep runs the auto-prune background pass until ctx ends:
// each tick deactivates connections whose credential-failure marking is older
// than the configured TTL. A zero TTL (the default) keeps the sweep inert.
//
// Only the first invocation spawns the goroutine; later calls return without
// replacing it. The caller is expected to pass shutdown.Context() so the sweep
// stops with the process instead of surviving it.
func StartKeysAutopruneSweep(ctx context.Context, h *ChatHandler, interval time.Duration) {
	if h == nil || h.Repo == nil {
		return
	}
	if interval <= 0 {
		interval = time.Minute
	}
	keysAutopruneSweepOnce.Do(func() {
		keysAutopruneSpawn(func() {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					ttl := keysAutopruneTTL()
					if ttl <= 0 {
						continue
					}
					pruned, err := pruneExpiredConnections(h.Repo, ttl, time.Now().UTC())
					if err != nil {
						log.Warn("autoprune", "sweep failed", "error", err)
						continue
					}
					if pruned > 0 {
						log.Info("autoprune", "pruned connections past TTL", "count", pruned, "ttl_minutes", int(ttl.Minutes()))
					}
				}
			}
		})
	})
}

// pruneExpiredConnections deletes connections whose credential-failure marking
// is older than ttl. Marking already removed them from the active pool; the TTL
// decides when the dead row itself is dropped. Returns the number pruned.
func pruneExpiredConnections(repo *db.Repo, ttl time.Duration, now time.Time) (int, error) {
	if repo == nil || ttl <= 0 {
		return 0, nil
	}
	cutoff := now.UTC().Add(-ttl)
	ids, err := repo.GetConnectionsDisabledBefore(cutoff)
	if err != nil {
		return 0, err
	}
	pruned := 0
	for _, id := range ids {
		ok, err := repo.DeleteConnectionDisabledBefore(id, cutoff)
		if err != nil {
			return pruned, err
		}
		if ok {
			pruned++
		}
	}
	return pruned, nil
}
