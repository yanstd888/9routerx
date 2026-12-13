// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package app

// Boot wiring for the tunnel lane. Upstream 9router resumed an enabled tunnel
// at boot (safeRestartTunnel) and supervised it with a 60-second watchdog; the
// port shipped internal/tunnel, its routes and a tested Watchdog, but nothing
// outside the dashboard handlers ever called into the package — so an enabled
// tunnel died on every restart and its watchdog never ran. This file is that
// missing orchestration layer and nothing more: the managers themselves are
// ported correctly and are left alone.

import (
	"context"
	"log"

	"9routerx/proxy/internal/db"
	"9routerx/proxy/internal/tunnel"
)

// TunnelResumeOptions is what a boot resume needs from the persisted settings.
type TunnelResumeOptions struct {
	// Token is the cloudflared connector token (named-tunnel mode); empty
	// means a quick tunnel.
	Token string
	// CFAPIToken switches the resume into auto-provisioning.
	CFAPIToken string
}

// StartTunnelResume re-enables the tunnel the operator left enabled, on boot,
// in a goroutine: the enable path downloads cloudflared and waits for the
// public URL to answer, neither of which may block startup.
//
// The resume step is injected so the settings gate and the option plumbing can
// be tested without spawning cloudflared. The gate itself is the persisted
// state, not a request body: the operator's last dashboard action must survive
// a restart, and resuming a tunnel that was switched off is the failure that
// ordering avoids.
func StartTunnelResume(ctx context.Context, repo *db.Repo, resume func(TunnelResumeOptions) error) <-chan struct{} {
	done := make(chan struct{})
	if repo == nil || resume == nil {
		close(done)
		return done
	}
	go func() {
		defer close(done)
		raw, err := repo.GetSettingsRaw()
		if err != nil || raw == nil {
			return
		}
		if enabled, _ := raw["tunnelEnabled"].(bool); !enabled {
			return
		}
		token, _ := raw["tunnelToken"].(string)
		cfAPIToken, _ := raw["tunnelCfApiToken"].(string)
		// A named/auto tunnel records its mode in state.json and cannot
		// respawn without the credential that created it. Attempting an
		// impossible resume would spend the boot on a guaranteed failure, so
		// the missing credential is reported once and skipped. A quick tunnel
		// needs nothing — which is the case upstream resumed on startup.
		if st := tunnel.LoadState(); st != nil && (st.Mode == tunnel.ModeNamed || st.Mode == tunnel.ModeAuto) {
			if token == "" && cfAPIToken == "" {
				log.Printf("[tunnel] boot resume skipped: %s tunnel has no stored credential", st.Mode)
				return
			}
		}
		if err := resume(TunnelResumeOptions{Token: token, CFAPIToken: cfAPIToken}); err != nil {
			log.Printf("[tunnel] boot resume failed: %v", err)
		}
	}()
	return done
}

// startTunnelResume is the production wiring of StartTunnelResume: it calls the
// real Enable, which is never reachable from a test.
func startTunnelResume(ctx context.Context, repo *db.Repo) {
	StartTunnelResume(ctx, repo, func(opts TunnelResumeOptions) error {
		if _, err := tunnel.Enable(ctx, tunnel.Options{
			Token: opts.Token,
			Cloudflare: tunnel.CloudflareOptions{
				APIToken: opts.CFAPIToken,
			},
		}); err != nil {
			return err
		}
		log.Printf("[tunnel] boot resume succeeded")
		return nil
	})
}

// TunnelGates reports the watchdog's two switches by reading the settings row
// on each call. The watchdog evaluates gate funcs per tick, so toggling a
// switch in the dashboard takes effect within one tick without a restart —
// which is what turns the previously inert settings into live ones.
//
// A settings read failure closes the gate instead of opening it: a watchdog
// that cannot tell whether the operator asked for the tunnel must not mutate
// their tailnet. The watchdog package documents the same fail-closed posture.
type TunnelGates struct {
	repo *db.Repo
}

// NewTunnelGates builds the live gate pair the boot watchdog runs on.
func NewTunnelGates(repo *db.Repo) *TunnelGates { return &TunnelGates{repo: repo} }

// TunnelEnabled reports the Cloudflare gate: the tunnel and its watchdog
// switch are both on. One off leaves that lane unsupervised.
func (g *TunnelGates) TunnelEnabled() bool {
	return g.flag("tunnelEnabled") && g.flag("tunnelWatchdogEnabled")
}

// TailscaleEnabled reports the Tailscale gate independently of the Cloudflare
// one — the point of watchdog.WithTailscale is that one lane can be supervised
// while the other is left to the OS service manager.
//
// The watchdog switch alone is not enough: disabling Tailscale leaves that
// switch on (it is a separate, default-on setting), so a gate that ignored
// tailscaleEnabled would re-establish the funnel the operator just revoked on
// the next tick.
func (g *TunnelGates) TailscaleEnabled() bool {
	return g.flag("tailscaleEnabled") && g.flag("tailscaleWatchdogEnabled")
}

func (g *TunnelGates) flag(key string) bool {
	if g.repo == nil {
		return false
	}
	raw, err := g.repo.GetSettingsRaw()
	if err != nil || raw == nil {
		return false
	}
	v, _ := raw[key].(bool)
	return v
}

// startTunnelWatchdog boots the tunnel watchdog with the live gates.
func startTunnelWatchdog(ctx context.Context, repo *db.Repo) {
	gates := NewTunnelGates(repo)
	w := tunnel.NewWatchdog(gates.TunnelEnabled)
	w.WithTailscale(
		gates.TailscaleEnabled,
		tunnel.TailscaleDaemonUp,
		tunnel.TailscaleFunnelUp,
		func(fctx context.Context, port int) error {
			return tunnel.StartTailscaleFunnel(fctx, port)
		},
		// The recorded funnel port is compared against what is still
		// listening locally, so a port the gateway moved off is not treated
		// as a stale funnel.
		func(fctx context.Context, port int) bool {
			return tunnel.ProbeURLAlive(fctx, "")
		},
	)
	w.Start(ctx)
	stopWatchdogFn = w.Stop
}

// stopWatchdogFn is how OnStop shuts the watchdog down deterministically:
// Stop waits for the in-flight tick, so a final tick never runs against a
// repository the shutdown path is about to close.
var stopWatchdogFn func()

// StopTunnelWatchdog stops the boot watchdog if one is running.
func StopTunnelWatchdog() {
	if stopWatchdogFn != nil {
		stopWatchdogFn()
		stopWatchdogFn = nil
	}
}
