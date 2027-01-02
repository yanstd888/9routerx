// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package providers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Token endpoints rotate refresh tokens (Google, GitHub and OpenAI all
// return a new one on refresh). Dropping it leaves the spent token in the
// connection row, so the next refresh fails.
func TestRefreshTokenKeepsRotatedRefreshToken(t *testing.T) {
	tests := []struct {
		name string
		body string
		want any // nil: no refresh token returned, stored value must stay untouched
	}{
		{"rotated", `{"access_token":"new-access","refresh_token":"rotated","expires_in":3600}`, "rotated"},
		{"not returned", `{"access_token":"new-access","expires_in":3600}`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, tt.body)
			}))
			defer srv.Close()

			resp, err := RefreshToken(OAuthClientConfig{ClientID: "id", TokenURL: srv.URL}, "old-refresh")
			if err != nil {
				t.Fatalf("RefreshToken: %v", err)
			}
			got, ok := resp.BuildConnectionUpdate()["refreshToken"]
			if tt.want == nil {
				if ok {
					t.Fatalf("refreshToken persisted as %v though the endpoint returned none; the stored token would be clobbered", got)
				}
				return
			}
			if got != tt.want {
				t.Fatalf("persisted refreshToken = %v, want %q; the rotated token is dropped and the next refresh reuses the spent one", got, tt.want)
			}
		})
	}
}

// A token endpoint may omit expires_in: OAuth 2.0 makes it optional. A zero
// ExpiresIn means "lifetime unknown", not "already expired" — stamping
// expiresAt=now makes IsExpired true immediately, so every request refreshes
// again.
func TestBuildConnectionUpdateZeroExpiresInIsNotExpired(t *testing.T) {
	update := (&OAuthTokenResponse{AccessToken: "new-access"}).BuildConnectionUpdate()

	raw, ok := update["expiresAt"].(string)
	if !ok {
		t.Fatalf("expiresAt missing from update: %v", update)
	}
	expiresAt, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		t.Fatalf("expiresAt %q is not RFC3339: %v", raw, err)
	}
	if expiresAt.Before(time.Now()) {
		t.Fatalf("expiresAt = %s is in the past", raw)
	}
	if (&OAuthConnectionData{AccessToken: "new-access", ExpiresAt: raw}).IsExpired() {
		t.Fatalf("expiresAt = %s, connection is already expired", raw)
	}
}
