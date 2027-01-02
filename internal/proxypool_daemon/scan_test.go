// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package proxypool_daemon

import (
	"context"
	"testing"
)

type fakeLister []map[string]any

func (f fakeLister) ListProxyPools() ([]map[string]any, error) { return f, nil }

type fakeDeleter struct{ deleted map[string]bool }

func (d *fakeDeleter) DeleteProxyPool(id string) error {
	d.deleted[id] = true
	return nil
}

type fakeBindings map[string]int

func (b fakeBindings) CountProxyPoolBindings() map[string]int { return b }

// TestScanCycle pins the auto-scan contract:
//   - a pool whose every URL fails the probe is dead
//   - a bound dead pool is kept (never auto-deleted), reported as skipped
//   - an unbound dead pool is deleted when not dry-run
//   - dry-run deletes nothing but still reports what it would
//   - a pool with one alive URL is kept
func TestScanCycle(t *testing.T) {
	pools := fakeLister{
		{"id": "alive", "urls": []any{"http://a:1", "http://a:2"}},
		{"id": "dead-bound", "urls": []any{"http://b:1"}},
		{"id": "dead-free", "urls": []any{"http://c:1"}},
	}
	// a:1 alive; b:1 and c:1 dead.
	prober := fakeProber{"http://a:1": true, "http://a:2": false, "http://b:1": false, "http://c:1": false}
	bindings := fakeBindings{"dead-bound": 2}

	t.Run("dry-run deletes nothing", func(t *testing.T) {
		del := &fakeDeleter{deleted: map[string]bool{}}
		res := ScanCycle(context.Background(), pools, del, bindings, prober, true)
		if res.Checked != 3 {
			t.Errorf("checked = %d, want 3", res.Checked)
		}
		if len(del.deleted) != 0 {
			t.Errorf("dry-run deleted %v, want nothing", del.deleted)
		}
		if len(res.Dead) != 2 {
			t.Errorf("dead = %v, want 2 (dead-bound, dead-free)", res.Dead)
		}
	})

	t.Run("real run deletes only unbound dead", func(t *testing.T) {
		del := &fakeDeleter{deleted: map[string]bool{}}
		res := ScanCycle(context.Background(), pools, del, bindings, prober, false)
		if !del.deleted["dead-free"] {
			t.Errorf("expected dead-free deleted, got %v", del.deleted)
		}
		if del.deleted["dead-bound"] {
			t.Error("bound dead pool must NOT be deleted")
		}
		if del.deleted["alive"] {
			t.Error("alive pool must not be deleted")
		}
		if len(res.Skipped) != 1 || res.Skipped[0] != "dead-bound" {
			t.Errorf("skipped = %v, want [dead-bound]", res.Skipped)
		}
	})
}

// blockingProber signals started, then only returns once ctx is cancelled:
// a probe cut short by shutdown must not count as a failed URL.
type blockingProber struct{ started chan struct{} }

func (p blockingProber) Probe(ctx context.Context, _ string) bool {
	close(p.started)
	<-ctx.Done()
	return false
}

func TestScanCycleAbortsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pools := fakeLister{{"id": "slow", "urls": []any{"http://slow:1"}}}
	prober := blockingProber{started: make(chan struct{})}
	del := &fakeDeleter{deleted: map[string]bool{}}
	go func() {
		<-prober.started
		cancel()
	}()
	res := ScanCycle(ctx, pools, del, nil, prober, false)
	if del.deleted["slow"] {
		t.Error("cancelled scan must not delete the pool")
	}
	if len(res.Dead) != 0 {
		t.Errorf("dead = %v, want none after cancellation", res.Dead)
	}
}

// TestScanCycleNoProbeableURLs pins that a pool with no usable URL is left
// untouched: an empty or malformed URL list must not read as "all URLs dead".
func TestScanCycleNoProbeableURLs(t *testing.T) {
	pools := fakeLister{
		{"id": "empty", "urls": []any{}},
		{"id": "malformed", "urls": []any{"", 42}},
	}
	prober := fakeProber{}
	del := &fakeDeleter{deleted: map[string]bool{}}
	res := ScanCycle(context.Background(), pools, del, fakeBindings{}, prober, false)
	if len(del.deleted) != 0 {
		t.Errorf("deleted %v, want nothing", del.deleted)
	}
	if len(res.Dead) != 0 {
		t.Errorf("dead = %v, want nothing", res.Dead)
	}
	if res.Checked != 0 {
		t.Errorf("checked = %d, want 0 (nothing was probed)", res.Checked)
	}
}
