// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"context"
	json "encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"9routerx/proxy/internal/providers"
	"9routerx/proxy/internal/proxy/oauth"
)

func TestNousConnectionOAuthBearer(t *testing.T) {
	for _, tc := range []struct {
		name        string
		data        string
		firstStatus int
		mint        bool
		wantValid   bool
	}{
		{"expired without api key", `{"accessToken":"old","refreshToken":"r","expiresAt":"2000-01-01T00:00:00Z"}`, 0, false, true},
		{"refresh only", `{"refreshToken":"r"}`, 0, true, true},
		{"rejected agent key", `{"accessToken":"old","apiKey":"agent","refreshToken":"r"}`, 403, true, true},
		{"rotated credentials survive failed retry", `{"accessToken":"old","refreshToken":"r"}`, 401, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, cleanup := setupProbeTestDB(t)
			t.Cleanup(cleanup)
			if err := repo.CreateProviderConnectionFull("n", "nous", "oauth", "Nous", nil, tc.data); err != nil {
				t.Fatal(err)
			}
			refreshes, probes := 0, 0
			oauth.ResetRefreshCache()
			t.Cleanup(oauth.ResetRefreshCache)
			original := oauth.Get("nous")
			t.Cleanup(func() { oauth.Register("nous", original) })
			oauth.Register("nous", func(_ context.Context, p *oauth.Params) (*oauth.TokenResult, error) {
				refreshes++
				if p.RefreshToken != "r" {
					t.Fatal("missing refresh credential")
				}
				out := &oauth.TokenResult{AccessToken: "fresh", RefreshToken: "rotated", ExpiresIn: 3600}
				if tc.mint {
					out.APIKey = "minted"
				}
				return out, nil
			})
			originalProbe := connectionProbeDo
			t.Cleanup(func() { connectionProbeDo = originalProbe })
			connectionProbeDo = func(_ context.Context, _ *http.Client, method, target string, headers map[string]string, body []byte) (int, []byte, error) {
				probes++
				if method != http.MethodPost || target != providers.NousChatCompletionsURL {
					t.Fatal("expected a Nous chat probe")
				}
				if !strings.Contains(string(body), `"max_tokens":1`) || !strings.Contains(string(body), `:free"`) {
					t.Error("probe must use a free one-token request")
				}
				if probes == 1 && tc.firstStatus != 0 {
					return tc.firstStatus, nil, nil
				}
				want := "Bearer fresh"
				if tc.mint {
					want = "Bearer minted"
				}
				if headers["Authorization"] != want {
					t.Error("probe did not use refreshed inference bearer")
				}
				if !tc.wantValid {
					return http.StatusForbidden, nil, nil
				}
				return http.StatusOK, nil, nil
			}
			status, result := postTestConnection(t, repo, "n")
			if status != http.StatusOK || result["valid"] != tc.wantValid || result["refreshed"] != true || refreshes != 1 {
				t.Fatalf("status %d, valid %v, refreshed %v, refreshes %d", status, result["valid"], result["refreshed"], refreshes)
			}
			if !tc.wantValid && result["error"] != "Access denied" {
				t.Error("lost the final upstream rejection")
			}
			saved := readConnectionData(t, repo, "n")
			if saved["accessToken"] != "fresh" || saved["refreshToken"] != "rotated" || (tc.mint && saved["apiKey"] != "minted") {
				t.Error("rotated credentials were not saved")
			}
		})
	}
}

