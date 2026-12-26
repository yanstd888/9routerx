// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package proxy

import (
	"net/http"
	"net/url"
	"strings"
)

// Edge-relay transport.
//
// A vercel/cloudflare/deno/netlify pool is not a CONNECT proxy: it is an
// ordinary HTTPS endpoint that forwards to whatever x-relay-target and
// x-relay-path name. Upstream expresses this at fetch time — proxyAwareFetch
// takes proxyOptions.vercelRelayUrl, rewrites the *dial* and leaves the
// requested URL untouched (open-sse/utils/proxyFetch.js).
//
// This port expressed it as a per-provider convention instead: the handler
// rewrote the provider's BaseURL to the relay host and stamped the two headers
// into StaticHeaders, and every executor that built its own requests had to
// re-apply the contract by hand. Four did (qoder, opencode-zen/go,
// minimax-code, freebuff) and every other one silently leaked: trae appended
// its session path to the relay host, zed and windsurf dialled the provider
// directly, and the embeddings lane never consulted the pool at all.
//
// A RoundTripper removes the convention. The request is built exactly as it
// would be for a direct call — real provider URL, real path, real query — and
// the transport moves the dial to the relay while naming that real URL in the
// headers. Every provider gets relay support by construction, including ones
// that do not exist yet, and an executor that signs a URL (Qoder's COSY) signs
// the URL it actually meant.

// RelayTransport redirects every request it sees at an edge relay, naming the
// request's own URL as the destination.
//
// A request that already carries x-relay-target is passed through untouched:
// that is an executor which routed itself, and re-stamping it would overwrite
// the lane it deliberately chose.
func RelayTransport(relayURL string, base http.RoundTripper) http.RoundTripper {
	return RelayTransportWithSecret(relayURL, "", base)
}

// RelayTransportWithSecret is RelayTransport for a relay deployed with a
// shared secret: every request carries it in x-relay-secret, which the relay
// function verifies before it forwards anything. An empty secret keeps the
// legacy behaviour for pools deployed before the gate existed.
func RelayTransportWithSecret(relayURL, secret string, base http.RoundTripper) http.RoundTripper {
	relay, err := url.Parse(strings.TrimSpace(relayURL))
	if err != nil || relay.Host == "" {
		return base
	}
	if base == nil {
		base = http.DefaultTransport
	}
	return &relayTransport{base: base, relay: relay, secret: secret}
}

type relayTransport struct {
	base   http.RoundTripper
	relay  *url.URL
	secret string
}

// forbidsDirectReplay marks a relay client as an operator-assigned egress
// path: callers that hold it (proxy.DoRequest, the media lanes) must never
// re-send the request over the direct client when the relay fails, or the
// answer would come from the host's real IP while the dashboard still shows
// the connection as proxied.
func (t *relayTransport) forbidsDirectReplay() bool { return true }

func (t *relayTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	relayed := req.Clone(req.Context())
	// The relay secret belongs to this transport, never to the caller: drop
	// anything an executor stamped so a stale or spoofed value cannot shadow
	// the one the deployed function was configured with.
	relayed.Header.Del("x-relay-secret")
	if t.secret != "" {
		relayed.Header.Set("x-relay-secret", t.secret)
	}
	// An executor that already named a destination keeps it: opencode-zen picks a
	// lane path per model, and re-stamping would overwrite that choice. The dial
	// still moves — naming a target is not dialling the relay — which is the bug
	// the first cut of this transport had.
	if relayed.Header.Get("x-relay-target") == "" {
		// The destination is the URL the caller built, in full: a provider that
		// appends its own lane path, or a signed request whose path is part of the
		// signature, keeps it.
		relayed.Header.Set("x-relay-target", req.URL.Scheme+"://"+req.URL.Host)
		relayed.Header.Set("x-relay-path", requestPath(req.URL))
	}

	// The dial goes to the relay's own path, which for a Netlify deployment is
	// the function route rather than "/".
	relayed.URL.Scheme = t.relay.Scheme
	relayed.URL.Host = t.relay.Host
	relayed.URL.Path = t.relay.Path
	relayed.URL.RawPath = t.relay.RawPath
	relayed.URL.RawQuery = t.relay.RawQuery
	relayed.Host = t.relay.Host
	relayed.RequestURI = ""
	return t.base.RoundTrip(relayed)
}

// requestPath is the path plus query a relay should forward to. A URL with no
// path still needs one, or the relay forwards to an empty target.
func requestPath(u *url.URL) string {
	path := u.Path
	if path == "" {
		path = "/"
	}
	if u.RawQuery != "" {
		path += "?" + u.RawQuery
	}
	return path
}
