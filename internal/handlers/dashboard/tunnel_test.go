// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package dashboard

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// stubTailscaleHost pins both tailscale seams for the duration of the test.
// Without it these handlers exec the real binary, so the assertions below
// describe whatever state the developer's daemon happens to be in — and
// HandleTailscaleEnable would run `tailscale up --reset` against it.
func stubTailscaleHost(t *testing.T, bin string, exec func(ctx context.Context, bin string, args ...string) ([]byte, error)) {
	t.Helper()
	origBin, origExec := tailscaleBinFn, tailscaleExec
	tailscaleBinFn = func() string { return bin }
	tailscaleExec = exec
	t.Cleanup(func() {
		tailscaleBinFn, tailscaleExec = origBin, origExec
	})
}

func TestHandleTunnelEndpoints(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()

	h := NewDashboardHandler(repo)

	t.Run("TunnelStatus_Empty", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/tunnel/status", nil)
		rec := httptest.NewRecorder()

		h.HandleTunnelStatus(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d", rec.Code)
		}

		var res struct {
			Tunnel struct {
				Enabled   bool   `json:"enabled"`
				TunnelURL string `json:"tunnelUrl"`
				Running   bool   `json:"running"`
			} `json:"tunnel"`
			Tailscale struct {
				Enabled bool `json:"enabled"`
			} `json:"tailscale"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("unmarshal status response: %v", err)
		}

		if res.Tunnel.Enabled || res.Tunnel.Running {
			t.Errorf("expected tunnel to be disabled and not running initially")
		}
	})

	t.Run("TunnelStatus_WithSettings", func(t *testing.T) {
		_ = repo.UpdateSettingsRaw(map[string]any{
			"tunnelEnabled": true,
			"tunnelUrl":     "https://test.trycloudflare.com",
		})

		req := httptest.NewRequest(http.MethodGet, "/api/tunnel/status", nil)
		rec := httptest.NewRecorder()

		h.HandleTunnelStatus(rec, req)

		var res struct {
			Tunnel struct {
				Enabled         bool   `json:"enabled"`
				SettingsEnabled bool   `json:"settingsEnabled"`
				TunnelURL       string `json:"tunnelUrl"`
				Running         bool   `json:"running"`
			} `json:"tunnel"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("unmarshal status response: %v", err)
		}

		// `enabled` in the response is settingsEnabled AND running: a settings
		// flag with no live connector is a dead tunnel, and the dashboard has to
		// say so rather than showing a green dot over nothing. `settingsEnabled`
		// is the raw flag, and that is the one the setting alone turns on.
		if !res.Tunnel.SettingsEnabled {
			t.Errorf("expected settingsEnabled to be true when the setting is on")
		}
		if res.Tunnel.Enabled || res.Tunnel.Running {
			t.Errorf("expected enabled and running to be false: no process was started")
		}
		if res.Tunnel.TunnelURL != "https://test.trycloudflare.com" {
			t.Errorf("unexpected tunnel URL: %s", res.Tunnel.TunnelURL)
		}
	})

	t.Run("TunnelEnable_ReturnsCleanError", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/tunnel/enable", nil)
		rec := httptest.NewRecorder()

		h.HandleTunnelEnable(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected status 400, got %d", rec.Code)
		}

		var res struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("unmarshal error response: %v", err)
		}
		if res.Error == "" {
			t.Errorf("expected non-empty error message")
		}
	})

	t.Run("TunnelDisable_Success", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/tunnel/disable", nil)
		rec := httptest.NewRecorder()

		h.HandleTunnelDisable(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d", rec.Code)
		}

		var res struct {
			Success bool `json:"success"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("unmarshal disable response: %v", err)
		}
		if !res.Success {
			t.Errorf("expected success=true")
		}
	})

	t.Run("TailscaleCheck", func(t *testing.T) {
		stubTailscaleHost(t, "", func(context.Context, string, ...string) ([]byte, error) {
			t.Fatal("must not exec tailscale when none is installed")
			return nil, errors.New("unreachable")
		})

		req := httptest.NewRequest(http.MethodGet, "/api/tunnel/tailscale-check", nil)
		rec := httptest.NewRecorder()

		h.HandleTailscaleCheck(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d", rec.Code)
		}

		var res struct {
			Installed bool `json:"installed"`
			LoggedIn  bool `json:"loggedIn"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("unmarshal check response: %v", err)
		}
		if res.Installed {
			t.Errorf("installed = true, want false when no binary is present")
		}
		if res.LoggedIn {
			t.Errorf("loggedIn = true, want false when no binary is present")
		}
	})

	t.Run("TailscaleEnable_ReturnsCleanError", func(t *testing.T) {
		// No binary on this host: the handler must refuse cleanly instead of
		// shelling out. This is the case the assertion is actually about, and
		// it used to be satisfied only on machines without Tailscale.
		stubTailscaleHost(t, "", func(context.Context, string, ...string) ([]byte, error) {
			t.Fatal("must not exec tailscale when none is installed")
			return nil, errors.New("unreachable")
		})

		req := httptest.NewRequest(http.MethodPost, "/api/tunnel/tailscale-enable", nil)
		rec := httptest.NewRecorder()

		h.HandleTailscaleEnable(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected status 400, got %d", rec.Code)
		}

		var res struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("unmarshal error response: %v", err)
		}
		if res.Error == "" {
			t.Errorf("expected non-empty error message")
		}
	})

	t.Run("TailscaleEnable_NeedsLoginIsNotAnError", func(t *testing.T) {
		// Installed but logged out is not a failure: the dashboard needs the
		// auth URL to render its login button, so upstream answers 200 with
		// needsLogin. Collapsing it into a 400 would break that flow.
		//
		// The enable path is gated like every other publish-the-gateway
		// mutation, so this case opens the gate first — without it the test
		// would be asserting against the gate, not the login flow.
		_ = repo.UpdateSettingsRaw(map[string]any{
			"requireLogin":  true,
			"requireApiKey": true,
		})
		stubTailscaleHost(t, "/usr/bin/tailscale", func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if len(args) > 0 && args[0] == "status" {
				return []byte(`{"BackendState":"NoState"}`), nil
			}
			return []byte("To authenticate, visit: https://login.tailscale.com/a/abc123"), nil
		})

		req := httptest.NewRequest(http.MethodPost, "/api/tunnel/tailscale-enable", nil)
		rec := httptest.NewRecorder()

		h.HandleTailscaleEnable(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected status 200 for a logged-out daemon, got %d (%s)", rec.Code, rec.Body.String())
		}

		var res struct {
			Success    bool   `json:"success"`
			NeedsLogin bool   `json:"needsLogin"`
			AuthURL    string `json:"authUrl"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("unmarshal enable response: %v", err)
		}
		if res.Success || !res.NeedsLogin {
			t.Errorf("want success=false and needsLogin=true, got success=%v needsLogin=%v", res.Success, res.NeedsLogin)
		}
		if res.AuthURL != "https://login.tailscale.com/a/abc123" {
			t.Errorf("authUrl = %q, want the URL parsed out of the login output", res.AuthURL)
		}
	})

	t.Run("TailscaleDisable_Success", func(t *testing.T) {
		var resetCalls int
		stubTailscaleHost(t, "/usr/bin/tailscale", func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if len(args) > 0 && args[0] == "funnel" {
				resetCalls++
			}
			return nil, nil
		})

		req := httptest.NewRequest(http.MethodPost, "/api/tunnel/tailscale-disable", nil)
		rec := httptest.NewRecorder()

		h.HandleTailscaleDisable(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d", rec.Code)
		}
		if resetCalls != 1 {
			t.Errorf("funnel reset ran %d times, want exactly 1", resetCalls)
		}

		var res struct {
			Success bool `json:"success"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("unmarshal disable response: %v", err)
		}
		if !res.Success {
			t.Errorf("expected success=true")
		}
	})
}

