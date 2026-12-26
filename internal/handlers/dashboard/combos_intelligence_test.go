// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	json "encoding/json/v2"
	"net/http"
	"slices"
	"testing"
)

// rankedClaudeLadder is the strongest-first order the `cc` catalog must
// produce: only the models the intelligence table knows, sorted by rank.
// cc/claude-haiku-4-5-20251001 is ranked in the intelligence table, so it
// appears after the sonnet rung (its rank is weaker than sonnet-5).
var rankedClaudeLadder = []string{
	"cc/claude-opus-5-5",
	"cc/claude-fable-5-1",
	"cc/claude-fable-5",
	"cc/claude-opus-5",
	"cc/claude-sonnet-5",
	"cc/claude-haiku-4-5-20251001",
}

func autoIntelligenceModels(t *testing.T, body []byte) []string {
	t.Helper()
	var resp struct {
		ID     string   `json:"id"`
		Name   string   `json:"name"`
		Models []string `json:"models"`
		Count  int      `json:"count"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("unmarshal auto-intelligence response: %v\n%s", err, body)
	}
	if resp.ID != AutoIntelligenceComboID {
		t.Fatalf("id = %q, want %q", resp.ID, AutoIntelligenceComboID)
	}
	if resp.Count != len(resp.Models) {
		t.Fatalf("count = %d, models = %d", resp.Count, len(resp.Models))
	}
	return resp.Models
}

// TestAutoIntelligenceComboBuildsStrongestFirst pins the generated ladder: the
// reachable chat models of a connected provider, ordered by the intelligence
// table, with unranked models left out, and the combo saved on the
// `intelligence` strategy so the order is recomputed per request.
func TestAutoIntelligenceComboBuildsStrongestFirst(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	router := setupTestRouter(repo)
	seedConnection(t, repo.RawDB(), "claude")

	rec := postJSON(t, router, "/api/combos/auto-intelligence", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("auto-intelligence expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := autoIntelligenceModels(t, rec.Body.Bytes()); !slices.Equal(got, rankedClaudeLadder) {
		t.Fatalf("models = %v, want %v", got, rankedClaudeLadder)
	}

	combo, err := repo.GetComboById(AutoIntelligenceComboID)
	if err != nil || combo == nil {
		t.Fatalf("combo row: %+v err=%v", combo, err)
	}
	if combo.Kind == nil || *combo.Kind != autoIntelligenceComboKind {
		t.Fatalf("kind = %v, want %q", combo.Kind, autoIntelligenceComboKind)
	}
	var stored []string
	if err := json.Unmarshal([]byte(combo.Models), &stored); err != nil {
		t.Fatalf("stored models are not a JSON array: %v", err)
	}
	if !slices.Equal(stored, rankedClaudeLadder) {
		t.Fatalf("stored models = %v, want %v", stored, rankedClaudeLadder)
	}

	settings, err := repo.GetSettings()
	if err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	if got := settings.ComboStrategies[autoIntelligenceComboName].Strategy; got != "intelligence" {
		t.Fatalf("combo strategy = %q, want intelligence", got)
	}
}

// TestAutoIntelligenceComboRespectsLimit pins `?limit=`: a cap trims the
// ladder to the strongest rungs, a malformed cap falls back to the default
// instead of failing the rebuild, and the default never exceeds its own cap.
func TestAutoIntelligenceComboRespectsLimit(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	router := setupTestRouter(repo)
	seedConnection(t, repo.RawDB(), "claude")

	rec := postJSON(t, router, "/api/combos/auto-intelligence?limit=2", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("limit=2 expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := autoIntelligenceModels(t, rec.Body.Bytes()); !slices.Equal(got, rankedClaudeLadder[:2]) {
		t.Fatalf("limit=2 models = %v, want %v", got, rankedClaudeLadder[:2])
	}

	// A malformed limit is not an error: the rebuild still happens, on the
	// default count.
	rec = postJSON(t, router, "/api/combos/auto-intelligence?limit=not-a-number", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("malformed limit expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := autoIntelligenceModels(t, rec.Body.Bytes()); !slices.Equal(got, rankedClaudeLadder) {
		t.Fatalf("malformed limit models = %v, want the full reachable ladder %v", got, rankedClaudeLadder)
	}
}

// TestAutoIntelligenceComboExcludesDisabledModels pins the operator's veto: a
// model switched off for the provider must not come back through the generated
// combo.
func TestAutoIntelligenceComboExcludesDisabledModels(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	router := setupTestRouter(repo)
	seedConnection(t, repo.RawDB(), "claude")
	if err := repo.SetKV("disabledModels", "cc", `["claude-opus-5-5"]`); err != nil {
		t.Fatalf("SetKV: %v", err)
	}

	rec := postJSON(t, router, "/api/combos/auto-intelligence", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	got := autoIntelligenceModels(t, rec.Body.Bytes())
	if slices.Contains(got, "cc/claude-opus-5-5") {
		t.Fatalf("disabled model was included: %v", got)
	}
	if want := rankedClaudeLadder[1:]; !slices.Equal(got, want) {
		t.Fatalf("models = %v, want %v", got, want)
	}
}

// TestAutoIntelligenceComboNameClashIsConflict pins the name-collision case: a
// combo the operator already named "Auto Intelligence" must produce a clear
// 409, not a 500 from the unique constraint, and must be left untouched.
func TestAutoIntelligenceComboNameClashIsConflict(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	router := setupTestRouter(repo)
	seedConnection(t, repo.RawDB(), "claude")
	if err := repo.CreateCombo("user-owned", autoIntelligenceComboName, "llm", `["cc/claude-opus-5"]`, ""); err != nil {
		t.Fatalf("seed clashing combo: %v", err)
	}

	rec := postJSON(t, router, "/api/combos/auto-intelligence", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on a name clash, got %d: %s", rec.Code, rec.Body.String())
	}
	combo, err := repo.GetComboById("user-owned")
	if err != nil || combo == nil {
		t.Fatalf("the operator's combo was disturbed: combo=%+v err=%v", combo, err)
	}
	if combo.Models != `["cc/claude-opus-5"]` {
		t.Fatalf("the operator's combo models changed: %s", combo.Models)
	}
}

// TestAutoIntelligenceComboRefusesWithNothingRanked pins the empty case: a
// gateway with no reachable ranked model must be told so rather than given an
// empty combo that can only fail at request time.
func TestAutoIntelligenceComboRefusesWithNothingRanked(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	router := setupTestRouter(repo)

	rec := postJSON(t, router, "/api/combos/auto-intelligence", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 with no reachable model, got %d: %s", rec.Code, rec.Body.String())
	}
	if combo, err := repo.GetComboById(AutoIntelligenceComboID); err != nil || combo != nil {
		t.Fatalf("a refused rebuild must not create a row: combo=%+v err=%v", combo, err)
	}
}

// TestAutoIntelligenceComboIsIdempotent pins the upsert: rebuilding refreshes
// the same row (including after an operator renames it), never stacks a second
// one.
func TestAutoIntelligenceComboIsIdempotent(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	router := setupTestRouter(repo)
	seedConnection(t, repo.RawDB(), "claude")

	for i := 0; i < 2; i++ {
		if rec := postJSON(t, router, "/api/combos/auto-intelligence", nil); rec.Code != http.StatusOK {
			t.Fatalf("rebuild %d expected 200, got %d: %s", i, rec.Code, rec.Body.String())
		}
	}
	var rows int
	if err := repo.RawDB().QueryRow(`SELECT COUNT(*) FROM combos WHERE id = ?`, AutoIntelligenceComboID).Scan(&rows); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if rows != 1 {
		t.Fatalf("combo rows = %d, want 1", rows)
	}
}
