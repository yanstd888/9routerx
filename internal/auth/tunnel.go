// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package auth

import (
	"net"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/net/idna"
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
func TunnelHost(r *http.Request, raw map[string]any) bool {
	host := canonicalHost(r.Host)
	for _, key := range []string{"tunnelUrl", "tailscaleUrl"} {
		rawURL, _ := raw[key].(string)
		if rawURL == "" {
			continue
		}
		u, err := url.Parse(rawURL)
		if err != nil {
			continue
		}
		if tunnelHost := canonicalHost(u.Hostname()); tunnelHost != "" && host == tunnelHost {
			return true
		}
	}
	return false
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
