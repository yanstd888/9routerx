// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProviderStrategySurvivesReentry(t *testing.T) {
	request := func(t *testing.T, h http.Handler, method, body string) []byte {
		t.Helper()
		req := httptest.NewRequest(method, "/api/settings", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s settings: %d %s", method, rec.Code, rec.Body)
		}
		return rec.Body.Bytes()
	}

	// Separate detail pages can start with the same empty snapshot. Each
	// save owns only the fields edited on that page. Re-open via a fresh GET.
	type strategy struct {
		Pool     string `json:"proxyPoolId"`
		Rotation string `json:"rotateStrategy"`
		Fallback string `json:"fallbackStrategy"`
		Sticky   int    `json:"stickyRoundRobinLimit"`
	}
	for _, tc := range []struct {
		name, patch string
		wantProxy   strategy
	}{
		{"pin pool", `{"proxyPoolId":"pool-1"}`, strategy{Pool: "pool-1"}},
		{"random", `{"rotateStrategy":"random"}`, strategy{Pool: "pool-1", Rotation: "random"}},
		{"edit connection rotation", `{"fallbackStrategy":"round-robin","stickyRoundRobinLimit":5}`, strategy{Pool: "pool-1", Fallback: "round-robin", Sticky: 5}},
		{"round robin", `{"rotateStrategy":"round-robin"}`, strategy{Pool: "pool-1", Rotation: "round-robin"}},
		{"disable rotation", `{"rotateStrategy":null}`, strategy{Pool: "pool-1"}},
		{"clear pool", `{"proxyPoolId":null}`, strategy{}},
		{"clear provider", `null`, strategy{}},
		{"empty provider", `{}`, strategy{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, cleanup := setupSettingsTestDB(t)
			defer cleanup()
			h := setupTestRouter(repo)
			request(t, h, http.MethodPatch, `{"providerStrategies":{"deepseek":{"fallbackStrategy":"round-robin","stickyRoundRobinLimit":7}}}`)
			request(t, h, http.MethodPatch, `{"providerStrategies":{"opencode":{"proxyPoolId":"pool-1"}}}`)
			request(t, h, http.MethodPatch, `{"providerStrategies":{"opencode":`+tc.patch+`}}`)
			var settings struct {
				Strategies map[string]strategy `json:"providerStrategies"`
			}
			if err := json.Unmarshal(request(t, h, http.MethodGet, ""), &settings); err != nil {
				t.Fatal(err)
			}
			if got := settings.Strategies["deepseek"]; got != (strategy{Fallback: "round-robin", Sticky: 7}) {
				t.Errorf("connection rotation after proxy save = %+v, want round-robin sticky 7", got)
			}
			if got, ok := settings.Strategies["opencode"]; got != tc.wantProxy || ok != (tc.wantProxy != strategy{}) {
				t.Errorf("proxy after reload = %+v (present %t), want %+v", got, ok, tc.wantProxy)
			}
		})
	}

	t.Run("PUT still replaces the map", func(t *testing.T) {
		repo, cleanup := setupSettingsTestDB(t)
		defer cleanup()
		h := setupTestRouter(repo)
		request(t, h, http.MethodPatch, `{"providerStrategies":{"deepseek":{"fallbackStrategy":"round-robin"}}}`)
		request(t, h, http.MethodPut, `{"providerStrategies":{}}`)
		var settings struct {
			Strategies map[string]strategy `json:"providerStrategies"`
		}
		if err := json.Unmarshal(request(t, h, http.MethodGet, ""), &settings); err != nil {
			t.Fatal(err)
		}
		if len(settings.Strategies) != 0 {
			t.Errorf("PUT left provider strategies %+v", settings.Strategies)
		}
	})
}
