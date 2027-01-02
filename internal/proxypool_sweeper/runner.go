// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package proxypool_sweeper

import (
	"context"
	"fmt"
	"sync"
	"time"

	applog "github.com/yanstd888/9routerx/internal/log"
	"github.com/yanstd888/9routerx/internal/proxyprobe"
)

// Workers and per-probe timeout match the harvester's batch probe: eight
// concurrent dials, twelve seconds each.
const (
	probeWorkers = 8
	probeTimeout = 12 * time.Second
)

// Repo is the slice of *db.Repo the sweeper needs.
type Repo interface {
	ListProxyPools() ([]map[string]any, error)
	UpdateProxyPool(id string, updates map[string]any) error
}

// Prober reports whether one pool URL is alive.
type Prober func(ctx context.Context, proxyURL string) bool

// Sweeper re-probes every URL of every active pool and prunes the dead ones.
type Sweeper struct {
	Repo      Repo
	Probe     Prober
	Threshold int
	Logf      func(format string, args ...any)
}

// Stats summarizes one sweep.
type Stats struct {
	Pools    int
	Probed   int
	Removed  int
	Disabled int
}

// Start is the single wiring point server.go calls. A disabled config starts
// nothing, probes nothing, and writes nothing.
func Start(ctx context.Context, repo Repo, cfg Config) {
	if !cfg.Enabled || repo == nil {
		return
	}
	interval, threshold := cfg.Interval, cfg.Threshold
	if interval <= 0 {
		interval = DefaultInterval
	}
	if threshold < 1 {
		threshold = DefaultThreshold
	}
	s := &Sweeper{
		Repo:      repo,
		Threshold: threshold,
		Probe: func(ctx context.Context, u string) bool {
			return proxyprobe.Probe(ctx, u, probeTimeout, proxyprobe.DefaultPrimaryProbeURL, proxyprobe.DefaultSecondaryProbeURL)
		},
	}
	applog.Info("proxy-health", "health sweeper enabled", "interval", interval.String(), "threshold", threshold)
	go s.RunLoop(ctx, interval)
}

// RunLoop sweeps once per tick. The first sweep waits one full interval: an
// immediate sweep on boot would dial every pool before the server is even up.
func (s *Sweeper) RunLoop(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = DefaultInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.Sweep(ctx)
		}
	}
}