func TestNousCatalogAndSync(t *testing.T) {
	const rows = `[{"id":"org/chat","name":"Chat","context_length":4096},{"id":"org/img","architecture":{"output_modalities":["image"]}}]`
	for _, tc := range []struct {
		name string
		body string
		want int
	}{
		{"data", `{"data":` + rows + `}`, 200},
		{"models", `{"models":` + rows + `}`, 200},
		{"results", `{"results":` + rows + `}`, 200},
		{"array", rows, 200},
		{"malformed", `{"data":[`, 502},
		{"no list", `{"error":{"message":"unavailable"}}`, 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, cleanup := setupTestDB(t)
			t.Cleanup(cleanup)
			if err := repo.CreateProviderConnectionFull("n", "nous", "oauth", "Nous", nil, `{"accessToken":"access","apiKey":"agent"}`); err != nil {
				t.Fatal(err)
			}
			if err := repo.RecordModelDeprecation(providers.ModelDeprecation{Provider: "nous", Model: "org/chat", Status: providers.DeprecationGone}); err != nil {
				t.Fatal(err)
			}
			client := &http.Client{Transport: probeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.Method != http.MethodGet || req.URL.String() != providers.NousModelsURL {
					t.Fatal("expected GET on the Nous inference catalogue")
				}
				if req.Header.Get("Authorization") != "Bearer access" {
					t.Error("catalogue should prefer OAuth access token")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}
			h := NewDashboardHandler(repo)
			req := httptest.NewRequestWithContext(withProbeClient(t.Context(), client), http.MethodGet, "/api/providers/n/models", nil)
			rec := httptest.NewRecorder()
			h.writeConnectionModels(rec, req, "n")
			if rec.Code != tc.want {
				t.Errorf("catalogue status %d, want %d", rec.Code, tc.want)
			}
			if tc.want == 200 {
				var out struct {
					Models []providers.NousCatalogModel `json:"models"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Models) != 1 {
					t.Errorf("expected one text model, got %d, err %v", len(out.Models), err)
				} else if m := out.Models[0]; m.ID != "nous/org/chat" || m.UpstreamModelID != "org/chat" || m.ContextLength == nil || *m.ContextLength != 4096 {
					t.Error("lost model identity or context length")
				}
			}
			rec = httptest.NewRecorder()
			h.HandleSyncProviderModels(rec, httptest.NewRequestWithContext(req.Context(), http.MethodPost, "/api/models/sync?provider=nous", nil))
			if rec.Code != tc.want {
				t.Fatalf("sync status %d, want %d", rec.Code, tc.want)
			}
			if tc.want == 200 {
				var sync struct {
					Synced  int `json:"synced"`
					Revived int `json:"revived"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &sync); err != nil || sync.Synced != 1 || sync.Revived != 1 {
					t.Errorf("sync %d, revived %d, want 1 each, err %v", sync.Synced, sync.Revived, err)
				}
				entries, err := repo.GetKVScope("customModels")
				if err != nil || entries[customModelKey("nous", "org/chat", "llm")] == "" {
					t.Errorf("expected the upstream ID in storage, err %v", err)
				}
			}
		})
	}
}

func TestNousProbeReturnsSanitizedRejection(t *testing.T) {
	stubProbeDo(t, func(string, string) (int, []byte) {
		return http.StatusForbidden, []byte(`{"error":{"message":"No inference access for placeholder","code":"denied"}}`)
	})
	data := connectionProbeData{AccessToken: "placeholder"}
	out := new(DashboardHandler).probeNousOAuth(t.Context(), "test", oauthProbeConfigs["nous"], data, nil)
	if out.valid || !strings.Contains(out.message, "No inference access") || strings.Contains(out.message, "placeholder") {
		t.Error("expected sanitized provider detail on the connection row")
	}
}

func TestNousCatalogRefresh(t *testing.T) {
	for _, tc := range []struct {
		name    string
		expires string
		calls   int
	}{
		{"expired", "2000-01-01T00:00:00Z", 1},
		{"rejected", "2099-01-01T00:00:00Z", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, cleanup := setupTestDB(t)
			t.Cleanup(cleanup)
			raw := `{"accessToken":"old","refreshToken":"initial","apiKey":"old-agent","lastError":"prior","expiresAt":"` + tc.expires + `"}`
			if err := repo.CreateProviderConnectionFull("n", "nous", "oauth", "Nous", nil, raw); err != nil {
				t.Fatal(err)
			}
			original := oauth.Get("nous")
			t.Cleanup(func() { oauth.Register("nous", original) })
			t.Cleanup(oauth.ResetRefreshCache)
			oauth.Register("nous", func(context.Context, *oauth.Params) (*oauth.TokenResult, error) {
				return &oauth.TokenResult{AccessToken: "fresh", APIKey: "minted", RefreshToken: "rotated", ExpiresIn: 3600}, nil
			})
			calls := 0
			client := &http.Client{Transport: probeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				status := http.StatusOK
				if req.Header.Get("Authorization") != "Bearer fresh" {
					status = http.StatusUnauthorized
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(`{"data":[]}`))}, nil
			})}
			h := NewDashboardHandler(repo)
			req := httptest.NewRequestWithContext(withProbeClient(t.Context(), client), http.MethodGet, "/api/providers/n/models", nil)
			rec := httptest.NewRecorder()
			h.writeConnectionModels(rec, req, "n")
			if rec.Code != 200 || calls != tc.calls || !strings.Contains(rec.Body.String(), `"models":[]`) {
				t.Fatalf("catalogue status %d after %d calls, want empty list after %d", rec.Code, calls, tc.calls)
			}
			saved := readConnectionData(t, repo, "n")
			if saved["accessToken"] != "fresh" || saved["refreshToken"] != "rotated" || saved["apiKey"] != "minted" || saved["lastError"] != "prior" {
				t.Error("refresh must persist both credentials without changing inference status")
			}
		})
	}
}
