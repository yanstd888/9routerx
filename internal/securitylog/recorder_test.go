// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package securitylog

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/db"
)

func openTestRepo(t *testing.T) *db.Repo {
	t.Helper()
	dir := t.TempDir()
	conn, err := db.OpenDatabase(filepath.Join(dir, "sec.sqlite"))
	if err != nil {
		t.Fatalf("OpenDatabase: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := db.EnsureCoreSchema(conn); err != nil {
		t.Fatalf("EnsureCoreSchema: %v", err)
	}
	return db.NewRepo(conn)
}

func TestRecorderAsyncAndFlush(t *testing.T) {
	repo := openTestRepo(t)
	rec := NewRecorder(repo, 500)
	defer rec.Close()

	for i := 0; i < 50; i++ {
		rec.Record(Entry{
			Type:     "login_failed",
			Severity: "warn",
			IP:       "127.0.0.1",
			Detail:   fmt.Sprintf("attempt %d", i),
		})
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := rec.Flush(ctx); err != nil {
		t.Fatalf("Flush failed: %v", err)
	}

	entries, err := repo.GetSecurityLogs(ctx, 100, "")
	if err != nil {
		t.Fatalf("GetSecurityLogs failed: %v", err)
	}
	if len(entries) != 50 {
		t.Fatalf("entries count = %d, want 50", len(entries))
	}
}

func TestRecorderRetentionTrimsOldest(t *testing.T) {
	repo := openTestRepo(t)
	const keep = 10
	rec := NewRecorder(repo, keep)
	defer rec.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Insert 30 entries sequentially with flush
	for i := 1; i <= 30; i++ {
		rec.Record(Entry{
			Type:     "probe",
			Severity: "critical",
			IP:       "10.0.0.1",
			Detail:   fmt.Sprintf("probe-%d", i),
		})
	}

	if err := rec.Flush(ctx); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	// Trigger retention trim
	if _, err := repo.TrimSecurityLog(ctx, keep); err != nil {
		t.Fatalf("TrimSecurityLog: %v", err)
	}

	remaining, err := repo.GetSecurityLogs(ctx, 100, "")
	if err != nil {
		t.Fatalf("GetSecurityLogs: %v", err)
	}
	if len(remaining) != keep {
		t.Fatalf("remaining = %d, want %d", len(remaining), keep)
	}
	// Oldest should have been pruned; newest (probe-30) must be present at head
	if remaining[0].Detail != "probe-30" {
		t.Errorf("newest entry = %q, want probe-30", remaining[0].Detail)
	}
	// The oldest preserved in remaining should be probe-21
	last := remaining[len(remaining)-1]
	if last.Detail != "probe-21" {
		t.Errorf("oldest preserved entry = %q, want probe-21", last.Detail)
	}
}

func TestRecorderNonBlockingUnderFlood(t *testing.T) {
	repo := openTestRepo(t)
	rec := NewRecorder(repo, 500)
	defer rec.Close()

	// Concurrently flood the channel with more than BufferCapacity events
	const flood = 5000
	var wg sync.WaitGroup
	start := time.Now()

	for i := 0; i < flood; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			rec.Record(Entry{
				Type:     "flood_event",
				Severity: "info",
				IP:       "192.168.1.1",
				Detail:   fmt.Sprintf("flood-%d", n),
			})
		}(i)
	}
	wg.Wait()
	duration := time.Since(start)

	// Flooding 5000 events must complete rapidly without blocking callers
	if duration > 2*time.Second {
		t.Errorf("flood took %v, want < 2s (non-blocking drop-oldest)", duration)
	}

	// Dropped count must be non-negative (can be > 0 if buffer saturated)
	t.Logf("dropped events during flood: %d", rec.DroppedCount())
}

