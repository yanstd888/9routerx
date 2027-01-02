// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"net/http"
	"net/http/httptest"
	"testing"

	json "github.com/yanstd888/9routerx/internal/fastjson"
	"github.com/yanstd888/9routerx/internal/providers"
)

func TestSuperTokenSyncAddsOnlyNewModels(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	t.Cleanup(cleanup)
	if err := repo.CreateProviderConnectionFull("st", "supertoken", "apikey", "ST", nil, `{"apiKey":"test-key"}`); err != nil {
		t.Fatal(err)
	}
	existing := map[string]string{
		"supertoken|Keep|llm":    `{"providerAlias":"supertoken","id":"Keep","name":"My label","caps":{"vision":true}}`,
		"supertoken|missing|llm": `{"providerAlias":"supertoken","id":"missing","contextWindow":12345}`,
		"other|org/New|llm":      `{"providerAlias":"other","id":"org/New"}`,
	}
	for key, value := range existing {
		if err := repo.SetKV("customModels", key, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.RecordModelDeprecation(providers.ModelDeprecation{
		Provider: "supertoken", Model: "keep", Status: providers.DeprecationGone,
	}); err != nil {
		t.Fatal(err)
	}
	calls := withProbeStub(t, func(call int, p capturedProbe) (int, []byte, error) {
		if p.method != http.MethodGet || p.url != "https://api.supertoken.id/v1/models" || p.headers.Get("Authorization") != "Bearer test-key" {
			t.Fatalf("unexpected SuperToken catalogue request to %s %s or wrong authorization", p.method, p.url)
		}
		if call == 0 {
			return http.StatusOK, []byte(`{"data":[{"id":"Keep"},{"id":"org/New"},{"id":"org/New"}]}`), nil
		}
		return http.StatusOK, []byte(`{"models":["org/New",{"model":"Keep"}]}`), nil
	})
	h := NewDashboardHandler(repo)
	for i, wantAdded := range []int{1, 0} {
		rec := httptest.NewRecorder()
		h.HandleSyncProviderModels(rec, httptest.NewRequest(http.MethodPost, "/api/models/sync?provider=supertoken", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("sync %d status %d, body %s", i+1, rec.Code, rec.Body.String())
		}
		var result struct {
			Synced  int `json:"synced"`
			Added   int `json:"added"`
			Revived int `json:"revived"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.Synced != 1 || result.Added != wantAdded {
			t.Errorf("sync %d synced=%d added=%d, want synced=1 added=%d", i+1, result.Synced, result.Added, wantAdded)
		}
		if i == 0 && result.Revived != 1 {
			t.Errorf("expected the listed model to lose its badge, got revived=%d", result.Revived)
		}
	}
	if len(*calls) != 2 {
		t.Errorf("got %d catalogue requests, want one per sync", len(*calls))
	}
	rows, err := repo.GetKVScope("customModels")
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range existing {
		if rows[key] != value {
			t.Errorf("sync changed or removed %q", key)
		}
	}
	if len(rows) != len(existing)+1 || rows["supertoken|org/New|llm"] == "" {
		t.Errorf("expected only supertoken|org/New|llm to be added, got %v", rows)
	}
}
