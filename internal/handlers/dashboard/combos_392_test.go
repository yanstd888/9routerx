// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	json "encoding/json/v2"
	"net/http"
	"reflect"
	"testing"

	"github.com/yanstd888/9routerx/internal/db"
)

// combo392Strategy reads one combo's strategy entry out of the settings blob.
func combo392Strategy(t *testing.T, repo *db.Repo, name string) (map[string]any, bool) {
	t.Helper()
	raw, err := repo.GetSettingsRaw()
	if err != nil {
		t.Fatalf("GetSettingsRaw: %v", err)
	}
	all, _ := raw["comboStrategies"].(map[string]any)
	entry, ok := all[name].(map[string]any)
	return entry, ok
}

// combo392Models reads the persisted model list of a combo by name.
func combo392Models(t *testing.T, repo *db.Repo, name string) []string {
	t.Helper()
	combo, err := repo.GetComboByName(name)
	if err != nil || combo == nil {
		t.Fatalf("GetComboByName(%q): combo=%v err=%v", name, combo, err)
	}
	var ids []string
	if err := json.Unmarshal([]byte(combo.Models), &ids); err != nil {
		t.Fatalf("combo models %q is not a JSON array: %v", combo.Models, err)
	}
	return ids
}

// TestCombo392CreatePersistsSubmittedStrategy pins the persistence fix: a
// submitted strategy must survive create instead of being deleted as a stale
// entry, while a create that submits no strategy still clears stale state.
func TestCombo392CreatePersistsSubmittedStrategy(t *testing.T) {
	tests := []struct {
		name           string
		seedStale      bool
		submitStrategy string
		wantStrategy   string
	}{
		{name: "submitted strategy is kept", submitStrategy: "intelligence", wantStrategy: "intelligence"},
		{name: "no strategy clears stale entry", seedStale: true, submitStrategy: "", wantStrategy: ""},
		{name: "submitted strategy replaces stale entry", seedStale: true, submitStrategy: "intelligence", wantStrategy: "intelligence"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, cleanup := setupTestDB(t)
			defer cleanup()
			router := setupTestRouter(repo)

			if tt.seedStale {
				if err := repo.SetComboStrategy("strategy-create", db.ComboStrategy{Strategy: "round-robin"}); err != nil {
					t.Fatalf("seed stale strategy: %v", err)
				}
			}
			payload := map[string]any{"name": "strategy-create", "models": []string{"zzz/model"}}
			if tt.submitStrategy != "" {
				payload["strategy"] = tt.submitStrategy
			}
			if rec := postJSON(t, router, "/api/combos", payload); rec.Code != http.StatusOK {
				t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
			}

			entry, ok := combo392Strategy(t, repo, "strategy-create")
			if tt.wantStrategy == "" {
				if ok {
					t.Fatalf("expected no strategy entry, got %v", entry)
				}
				return
			}
			if !ok {
				t.Fatal("the submitted strategy was not persisted")
			}
			if got, _ := entry["strategy"].(string); got != tt.wantStrategy {
				t.Fatalf("stored strategy = %q, want %q (entry %v)", got, tt.wantStrategy, entry)
			}
		})
	}
}

// TestCombo392UpdatePersistsSubmittedStrategy pins the update half of the fix:
// a strategy submitted on PUT is saved, a PUT without one leaves the stored
// strategy alone, and a rename moves the entry to the new name.
func TestCombo392UpdatePersistsSubmittedStrategy(t *testing.T) {
	tests := []struct {
		name           string
		seedStrategy   string
		updateName     string
		submitStrategy string
		wantName       string
		wantStrategy   string
		wantOldGone    bool
	}{
		{name: "submitted strategy is saved", seedStrategy: "", submitStrategy: "intelligence", wantName: "strategy-update", wantStrategy: "intelligence"},
		{name: "absent strategy leaves stored value alone", seedStrategy: "intelligence", submitStrategy: "", wantName: "strategy-update", wantStrategy: "intelligence"},
		{name: "rename with strategy moves the entry", seedStrategy: "round-robin", updateName: "strategy-renamed", submitStrategy: "intelligence", wantName: "strategy-renamed", wantStrategy: "intelligence", wantOldGone: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, cleanup := setupTestDB(t)
			defer cleanup()
			router := setupTestRouter(repo)

			if rec := postJSON(t, router, "/api/combos", map[string]any{
				"name": "strategy-update", "models": []string{"zzz/model"},
			}); rec.Code != http.StatusOK {
				t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
			}
			combo, err := repo.GetComboByName("strategy-update")
			if err != nil || combo == nil {
				t.Fatalf("reload: combo=%v err=%v", combo, err)
			}
			if tt.seedStrategy != "" {
				if err := repo.SetComboStrategy("strategy-update", db.ComboStrategy{Strategy: tt.seedStrategy}); err != nil {
					t.Fatalf("seed strategy: %v", err)
				}
			}
			payload := map[string]any{"updatedAt": combo.UpdatedAt}
			if tt.updateName != "" {
				payload["name"] = tt.updateName
			}
			if tt.submitStrategy != "" {
				payload["strategy"] = tt.submitStrategy
			}
			if rec := putJSON(t, router, "/api/combos/"+combo.ID, payload); rec.Code != http.StatusOK {
				t.Fatalf("update: %d %s", rec.Code, rec.Body.String())
			}

			entry, ok := combo392Strategy(t, repo, tt.wantName)
			if !ok {
				t.Fatal("the submitted strategy was not persisted on update")
			}
			if got, _ := entry["strategy"].(string); got != tt.wantStrategy {
				t.Fatalf("stored strategy = %q, want %q (entry %v)", got, tt.wantStrategy, entry)
			}
			if tt.wantOldGone {
				if old, exists := combo392Strategy(t, repo, "strategy-update"); exists {
					t.Fatalf("the old name kept its strategy entry after rename: %v", old)
				}
			}
		})
	}
}

// TestCombo392PersistsOperatorOrder pins that the dashboard stores the model
// list the operator submitted, in that order, for every combo name. Routing
// strategies (including `intelligence`) re-rank at request time; the stored
// list must stay exactly what the operator entered.
func TestCombo392PersistsOperatorOrder(t *testing.T) {
	unordered := []string{"zzz/unknown", "gemini-4-carbon", "claude-fable-5.2", "gemini-4-neon"}

	for _, comboName := range []string{"Any Combo", "Aistsat Fable 5", "Aistsat Fable 5 clone"} {
		t.Run(comboName, func(t *testing.T) {
			repo, cleanup := setupTestDB(t)
			defer cleanup()
			router := setupTestRouter(repo)

			if rec := postJSON(t, router, "/api/combos", map[string]any{
				"name": comboName, "models": unordered,
			}); rec.Code != http.StatusOK {
				t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
			}
			if got := combo392Models(t, repo, comboName); !reflect.DeepEqual(got, unordered) {
				t.Fatalf("create stored models = %v, want %v", got, unordered)
			}

			combo, err := repo.GetComboByName(comboName)
			if err != nil || combo == nil {
				t.Fatalf("reload: combo=%v err=%v", combo, err)
			}
			if rec := putJSON(t, router, "/api/combos/"+combo.ID, map[string]any{
				"models": unordered, "strategy": "intelligence", "updatedAt": combo.UpdatedAt,
			}); rec.Code != http.StatusOK {
				t.Fatalf("update: %d %s", rec.Code, rec.Body.String())
			}
			if got := combo392Models(t, repo, comboName); !reflect.DeepEqual(got, unordered) {
				t.Fatalf("update stored models = %v, want %v", got, unordered)
			}
		})
	}
}
