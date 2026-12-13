// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package app_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"9routerx/proxy/internal/app"
)

// TestStartTunnelResume_HonoursTheSetting pins the boot auto-resume wiring
// (T-1): a tunnel the operator enabled before a restart comes back up without
// pressing the dashboard button, and a disabled tunnel stays down.
//
// Upstream 9router did exactly this at boot (safeRestartTunnel) alongside a
// watchdog; the port shipped the tunnel package, all its routes and a
// fully-implemented watchdog that nothing ever started, so an enabled tunnel
// died on every restart — the reported R1 symptom. A test that only asserted
// "Enable was reached" would pass even with the setting ignored, so both
// directions are pinned, along with the persisted credentials a resumed
// tunnel needs (a named tunnel without its token cannot respawn).
func TestStartTunnelResume_HonoursTheSetting(t *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled bool
		token   string
		wantRun bool
	}{
		{name: "restart with tunnel enabled resumes it", enabled: true, wantRun: true},
		{name: "restart with tunnel disabled leaves it down", enabled: false, wantRun: false},
		{name: "resumed tunnel carries the persisted token", enabled: true, token: "cf-tok-1", wantRun: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := openWiringRepo(t)
			if tc.enabled {
				if err := repo.UpdateSettingsRaw(map[string]any{
					"tunnelEnabled": true,
					"tunnelToken":   tc.token,
				}); err != nil {
					t.Fatalf("seed settings: %v", err)
				}
			}
			var resume atomic.Value // s <nil> means not called
			started := make(chan struct{})
			done := app.StartTunnelResume(context.Background(), repo, func(opts app.TunnelResumeOptions) error {
				resume.Store(opts)
				close(started)
				return nil
			})
			if !tc.wantRun {
				// A negative case cannot be observed through a channel the
				// call never opens, so the assertion is that nothing arrives
				// before the tick would have fired.
				select {
				case <-done:
				case <-time.After(2 * time.Second):
					t.Fatal("resume goroutine did not settle")
				}
				select {
				case <-started:
					t.Fatal("resume ran while tunnelEnabled was false")
				default:
				}
				return
			}
			<-started
			got, ok := resume.Load().(app.TunnelResumeOptions)
			if !ok {
				t.Fatal("resume ran but options were not a TunnelResumeOptions value")
			}
			if got.Token != tc.token {
				t.Errorf("resumed token = %q, want %q", got.Token, tc.token)
			}
		})
	}
}

// TestStartTunnelResume_NilRepoIsNoOp pins that a server built without a
// repository (headless modes, tests) does not panic reaching for the settings
// row the resume path reads.
func TestStartTunnelResume_NilRepoIsNoOp(t *testing.T) {
	<-app.StartTunnelResume(context.Background(), nil, func(app.TunnelResumeOptions) error {
		t.Error("resume must not run without a repository")
		return nil
	})
}

// TestTunnelGates_ReadTheLiveSettingsRow pins T-2's other half: the
// watchdog's gates read the settings row on every call rather than capturing
// a value at construction, so the dashboard's tunnelWatchdogEnabled /
// tailscaleWatchdogEnabled switches take effect on the next tick without a
// restart. Those settings were inert before (R3a) because nothing read them.
func TestTunnelGates_ReadTheLiveSettingsRow(t *testing.T) {
	repo := openWiringRepo(t)
	if err := repo.UpdateSettingsRaw(map[string]any{
		"tunnelEnabled":            true,
		"tunnelWatchdogEnabled":    true,
		"tailscaleWatchdogEnabled": false,
	}); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	gates := app.NewTunnelGates(repo)
	if !gates.TunnelEnabled() {
		t.Error("Cloudflare gate closed while tunnelEnabled and tunnelWatchdogEnabled are both true")
	}
	if gates.TailscaleEnabled() {
		t.Error("Tailscale gate open while its own switch is false; the two gates must be independent")
	}

	// The dashboard toggle flips without a restart.
	if err := repo.UpdateSettingsRaw(map[string]any{
		"tunnelWatchdogEnabled":    false,
		"tailscaleEnabled":         true,
		"tailscaleWatchdogEnabled": true,
	}); err != nil {
		t.Fatalf("toggle settings: %v", err)
	}
	if gates.TunnelEnabled() {
		t.Error("Cloudflare gate still open after its switch was turned off")
	}
	if !gates.TailscaleEnabled() {
		t.Error("Tailscale gate still closed after its switch was turned on")
	}
}

// TestTunnelGates_TailscaleGateRequiresEnabled pins that the Tailscale
// watchdog switch is not sufficient on its own: disabling Tailscale leaves the
// (default-on) watchdog setting untouched, and a gate that only read the switch
// would restart the funnel the operator revoked.
func TestTunnelGates_TailscaleGateRequiresEnabled(t *testing.T) {
	repo := openWiringRepo(t)
	if err := repo.UpdateSettingsRaw(map[string]any{
		"tailscaleEnabled":         false,
		"tailscaleWatchdogEnabled": true,
	}); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	if app.NewTunnelGates(repo).TailscaleEnabled() {
		t.Fatal("Tailscale gate opened while tailscaleEnabled is false")
	}
}

// TestTunnelGates_FailClosed pins that a settings read failure closes the gate
// instead of opening it: a watchdog that cannot tell whether the tunnel is on
// must not mutate the operator's tailnet.
func TestTunnelGates_FailClosed(t *testing.T) {
	gates := app.NewTunnelGates(nil)
	if gates.TunnelEnabled() || gates.TailscaleEnabled() {
		t.Error("gate opened while the settings read failed; watchdog gates must fail closed")
	}
	if gates.TunnelEnabled() || gates.TailscaleEnabled() {
		t.Error("gate opened while the settings read failed; watchdog gates must fail closed")
	}
}
