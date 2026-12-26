// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"

	"github.com/yanstd888/9routerx/internal/log"
	internalproxy "github.com/yanstd888/9routerx/internal/proxy"
)

// maxProxyClients caps rotating-proxy growth: each entry pins a Transport
// plus idle sockets, so unbounded distinct URLs (residential rotation)
// would leak descriptors without eviction.
const maxProxyClients = 128

// strictCachePrefix namespaces the InsecureStrict-free, no-direct-replay
// variants in proxyClients: a strict pool and a lax one may point at the same
// URL, and sharing a client would leak the strict decision onto whichever
// connection asked second.
const strictCachePrefix = "strict\x00"

// relayCachePrefix namespaces relay clients in proxyClients. A relay and an
// HTTP proxy can name the same URL — a pool typed "http" whose host is a
// vercel.app deployment is recognised as a relay — so the two variants must not
// share a cache entry.
const relayCachePrefix = "relay\x00"

var (
	proxyClientsMu sync.RWMutex
	proxyClients   = make(map[string]*http.Client)
	// proxyPoolLogged tracks pool IDs already announced at debug level so the
	// "routing via proxy" line appears once per pool, not on every request.
	proxyPoolLogged sync.Map
)

// redactProxyURL drops userinfo: scheme://host:port only. It is the one place
// proxy URLs are formatted for logs, so every logProxyOnce caller is safe by
// construction.
func redactProxyURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "<invalid-proxy-url>"
	}
	if u.Scheme == "" {
		return u.Host
	}
	return u.Scheme + "://" + u.Host
}

// redactProxyURLError renders err with the raw proxy URL removed: net/url's
// *url.Error prints the URL it was given verbatim, so logging it directly
// would put user:pass back into the line redactProxyURL just cleaned.
func redactProxyURLError(err error, raw string) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		inner := ""
		if urlErr.Err != nil {
			inner = redactAuthorityFragments(urlErr.Err.Error(), raw)
		}
		return fmt.Sprintf("%s %q: %s", urlErr.Op, redactProxyURL(raw), inner)
	}
	return strings.ReplaceAll(err.Error(), raw, redactProxyURL(raw))
}

// redactAuthorityFragments removes user and password values from msg. net/url
// can quote part of the authority in its parse error (for example
// `invalid port ":secret" after host`), so replacing only the full raw URL is
// not enough.
func redactAuthorityFragments(msg, raw string) string {
	rest := raw
	if i := strings.Index(rest, "://"); i >= 0 {
		rest = rest[i+3:]
	}
	end := strings.IndexAny(rest, "@/?")
	if end < 0 {
		return msg
	}
	userinfo := rest[:end]
	fragments := strings.FieldsFunc(userinfo, func(r rune) bool { return r == ':' || r == '#' })
	sort.Slice(fragments, func(i, j int) bool { return len(fragments[i]) > len(fragments[j]) })
	pairs := make([]string, 0, 2*len(fragments))
	for _, fragment := range fragments {
		if fragment != "" {
			pairs = append(pairs, fragment, "REDACTED")
		}
	}
	if len(pairs) == 0 {
		return msg
	}
	// One pass with the longest fragments first: sequential ReplaceAll calls
	// could rewrite text produced by an earlier replacement and copy msg once
	// per fragment.
	return strings.NewReplacer(pairs...).Replace(msg)
}

// logProxyOnce records proxy usage once per pool at debug level, e.g.
// proxy routing requests via proxy pool pool=abc123 url=http://host:8080 type=http
// Run with LOG_LEVEL=debug and grep for "proxy" to confirm traffic uses the pool.
func logProxyOnce(poolID, proxyURLStr, proxyType string) {
	if poolID == "" {
		return
	}
	if _, loaded := proxyPoolLogged.LoadOrStore(poolID, true); loaded {
		return
	}
	if proxyType == "" {
		proxyType = "http"
	}
	log.Debug("proxy", "routing requests via proxy pool", "pool", poolID, "url", redactProxyURL(proxyURLStr), "type", proxyType)
}

// GetClientForConnection returns an http.Client configured with ProxyPool transport if set.
// A connection bound to a pool that cannot serve traffic gets an error instead of a
// client: silently dropping the pool would send the request out from the real IP,
// which is the one thing the assignment exists to prevent.
func (h *ChatHandler) GetClientForConnection(connData *ConnectionData) (*http.Client, error) {
	return h.getClientForConnection(connData)
}

