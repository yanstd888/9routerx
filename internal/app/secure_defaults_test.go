// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package app

import (
	"testing"

	"9routerx/proxy/internal/config"
)

// TestServer_SecureByDefault locks the defaults a fresh install must not
// regress on: the gateway binds to loopback unless explicitly widened, and the
// web-session / reverse-engineered lanes stay off until an operator opts in.
// These are the two settings that decide whether a fresh gateway is reachable
// from the network, so a silent flip is a security regression.
func TestServer_SecureByDefault(t *testing.T) {
	cfg := config.LoadConfig()
	// ProvideServer maps an empty Host to loopback and only widens on an
	// explicit "*". Assert the mapping a fresh install gets.
	host := hostForBind(cfg.Host)
	if host != "127.0.0.1" {
		t.Errorf("default bind host = %q, want 127.0.0.1 so a fresh gateway is not reachable from the network", host)
	}

	if cfg.EnableWebExecutors {
		t.Error("EnableWebExecutors = true by default; web-session lanes must stay off until an operator opts in")
	}
}

// hostForBind mirrors the loopback/wildcard mapping ProvideServer applies to
// Config.Host. It is duplicated here so the test pins the mapping itself rather
// than depending on a server that may not be constructible in every test env.
func hostForBind(h string) string { //nolint:unparam // mirrors ProvideServer's switch

	switch h {
	case "":
		return "127.0.0.1"
	case "*":
		return "0.0.0.0"
	}
	return h
}
