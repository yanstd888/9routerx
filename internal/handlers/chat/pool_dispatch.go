// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/yanstd888/9routerx/internal/db"
	internalproxy "github.com/yanstd888/9routerx/internal/proxy"
)

// maxProxyPoolsPerConnection bounds providerSpecificData.proxyPoolIds. The
// binding is a short ordered list an operator picks in the dashboard, not a
// feed: a hundred pools on one connection would only make every rotation step
// as slow as its slowest dead member.
const maxProxyPoolsPerConnection = 16

// multiPoolCachePrefix namespaces multi-pool clients in proxyClients. A
// multi-pool client is cached by its ordered id list, so it can never collide
// with a single-pool entry whose id happens to equal the first element.
const multiPoolCachePrefix = "multi\x00"

// multiPoolCursors holds one round-robin cursor per ordered pool list. Keyed by
// the list rather than by connection: two connections bound to the same set
// share the rotation, which spreads load evenly instead of giving each
// connection its own starting point.
var multiPoolCursors sync.Map // map[string]*atomic.Uint64

// poolSource is the slice of *db.Repo the dispatcher needs. The pool list is
// resolved per request, so a pool deleted or deactivated between requests
// drops out of the rotation without rebuilding the client.
type poolSource interface {
	GetProxyPoolContext(ctx context.Context, poolID string) (*db.ProxyPool, error)
	ActivePoolIDsContext(ctx context.Context) []string
}

