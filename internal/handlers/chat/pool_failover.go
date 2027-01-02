package chat

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/yanstd888/9routerx/internal/db"
	internalproxy "github.com/yanstd888/9routerx/internal/proxy"
)

const (
	// maxPoolFailoverAttempts bounds how many egresses one request may try when
	// the selected proxy does not answer. A pool binding is not a load balancer
	// of last resort: four attempts covers a binding of a few pools or members
	// without stacking timeouts on a request.
	maxPoolFailoverAttempts = 4
)

// poolRuntimeFailureCooldown is how long a member URL that just failed at the
// transport level is skipped in favour of the other members. The health sweeper
// disables a URL only after repeated probe failures on its own interval; this
// is the immediate layer that keeps a request off a dead proxy until then.
// A var so tests can shrink it.
var poolRuntimeFailureCooldown = 2 * time.Minute

// poolURLFailures remembers member URLs that failed a live request, keyed by
// pool id + URL.
var poolURLFailures sync.Map // map[string]time.Time

func poolURLFailureKey(poolID, u string) string { return poolID + "\x00" + u }

// poolURLRecentlyFailed reports whether u failed within the cooldown window. An
// expired entry is dropped so the URL becomes a candidate again.
func poolURLRecentlyFailed(poolID, u string) bool {
	v, ok := poolURLFailures.Load(poolURLFailureKey(poolID, u))
	if !ok {
		return false
	}
	at, ok := v.(time.Time)
	if !ok || time.Since(at) >= poolRuntimeFailureCooldown {
		poolURLFailures.Delete(poolURLFailureKey(poolID, u))
		return false
	}
	return true
}

func markPoolURLFailed(poolID, u string) {
	if poolID == "" || u == "" {
		return
	}
	poolURLFailures.Store(poolURLFailureKey(poolID, u), time.Now())
}

func notePoolURLSuccess(poolID, u string) {
	poolURLFailures.Delete(poolURLFailureKey(poolID, u))
}

// resetPoolURLFailures clears the runtime blacklist (tests).
func resetPoolURLFailures() {
	poolURLFailures.Range(func(k, _ any) bool {
		poolURLFailures.Delete(k)
		return true
	})
}

// poolHasRecentFailure reports whether any member of poolID failed a live
// request within the cooldown window. It reads only the in-memory failure map
// (no database round trip), so provider rotation can prefer healthy pools on
// the request path.
func poolHasRecentFailure(poolID string) bool {
	if poolID == "" {
		return false
	}
	prefix := poolID + "\x00"
	found := false
	poolURLFailures.Range(func(k, v any) bool {
		ks, ok := k.(string)
		if !ok || !strings.HasPrefix(ks, prefix) {
			return true
		}
		at, ok := v.(time.Time)
		if ok && time.Since(at) < poolRuntimeFailureCooldown {
			found = true
			return false
		}
		poolURLFailures.Delete(k)
		return true
	})
	return found
}

// allPoolURLsRecentlyFailed reports whether every member of poolID failed a
// live request inside the cooldown window. The dispatcher uses it to skip a
// dead pool while other pools are available, and still retries it when it is
// the only binding left.
func allPoolURLsRecentlyFailed(poolID string, urls []string) bool {
	if poolID == "" || len(urls) == 0 {
		return false
	}
	for _, u := range urls {
		if !poolURLRecentlyFailed(poolID, u) {
			return false
		}
	}
	return true
}

// orderPoolCandidates puts the rotation's next pick first, then the remaining
// usable members, with members that failed in the last cooldown window moved to
// the back: fresh members are tried first, and the recently-failed ones stay as
// a last resort so a transient network blip cannot black out a pool
// permanently.
func orderPoolCandidates(poolID, first string, usable []string) []string {
	if len(usable) == 0 {
		return nil
	}
	ordered := make([]string, 0, len(usable))
	start := 0
	for i, u := range usable {
		if u == first {
			start = i
			break
		}
	}
	for i := 0; i < len(usable); i++ {
		ordered = append(ordered, usable[(start+i)%len(usable)])
	}
	fresh := make([]string, 0, len(ordered))
	stale := make([]string, 0)
	for _, u := range ordered {
		if poolURLRecentlyFailed(poolID, u) {
			stale = append(stale, u)
		} else {
			fresh = append(fresh, u)
		}
	}
	return append(fresh, stale...)
}

// canReplayRequest reports whether the request body can be sent a second time
// after a transport error (a consumed stream cannot).
func canReplayRequest(req *http.Request) bool {
	if req == nil {
		return false
	}
	if req.Body == nil || req.Body == http.NoBody {
		return true
	}
	return req.GetBody != nil
}

// replayRequest clones req with a fresh body for another attempt; ok=false when
// the body cannot be replayed.
func replayRequest(req *http.Request) (*http.Request, bool) {
	if !canReplayRequest(req) {
		return nil, false
	}
	if req.Body == nil || req.Body == http.NoBody {
		return req, true
	}
	body, err := req.GetBody()
	if err != nil {
		return nil, false
	}
	clone := req.Clone(req.Context())
	clone.Body = body
	return clone, true
}

