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

// callbackRedirectURI resolves the OAuth callback URL for authorize handlers:
// an explicit ?redirect_uri= wins when valid (mirrors upstream 9router
// route.js), otherwise it is derived from the request host so the callback
// follows wherever the dashboard is served (host + port), e.g.
// http://localhost:20131/callback.
func callbackRedirectURI(r *http.Request) string {
	if v := strings.TrimSpace(r.URL.Query().Get("redirect_uri")); validRedirectURI(v) {
		return v
	}
	return requestScheme(r) + "://" + requestHost(r) + "/callback"
}

// callbackRedirectURIFor resolves the authorize-step redirect URI for a PKCE
// provider. A provider with a fixedRedirectURI (Codex, ChatGPT plan) always
// wins over the dashboard-derived value: its public OAuth client registered
// exactly one loopback callback, so a dashboard-host URL makes
// auth.openai.com reject the authorize step with invalid_authorize_request
// before the user ever sees the login page. Every other provider keeps
// following the dashboard.
func callbackRedirectURIFor(cfg *pkceConfig, r *http.Request) string {
	if cfg != nil && cfg.fixedRedirectURI != "" {
		return cfg.fixedRedirectURI
	}
	return callbackRedirectURI(r)
}

// exchangeRedirectURIFor is the exchange-step twin of callbackRedirectURIFor.
// The frontend echoes back the redirectUri the authorize step handed it, so
// both legs always agree; the fixed value is the fallback for clients that
// omit it.
func exchangeRedirectURIFor(cfg *pkceConfig, r *http.Request, camel, snake string) string {
	if cfg != nil && cfg.fixedRedirectURI != "" {
		return cfg.fixedRedirectURI
	}
	return exchangeRedirectURI(r, camel, snake)
}

// exchangeRedirectURI resolves the redirect_uri for exchange handlers: the
// value sent back by the frontend (which echoes authorize's redirectUri, so
// both legs always match) wins, otherwise fall back to the request host.
func exchangeRedirectURI(r *http.Request, camel, snake string) string {
	if v := strings.TrimSpace(camel); v != "" {
		return v
	}
	if v := strings.TrimSpace(snake); v != "" {
		return v
	}
	return requestScheme(r) + "://" + requestHost(r) + "/callback"
}