// Sweep probes all URLs of all active pools once. Harvest pools lose dead
// entries from `urls`; manual pools keep them with `health[url].disabled=true`
// so GetClientForConnection skips them without losing the operator's input.
func (s *Sweeper) Sweep(ctx context.Context) Stats {
	var stats Stats
	if s == nil || s.Repo == nil {
		return stats
	}
	pools, err := s.Repo.ListProxyPools()
	if err != nil {
		s.logf("proxy health sweep: list pools: %v", err)
		return stats
	}

	type poolState struct {
		raw     map[string]any
		urls    []string
		harvest bool
	}
	type job struct{ id, url string }

	states := make(map[string]*poolState, len(pools))
	var jobs []job
	for _, raw := range pools {
		id, _ := raw["id"].(string)
		if id == "" {
			continue
		}
		if active, _ := raw["isActive"].(bool); !active {
			continue
		}
		// Per-pool opt-out: autoHealth:false keeps a pool out of the sweep.
		if auto, ok := raw["autoHealth"].(bool); ok && !auto {
			continue
		}
		urls := poolURLs(raw)
		if len(urls) == 0 {
			continue
		}
		states[id] = &poolState{raw: raw, urls: urls, harvest: isHarvestPool(id, raw)}
		for _, u := range urls {
			jobs = append(jobs, job{id: id, url: u})
		}
	}
	if len(jobs) == 0 {
		return stats
	}
	stats.Pools, stats.Probed = len(states), len(jobs)

	results := make(map[job]bool, len(jobs))
	var mu sync.Mutex
	work := make(chan job)
	var wg sync.WaitGroup
	for i := 0; i < probeWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range work {
				ok := s.Probe != nil && s.Probe(ctx, j.url)
				mu.Lock()
				results[j] = ok
				mu.Unlock()
			}
		}()
	}
	for _, j := range jobs {
		work <- j
	}
	close(work)
	wg.Wait()

	threshold := s.threshold()
	now := time.Now().UTC().Format(time.RFC3339)
	for id, st := range states {
		health := healthMap(st.raw)
		kept := make([]string, 0, len(st.urls))
		changed := false
		for _, u := range st.urls {
			entry := healthEntryOf(health[u])
			if results[job{id: id, url: u}] {
				if entry.Fails != 0 || entry.Disabled {
					changed = true
				}
				delete(health, u)
				entry = healthEntry{}
			} else {
				entry.Fails++
				entry.LastFail = now
				changed = true
				if entry.Fails >= threshold {
					if st.harvest {
						stats.Removed++
						delete(health, u)
						continue
					}
					if !entry.Disabled {
						entry.Disabled = true
						stats.Disabled++
					}
				}
			}
			if entry.Fails != 0 || entry.Disabled {
				health[u] = entry.toMap()
			}
			kept = append(kept, u)
		}
		if !changed {
			continue
		}
		updates := map[string]any{"health": health}
		if st.harvest {
			updates["urls"] = kept
		}
		if err := s.Repo.UpdateProxyPool(id, updates); err != nil {
			s.logf("proxy health sweep: update pool %s: %v", id, err)
		}
	}
	s.logf("proxy health sweep: pools=%d probed=%d removed=%d disabled=%d",
		stats.Pools, stats.Probed, stats.Removed, stats.Disabled)
	return stats
}

func (s *Sweeper) threshold() int {
	if s.Threshold >= 1 {
		return s.Threshold
	}
	return DefaultThreshold
}

// logf never logs a URL: pool ids and counts only.
func (s *Sweeper) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
		return
	}
	applog.Info("proxy-health", fmt.Sprintf(format, args...))
}

// poolURLs reads a pool payload's `urls` array, falling back to the single
// `proxyUrl` field older rows use.
func poolURLs(raw map[string]any) []string {
	var out []string
	switch v := raw["urls"].(type) {
	case []any:
		for _, e := range v {
			if s, ok := e.(string); ok && s != "" {
				out = append(out, s)
			}
		}
	case []string:
		for _, s := range v {
			if s != "" {
				out = append(out, s)
			}
		}
	}
	if len(out) == 0 {
		if u, ok := raw["proxyUrl"].(string); ok && u != "" {
			out = append(out, u)
		}
	}
	return out
}

// isHarvestPool reports whether the pool is the harvester's disposable feed
// output: RepoPoolSink's fixed id "harvested", or an explicit harvest flag.
func isHarvestPool(id string, raw map[string]any) bool {
	if id == "harvested" {
		return true
	}
	if h, ok := raw["harvest"].(bool); ok {
		return h
	}
	return false
}

func healthMap(raw map[string]any) map[string]any {
	if m, ok := raw["health"].(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

type healthEntry struct {
	Fails    int
	LastFail string
	Disabled bool
}

func healthEntryOf(v any) healthEntry {
	m, ok := v.(map[string]any)
	if !ok {
		return healthEntry{}
	}
	e := healthEntry{}
	switch f := m["fails"].(type) {
	case float64: // decoded JSON
		e.Fails = int(f)
	case int: // an entry written by this sweeper in the same process
		e.Fails = f
	case int64:
		e.Fails = int(f)
	}
	e.LastFail, _ = m["lastFail"].(string)
	e.Disabled, _ = m["disabled"].(bool)
	return e
}

func (e healthEntry) toMap() map[string]any {
	m := map[string]any{"fails": e.Fails}
	if e.LastFail != "" {
		m["lastFail"] = e.LastFail
	}
	if e.Disabled {
		m["disabled"] = true
	}
	return m
}