// roundTripWithPoolFailover tries the request over the ordered member URLs of
// one pool until a transport answers. Only transport errors fail over — a
// response, even an error status, is the upstream's answer and is returned; a
// body that cannot be replayed stops after the first attempt.
func roundTripWithPoolFailover(req *http.Request, poolID string, ordered []string, rtFor func(url string) http.RoundTripper) (*http.Response, error) {
	bodyHandedOff := false
	defer func() {
		if !bodyHandedOff && req.Body != nil {
			_ = req.Body.Close()
		}
	}()
	var lastErr error
	for i, u := range ordered {
		if i >= maxPoolFailoverAttempts {
			break
		}
		if err := req.Context().Err(); err != nil {
			lastErr = err
			break
		}
		attempt := req
		if i > 0 {
			var ok bool
			attempt, ok = replayRequest(req)
			if !ok {
				break
			}
		}
		bodyHandedOff = true
		resp, err := rtFor(u).RoundTrip(attempt)
		if err == nil {
			notePoolURLSuccess(poolID, u)
			return resp, nil
		}
		lastErr = err
		if ctxErr := req.Context().Err(); ctxErr != nil {
			lastErr = ctxErr
			break
		}
		markPoolURLFailed(poolID, u)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("proxy pool %q carries no usable url", poolID)
	}
	return nil, lastErr
}

// proxyMemberTransport builds the RoundTripper for one pool member URL: a relay
// pool uses the relay transport over the base leg, everything else the
// SSRF-guarded proxy transport.
func proxyMemberTransport(pool *db.ProxyPool, proxyURLStr string, base http.RoundTripper) http.RoundTripper {
	if pool != nil && pool.IsEdgeRelay() {
		return internalproxy.RelayTransportWithSecret(proxyURLStr, pool.RelaySecret, base)
	}
	return internalproxy.NewSafeTransportForProxy(proxyURLStr)
}

// poolFailoverTransport is the RoundTripper of a pool-backed client: each
// request re-reads the pool row (so deactivating, deleting or repairing the
// pool takes effect at once), rotates to the next usable member, and fails over
// to the remaining members when the chosen one refuses the connection.
type poolFailoverTransport struct {
	poolID string
	repo   *db.Repo
	base   http.RoundTripper

	mu         sync.Mutex
	transports map[string]http.RoundTripper
}