// proxyPoolIDsFromPSD reads the ordered multi-pool binding out of a
// providerSpecificData map, normalizing it the same way the dashboard
// validation does: trimmed, deduplicated, sentinels dropped, capped.
func proxyPoolIDsFromPSD(psd map[string]any) []string {
	if psd == nil {
		return nil
	}
	switch v := psd["proxyPoolIds"].(type) {
	case []string:
		return normalizeProxyPoolIDList(v)
	case []any:
		out := make([]string, 0, len(v))
		for _, e := range v {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return normalizeProxyPoolIDList(out)
	}
	return nil
}

// normalizeProxyPoolIDList trims, drops empty/sentinel entries and duplicates
// (first occurrence wins), and caps the list at maxProxyPoolsPerConnection.
func normalizeProxyPoolIDList(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, id := range in {
		id = strings.TrimSpace(id)
		if id == "" || id == "__none__" || seen[id] {
			continue
		}
		if id == db.ProxyPoolAllSentinel {
			// "All active pools" is resolved per request; a longer list would
			// just pin a stale snapshot of the same set.
			return []string{db.ProxyPoolAllSentinel}
		}
		seen[id] = true
		out = append(out, id)
		if len(out) == maxProxyPoolsPerConnection {
			break
		}
	}
	return out
}

// poolDispatchTransport is the two-layer rotation: each request picks the next
// pool from the ordered binding, then that pool's own NextURL rotates inside
// it. Requests are delegated to a per-URL transport cached here, so the
// connection pooling (and the SSRF-guarded dialer) of every member is reused.
type poolDispatchTransport struct {
	ids     []string
	source  poolSource
	counter *atomic.Uint64
	// all resolves the binding to every active pool on each request. It is the
	// "__all__" sentinel, stored as a flag so a dashboard can add pools later
	// without rewriting the connection.
	all bool
	// base is the connection's client transport, used as the base leg of a
	// relay pool (a relay is a RoundTripper over an ordinary client).
	base http.RoundTripper

	mu         sync.Mutex
	transports map[string]http.RoundTripper
}

// candidateIDs resolves the binding for this request. In all mode the active
// set is read live, so a pool added or deactivated after the client was cached
// is picked up without a restart.
func (t *poolDispatchTransport) candidateIDs(ctx context.Context) []string {
	if t.all {
		if t.source == nil {
			return nil
		}
		return t.source.ActivePoolIDsContext(ctx)
	}
	return t.ids
}

// usablePool resolves one bound pool now: a pool that was deleted, deactivated
// or emptied since the client was cached simply drops out of this request's
// rotation.
func (t *poolDispatchTransport) usablePool(ctx context.Context, id string) *db.ProxyPool {
	if t.source == nil {
		return nil
	}
	pool, err := t.source.GetProxyPoolContext(ctx, id)
	if err != nil || pool == nil || !pool.IsActive {
		return nil
	}
	// A pool whose last probe failed is skipped by rotation so the healthy
	// pools take over; a pinned single pool still reports its own error.
	if strings.EqualFold(pool.TestStatus, "failed") {
		return nil
	}
	if len(pool.UsableURLs()) == 0 {
		return nil
	}
	return pool
}

// hasUsable reports whether the binding resolves to at least one pool this
// request could dial. All mode only needs the active set, not every pool row.
func (t *poolDispatchTransport) hasUsable(ctx context.Context) bool {
	ids := t.candidateIDs(ctx)
	if t.all {
		return len(ids) > 0
	}
	for _, id := range ids {
		if t.usablePool(ctx, id) != nil {
			return true
		}
	}
	return false
}

// RoundTrip selects a pool, then a URL inside it, and delegates.
func (t *poolDispatchTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Until a transport takes it, the request body is ours to close on every
	// early return (the RoundTripper contract).
	bodyHandedOff := false
	defer func() {
		if !bodyHandedOff && req.Body != nil {
			_ = req.Body.Close()
		}
	}()
	ids := t.candidateIDs(req.Context())
	if ctxErr := req.Context().Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if len(ids) == 0 {
		// Never fall back to a direct dial: the binding exists to keep the
		// request off the host's real IP, and a silent direct call would
		// publish it while the dashboard still shows the connection proxied.
		return nil, fmt.Errorf("proxy pools assigned (%d) but none usable", len(ids))
	}
	// Rotation starts at the next pool, then walks the remaining pools and
	// their members. A pool whose members all failed recently is tried last, so
	// a dead egress is replaced by a live one instead of failing the request
	// under a round-robin that looks identical to a one-to-one binding.
	// The counter starts at 0 and adds 1 per request; it cannot approach
	// MaxInt64 in any realistic lifetime, and the value is only consumed as
	// start modulo len(ids) below.
	start := int(t.counter.Add(1) - 1) //#nosec G115 -- monotonic per-request counter, far below MaxInt64; only used modulo len(ids)
	var lastErr, strictErr error
	attempts := 0
	tryPool := func(pool *db.ProxyPool) (*http.Response, bool) {
		usable := pool.UsableURLs()
		// Claim the member only for a pool this request actually reaches, so
		// pools skipped by rotation keep their own cursor.
		first := pool.NextUsableURL()
		if first == "" {
			return nil, false
		}
		for _, u := range orderPoolCandidates(pool.ID, first, usable) {
			if attempts >= maxPoolFailoverAttempts {
				return nil, true
			}
			if ctxErr := req.Context().Err(); ctxErr != nil {
				lastErr = ctxErr
				return nil, true
			}
			attempt := req
			if attempts > 0 {
				var ok bool
				attempt, ok = replayRequest(req)
				if !ok {
					return nil, true
				}
			}
			attempts++
			logProxyOnce(pool.ID, u, pool.Type)
			bodyHandedOff = true
			resp, err := t.transportFor(pool, u).RoundTrip(attempt)
			if err == nil {
				notePoolURLSuccess(pool.ID, u)
				return resp, false
			}
			if ctxErr := req.Context().Err(); ctxErr != nil {
				lastErr = ctxErr
				return nil, true
			}
			markPoolURLFailed(pool.ID, u)
			lastErr = err
			if pool.StrictProxy && strictErr == nil {
				// In a mixed binding the strict decision follows the pool this
				// request tried: a lax member may fail open, a strict one never may.
				// Failover to another member/pool is still proxied, so it keeps
				// going; only the final verdict becomes the strict error.
				strictErr = fmt.Errorf("%w: proxy pool %q failed: %w", internalproxy.ErrStrictProxyRequired, pool.ID, err)
			}
		}
		return nil, false
	}
	var deferred []*db.ProxyPool
	for i := 0; i < len(ids) && attempts < maxPoolFailoverAttempts; i++ {
		pool := t.usablePool(req.Context(), ids[(start+i)%len(ids)])
		if pool == nil {
			if ctxErr := req.Context().Err(); ctxErr != nil {
				return nil, ctxErr
			}
			continue
		}
		// Advance past skipped entries so inactive pools do not skew which
		// live pool is selected on later requests.
		if i > 0 {
			t.counter.Add(uint64(i)) //#nosec G115 -- indexes bounded by the pool list
		}
		if len(ids) > 1 && allPoolURLsRecentlyFailed(pool.ID, pool.UsableURLs()) {
			// Try fresh pools first, but keep a recently failed pool as the
			// last resort: if every pool is cooling down, one of them must
			// still be attempted instead of failing without any request.
			deferred = append(deferred, pool)
			continue
		}
		resp, stop := tryPool(pool)
		if resp != nil {
			return resp, nil
		}
		if stop {
			break
		}
	}
	for _, pool := range deferred {
		if attempts >= maxPoolFailoverAttempts {
			break
		}
		resp, stop := tryPool(pool)
		if resp != nil {
			return resp, nil
		}
		if stop {
			break
		}
	}
	if ctxErr := req.Context().Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if strictErr != nil {
		return nil, strictErr
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("proxy pools assigned (%d) but none usable", len(ids))
	}
	return nil, lastErr
}

// transportFor returns (and caches) the transport for one pool URL. Relays get
// the relay RoundTripper over the connection's base transport; CONNECT proxies
// get the SSRF-guarded proxy transport.
func (t *poolDispatchTransport) transportFor(pool *db.ProxyPool, proxyURLStr string) http.RoundTripper {
	key := proxyURLStr
	if pool.IsEdgeRelay() {
		key = relayCachePrefix + proxyURLStr + "\x00" + pool.RelaySecret
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if rt := t.transports[key]; rt != nil {
		return rt
	}
	if len(t.transports) >= maxProxyClients {
		for victimKey, victim := range t.transports {
			if closer, ok := victim.(interface{ CloseIdleConnections() }); ok {
				closer.CloseIdleConnections()
			}
			delete(t.transports, victimKey)
			break
		}
	}
	var rt http.RoundTripper
	if pool.IsEdgeRelay() {
		rt = internalproxy.RelayTransportWithSecret(proxyURLStr, pool.RelaySecret, t.base)
	} else {
		rt = internalproxy.NewSafeTransportForProxy(proxyURLStr)
	}
	t.transports[key] = rt
	return rt
}

// multiPoolClient returns the client for an ordered multi-pool binding,
// cached under the list's fingerprint. The client is marked no-direct-replay:
// a multi-pool binding is an assigned egress exactly like a single pool, so a
// proxy failure must surface instead of answering from the real IP.
func (h *ChatHandler) multiPoolClient(ctx context.Context, connData *ConnectionData, strictProxy bool) (*http.Client, error) {
	ids := connData.ProxyPoolIDs
	all := len(ids) == 1 && ids[0] == db.ProxyPoolAllSentinel
	label := fmt.Sprintf("%d pools", len(ids))
	if all {
		label = "all active pools"
	}
	key := multiPoolCachePrefix + strings.Join(ids, "\x00")
	if strictProxy {
		key = strictCachePrefix + key
	}

	proxyClientsMu.RLock()
	client, ok := proxyClients[key]
	proxyClientsMu.RUnlock()
	if ok {
		connData.ResolvedProxyPool = label
		return client, nil
	}

	proxyClientsMu.Lock()
	defer proxyClientsMu.Unlock()
	if client, ok = proxyClients[key]; ok {
		connData.ResolvedProxyPool = label
		return client, nil
	}

	counter, _ := multiPoolCursors.LoadOrStore(key, new(atomic.Uint64))
	base := http.DefaultTransport
	timeout := http.Client{}.Timeout
	if h.Client != nil {
		timeout = h.Client.Timeout
		if h.Client.Transport != nil {
			base = h.Client.Transport
		}
	}
	tr := &poolDispatchTransport{
		ids:        ids,
		source:     h.Repo,
		counter:    counter.(*atomic.Uint64),
		all:        all,
		base:       base,
		transports: make(map[string]http.RoundTripper),
	}
	if !tr.hasUsable(ctx) {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, fmt.Errorf("proxy pools assigned (%d) but none usable", len(ids))
	}
	if len(proxyClients) >= maxProxyClients {
		for victimKey, victim := range proxyClients {
			victim.CloseIdleConnections()
			delete(proxyClients, victimKey)
			break
		}
	}
	client = internalproxy.ForbidDirectReplay(&http.Client{Transport: tr, Timeout: timeout})
	proxyClients[key] = client
	connData.ResolvedProxyPool = label
	return client, nil
}
