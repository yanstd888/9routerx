// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package proxypool_sweeper

import (
	"context"
	"sync"
	"testing"
	"time"
)

type fakeRepo struct {
	mu        sync.Mutex
	pools     []map[string]any
	listCalls int
	updates   map[string]map[string]any
}

func (f *fakeRepo) ListProxyPools() ([]map[string]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listCalls++
	return f.pools, nil
}

func (f *fakeRepo) UpdateProxyPool(id string, updates map[string]any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.updates == nil {
		f.updates = make(map[string]map[string]any)
	}
	merged := make(map[string]any, len(updates))
	for k, v := range updates {
		merged[k] = v
	}
	f.updates[id] = merged
	for _, p := range f.pools {
		if p["id"] == id {
			for k, v := range updates {
				p[k] = v
			}
		}
	}
	return nil
}

func (f *fakeRepo) pool(id string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.pools {
		if p["id"] == id {
			return p
		}
	}
	return nil
}

func (f *fakeRepo) updateCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.updates)
}

func newSweeper(repo *fakeRepo, dead ...string) *Sweeper {
	deadSet := make(map[string]bool, len(dead))
	for _, d := range dead {
		deadSet[d] = true
	}
	return &Sweeper{
		Repo:      repo,
		Threshold: 3,
		Logf:      func(string, ...any) {},
		Probe: func(_ context.Context, u string) bool {
			return !deadSet[u]
		},
	}
}

func TestSweep_HarvestPoolDropsDeadURLAfterThreshold(t *testing.T) {
	repo := &fakeRepo{pools: []map[string]any{{
		"id":       "harvested",
		"isActive": true,
		"urls":     []any{"http://dead:1", "http://alive:2"},
	}}}
	s := newSweeper(repo, "http://dead:1")

	for i := 0; i < 2; i++ {
		s.Sweep(context.Background())
	}
	if got := poolURLs(repo.pool("harvested")); len(got) != 2 {
		t.Fatalf("after 2 failures urls = %v, want both kept", got)
	}

	stats := s.Sweep(context.Background())
	if stats.Removed != 1 {
		t.Fatalf("Removed = %d, want 1", stats.Removed)
	}
	got := poolURLs(repo.pool("harvested"))
	if len(got) != 1 || got[0] != "http://alive:2" {
		t.Fatalf("urls = %v, want only the alive URL", got)
	}
	health := repo.pool("harvested")["health"].(map[string]any)
	if _, ok := health["http://alive:2"]; ok {
		t.Fatalf("healthy URL must not carry a health entry: %v", health)
	}
}

func TestSweep_PrunedHarvestURLDropsHealthEntry(t *testing.T) {
	repo := &fakeRepo{pools: []map[string]any{{
		"id":       "harvested",
		"isActive": true,
		"urls":     []any{"http://dead:1"},
	}}}
	s := newSweeper(repo, "http://dead:1")

	for i := 0; i < 3; i++ {
		s.Sweep(context.Background())
	}
	if got := poolURLs(repo.pool("harvested")); len(got) != 0 {
		t.Fatalf("urls = %v, want the dead URL pruned", got)
	}
	health := healthMap(repo.pool("harvested"))
	if e, ok := health["http://dead:1"]; ok {
		t.Fatalf("pruned URL must not keep a health entry, got %v", e)
	}

	// Rediscovered URL must start clean, not inherit the old fails/disabled state.
	repo.pool("harvested")["urls"] = []any{"http://dead:1"}
	s.Probe = func(context.Context, string) bool { return true }
	if stats := s.Sweep(context.Background()); stats.Disabled != 0 {
		t.Fatalf("Disabled = %d, want 0", stats.Disabled)
	}
	if health := healthMap(repo.pool("harvested")); len(health) != 0 {
		t.Fatalf("health = %v, want empty after one successful sweep", health)
	}
}

func TestSweep_ManualPoolDisablesInsteadOfDropping(t *testing.T) {
	repo := &fakeRepo{pools: []map[string]any{{
		"id":       "manual",
		"isActive": true,
		"urls":     []any{"http://dead:1"},
	}}}
	s := newSweeper(repo, "http://dead:1")

	for i := 0; i < 3; i++ {
		s.Sweep(context.Background())
	}

	p := repo.pool("manual")
	urls := p["urls"].([]any)
	if len(urls) != 1 || urls[0] != "http://dead:1" {
		t.Fatalf("manual urls = %v, want the entry kept", urls)
	}
	health := p["health"].(map[string]any)
	entry := health["http://dead:1"].(map[string]any)
	if disabled, _ := entry["disabled"].(bool); !disabled {
		t.Fatalf("manual entry = %v, want disabled after 3 failures", entry)
	}
}

func TestSweep_SuccessResetsScore(t *testing.T) {
	repo := &fakeRepo{pools: []map[string]any{{
		"id":       "manual",
		"isActive": true,
		"urls":     []any{"http://flaky:1"},
		"health": map[string]any{
			"http://flaky:1": map[string]any{"fails": float64(2), "lastFail": "2026-01-01T00:00:00Z"},
		},
	}}}
	s := newSweeper(repo)

	s.Sweep(context.Background())

	health := repo.pool("manual")["health"].(map[string]any)
	if len(health) != 0 {
		t.Fatalf("health = %v, want reset on success", health)
	}
}

func TestSweep_SkipsInactiveAndOptedOutPools(t *testing.T) {
	repo := &fakeRepo{pools: []map[string]any{
		{"id": "inactive", "isActive": false, "urls": []any{"http://dead:1"}},
		{"id": "optedout", "isActive": true, "autoHealth": false, "urls": []any{"http://dead:1"}},
	}}
	probes := 0
	s := &Sweeper{
		Repo:      repo,
		Threshold: 3,
		Logf:      func(string, ...any) {},
		Probe:     func(context.Context, string) bool { probes++; return false },
	}

	if stats := s.Sweep(context.Background()); stats.Probed != 0 || probes != 0 {
		t.Fatalf("Probed = %d, probes = %d, want zero", stats.Probed, probes)
	}
	if repo.updateCount() != 0 {
		t.Fatalf("updates = %d, want none", repo.updateCount())
	}
}

func TestStart_DisabledGateDoesNothing(t *testing.T) {
	repo := &fakeRepo{pools: []map[string]any{{"id": "p", "isActive": true, "urls": []any{"http://a:1"}}}}
	Start(context.Background(), repo, Config{Enabled: false, Interval: time.Millisecond, Threshold: 3})

	if repo.listCalls != 0 {
		t.Fatalf("listCalls = %d, a disabled gate must not touch pools", repo.listCalls)
	}
}

func TestConfigFromEnv(t *testing.T) {
	t.Setenv(EnvEnabled, "true")
	t.Setenv(EnvInterval, "5m")
	t.Setenv(EnvThreshold, "2")
	cfg := ConfigFromEnv()
	if !cfg.Enabled || cfg.Interval != 5*time.Minute || cfg.Threshold != 2 {
		t.Fatalf("cfg = %+v", cfg)
	}

	t.Setenv(EnvEnabled, "")
	t.Setenv(EnvInterval, "bogus")
	t.Setenv(EnvThreshold, "0")
	cfg = ConfigFromEnv()
	if cfg.Enabled || cfg.Interval != DefaultInterval || cfg.Threshold != DefaultThreshold {
		t.Fatalf("defaults = %+v", cfg)
	}
}
