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

// The sweep must never delete a disabled row: a misclassified permanent
// error would destroy the credential with no recovery path. It only counts
// the rows past the TTL; both rows stay, disabled, for operator review.
func TestCountExpiredDisabledConnectionsKeepsRows(t *testing.T) {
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
	// Rows disabled after each permanent-error class must survive the sweep.
	for _, status := range []string{"401", "403", "402"} {
		id := "conn-permanent-" + status
		if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, disabledReason, disabledAt, data, createdAt, updatedAt) VALUES
			(?, 'deepseek', 'apikey', ?, 0, 0, ?, ?, '{}', '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
			id, id, "upstream "+status+": permanent", now.Add(-2*time.Hour).Format(time.RFC3339)); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	insert("conn-fresh", now.Add(-10*time.Minute).Format(time.RFC3339))

	expired, err := countExpiredDisabledConnections(repo, time.Hour, now)
	if err != nil {
		t.Fatalf("count expired: %v", err)
	}
	if expired != 4 {
		t.Fatalf("expired = %d, want 4", expired)
	}
	var gone, kept int
	if err := database.QueryRow(`SELECT COUNT(*) FROM providerConnections WHERE id = 'conn-expired'`).Scan(&gone); err != nil {
		t.Fatalf("count expired: %v", err)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM providerConnections WHERE id = 'conn-fresh'`).Scan(&kept); err != nil {
		t.Fatalf("count fresh: %v", err)
	}
	if gone != 1 || kept != 1 {
		t.Fatalf("expired=%d fresh=%d, want 1/1 (rows kept, not deleted)", gone, kept)
	}
	var permanent int
	if err := database.QueryRow(`SELECT COUNT(*) FROM providerConnections WHERE id LIKE 'conn-permanent-%'`).Scan(&permanent); err != nil {
		t.Fatalf("count permanent: %v", err)
	}
	if permanent != 3 {
		t.Fatalf("permanent-error rows = %d, want 3 (401/403/402 rows kept)", permanent)
	}

	// Re-enabling clears the disabled marking, so a later manual disable
	// cannot inherit a stale disabledAt.
	if err := repo.SetConnectionStatus("conn-expired", true); err != nil {
		t.Fatalf("re-enable expired: %v", err)
	}
	var reason, at string
	if err := database.QueryRow(`SELECT disabledReason, disabledAt FROM providerConnections WHERE id = 'conn-expired'`).Scan(&reason, &at); err != nil {
		t.Fatalf("read marking: %v", err)
	}
	if reason != "" || at != "" {
		t.Fatalf("marking after re-enable = (%q, %q), want cleared", reason, at)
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
