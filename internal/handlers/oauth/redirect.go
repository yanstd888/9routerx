// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/yanstd888/9routerx/internal/auth"
)

// defaultCallbackHost is the last-resort host when the request carries no Host
// (should not happen for real HTTP traffic; httptest always sets one).
const defaultCallbackHost = "localhost:8080"

// validRedirectURI reports whether v is an absolute http(s) URL whose host is
// either the host the dashboard itself is served on (so the OAuth code returns
// to the gateway) or a loopback address (the local CLI flows). Foreign hosts are
// refused so a crafted ?redirect_uri= cannot deliver an authorization code to an
// attacker-controlled endpoint, and javascript:/data: schemes are rejected
// outright (S1).
func validRedirectURI(v string) bool {
	u, err := url.Parse(v)
	if err != nil || u.Host == "" {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return isOwnOrLoopbackHost(u.Host)
}

// isOwnOrLoopbackHost reports whether host is the host the dashboard is served
// on (request host, reverse-proxy aware) or a loopback address.
func isOwnOrLoopbackHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return strings.EqualFold(host, defaultCallbackHost)
}

// requestHost returns the host the dashboard was opened on. X-Forwarded-Host
// is honored only from a trusted proxy, and only its last hop (proxies append,
// so the first entry is client-controlled). Otherwise the request Host wins.
func requestHost(r *http.Request) string {
	if fwd := auth.ForwardedHeader(r, "X-Forwarded-Host"); fwd != "" {
		return fwd
	}
	if r.Host != "" {
		return r.Host
	}
	return defaultCallbackHost
}

// requestScheme returns https when the request came over TLS or a trusted
// proxy says so. Like requestHost, the forwarded value is last-hop only.
func requestScheme(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	if proto := strings.ToLower(auth.ForwardedHeader(r, "X-Forwarded-Proto")); proto == "https" || proto == "http" {
		return proto
	}
	return "http"
}

// callbackHost is the host the callback URI may point at. requestHost is
// client-controlled (Host header, or a trusted proxy's forwarding), so it is
// only kept when it names the dashboard itself: loopback, an IP literal, the
// configured listen host, or a known tunnel hostname (same policy as the
// dashboard login guard, H-04). Anything else falls back to loopback so a
// poisoned Host or DNS rebinding cannot deliver the authorization code to
// another origin.
func callbackHost(r *http.Request, raw map[string]any) string {
	host := requestHost(r)
	probe := *r
	probe.Host = host
	if auth.TrustedDashboardHost(&probe, callbackHostSettings(raw)) {
		return host
	}
	return defaultCallbackHost
}

// callbackHostSettings narrows the settings row to an exact allowlist of
// configured hostnames. TunnelHost conjoins the fail-closed rule for a
// tunnel whose hostname is unknown; that is right for blocking dashboard
// access, but as an authorization check it would trust every DNS name while
// tunnelEnabled or tailscaleEnabled is set. Dropping those switches leaves
// only exact configured tunnel URLs, which is what the callback may trust.
func callbackHostSettings(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	filtered := make(map[string]any, len(raw))
	for k, v := range raw {
		if k == "tunnelEnabled" || k == "tailscaleEnabled" {
			continue
		}
		filtered[k] = v
	}
	return filtered
}

// settingsRaw returns the raw settings row used by the host policy, or nil
// when the store is unavailable. A nil map keeps the policy fail-closed.
func (h *OAuthHandler) settingsRaw() map[string]any {
	if h == nil || h.Repo == nil {
		return nil
	}
	raw, err := h.Repo.GetSettingsRaw()
	if err != nil {
		return nil
	}
	return raw
}

// callbackRedirectURI resolves the OAuth callback URL for authorize handlers:
// an explicit ?redirect_uri= wins when valid (mirrors upstream 9router
// route.js), otherwise it is derived from the validated request host so the
// callback follows wherever the dashboard is served (host + port), e.g.
// http://localhost:20131/callback.
func callbackRedirectURI(r *http.Request, raw ...map[string]any) string {
	if v := strings.TrimSpace(r.URL.Query().Get("redirect_uri")); validRedirectURI(v) {
		return v
	}
	return requestScheme(r) + "://" + callbackHost(r, firstRaw(raw)) + "/callback"
}

// firstRaw returns the first settings map passed by a caller, or nil. It keeps
// the existing call sites (and tests) source-compatible while handlers thread
// the settings row into the host policy.
func firstRaw(raw []map[string]any) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	return raw[0]
}

// callbackRedirectURIFor resolves the authorize-step redirect URI for a PKCE
// provider. A provider with a fixedRedirectURI (Codex, ChatGPT plan) always
// wins over the dashboard-derived value: its public OAuth client registered
// exactly one loopback callback, so a dashboard-host URL makes
// auth.openai.com reject the authorize step with invalid_authorize_request
// before the user ever sees the login page. Every other provider keeps
// following the dashboard.
func callbackRedirectURIFor(cfg *pkceConfig, r *http.Request, raw ...map[string]any) string {
	if cfg != nil && cfg.fixedRedirectURI != "" {
		return cfg.fixedRedirectURI
	}
	return callbackRedirectURI(r, raw...)
}

// exchangeRedirectURIFor is the exchange-step twin of callbackRedirectURIFor.
// The frontend echoes back the redirectUri the authorize step handed it, so
// both legs always agree; the fixed value is the fallback for clients that
// omit it.
func exchangeRedirectURIFor(cfg *pkceConfig, r *http.Request, camel, snake string, raw ...map[string]any) string {
	if cfg != nil && cfg.fixedRedirectURI != "" {
		return cfg.fixedRedirectURI
	}
	return exchangeRedirectURI(r, camel, snake, raw...)
}

// exchangeRedirectURI resolves the redirect_uri for exchange handlers: the
// value sent back by the frontend (which echoes authorize's redirectUri, so
// both legs always match) wins, otherwise fall back to the same validated
// callback host the authorize step used.
func exchangeRedirectURI(r *http.Request, camel, snake string, raw ...map[string]any) string {
	if v := strings.TrimSpace(camel); v != "" {
		return v
	}
	if v := strings.TrimSpace(snake); v != "" {
		return v
	}
	return requestScheme(r) + "://" + callbackHost(r, firstRaw(raw)) + "/callback"
}
