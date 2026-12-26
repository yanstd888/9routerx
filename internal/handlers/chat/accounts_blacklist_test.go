// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/db"
)

// TestAccountsBlacklistTTLConfig pins the contract: 0 (default) keeps the
// old behavior, a positive value activates the override window.
func TestAccountsBlacklistTTLConfig(t *testing.T) {
	t.Cleanup(func() { SetAccountsBlacklistTTL(0) })
	SetAccountsBlacklistTTL(0)
	if accountsBlacklistTTLActive() {
		t.Error("default must be inactive")
	}
	SetAccountsBlacklistTTL(30)
	if !accountsBlacklistTTLActive() {
		t.Error("positive minutes must activate the blacklist")
	}
	until := accountsBlacklistUntil(time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC))
	want := time.Date(2026, 11, 18, 12, 30, 0, 0, time.UTC)
	if !until.Equal(want) {
		t.Errorf("blacklist until = %v, want %v (30 minutes)", until, want)
	}
}

// The sweep used to only log the ids it read; the TTL must actually drop the
// dead rows, and only the ones past it.
func TestPruneExpiredConnections(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	insert := func(id string, disabledAt string) {
		t.Helper()
		if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, disabledReason, disabledAt, data, createdAt, updatedAt) VALUES
			(?, 'deepseek', 'apikey', ?, 0, 0, 'auth_error', ?, '{}', '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
			id, id, disabledAt); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	insert("conn-expired", now.Add(-2*time.Hour).Format(time.RFC3339))
	insert("conn-fresh", now.Add(-10*time.Minute).Format(time.RFC3339))

	pruned, err := pruneExpiredConnections(repo, time.Hour, now)
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if pruned != 1 {
		t.Fatalf("pruned = %d, want 1", pruned)
	}
	var gone, kept int
	if err := database.QueryRow(`SELECT COUNT(*) FROM providerConnections WHERE id = 'conn-expired'`).Scan(&gone); err != nil {
		t.Fatalf("count expired: %v", err)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM providerConnections WHERE id = 'conn-fresh'`).Scan(&kept); err != nil {
		t.Fatalf("count fresh: %v", err)
	}
	if gone != 0 || kept != 1 {
		t.Fatalf("expired=%d fresh=%d, want 0/1", gone, kept)
	}

	// Re-enabled between the read and the delete: the DELETE re-checks and
	// keeps it rather than deleting a live connection.
	if _, err := database.Exec(`UPDATE providerConnections SET isActive = 1 WHERE id = 'conn-fresh'`); err != nil {
		t.Fatalf("re-enable: %v", err)
	}
	ok, err := repo.DeleteConnectionDisabledBefore("conn-fresh", now)
	if err != nil {
		t.Fatalf("delete re-enabled: %v", err)
	}
	if ok {
		t.Error("re-enabled connection was pruned")
	}
}

// TestAutopruneSweepStartedOnce pins the once-guard: four construction sites
// share NewChatHandler, so without a sync.Once each would spawn its own
// process-lifetime ticker. Only the first StartKeysAutopruneSweep call may
// launch the sweep goroutine.
func TestAutopruneSweepStartedOnce(t *testing.T) {
	resetKeysAutopruneSweepForTest()
	t.Cleanup(resetKeysAutopruneSweepForTest)

	var spawns atomic.Int32
	keysAutopruneSpawn = func(fn func()) {
		spawns.Add(1)
	}

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	h := &ChatHandler{Repo: repo}

	// First call spawns; second/third are no-ops.
	StartKeysAutopruneSweep(context.Background(), h, time.Minute)
	StartKeysAutopruneSweep(context.Background(), h, time.Minute)
	StartKeysAutopruneSweep(context.Background(), h, time.Minute)

	if got := spawns.Load(); got != 1 {
		t.Errorf("spawns = %d, want 1 (once-guard must collapse the four NewChatHandler construction sites into one sweep goroutine)", got)
	}
}
