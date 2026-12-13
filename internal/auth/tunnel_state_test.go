// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"9routerx/proxy/internal/tunnel"
)

// The live Cloudflare hostname lives in the tunnel state file, not the
// settings row: matching only the settings keys let a request on the hostname
// the tunnel actually served through the login gate.
func TestTunnelLoginBlockedReadsLiveStateURL(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	if err := tunnel.SaveState(&tunnel.State{TunnelURL: "https://live.trycloudflare.com"}); err != nil {
		t.Fatalf("save state: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
	req.Host = "live.trycloudflare.com"
	// The settings copy is stale (or empty): only the state file knows the
	// hostname currently served.
	raw := map[string]any{"tunnelEnabled": true, "tunnelUrl": "https://stale.trycloudflare.com"}
	if !TunnelLoginBlocked(req, raw) {
		t.Fatal("request on the live tunnel host must be blocked without explicit dashboard access")
	}
	raw["tunnelDashboardAccess"] = true
	if TunnelLoginBlocked(req, raw) {
		t.Fatal("explicit tunnel dashboard access must allow the live tunnel host")
	}
}

// A named tunnel serves the operator's custom domain, which is persisted in
// settings rather than the state file.
func TestTunnelLoginBlockedMatchesCustomDomain(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
	req.Host = "dashboard.example.com"
	raw := map[string]any{"tunnelEnabled": true, "tunnelCustomDomain": "https://dashboard.example.com"}
	if !TunnelLoginBlocked(req, raw) {
		t.Fatal("request on the configured custom domain must be blocked")
	}
}

// With a tunnel enabled and no hostname recorded anywhere, a DNS-named Host
// could be the tunnel, so it is treated as one; IP literals and localhost are
// provably not the tunnel's public name and stay usable.
func TestTunnelLoginBlockedFailsClosedOnUnknownHost(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	raw := map[string]any{"tunnelEnabled": true}
	cases := []struct {
		host string
		want bool
	}{
		{"some-name.example.net", true},
		{"192.168.1.5:20128", false},
		{"localhost:20128", false},
		{"[::1]:20128", false},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
		req.Host = tc.host
		if got := TunnelLoginBlocked(req, raw); got != tc.want {
			t.Errorf("host %q: blocked = %v, want %v", tc.host, got, tc.want)
		}
	}
}
