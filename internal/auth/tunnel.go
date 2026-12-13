// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package auth

import (
	"net"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/net/idna"

	"9routerx/proxy/internal/tunnel"
)

// TunnelLoginBlocked mirrors upstream's tunnel gate (login/route.js
// isTunnelRequest + dashboardGuard's dashboard branch): when tunnel dashboard
// access is not explicitly enabled, a request arriving via the configured
// tunnel/tailscale hostname must not log in (or view the dashboard).
func TunnelLoginBlocked(r *http.Request, raw map[string]any) bool {
	if v, ok := raw["tunnelDashboardAccess"].(bool); ok && v {
		return false
	}
	return TunnelHost(r, raw)
}

// TunnelHost reports whether the request arrived on the configured
// tunnel/tailscale hostname, whatever the dashboard-access switch says. A
// request through a tunnel is remote even when the tunnel connects from
// loopback, so the fresh-install guard cannot treat it as local.
//
// The settings row is not the only place a tunnel hostname lives: the live
// Cloudflare hostname rotates and is written only to the tunnel state file
// (internal/tunnel/state.go), and a named tunnel serves tunnelCustomDomain.
// Reading only the settings keys missed every rotation, so a request on the
// hostname the tunnel actually served was not recognised as a tunnel request.
func TunnelHost(r *http.Request, raw map[string]any) bool {
	host := canonicalHost(r.Host)

	cfKnown, tsKnown := false, false
	for _, key := range []string{"tunnelUrl", "tunnelCustomDomain"} {
		rawURL, _ := raw[key].(string)
		if rawURL == "" {
			continue
		}
		cfKnown = true
		if hostMatchesURL(host, rawURL) {
			return true
		}
	}
	if rawURL, _ := raw["tailscaleUrl"].(string); rawURL != "" {
		tsKnown = true
		if hostMatchesURL(host, rawURL) {
			return true
		}
	}
	if st := tunnel.LoadState(); st != nil && st.TunnelURL != "" {
		cfKnown = true
		if hostMatchesURL(host, st.TunnelURL) {
			return true
		}
	}

	// Fail closed when a tunnel is enabled but its hostname is unknown (a
	// restored database with no state file, a rotation not yet recorded): a
	// request addressed by DNS name could be the tunnel, and serving it would
	// silently defeat the operator's dashboard-access restriction. Loopback,
	// localhost and IP-literal hosts cannot be the tunnel's public name, so
	// local and LAN access stay usable.
	tunnelEnabled, _ := raw["tunnelEnabled"].(bool)
	tailscaleEnabled, _ := raw["tailscaleEnabled"].(bool)
	if (tunnelEnabled && !cfKnown) || (tailscaleEnabled && !tsKnown) {
		if host != "" && net.ParseIP(host) == nil && host != "localhost" && !strings.HasSuffix(host, ".localhost") {
			return true
		}
	}
	return false
}

// hostMatchesURL compares a canonical request host against a configured value
// that may be a full URL or a bare hostname.
func hostMatchesURL(host, rawURL string) bool {
	if strings.Contains(rawURL, "://") {
		u, err := url.Parse(rawURL)
		if err != nil {
			return false
		}
		rawURL = u.Hostname()
	}
	tunnelHost := canonicalHost(rawURL)
	return tunnelHost != "" && host == tunnelHost
}

// canonicalHost reduces a host to the one spelling a comparison can trust:
// lowercase, no port, no IPv6 brackets, no trailing dot, and IDNs in their
// ASCII (punycode) form. Without this, tunnel.example.com. or a punycode Host
// names the same host as the configured tunnel URL but compares unequal, and
// the tunnel gate is skipped (F-420e284ca2).
func canonicalHost(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	host = strings.TrimSuffix(host, ".")
	if ascii, err := idna.Lookup.ToASCII(host); err == nil {
		host = ascii
	}
	return strings.TrimSuffix(host, ".")
}
