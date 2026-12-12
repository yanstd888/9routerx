// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"9routerx/proxy/internal/db"
	"9routerx/proxy/internal/handlerutil"
	"9routerx/proxy/internal/models"
)

// rrTestConnections returns three connections with distinct ids, in DB
// priority order, so a test can tell whether rotation actually reordered them.
// rrTestConnections stamps LastUsedAt so the LRU/sticky selector has a
// rotation history to act on: with no stamps every row ties and the selector
// legitimately returns priority order.
// rrTestConnections gives conn-a a recency stamp AND a consecutive-use count
// already at the sticky limit, so a sticky selector must hand off to the least
// recently used row rather than keep serving conn-a. With no history the
// selector legitimately returns priority order and the assertion would prove
// nothing.
func rrTestConnections() []*models.ProviderConnection {
	mk := func(id, used string, count int) *models.ProviderConnection {
		stamp := used
		c := count
		return &models.ProviderConnection{ID: id, Provider: "openai", IsActive: 1, LastUsedAt: &stamp, ConsecutiveUseCount: &c}
	}
	return []*models.ProviderConnection{
		mk("conn-a", "2026-01-01T00:00:03Z", 1),
		mk("conn-b", "2026-01-01T00:00:02Z", 0),
		mk("conn-c", "2026-01-01T00:00:01Z", 0),
	}
}

// TestApplyConnectionStrategy_StickyRoundRobinRotates pins R-1: the /profile
// select offers `sticky-round-robin`, and that value silently did NOTHING —
// applyConnectionStrategy only rotated on round-robin|roundrobin|sticky, so a
// profile that picked "Sticky Round-Robin" kept DB priority order while the UI
// claimed it was active. The value must rotate like the equivalent upstream
// binary toggle.
func TestApplyConnectionStrategy_StickyRoundRobinRotates(t *testing.T) {
	h := NewChatHandler(nil)
	strat := db.ProviderStrategy{RotateStrategy: "sticky-round-robin", StickyLimit: 1}
	got := h.applyConnectionStrategy(rrTestConnections(), strat)
	if len(got) != 3 {
		t.Fatalf("rotated list has %d entries, want 3", len(got))
	}
	t.Logf("sticky-round-robin order: %s %s %s", got[0].ID, got[1].ID, got[2].ID)
	// LRU picks the least-recently-used row first (conn-c), which is exactly
	// what distinguishes rotation from the no-op that kept priority order.
	if got[0].ID == "conn-a" {
		t.Errorf("sticky-round-robin kept DB priority order (first=%s): rotation is a silent no-op", got[0].ID)
	}
	if want := map[string]bool{"conn-b": true, "conn-c": true}; !want[got[0].ID] {
		t.Errorf("sticky-round-robin first = %s, want the LRU row (conn-b or conn-c)", got[0].ID)
	}
}

// TestApplyConnectionStrategy_FailoverKeepsPriority pins the other half of
// R-1: `failover` is genuinely "try in priority order, move on error", so it
// must keep DB priority order rather than being mapped onto rotation.
func TestApplyConnectionStrategy_FailoverKeepsPriority(t *testing.T) {
	h := NewChatHandler(nil)
	strat := db.ProviderStrategy{RotateStrategy: "failover", StickyLimit: 1}
	got := h.applyConnectionStrategy(rrTestConnections(), strat)
	if got[0].ID != "conn-a" {
		t.Errorf("failover reordered connections (first=%s), want priority order", got[0].ID)
	}
}

