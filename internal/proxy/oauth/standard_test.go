// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"9routerx/proxy/internal/providers"
)

// Antigravity and every other provider on a plain OAuth2 grant refresh through
// this refresher, so a revoked grant has to arrive at the router as a status
// it can read — not as a sentence it has to parse.
func TestStandardRefresher_SurfacesRejectionStatus(t *testing.T) {
	tests := []struct {
		name   string
		status int
		want   bool
	}{
		{"revoked grant", http.StatusUnauthorized, true},
		{"invalid request", http.StatusBadRequest, false},
		{"token endpoint down", http.StatusInternalServerError, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			}))
			defer server.Close()

			refresher := NewStandardRefresher(server.URL, "cid", "cs")
			_, err := refresher(context.Background(), &Params{Client: server.Client(), Provider: "antigravity", RefreshToken: "rt"})
			if err == nil {
				t.Fatalf("refresh against a %d endpoint returned no error", tt.status)
			}
			if got := providers.IsRefreshUnauthorized(err); got != tt.want {
				t.Errorf("IsRefreshUnauthorized(err) = %v, want %v (err: %v)", got, tt.want, err)
			}
			var refreshErr *providers.OAuthRefreshError
			if !errors.As(err, &refreshErr) {
				t.Fatalf("error is not a *providers.OAuthRefreshError: %v", err)
			}
			if refreshErr.Status != tt.status {
				t.Errorf("status = %d, want %d", refreshErr.Status, tt.status)
			}
		})
	}
}

// The grant is in the body the token endpoint gets; an error that echoes it
// would write a live credential into the logs.
func TestStandardRefresher_TruncatesEchoedGrant(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write(make([]byte, 4096))
	}))
	defer server.Close()

	refresher := NewStandardRefresher(server.URL, "cid", "cs")
	_, err := refresher(context.Background(), &Params{Client: server.Client(), Provider: "antigravity", RefreshToken: "rt"})
	var refreshErr *providers.OAuthRefreshError
	if !errors.As(err, &refreshErr) {
		t.Fatalf("error is not a *providers.OAuthRefreshError: %v", err)
	}
	if len(refreshErr.Body) > 200 {
		t.Errorf("body length = %d, want it truncated to 200", len(refreshErr.Body))
	}
}

// oversizedRoundTripper answers every refresh request with a valid token JSON
// object followed by padding past any sane cap.
type oversizedRoundTripper struct{}

func (oversizedRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	body := `{"access_token":"at"}` + strings.Repeat(" ", 2<<20)
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// TestTokenRefreshersRejectOversizedResponses pins the size bound on every
// token-endpoint read. The endpoint is untrusted for its body, and a truncated
// read that still parses would be accepted as a token.
func TestTokenRefreshersRejectOversizedResponses(t *testing.T) {
	client := &http.Client{Transport: oversizedRoundTripper{}}
	tests := []struct {
		name    string
		refresh func(context.Context, *Params) (*TokenResult, error)
	}{
		{"standard form refresh", func(ctx context.Context, p *Params) (*TokenResult, error) {
			return doFormRefresh(ctx, p.Client, "https://token.invalid", url.Values{"a": {"b"}})
		}},
		{"claude", refreshClaude},
		{"xai", refreshXAI},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := tt.refresh(context.Background(), &Params{Client: client, RefreshToken: "rt"}); err == nil {
				t.Fatal("an oversized token response was accepted")
			}
		})
	}
}
