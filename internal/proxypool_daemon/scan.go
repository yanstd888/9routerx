// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package proxypool_daemon

import (
	"context"
)

// PoolLister reads every proxy pool as its dashboard map shape (id, urls, ...).
type PoolLister interface {
	ListProxyPools() ([]map[string]any, error)
}

// PoolDeleter removes one pool.
type PoolDeleter interface {
	DeleteProxyPool(id string) error
}

// BindingCounter reports how many provider connections use a pool. A bound pool
// is never auto-deleted, whatever its probe says: deleting it would break live
// traffic.
type BindingCounter interface {
	CountProxyPoolBindings() map[string]int
}

// ScanResult reports what one auto-scan pass found.
type ScanResult struct {
	Checked int
	Dead    []string // pool ids whose only URLs failed the probe
	Deleted []string // pool ids actually removed (empty in dry-run)
	Skipped []string // dead but kept because bound
}

// ScanCycle probes every pool URL once and decides what to do with dead pools.
// With dryRun true nothing is deleted; the returned ScanResult still lists what
// would be. A pool is "dead" only when every one of its URLs fails the probe,
// and it is skipped when bound to a live connection.
func ScanCycle(ctx context.Context, lister PoolLister, deleter PoolDeleter, bindings BindingCounter, prober HTTPProber, dryRun bool) ScanResult {
	var res ScanResult
	if lister == nil || prober == nil {
		return res
	}
	pools, err := lister.ListProxyPools()
	if err != nil {
		return res
	}
	bound := map[string]int{}
	if bindings != nil {
		bound = bindings.CountProxyPoolBindings()
	}
	for _, pool := range pools {
		if pool == nil {
			continue
		}
		if ctx.Err() != nil {
			return res
		}
		id, _ := pool["id"].(string)
		if id == "" {
			continue
		}
		var urls []string
		if raw, ok := pool["urls"].([]any); ok {
			for _, u := range raw {
				if s, ok := u.(string); ok && s != "" {
					urls = append(urls, s)
				}
			}
		} else if single, ok := pool["proxyUrl"].(string); ok && single != "" {
			urls = append(urls, single)
		}
		if len(urls) == 0 {
			// Nothing probeable: not evidence of death, so leave the pool alone.
			continue
		}
		res.Checked++
		alive := false
		for _, u := range urls {
			if prober.Probe(ctx, u) {
				alive = true
				break
			}
			if ctx.Err() != nil {
				// Cancelled mid-probe: the failure says nothing about the
				// pool, so abort the cycle without recording or deleting.
				return res
			}
		}
		if alive {
			continue
		}
		res.Dead = append(res.Dead, id)
		if bound[id] > 0 {
			res.Skipped = append(res.Skipped, id)
			continue
		}
		if dryRun || deleter == nil {
			continue
		}
		if err := deleter.DeleteProxyPool(id); err == nil {
			res.Deleted = append(res.Deleted, id)
		}
	}
	return res
}