// TestRecorderOverflowKeepsQueuedEvidence proves a flood cannot erase events
// already queued (F-6a3675df29).
//
// Dropping the oldest entry discards unpersisted evidence of earlier probes or
// sign-ins; the incoming event is the one a flood supplies, so it is the one
// that must be dropped.
func TestRecorderOverflowKeepsQueuedEvidence(t *testing.T) {
	// No worker: the queue is inspected directly.
	r := &Recorder{ch: make(chan Entry, 2)}
	r.ch <- Entry{Type: "first"}
	r.ch <- Entry{Type: "second"}

	r.Record(Entry{Type: "third"})

	if got := (<-r.ch).Type; got != "first" {
		t.Errorf("oldest queued event was dropped, got %q first", got)
	}
	if got := (<-r.ch).Type; got != "second" {
		t.Errorf("second queued event = %q, want second", got)
	}
	if got := r.DroppedCount(); got != 1 {
		t.Errorf("dropped = %d, want the incoming event counted", got)
	}
}

// TestRecorderPersistsCriticalWhenSaturated proves a critical event is written
// synchronously rather than lost when the queue is full (F-6a3675df29).
func TestRecorderPersistsCriticalWhenSaturated(t *testing.T) {
	repo := openTestRepo(t)
	// No worker, and a full queue: there is no other way the event is written.
	r := &Recorder{repo: repo, ch: make(chan Entry, 1)}
	r.ch <- Entry{Type: "queued"}

	r.Record(Entry{Type: "probe", Severity: "critical", IP: "10.0.0.1", Detail: "must-survive"})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	entries, err := repo.GetSecurityLogs(ctx, 10, "")
	if err != nil {
		t.Fatalf("GetSecurityLogs: %v", err)
	}
	found := false
	for _, e := range entries {
		if e.Detail == "must-survive" {
			found = true
		}
	}
	if !found {
		t.Error("critical event was dropped instead of persisted")
	}
	if got := (<-r.ch).Type; got != "queued" {
		t.Errorf("queued event = %q, want it untouched", got)
	}
}

func TestRecorderCloseIsIdempotentUnderConcurrency(t *testing.T) {
	repo := openTestRepo(t)
	rec := NewRecorder(repo, 100)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec.Close()
		}()
	}
	wg.Wait()
	rec.Close()
}

// TestRecorderFlushAfterCloseReturnsError proves Flush does not block on the
// worker's syncCh once the recorder is closed (F-385).
func TestRecorderFlushAfterCloseReturnsError(t *testing.T) {
	repo := openTestRepo(t)
	rec := NewRecorder(repo, 100)
	rec.Close()

	done := make(chan error, 1)
	go func() { done <- rec.Flush(context.Background()) }()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Flush after Close = nil, want an error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Flush hung after Close")
	}
}

// TestRecorderFlushUnblockedWhenAckAbandoned proves Flush waiting for its ack
// is unblocked when the worker exits without closing it (F-385).
func TestRecorderFlushUnblockedWhenAckAbandoned(t *testing.T) {
	r := &Recorder{syncCh: make(chan chan struct{}), doneCh: make(chan struct{})}
	ackSeen := make(chan chan struct{}, 1)
	go func() { ackSeen <- <-r.syncCh }() // fake worker takes ack, never closes it

	done := make(chan error, 1)
	go func() { done <- r.Flush(context.Background()) }()
	<-ackSeen
	close(r.doneCh) // worker exits, abandoning the ack

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Flush = nil, want an error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Flush hung waiting for an abandoned ack")
	}
}

// TestRecorderFlushRacingCloseAlwaysReturns proves a Flush racing with Close
// is always unblocked (F-385).
func TestRecorderFlushRacingCloseAlwaysReturns(t *testing.T) {
	repo := openTestRepo(t)
	for i := 0; i < 50; i++ {
		rec := NewRecorder(repo, 100)
		done := make(chan error, 1)
		go func() { done <- rec.Flush(context.Background()) }()
		rec.Close()

		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("Flush hung racing with Close")
		}
	}
}