// TestConnRotationStrategy_MapsStickyRoundRobin pins that the stored
// fallbackStrategy value "sticky-round-robin" reaches the strategy resolver as
// a value the rotation switch understands, and that a failover value stays
// failover rather than becoming rotation.
func TestConnRotationStrategy_MapsStickyRoundRobin(t *testing.T) {
	// `failover` is stored verbatim and lands in applyConnectionStrategy's
	// default arm, which keeps DB priority order — so it is recorded here as a
	// non-rotating value rather than asserted to be cleared.
	cases := map[string]struct{ wantRotate string }{
		"sticky-round-robin": {wantRotate: "sticky"},
		"round-robin":        {wantRotate: "round-robin"},
		"failover":           {wantRotate: "failover"},
	}
	for stored, want := range cases {
		settings := &db.SettingsData{FallbackStrategy: stored}
		strat := connRotationStrategy(settings, "openai")
		if strat.RotateStrategy != want.wantRotate {
			t.Errorf("fallbackStrategy %q -> RotateStrategy %q, want %q", stored, strat.RotateStrategy, want.wantRotate)
		}
		if got := NewChatHandler(nil).applyConnectionStrategy(rrTestConnections(), strat); got[0].ID != "conn-a" {
			t.Errorf("fallbackStrategy %q reordered connections (first=%s)", stored, got[0].ID)
		}
	}
}

// TestConnRotationStrategy_StickyDefaultFive pins the connection round-robin
// sticky limit default to 5: an operator who never typed a value keeps an
// account for five turns (prompt-cache friendly), never a limit of 1 that pins
// one account forever by accident.
func TestConnRotationStrategy_StickyDefaultFive(t *testing.T) {
	settings := &db.SettingsData{FallbackStrategy: "sticky-round-robin"}
	strat := connRotationStrategy(settings, "openai")
	if strat.StickyLimit != 5 {
		t.Errorf("StickyLimit = %d, want the default 5", strat.StickyLimit)
	}
}

// TestConnRotationStrategy_SavedLimitWins pins that an explicit operator value
// is authoritative over the default: aligning the default to 5 must not
// override a saved 3.
func TestConnRotationStrategy_SavedLimitWins(t *testing.T) {
	settings := &db.SettingsData{FallbackStrategy: "sticky-round-robin", StickyRoundRobinLimit: 3}
	strat := connRotationStrategy(settings, "openai")
	if strat.StickyLimit != 3 {
		t.Errorf("StickyLimit = %d, want the saved 3", strat.StickyLimit)
	}
}

// TestGetBestConnection_EvictsAffinityBoundToCoolingAccount pins R-3: a
// session bound to an account that is now cooling down must be evicted on the
// first resolve, so rotation can advance to an eligible account. Affinity
// bindings live for the session TTL; without this eviction a bound-but-cooling
// account would keep being re-selected (or starve rotation) for the rest of its
// TTL. The eviction lives in getBestConnectionWithContext, so the regression is
// asserted at that seam rather than against the store in isolation.
func TestGetBestConnection_EvictsAffinityBoundToCoolingAccount(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	t.Cleanup(cleanup)
	dropSeededConn(t, database)
	_, _ = database.Exec(`DELETE FROM providerConnections`)
	repo := db.NewRepo(database)
	h := NewChatHandler(repo)
	// conn-hot is parked with an account-wide rateLimitedUntil in the future;
	// conn-idle is healthy.
	hotData, _ := json.Marshal(map[string]any{
		"apiKey":           "sk-hot",
		"baseUrl":          "http://127.0.0.1:1",
		"rateLimitedUntil": "2099-01-01T00:00:00Z",
	})
	idleData, _ := json.Marshal(map[string]any{"apiKey": "sk-idle", "baseUrl": "http://127.0.0.1:1"})
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES ('conn-hot','deepseek','apikey','hot',1,1,?,'2026-07-18T00:00:00Z','2026-07-18T00:00:00Z')`, string(hotData)); err != nil {
		t.Fatalf("seed hot conn: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES ('conn-idle','deepseek','apikey','idle',2,1,?,'2026-07-18T00:00:00Z','2026-07-18T00:00:00Z')`, string(idleData)); err != nil {
		t.Fatalf("seed idle conn: %v", err)
	}
	sessionID := "sess-rr-evict"
	model := "deepseek-chat"
	// Affinity only applies while a rotation strategy is active, so the test
	// sets one — otherwise the affinity block is skipped and there is nothing
	// to evict (that is the same guard the production path honours).
	if err := repo.SetProviderStrategy("deepseek", db.ProviderStrategy{RotateStrategy: "round-robin"}); err != nil {
		t.Fatalf("SetProviderStrategy: %v", err)
	}
	h.getSessionAffinity().Bind("deepseek", model, sessionID, "conn-hot")
	ctx := handlerutil.WithSessionID(context.Background(), sessionID)
	conn, _, err := h.getBestConnectionWithContext(ctx, "deepseek", "", nil, model)
	if err != nil {
		t.Fatalf("getBestConnectionWithContext: %v", err)
	}
	if conn == nil || conn.ID != "conn-idle" {
		t.Fatalf("selected %v, want the healthy conn-idle", connID(conn))
	}
	// The binding must no longer point at the cooling account: upstream
	// re-binds to the account actually served, and leaving a stale pointer to a
	// parked account would send later requests in this session back to it.
	if bound, still := h.getSessionAffinity().Get("deepseek", model, sessionID); still && bound == "conn-hot" {
		t.Error("affinity binding to the cooling account survived; this session keeps hitting a parked account")
	}
}