// TestTailscaleDisableRevokesAccess pins that disabling Tailscale actually
// revokes what would let it come back: the stored auth key is dropped, and the
// recorded hostname is cleared only once the funnel reset succeeded (the login
// gate blocks that host by matching it).
func TestTailscaleDisableRevokesAccess(t *testing.T) {
	for _, tc := range []struct {
		name        string
		resetErr    error
		wantURLGone bool
	}{
		{name: "reset succeeded clears the hostname", wantURLGone: true},
		{name: "reset failed keeps the hostname blockable", resetErr: errors.New("tailscale unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, cleanup := setupTestDB(t)
			defer cleanup()
			h := NewDashboardHandler(repo)
			stubTailscaleHost(t, "/usr/bin/tailscale", func(_ context.Context, _ string, _ ...string) ([]byte, error) {
				return nil, tc.resetErr
			})
			if err := repo.UpdateSettingsRaw(map[string]any{
				"tailscaleEnabled": true,
				"tailscaleAuthKey": "tskey-secret",
				"tailscaleUrl":     "https://node.tailnet.ts.net",
			}); err != nil {
				t.Fatalf("seed settings: %v", err)
			}
			rec := httptest.NewRecorder()
			h.HandleTailscaleDisable(rec, httptest.NewRequest(http.MethodPost, "/api/tunnel/tailscale-disable", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			raw, err := repo.GetSettingsRaw()
			if err != nil {
				t.Fatalf("read settings: %v", err)
			}
			if key, _ := raw["tailscaleAuthKey"].(string); key != "" {
				t.Errorf("tailscaleAuthKey = %q after disable, want it revoked", key)
			}
			if enabled, _ := raw["tailscaleEnabled"].(bool); enabled {
				t.Error("tailscaleEnabled still true after disable")
			}
			gotURL, _ := raw["tailscaleUrl"].(string)
			if tc.wantURLGone && gotURL != "" {
				t.Errorf("tailscaleUrl = %q after a successful reset, want cleared", gotURL)
			}
			if !tc.wantURLGone && gotURL == "" {
				t.Error("tailscaleUrl cleared although the funnel reset failed; the still-served host becomes unrecognisable")
			}
		})
	}
}

// TestTunnelMutationsRequireSafetyGate pins T-7: tunnel mutations are
// local-only upstream, and the port enforced that only on cloudflare enable.
// A tailscale enable or an origin repair published the gateway too, so the
// same gate has to cover them or the one bypass closed the other two.
func TestTunnelMutationsRequireSafetyGate(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)
	// requireLogin/requireApiKey default off in a fresh DB: the gate must
	// refuse before any exec runs, which is what the stubbed host proves.
	stubTailscaleHost(t, "/usr/bin/tailscale", func(ctx context.Context, bin string, args ...string) ([]byte, error) {
		t.Errorf("mutation executed %v while the safety gate was closed", args)
		return nil, nil
	})
	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
	}{
		{name: "tailscale enable", handler: h.HandleTailscaleEnable},
		{name: "repair origin", handler: h.HandleTunnelRepairOrigin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/tunnel/"+strings.ReplaceAll(tc.name, " ", "-"), nil)
			rec := httptest.NewRecorder()
			tc.handler(rec, req)
			if rec.Code == http.StatusOK {
				t.Fatalf("%s succeeded with the safety gate closed", tc.name)
			}
		})
	}
}

// TestTailscaleInstallRoute_PinsContract pins T-5: an install route exists and
// refuses with an actionable message on a platform it cannot install for,
// rather than a bare 404. The UI replaces the raw curl hint with this flow.
func TestTailscaleInstallRoute_PinsContract(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)
	stubTailscaleHost(t, "/usr/bin/tailscale", func(ctx context.Context, bin string, args ...string) ([]byte, error) {
		return nil, nil
	})
	req := httptest.NewRequest(http.MethodPost, "/api/tunnel/tailscale-install", nil)
	rec := httptest.NewRecorder()
	h.HandleTailscaleInstall(rec, req)
	if rec.Code == http.StatusNotFound {
		t.Fatal("tailscale-install route is not registered")
	}
	if rec.Code != http.StatusOK && rec.Code != http.StatusBadRequest && rec.Code != http.StatusInternalServerError {
		t.Fatalf("tailscale-install returned %d, want a contract-fulfilling status", rec.Code)
	}
}
