// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestProviderCatalogExposesCapabilities pins that the dashboard's capability
// flags come from the backend instead of a hand-copied TS list: web-cookie
// providers have no listable catalogue, but most of them do have a browser
// sign-in.
func TestProviderCatalogExposesCapabilities(t *testing.T) {
	h := &DashboardHandler{}
	req := httptest.NewRequest(http.MethodGet, "/api/providers/catalog", nil)
	rec := httptest.NewRecorder()
	h.HandleGetProviderCatalog(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("catalog status = %d", rec.Code)
	}
	var out struct {
		Sections []struct {
			Providers []struct {
				ID         string `json:"id"`
				ModelsList bool   `json:"modelsList"`
				WebLogin   bool   `json:"webLogin"`
			} `json:"providers"`
		} `json:"sections"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}
	got := map[string]struct{ modelsList, webLogin bool }{}
	for _, section := range out.Sections {
		for _, p := range section.Providers {
			got[p.ID] = struct{ modelsList, webLogin bool }{p.ModelsList, p.WebLogin}
		}
	}
	cases := []struct {
		id                   string
		modelsList, webLogin bool
	}{
		{"meta-web", false, true},    // no catalogue, browser sign-in exists
		{"tokenharbor", true, false}, // live /v1/models catalogue
		{"antigravity", true, false},
		{"grok-web", false, true},
		{"supertoken", true, false}, // OpenAI-compatible gateway with /v1/models
	}
	for _, c := range cases {
		entry, ok := got[c.id]
		if !ok {
			t.Errorf("%q missing from catalog", c.id)
			continue
		}
		if entry.modelsList != c.modelsList || entry.webLogin != c.webLogin {
			t.Errorf("%q capabilities = modelsList:%v webLogin:%v, want modelsList:%v webLogin:%v",
				c.id, entry.modelsList, entry.webLogin, c.modelsList, c.webLogin)
		}
	}
}