func connID(c *models.ProviderConnection) string {
	if c == nil {
		return "<nil>"
	}
	return c.ID
}

// TestApplyConnectionStrategy_RotationWindowKeepsTail pins that ROTATION_WINDOW
// only narrows WHICH connection is picked, not which ones the caller may fail
// over to. The window used to slice the candidate list itself, so everything
// past the window became unreachable for the whole request.
func TestApplyConnectionStrategy_RotationWindowKeepsTail(t *testing.T) {
	t.Setenv("ROTATION_WINDOW", "2")
	h := NewChatHandler(nil)
	got := h.applyConnectionStrategy(rrTestConnections(), db.ProviderStrategy{RotateStrategy: "round-robin", StickyLimit: 1})
	if len(got) != 3 {
		t.Fatalf("got %d candidates, want all 3: the window must not drop the tail", len(got))
	}
	seen := map[string]bool{}
	for _, c := range got {
		seen[c.ID] = true
	}
	if !seen["conn-c"] {
		t.Errorf("conn-c was dropped by the rotation window: %v", got)
	}
}

// TestSelectByRecency_EqualStampKeepsListOrder pins the tie-break comment: with
// equal stamps the FIRST row (priority order) keeps serving, not the last.
func TestSelectByRecency_EqualStampKeepsListOrder(t *testing.T) {
	h := NewChatHandler(nil)
	stamp := "2026-01-01T00:00:03Z"
	count := 0
	a := &models.ProviderConnection{ID: "a", LastUsedAt: &stamp, ConsecutiveUseCount: &count}
	b := &models.ProviderConnection{ID: "b", LastUsedAt: &stamp, ConsecutiveUseCount: &count}
	got := h.selectByRecency([]*models.ProviderConnection{a, b}, 5, 0)
	if got[0].ID != "a" {
		t.Errorf("equal stamps selected %s, want the first row (a)", got[0].ID)
	}
}