func (h *ChatHandler) getClientForConnection(connData *ConnectionData) (*http.Client, error) {
	if connData == nil {
		return h.Client, nil
	}

	var proxyURLStr string
	var proxyType string
	// The row's own flag, which the pool below may override. Seeding it here is
	// what makes a legacy connection's strict setting mean anything: the
	// declaration alone would leave it false for every connection that is not
	// bound to a pool.
	strictProxy := connData.StrictProxy
	// Whether the operator meant this connection to leave through a proxy at
	// all. Upstream gates its strictProxy refusal on exactly this
	// (decolua/9router#4333): executors such as Qoder set strictProxy to mean
	// "do not replay this request directly if the proxy fails" — a replayed
	// COSY signature answers 403 — not "a proxy must exist". With nothing
	// configured those callers must keep working direct, so a strict flag
	// alone may never turn into an error.
	proxyIntended := connData.ProxyPoolID != "" || len(connData.ProxyPoolIDs) > 0

	// 0. An ordered multi-pool binding wins over the single id: the dashboard
	// wrote a richer binding, and a stale single id must not narrow it.
	if len(connData.ProxyPoolIDs) > 0 {
		return h.multiPoolClient(connData, strictProxy)
	}

	// 1. Resolve from ProxyPool. A pool that cannot serve traffic (deleted,
	// inactive, or carrying no URL) makes the request fail: silently going
	// direct would publish the operator's egress IP, which is the one thing a
	// proxy was assigned to prevent, and the dashboard would keep showing the
	// connection as proxied.
	if connData.ProxyPoolID != "" {
		pool, err := h.Repo.GetProxyPool(connData.ProxyPoolID)
		switch {
		case err != nil || pool == nil:
			log.Warn("proxy", "assigned pool not found", "pool", connData.ProxyPoolID)
			return nil, fmt.Errorf("proxy pool %q is assigned but does not exist", connData.ProxyPoolID)
		case !pool.IsActive:
			log.Warn("proxy", "assigned pool is inactive", "pool", connData.ProxyPoolID)
			return nil, fmt.Errorf("proxy pool %q is assigned but inactive", connData.ProxyPoolID)
		}
		proxyType = pool.Type
		strictProxy = pool.StrictProxy
		// Name the pool for the log line. The lookup already happened, so this
		// costs nothing, and "Vercel Relay" answers a question a UUID cannot.
		connData.ResolvedProxyPool = pool.Name

		if pool.IsEdgeRelay() {
			// A relay is an HTTPS endpoint that forwards on x-relay-target /
			// x-relay-path, not a CONNECT proxy: dialing it with http.ProxyURL
			// answers "malformed HTTP status code" (see db.ProxyPool.IsEdgeRelay).
			//
			// The client carries the relay as a RoundTripper, so every provider
			// — including one added later, and every request an executor builds
			// itself — leaves through the relay without provider-specific code.
			// The dial moves; the request keeps the URL it was built for.
			proxyURLStr = h.relayURLFor(connData, pool)
			if proxyURLStr == "" {
				log.Warn("proxy", "assigned pool has no url", "pool", connData.ProxyPoolID)
				return nil, fmt.Errorf("proxy pool %q is assigned but carries no url", connData.ProxyPoolID)
			}
			logProxyOnce(connData.ProxyPoolID, proxyURLStr, proxyType)
			return h.relayClient(proxyURLStr), nil
		}

		// Every pool-backed binding gets the failover client — including a
		// pool with one URL and pools typed socks5/https, which the old
		// per-URL client path silently dropped to the plain client (direct
		// egress). RoundTrip rotates the member per request, records a
		// transport failure in the runtime blacklist (so provider rotation
		// stops picking a dead egress at once) and fails over to the next
		// member when one exists.
		if len(pool.UsableURLs()) == 0 {
			log.Warn("proxy", "assigned pool has no url", "pool", connData.ProxyPoolID)
			return nil, fmt.Errorf("proxy pool %q is assigned but carries no url", connData.ProxyPoolID)
		}
		return h.poolFailoverClient(pool, strictProxy), nil
	}

	// 2. Fallback to legacy connection proxy
	if proxyURLStr == "" {
		proxyEnabled := connData.ConnectionProxyEnabled
		proxyURL := connData.ConnectionProxyURL
		if connData.ProviderSpecificData != nil {
			if u, ok := connData.ProviderSpecificData["vercelRelayUrl"].(string); ok && strings.TrimSpace(u) != "" {
				return h.relayClient(strings.TrimSpace(u)), nil
			}
			if en, ok := connData.ProviderSpecificData["connectionProxyEnabled"].(bool); ok {
				proxyEnabled = en
			}
			if u, ok := connData.ProviderSpecificData["connectionProxyUrl"].(string); ok {
				proxyURL = u
			}
			if sp, ok := connData.ProviderSpecificData["strictProxy"].(bool); ok {
				strictProxy = sp
			}
		}
		if proxyEnabled || strings.TrimSpace(proxyURL) != "" {
			proxyIntended = true
		}
		if proxyEnabled && proxyURL != "" {
			proxyURLStr = proxyURL
			proxyType = "http"
		}
	}

	if proxyURLStr == "" {
		if strictProxy && proxyIntended {
			// Strict mode means "never leave over the direct IP". A connection
			// that names a proxy, has one enabled, or is bound to a pool, but
			// resolves no usable URL, is exactly that case: an empty or
			// discarded URL would otherwise go straight out from the real
			// address while the dashboard shows it proxied (#4333).
			log.Error("proxy", "strict proxy enabled but none resolved", "pool", connData.ProxyPoolID, "proxyUrl", redactProxyURL(connData.ConnectionProxyURL))
			return nil, fmt.Errorf("%w: the connection enables a proxy but resolves none", internalproxy.ErrStrictProxyRequired)
		}
		return h.Client, nil
	}
	logProxyOnce(connData.ProxyPoolID, proxyURLStr, proxyType)

	parsedURL, err := url.Parse(proxyURLStr)
	if err == nil && (parsedURL.Scheme == "" || parsedURL.Host == "") {
		err = fmt.Errorf("no scheme or host in %q", redactProxyURL(proxyURLStr))
	}
	if err != nil {
		log.Warn("proxy", "invalid proxy pool url", "pool", connData.ProxyPoolID, "url", redactProxyURL(proxyURLStr), "error", redactProxyURLError(err, proxyURLStr))
		// The operator named a proxy and the transport cannot dial it. Under a
		// strict connection that is a refusal, not a reason to leave directly.
		if connData.ProxyPoolID != "" {
			// The connection is bound to this pool, so a URL the transport
			// cannot parse is a broken assignment, not a missing one.
			return nil, fmt.Errorf("proxy pool %q has an unparseable url", connData.ProxyPoolID)
		}
		if strictProxy {
			log.Error("proxy", "strict proxy enabled but proxy url invalid", "url", redactProxyURL(proxyURLStr))
			return nil, fmt.Errorf("%w: unparseable proxy url %q", internalproxy.ErrStrictProxyRequired, redactProxyURL(proxyURLStr))
		}
		return h.Client, nil
	}

	if proxyType == "http" || proxyType == "" {
		cacheKey := proxyURLStr
		if strictProxy {
			cacheKey = strictCachePrefix + proxyURLStr
		}
		proxyClientsMu.RLock()
		client, ok := proxyClients[cacheKey]
		proxyClientsMu.RUnlock()
		if ok {
			return client, nil
		}

		proxyClientsMu.Lock()
		defer proxyClientsMu.Unlock()
		if client, ok = proxyClients[cacheKey]; ok {
			return client, nil
		}
		// Evict idle sockets of a random victim when over cap (amortized O(1);
		// exact LRU is overkill — URLs are hot or dead, never warm).
		if len(proxyClients) >= maxProxyClients {
			for victimURL, victim := range proxyClients {
				victim.CloseIdleConnections()
				delete(proxyClients, victimURL)
				break
			}
		}

		baseTransport := internalproxy.NewSafeTransportForProxy(parsedURL.String())
		client = &http.Client{
			Transport: baseTransport,
			Timeout:   h.Client.Timeout,
		}
		if strictProxy {
			// The marker travels with the client, so every caller that dials a
			// strict pool — the chat forwarder, the media lanes, the executors —
			// refuses the direct replay in proxy.DoRequest without having to
			// thread a flag through each of them.
			client = internalproxy.ForbidDirectReplay(client)
		}
		proxyClients[cacheKey] = client
		return client, nil
	}

	// A pool type the transport cannot dial falls back to the connection's
	// plain client. Relay pools never reach here: they are answered above.
	return h.Client, nil
}

// relayClient is the client a relay pool hands out: the connection's own client
// with an edge relay wrapped around its transport.
//
// Clients are cached per relay URL for the same reason the CONNECT ones are —
// each pins a transport and its idle sockets — and the cache is the same map,
// namespaced so a relay and an HTTP proxy on one URL cannot share an entry.
func (h *ChatHandler) relayClient(relayURL string) *http.Client {
	cacheKey := relayCachePrefix + relayURL
	proxyClientsMu.RLock()
	client, ok := proxyClients[cacheKey]
	proxyClientsMu.RUnlock()
	if ok {
		return client
	}

	proxyClientsMu.Lock()
	defer proxyClientsMu.Unlock()
	if client, ok = proxyClients[cacheKey]; ok {
		return client
	}
	base := h.Client
	if base == nil {
		base = http.DefaultClient
	}
	if len(proxyClients) >= maxProxyClients {
		for victimURL, victim := range proxyClients {
			victim.CloseIdleConnections()
			delete(proxyClients, victimURL)
			break
		}
	}
	clone := *base
	clone.Transport = internalproxy.RelayTransport(relayURL, base.Transport)
	proxyClients[cacheKey] = &clone
	return &clone
}
