// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"9routerx/proxy/internal/proxy/oauth"
)

func TestProbeRetryKeepsRotatedTokenOnRejection(t *testing.T) {
	const provider = "probe-retry-fixture"
	oauth.Register(provider, func(context.Context, *oauth.Params) (*oauth.TokenResult, error) {
		return &oauth.TokenResult{AccessToken: "new", RefreshToken: "rotated"}, nil
	})
	t.Cleanup(func() { oauth.Unregister(provider) })
	stubProbeDo(t, func(string, string) (int, []byte) { return http.StatusUnauthorized, nil })
	cfg := oauthProbeConfig{url: "https://example.invalid", refreshable: true}
	data := connectionProbeData{RefreshToken: "initial"}
	out := new(DashboardHandler).probeOAuthEndpoint(t.Context(), "test", provider, cfg, nil, "old", false, nil, data)
	if out.valid || !out.refreshed || out.tokens == nil || out.tokens.RefreshToken != "rotated" {
		t.Error("provider rejection discarded rotated credentials")
	}
}

func TestDashboardProbeUserAgent(t *testing.T) {
	for _, tc := range []struct {
		name string
		ua   string
		want string
	}{
		{"default", "", "node"},
		{"provider override", "provider-cli", "provider-cli"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headers := map[string]string{}
			if tc.ua != "" {
				headers["user-agent"] = tc.ua
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.UserAgent() != tc.want {
					t.Errorf("received User-Agent %q, want %q", r.UserAgent(), tc.want)
					w.WriteHeader(http.StatusForbidden)
				}
			}))
			defer server.Close()
			ctx := withProbeClient(t.Context(), server.Client())
			if code, _, err := validateProbeDo(ctx, http.MethodGet, server.URL, headers, nil); err != nil || code != 200 {
				t.Errorf("catalogue: status %d, err %v", code, err)
			}
			if code, _, err := connectionProbeDo(ctx, server.Client(), http.MethodPost, server.URL, headers, nil); err != nil || code != 200 {
				t.Errorf("connection: status %d, err %v", code, err)
			}
		})
	}
}