// TestGetBestConnection_PreFiltersCoolingBeforeRotation pins that a parked
// account is not handed to the rotation selector: the selector stamps its
// winner, and stamping an account that the loop then skips both burns a
// rotation slot and pollutes that account's counter.
func TestGetBestConnection_PreFiltersCoolingBeforeRotation(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	t.Cleanup(cleanup)
	dropSeededConn(t, database)
	_, _ = database.Exec(`DELETE FROM providerConnections`)
	repo := db.NewRepo(database)
	h := NewChatHandler(repo)
	oldStamp := "2026-01-01T00:00:01Z"
	coldData, _ := json.Marshal(map[string]any{
		"apiKey":           "sk-cold",
		"baseUrl":          "http://127.0.0.1:1",
		"rateLimitedUntil": "2099-01-01T00:00:00Z",
	})
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, lastUsedAt, consecutiveUseCount, createdAt, updatedAt) VALUES ('conn-cold','deepseek','apikey','cold',1,1,?,?,0,'2026-07-18T00:00:00Z','2026-07-18T00:00:00Z')`, string(coldData), oldStamp); err != nil {
		t.Fatalf("seed cold conn: %v", err)
	}
	hotData, _ := json.Marshal(map[string]any{"apiKey": "sk-hot", "baseUrl": "http://127.0.0.1:1"})
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, lastUsedAt, consecutiveUseCount, createdAt, updatedAt) VALUES ('conn-hot','deepseek','apikey','hot',2,1,?,'2026-01-01T00:00:09Z',1,'2026-07-18T00:00:00Z','2026-07-18T00:00:00Z')`, string(hotData)); err != nil {
		t.Fatalf("seed hot conn: %v", err)
	}
	if err := repo.SetProviderStrategy("deepseek", db.ProviderStrategy{RotateStrategy: "round-robin", StickyLimit: 1}); err != nil {
		t.Fatalf("SetProviderStrategy: %v", err)
	}
	conn, _, err := h.getBestConnectionWithContext(context.Background(), "deepseek", "", nil, "deepseek-chat")
	if err != nil {
		t.Fatalf("getBestConnectionWithContext: %v", err)
	}
	if conn == nil || conn.ID != "conn-hot" {
		t.Fatalf("selected %v, want the healthy conn-hot", connID(conn))
	}
	var stamp string
	if err := database.QueryRow(`SELECT lastUsedAt FROM providerConnections WHERE id='conn-cold'`).Scan(&stamp); err != nil {
		t.Fatalf("read cold stamp: %v", err)
	}
	if stamp != oldStamp {
		t.Errorf("the cooling account was stamped by the selector: %q -> %q", oldStamp, stamp)
	}
}

// TestSelectByRecencyRotatesAcrossMoreThanThree pins that a provider with four
// accounts still rotates through all of them: nothing in the window/tie-break
// or cooldown work may leave the fourth account unreachable.
func TestSelectByRecencyRotatesAcrossMoreThanThree(t *testing.T) {
	h := NewChatHandler(nil)
	mk := func(id string) *models.ProviderConnection {
		count := 0
		return &models.ProviderConnection{ID: id, ConsecutiveUseCount: &count}
	}
	conns := []*models.ProviderConnection{mk("a"), mk("b"), mk("c"), mk("d")}
	seen := map[string]int{}
	for range 4 {
		conns = h.selectByRecency(conns, 1, 0)
		seen[conns[0].ID]++
	}
	if len(seen) != 4 {
		t.Fatalf("only %d of 4 accounts served: %v", len(seen), seen)
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("%s served %d times in 4 picks, want 1: %v", id, n, seen)
		}
	}
}

// TestSelectByRecencyRotatesAcrossFiftyAndHundred pins that the selector keeps
// cycling through a large pool: with 50 or 100 accounts and stickyLimit 1, one
// full round serves every account exactly once. The selection is O(n) per pick
// and the rotation stamp is persisted per winner, so the pool size alone must
// not skip or repeat an account.
func TestSelectByRecencyRotatesAcrossFiftyAndHundred(t *testing.T) {
	for _, size := range []int{50, 100} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			h := NewChatHandler(nil)
			conns := make([]*models.ProviderConnection, 0, size)
			for i := range size {
				count := 0
				conns = append(conns, &models.ProviderConnection{
					ID:                  fmt.Sprintf("conn-%03d", i),
					ConsecutiveUseCount: &count,
				})
			}
			seen := map[string]int{}
			for range size {
				conns = h.selectByRecency(conns, 1, 0)
				seen[conns[0].ID]++
			}
			if len(seen) != size {
				t.Fatalf("%d accounts: only %d were ever served", size, len(seen))
			}
			for id, n := range seen {
				if n != 1 {
					t.Errorf("%s served %d times in one round, want 1", id, n)
				}
			}
		})
	}
}