func (t *poolFailoverTransport) rtFor(pool *db.ProxyPool, u string) http.RoundTripper {
	key := u
	if pool.IsEdgeRelay() {
		// The secret is part of the key: a redeploy that rotates it must not
		// reuse a transport still carrying the old value.
		key = relayCachePrefix + u + "\x00" + pool.RelaySecret
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.transports == nil {
		t.transports = make(map[string]http.RoundTripper)
	}
	if rt := t.transports[key]; rt != nil {
		return rt
	}
	if len(t.transports) >= maxProxyClients {
		for k, victim := range t.transports {
			if closer, ok := victim.(interface{ CloseIdleConnections() }); ok {
				closer.CloseIdleConnections()
			}
			delete(t.transports, k)
			break
		}
	}
	rt := proxyMemberTransport(pool, u, t.base)
	t.transports[key] = rt
	return rt
}

// Proxy resolves the pool's first usable member URL as a proxy URL, giving the
// transport the same shape an *http.Transport exposes for callers (and tests)
// that ask which egress a pool client dials. It does not advance the rotation
// cursor: RoundTrip picks the member.
func (t *poolFailoverTransport) Proxy(req *http.Request) (*url.URL, error) {
	pool, err := t.repo.GetProxyPoolContext(req.Context(), t.poolID)
	if err != nil || pool == nil {
		if ctxErr := req.Context().Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, fmt.Errorf("proxy pool %q is assigned but does not exist", t.poolID)
	}
	usable := pool.UsableURLs()
	if len(usable) == 0 {
		return nil, fmt.Errorf("proxy pool %q is assigned but carries no url", t.poolID)
	}
	u, perr := url.Parse(usable[0])
	if perr != nil || u.Host == "" {
		return nil, fmt.Errorf("proxy pool %q has an unparseable url", t.poolID)
	}
	return u, nil
}

// poolAttempt is one (pool, member URL) pair a failover transport may try.
type poolAttempt struct {
	pool *db.ProxyPool
	url  string
}

// AssignedProxy reports that every member of the pool is an egress path the
// operator chose. proxy.ProxiesViaAssignment reads it to refuse the direct
// replay on a pool failure even when the pool is not strict: re-dialing direct
// would answer the request from the host's real IP.
func (t *poolFailoverTransport) AssignedProxy() bool { return true }

func (t *poolFailoverTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	bodyHandedOff := false
	defer func() {
		if !bodyHandedOff && req.Body != nil {
			_ = req.Body.Close()
		}
	}()
	primary, err := t.repo.GetProxyPoolContext(req.Context(), t.poolID)
	if err != nil || primary == nil {
		if ctxErr := req.Context().Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, fmt.Errorf("proxy pool %q is assigned but does not exist", t.poolID)
	}
	if !primary.IsActive {
		return nil, fmt.Errorf("proxy pool %q is assigned but inactive", t.poolID)
	}
	first := primary.NextUsableURL()
	primaryAttempts := make([]poolAttempt, 0, len(primary.UsableURLs()))
	for _, u := range orderPoolCandidates(primary.ID, first, primary.UsableURLs()) {
		primaryAttempts = append(primaryAttempts, poolAttempt{pool: primary, url: u})
	}

	var (
		lastErr   error
		strictErr error
		tried     = make(map[string]bool)
		attempts  int
	)
	// try sends one candidate. It returns (resp, true) on success; on a
	// transport error it records the failure and returns false so the caller
	// moves on. Replaying the body needs GetBody; a consumed stream stops the
	// failover instead of sending half a body to another proxy.
	try := func(c poolAttempt) (*http.Response, bool) {
		key := c.pool.ID + "\x00" + c.url
		if ctxErr := req.Context().Err(); ctxErr != nil {
			lastErr = ctxErr
			return nil, false
		}
		if tried[key] || attempts >= maxPoolFailoverAttempts {
			return nil, false
		}
		attemptReq := req
		if attempts > 0 {
			var ok bool
			attemptReq, ok = replayRequest(req)
			if !ok {
				attempts = maxPoolFailoverAttempts
				return nil, false
			}
		}
		tried[key] = true
		attempts++
		bodyHandedOff = true
		logProxyOnce(c.pool.ID, c.url, c.pool.Type)
		resp, rerr := t.rtFor(c.pool, c.url).RoundTrip(attemptReq)
		if rerr == nil {
			notePoolURLSuccess(c.pool.ID, c.url)
			return resp, true
		}
		if ctxErr := req.Context().Err(); ctxErr != nil {
			lastErr = ctxErr
			return nil, false
		}
		markPoolURLFailed(c.pool.ID, c.url)
		lastErr = rerr
		if c.pool.StrictProxy && strictErr == nil {
			strictErr = fmt.Errorf("%w: proxy pool %q failed: %w", internalproxy.ErrStrictProxyRequired, c.pool.ID, rerr)
		}
		return nil, false
	}

	// 1. Fresh members of the bound pool first, in rotation order.
	for _, c := range primaryAttempts {
		if poolURLRecentlyFailed(primary.ID, c.url) {
			continue
		}
		if resp, ok := try(c); ok {
			return resp, nil
		}
	}

	// 2. Dead-proxy replacement: any other active pool with a fresh member.
	// This is what keeps a one-to-one binding (or a rotated turn that landed
	// on a dead pool) working: the dead egress is replaced by a healthy active
	// pool instead of failing the request.
	if ctxErr := req.Context().Err(); ctxErr != nil {
		return nil, ctxErr
	}
	for _, id := range t.repo.ActivePoolIDsContext(req.Context()) {
		if ctxErr := req.Context().Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if id == primary.ID || poolHasRecentFailure(id) {
			continue
		}
		pool, perr := t.repo.GetProxyPoolContext(req.Context(), id)
		if perr != nil || pool == nil || !pool.IsActive || strings.EqualFold(pool.TestStatus, "failed") {
			continue
		}
		u := pool.NextUsableURL()
		if u == "" {
			continue
		}
		if resp, ok := try(poolAttempt{pool: pool, url: u}); ok {
			return resp, nil
		}
	}

	// 3. Last resort: the bound pool's recently failed members (a transient
	// blip may have healed).
	if ctxErr := req.Context().Err(); ctxErr != nil {
		return nil, ctxErr
	}
	for _, c := range primaryAttempts {
		if !poolURLRecentlyFailed(primary.ID, c.url) {
			continue
		}
		if resp, ok := try(c); ok {
			return resp, nil
		}
	}

	if ctxErr := req.Context().Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if strictErr != nil {
		return nil, strictErr
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("proxy pool %q carries no usable url", t.poolID)
}

// poolFailoverPrefix namespaces pool-failover clients in proxyClients: one
// client per pool, whose transport fails over across the members.
const poolFailoverPrefix = "pool\x00"

// poolFailoverClient returns the client for a single pool binding: rotation
// across the pool's usable members with live failover when a member refuses.
func (h *ChatHandler) poolFailoverClient(pool *db.ProxyPool, strictProxy bool) *http.Client {
	cacheKey := poolFailoverPrefix + pool.ID
	if strictProxy {
		cacheKey = strictCachePrefix + cacheKey
	}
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
	if len(proxyClients) >= maxProxyClients {
		for victimURL, victim := range proxyClients {
			victim.CloseIdleConnections()
			delete(proxyClients, victimURL)
			break
		}
	}
	base := http.DefaultTransport
	timeout := http.Client{}.Timeout
	if h.Client != nil {
		timeout = h.Client.Timeout
		if h.Client.Transport != nil {
			base = h.Client.Transport
		}
	}
	client = &http.Client{
		Transport: &poolFailoverTransport{poolID: pool.ID, repo: h.Repo, base: base},
		Timeout:   timeout,
	}
	if strictProxy {
		client = internalproxy.ForbidDirectReplay(client)
	}
	proxyClients[cacheKey] = client
	return client
}
