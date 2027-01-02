// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"testing"
	"time"
)

// A member backed by a pool must report the pool's state, not the last
// connection's: one usable connection is ok even while a sibling cools
// down, and a fully parked pool reports cooldown until its earliest
// recovery (the reset instant the 429 named).
func TestComboMemberHealthPoolAggregation(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	early := time.Now().UTC().Add(30 * time.Minute).Truncate(time.Second)
	late := time.Now().UTC().Add(5 * time.Hour).Truncate(time.Second)
	seed := func(id, provider, data string) {
		t.Helper()
		if _, err := repo.RawDB().Exec(
			`INSERT INTO providerConnections (id, provider, authType, name, isActive, data, createdAt, updatedAt)
			 VALUES (?, ?, 'apikey', ?, 1, ?, '2027-01-01T00:00:00Z', '2027-01-01T00:00:00Z')`,
			id, provider, id, data); err != nil {
			t.Fatal(err)
		}
	}
	// Pool A: first connection healthy, second parked — the old
	// last-connection-wins loop reported cooldown here.
	seed("a-ok", "glm", `{}`)
	seed("a-parked", "glm", `{"rateLimitedUntil":"`+late.Format(time.RFC3339)+`","lastError":{"message":"1308 usage limit","timestamp":"2027-01-01T00:00:00Z"}}`)
	// Pool B: every connection parked, at different resets.
	seed("b-late", "synthetic", `{"modelLock_hf:zai-org/GLM-5.2":"`+late.Format(time.RFC3339)+`"}`)
	seed("b-early", "synthetic", `{"rateLimitedUntil":"`+early.Format(time.RFC3339)+`","lastError":{"message":"429 rate limited","timestamp":"2027-01-01T00:00:00Z"}}`)

	h := &DashboardHandler{Repo: repo}
	health := h.comboMemberHealth([]string{"glm/glm-5.2", "synthetic/hf:zai-org/GLM-5.2"}, nil)
	if len(health) != 2 {
		t.Fatalf("health = %+v", health)
	}
	if health[0].Status != "ok" || health[0].Until != "" {
		t.Errorf("pool with a healthy connection = %+v, want ok with no until", health[0])
	}
	if health[1].Status != "cooldown" || health[1].Until != early.Format(time.RFC3339) {
		t.Errorf("fully parked pool = %+v, want cooldown until earliest reset %s", health[1], early.Format(time.RFC3339))
	}
	if health[1].LastError != "429 rate limited" {
		t.Errorf("fully parked pool lastError = %q, want the earliest-recovering connection's error", health[1].LastError)
	}
}

// CodeRabbit minors: a no-auth member with no connection row is healthy
// (keyless is its normal state), a historical lastError on a recovered
// connection does not park the member in "error", and a model-scoped
// error does not mark a sibling model on the same connection.
func TestComboMemberHealthNoAuthAndHistoricalError(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	seed := func(id, provider, data string) {
		t.Helper()
		if _, err := repo.RawDB().Exec(
			`INSERT INTO providerConnections (id, provider, authType, name, isActive, data, createdAt, updatedAt)
			 VALUES (?, ?, 'apikey', ?, 1, ?, '2027-01-01T00:00:00Z', '2027-01-01T00:00:00Z')`,
			id, provider, id, data); err != nil {
			t.Fatal(err)
		}
	}
	seed("recovered", "glm", `{"testStatus":"active","status":"active","lastError":{"message":"old 429","timestamp":"2026-12-01T00:00:00Z"}}`)
	seed("scoped", "synthetic", `{"status":"error","lastError":{"message":"other model broke","model":"hf:other/model","timestamp":"2027-01-01T00:00:00Z"}}`)
	seed("scoped-own", "openrouter", `{"status":"error","lastError":{"message":"this model broke","model":"some-model","timestamp":"2027-01-01T00:00:00Z"}}`)

	h := &DashboardHandler{Repo: repo}
	loader := h.newComboHealthLoader()
	health := loader.health([]string{
		"mimo-free/mimo-v2-flash", "glm/glm-5.2",
		"synthetic/hf:zai-org/GLM-5.2", "openrouter/some-model",
	}, nil)
	want := []string{"ok", "ok", "ok", "error"}
	if len(health) != len(want) {
		t.Fatalf("health = %+v", health)
	}
	for i, status := range want {
		if health[i].Status != status {
			t.Errorf("member %s status = %q, want %q (%+v)", health[i].Member, health[i].Status, status, health[i])
		}
	}
	if health[3].LastError != "this model broke" {
		t.Errorf("own-model scoped error lost: %+v", health[3])
	}
	// The loader is reusable across combos without reloading.
	again := loader.health([]string{"glm/glm-5.2"}, nil)
	if len(again) != 1 || again[0].Status != "ok" {
		t.Errorf("loader reuse = %+v, want ok", again)
	}
}
