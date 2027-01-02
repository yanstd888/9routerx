// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package proxy

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/yanstd888/9routerx/internal/constants"
	"github.com/yanstd888/9routerx/internal/netguard"

	"golang.org/x/sync/singleflight"
)

var (
	// ErrSSRFBlocked is returned when an outbound dial attempts to reach a private,
	// loopback, link-local, or cloud metadata IP address without authorization.
	ErrSSRFBlocked = errors.New("request to private/reserved IP blocked by SSRF protection")
)

type allowLoopbackKey struct{}

// WithAllowLoopback returns a child context that permits connections to loopback
// addresses (127.0.0.1, ::1, localhost). Used for local-by-design providers
// like ollama-local.
func WithAllowLoopback(ctx context.Context) context.Context {
	return context.WithValue(ctx, allowLoopbackKey{}, true)
}

// IsLoopbackAllowed reports whether loopback connections are permitted in the context.
func IsLoopbackAllowed(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(allowLoopbackKey{}).(bool)
	return v
}

// IsPrivateIP reports whether an IP address is private, loopback, link-local,
// cloud metadata, carrier-grade-NAT, or reserved.
//
// The predicate lives in internal/netguard so that every layer which has to
// answer this question can answer it the same way without an import cycle —
// internal/proxy already imports internal/translator. The copy that lived here
// checked only net.IP's stdlib predicates and so missed 100.64.0.0/10, which
// puts Alibaba Cloud's metadata endpoint (100.100.100.200) inside a range the
// guard called public.
//
// A caller that legitimately targets a private address — an ollama on loopback,
// a provider behind a Tailscale overlay — is served by WithAllowLoopback and
// ALLOW_PRIVATE_NETWORKING, which short-circuit the guard rather than needing
// it to be lenient.
func IsPrivateIP(ip net.IP) bool {
	return netguard.IsPrivateOrReserved(ip)
}

// IsPrivateNetworkingAllowed reports whether connections to private/local IPs
// are globally permitted via ALLOW_PRIVATE_NETWORKING=true/1.
func IsPrivateNetworkingAllowed() bool {
	v := strings.TrimSpace(os.Getenv("ALLOW_PRIVATE_NETWORKING"))
	if b, err := strconv.ParseBool(v); err == nil {
		return b
	}
	return false
}

// NewSafeDialer returns a *net.Dialer equipped with an active socket ControlContext
// hook that aborts connection attempts to private or reserved IP addresses after
// DNS resolution (mitigating DNS rebinding).
func NewSafeDialer() *net.Dialer {
	return newSafeDialerForProxy(ambientProxyAllowlist())
}

// NewSafeDialerForProxy returns NewSafeDialer's dialer with one explicitly
// configured proxy endpoint exempted from the private-IP guard.
//
// A caller that installs its own proxy (rather than inheriting the
// environment's) has to name it here, or the guard refuses the proxy's own
// address when the proxy runs on loopback or a private network. An empty or
// unparseable proxyURL behaves exactly like NewSafeDialer.
func NewSafeDialerForProxy(proxyURL string) *net.Dialer {
	if proxyURL != "" {
		if u, err := url.Parse(proxyURL); err == nil && u.Host != "" {
			return newSafeDialerForProxy(newProxyAllowlist(proxyAllowlistHost(u)))
		}
	}
	return NewSafeDialer()
}

// proxyAllowlistHost renders a proxy URL's host as "host:port" with the
// scheme's default port when the URL omitted one (M-05). A bare host used to
// exempt that host on EVERY port — including the dashboard's own — for any
// target that resolved to it; the dial address always carries a port, so the
// allowlist must too.
func proxyAllowlistHost(u *url.URL) string {
	if u == nil || u.Host == "" {
		return ""
	}
	if _, _, err := net.SplitHostPort(u.Host); err == nil {
		return u.Host
	}
	port := u.Port()
	if port == "" {
		switch strings.ToLower(u.Scheme) {
		case "https":
			port = "443"
		case "socks5", "socks5h", "socks4", "socks4a":
			port = "1080"
		default:
			port = "80"
		}
	}
	return net.JoinHostPort(u.Hostname(), port)
}

// proxyAllowlist holds the outbound-proxy endpoints a transport is allowed to
// dial even though they resolve to a private address.
//
// The socket-level guard exists to stop a *request* from reaching an internal
// address. A request routed through an outbound proxy never dials the target at
// all — the proxy does — so applying the guard to the proxy's own address
// protects nothing and breaks the operator's egress path instead. That is the
// reported failure: an operator running the proxy on loopback (a local CONNECT
// proxy for DNS, a sandbox sidecar, the common Termux setup) had every upstream
// call answered with
//
//	proxyconnect tcp: dial tcp 127.0.0.1:8888: request to private/reserved IP
//	blocked by SSRF protection ... (strictProxy=true)
//
// The set is bounded because a connection pool can rotate endpoints; past the
// bound the first entries stay (they are the ones a pool reuses).
type proxyAllowlist struct {
	mu    sync.RWMutex
	hosts map[string]struct{}
}

// proxyAllowlistMax bounds the remembered proxy endpoints.
const proxyAllowlistMax = 64

func newProxyAllowlist(hosts ...string) *proxyAllowlist {
	a := &proxyAllowlist{}
	for _, h := range hosts {
		a.allow(h)
	}
	return a
}

// allow records hostPort ("127.0.0.1:8888", "proxy.example") as a permitted
// dial target.
//
// Matching happens in allows, on the dial address Go hands ControlContext —
// which is a resolved "ip:port", never a name. A literal address therefore
// matches exactly, and a proxy URL written without a port exempts its host on
// any port (the operator named that host as their proxy; the port is implied by
// the scheme). A proxy named by *hostname* cannot be compared there without a
// DNS lookup in the dial path, and is not matched — the reported case, and every
// local proxy, is written as a literal address, while a hostname proxy that
// resolves to a public IP is never blocked to begin with.
func (a *proxyAllowlist) allow(hostPort string) {
	if a == nil || hostPort == "" {
		return
	}
	// A bare host (no port) must never exempt every port on that address
	// (M-05). Callers normalise through proxyAllowlistHost; an entry without a
	// port is dropped here rather than widening the exemption.
	if _, _, err := net.SplitHostPort(hostPort); err != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.hosts == nil {
		a.hosts = make(map[string]struct{}, 4)
	}
	if _, ok := a.hosts[hostPort]; ok {
		return
	}
	if len(a.hosts) >= proxyAllowlistMax {
		return
	}
	a.hosts[hostPort] = struct{}{}
}

// allows reports whether address matches a remembered proxy endpoint. address is
// the dial target as the ControlContext receives it ("host:port" — a resolved
// "ip:port" for a named proxy, since Go resolves the name before the guard
// runs); a proxy URL without an explicit port is remembered bare, so the bare
// host is tried too.
//
// A proxy named by hostname is additionally matched by resolution: the
// operator wrote "hatch-egress-proxy:3128" and Podman-internal DNS answers
// 198.19.0.1 (a reserved range, #1078), so comparing strings never matches.
// matchesResolved looks the remembered names up and compares IPs; the DNS
// answer is cached there, so the hot path keeps paying no lookup.
func (a *proxyAllowlist) allows(ctx context.Context, address, host string) bool {
	if a == nil {
		return false
	}
	a.mu.RLock()
	_, exact := a.hosts[address]
	_, bare := a.hosts[host]
	empty := len(a.hosts) == 0
	a.mu.RUnlock()
	if exact || bare {
		return true
	}
	if empty {
		return false
	}
	// The dial address is an IP the guard is about to refuse. Exempt it only
	// when it is one of the configured proxies' resolved addresses.
	return a.matchesResolved(ctx, address, host)
}

// matchesResolved decides a hostname-named proxy by resolution. Every name the
// allowlist remembers that is not already a literal IP is resolved (shared per
// name via resolveProxyIPs) and compared against the dial address.
func (a *proxyAllowlist) matchesResolved(ctx context.Context, address, host string) bool {
	ip := netguard.ParseIP(host)
	if ip == nil {
		return false
	}
	_, port, splitErr := net.SplitHostPort(address)
	if splitErr != nil {
		port = ""
	}
	a.mu.RLock()
	names := make([]string, 0, len(a.hosts))
	for h := range a.hosts {
		if netguard.ParseIP(h) == nil {
			// A bare remembered host can own any port; a host:port entry is
			// compared on its own port. The DNS answer is for the bare
			// hostname — a resolver has no notion of ports.
			name, p, err := net.SplitHostPort(h)
			if err != nil {
				name = h
				p = ""
			}
			if p == "" || p == port {
				names = append(names, name)
			}
		}
	}
	a.mu.RUnlock()
	for _, name := range names {
		for _, resolved := range resolveProxyIPs(ctx, name) {
			if resolved.Equal(ip) {
				return true
			}
		}
	}
	return false
}

// allowsName reports whether address or host is a remembered proxy endpoint
// by exact string match only: no DNS lookup, no cache. The cached dialer uses
// it to decide whether a hostname is the operator's proxy (dial it with the
// full resolver) or a target (resolve once through the cache).
func (a *proxyAllowlist) allowsName(address, host string) bool {
	if a == nil {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if _, ok := a.hosts[address]; ok {
		return true
	}
	_, ok := a.hosts[host]
	return ok
}

// proxyResolutionTTL bounds how long a proxy name's resolved addresses stay
// trusted. Podman/compose networks reassign container IPs on recreate, so a
// stale answer must not exempt a stranger forever.
const proxyResolutionTTL = 5 * time.Minute

type proxyResolution struct {
	ips     []net.IP
	expires time.Time
}

var (
	resolverMu       sync.RWMutex
	resolverCache    = map[string]proxyResolution{}
	resolverFailures = map[string]proxyFailure{}
	resolverInFlight singleflight.Group

	// lookupIPAddr is net.DefaultResolver.LookupIPAddr bound to the default
	// resolver, indirect so a test can supply answers without touching the
	// process resolver (the same seam pattern as proxyFromEnvironment above).
	lookupIPAddr = func(ctx context.Context, name string) ([]net.IPAddr, error) {
		return net.DefaultResolver.LookupIPAddr(ctx, name)
	}
)

// proxyFailure remembers a failed resolution so the next dial does not pay the
// lookup again before proxyResolutionFailureTTL passes.
type proxyFailure struct {
	expires time.Time
}

// proxyResolutionFailureTTL bounds how long a failed resolution is remembered.
// It is deliberately shorter than proxyResolutionTTL: a proxy that was briefly
// unresolvable (a container still starting) must start answering as soon as it
// is up, not wait a full success TTL.
const proxyResolutionFailureTTL = 30 * time.Second

// resolveProxyIPs answers with the addresses a proxy name currently resolves
// to, cached for proxyResolutionTTL and collapsed across concurrent dials by
// singleflight so a burst of proxyconnects shares one lookup.
//
// The failure is cached here rather than left to singleflight: a group keeps a
// failed result only for its in-flight window, so a name that is briefly
// unresolvable at boot would be retried on every dial. Caching the error
// ourselves bounds that retry cost while still letting a transient failure
// recover at proxyResolutionFailureTTL.
//
// The lookup runs detached from the caller's context. A shared flight
// inherits its FIRST caller's context, and this resolver serves every dial
// through the same proxy: one client hanging up mid-lookup would cancel the
// lookup for all concurrent waiters and, worse, cache the cancellation as a
// failure — refusing every proxied dial for the failure TTL and
// re-introducing the #1078 symptom from an unrelated aborted request. The
// same reasoning as live_catalog.go and codex_proxy.go. The lookup itself is
// still bounded by the stdlib resolver's per-attempt timeouts; a hung
// answer recovers at the success/failure TTLs.
func resolveProxyIPs(ctx context.Context, name string) []net.IP {
	resolverMu.RLock()
	hit, ok := resolverCache[name]
	failed, failing := resolverFailures[name]
	resolverMu.RUnlock()
	now := time.Now()
	if ok && now.Before(hit.expires) {
		return hit.ips
	}
	if failing && now.Before(failed.expires) {
		return nil
	}
	v, _, _ := resolverInFlight.Do(name, func() (any, error) {
		addrs, err := lookupIPAddr(context.WithoutCancel(ctx), name)
		now := time.Now()
		if err != nil {
			resolverMu.Lock()
			resolverFailures[name] = proxyFailure{expires: now.Add(proxyResolutionFailureTTL)}
			resolverMu.Unlock()
			return nil, err
		}
		ips := make([]net.IP, 0, len(addrs))
		for _, addr := range addrs {
			ips = append(ips, addr.IP)
		}
		resolverMu.Lock()
		resolverCache[name] = proxyResolution{ips: ips, expires: now.Add(proxyResolutionTTL)}
		delete(resolverFailures, name)
		resolverMu.Unlock()
		return ips, nil
	})
	ips, _ := v.([]net.IP)
	return ips
}

// proxyFromEnvironment is http.ProxyFromEnvironment, indirect so a test can
// supply a proxy without mutating the process environment: the stdlib caches
// the environment on first use for the life of the process, which would make an
// env-driven test depend on whether an earlier call had already frozen it.
// The transports themselves keep using the stdlib function directly — see
// proxyFuncIsAssigned, which tells an assigned proxy from an ambient one by that
// function's identity.
var proxyFromEnvironment = http.ProxyFromEnvironment

// ambientProxyURL reports the proxy the environment installs for outbound
// requests, or nil when the environment asks for a direct dial. no_proxy is
// resolved for a public host: an environment that only excludes internal
// targets still proxies this one.
func ambientProxyURL() *url.URL {
	req := &http.Request{URL: &url.URL{Scheme: "https", Host: "proxy-target.invalid"}}
	u, err := proxyFromEnvironment(req)
	if err != nil || u == nil || u.Host == "" {
		return nil
	}
	return u
}

// ambientProxyAllowlist permits the environment's own proxy endpoint.
func ambientProxyAllowlist() *proxyAllowlist {
	if u := ambientProxyURL(); u != nil {
		return newProxyAllowlist(proxyAllowlistHost(u))
	}
	return nil
}

// newSafeDialerForProxy returns NewSafeDialer's dialer with the given proxy
// endpoints exempted from the private-IP guard. A nil allowlist behaves exactly
// like NewSafeDialer.
//
// This hook is the resolved-address layer of the SSRF posture: ControlContext
// runs after DNS, and `address` is the "ip:port" the connection will actually
// use, so a hostname that resolved to something internal is refused here even
// though its name looked public at the URL layer (dispatch_guard.go, which
// intentionally judges literals only and never resolves). An address the URL
// layer admitted because the operator opted in still has to get past this hook:
// the WithAllowLoopback marker admits only loopback, everything else needs
// ALLOW_PRIVATE_NETWORKING.
// addrCacheEntry is one cached DNS answer. A successful answer is kept for
// ttl; an error (including NXDOMAIN) is kept only for errTTL so a temporary
// resolver outage cannot poison routing for minutes.
type addrCacheEntry struct {
	addr string
	err  error
	at   time.Time
	ttl  time.Duration
}

// addrCache resolves a hostname to one preferred address and reuses it until
// its TTL expires. The SSRF guard is not part of this cache: ControlContext
// still checks the resolved address on every dial, so a cached answer never
// bypasses the private-IP check.
type addrCache struct {
	mu      sync.Mutex
	entries map[string]addrCacheEntry
	ttl     time.Duration
	errTTL  time.Duration
	now     func() time.Time
	resolve func(context.Context, string) (string, error)
}

const (
	dnsCacheTTL      = 45 * time.Second
	dnsErrorCacheTTL = 3 * time.Second
)

func (c *addrCache) get(ctx context.Context, host string) (string, error) {
	now := c.now()
	c.mu.Lock()
	if e, ok := c.entries[host]; ok && now.Sub(e.at) < e.ttl {
		c.mu.Unlock()
		return e.addr, e.err
	}
	c.mu.Unlock()

	addr, err := c.resolve(ctx, host)
	ttl := c.ttl
	if err != nil {
		ttl = c.errTTL
	}
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[string]addrCacheEntry)
	}
	c.entries[host] = addrCacheEntry{addr: addr, err: err, at: now, ttl: ttl}
	c.mu.Unlock()
	return addr, err
}

func newAddrCache() *addrCache {
	return &addrCache{
		entries: make(map[string]addrCacheEntry),
		ttl:     dnsCacheTTL,
		errTTL:  dnsErrorCacheTTL,
		now:     time.Now,
		resolve: func(ctx context.Context, host string) (string, error) {
			addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return "", err
			}
			for _, a := range addrs {
				if ip := netguard.ParseIP(a.String()); ip != nil && !ip.IsLoopback() {
					return a.String(), nil
				}
			}
			if len(addrs) > 0 {
				return addrs[0].String(), nil
			}
			return "", errors.New("dns: no addresses for " + host)
		},
	}
}

var sharedAddrCache = newAddrCache()

// newSafeDialerForProxyWithCache installs a caching resolver in front of the
// guarded dialer. Hostnames go through the cache first; the resulting address
// is then passed to the guarded DialContext so ControlContext still sees and
// judges the resolved IP. Literals skip the resolver entirely.
// cachedDialer resolves hostnames through addrCache, then delegates to the
// guarded net.Dialer so ControlContext still sees the resolved address.
type cachedDialer struct {
	base  *net.Dialer
	cache *addrCache
	allow *proxyAllowlist
}

func (d *cachedDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return d.base.DialContext(ctx, network, address)
	}
	if netguard.ParseIP(host) != nil {
		return d.base.DialContext(ctx, network, address)
	}
	// The operator's proxy is dialled with Go's own resolver so every address
	// family it answers is tried, including Happy Eyeballs; the single-answer
	// cache would pin one family and refuse the proxy when that family is not
	// the one listening (a "localhost" proxy on Windows answers ::1 first).
	// Only an exact name/port match skips the cache: a target hostname is
	// still resolved once and guarded.
	if d.allow.allowsName(address, host) {
		return d.base.DialContext(ctx, network, address)
	}
	resolved, err := d.cache.get(ctx, host)
	if err != nil {
		return nil, err
	}
	return d.base.DialContext(ctx, network, net.JoinHostPort(resolved, port))
}

func newSafeDialerForProxyWithCache(allow *proxyAllowlist, cache *addrCache) *cachedDialer {
	return &cachedDialer{base: newSafeDialerForProxy(allow), cache: cache, allow: allow}
}

func newSafeDialerForProxy(allow *proxyAllowlist) *net.Dialer {
	return &net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
		ControlContext: func(ctx context.Context, network, address string, c syscall.RawConn) error {
			if IsPrivateNetworkingAllowed() {
				return nil
			}
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				host = address
			}
			// The operator's own egress proxy is not the SSRF surface: the
			// request never reaches an internal target through it that the
			// request-scoped checks above have not already judged.
			if allow.allows(ctx, address, host) {
				return nil
			}
			// netguard.ParseIP strips an IPv6 zone. net.ParseIP answers nil
			// for "::1%lo", and the nil branch below is "not an address, let
			// it through" — so a zoned literal dialled a loopback or metadata
			// target this hook exists to refuse.
			ip := netguard.ParseIP(host)
			if ip != nil {
				if ip.IsLoopback() && IsLoopbackAllowed(ctx) {
					return nil
				}
				if IsPrivateIP(ip) {
					return ErrSSRFBlocked
				}
			}
			return nil
		},
	}
}

// NewDirectSafeTransport returns an *http.Transport with the SSRF-filtering
// dialer and no proxy function at all: callers that must never inherit the
// environment's proxy use it instead of NewSafeTransport.
func NewDirectSafeTransport() *http.Transport {
	t := constants.DefaultHTTPTransportConfig.NewTransport()
	t.DialContext = newSafeDialerForProxy(nil).DialContext
	return t
}

// NewSafeTransport returns an *http.Transport configured with production pool
// defaults and an active SSRF-filtering DialContext. t.Proxy is left nil so the
// stdlib applies http.ProxyFromEnvironment, and the dialer permits whatever
// endpoint that environment names.
func NewSafeTransport() *http.Transport {
	return NewSafeTransportForProxy("")
}

// NewSafeTransportForProxy returns NewSafeTransport's transport for a caller
// that installs its own proxy: the proxy is set on the transport and its
// endpoint is exempted from the private-IP guard. An empty proxyURL is the
// ambient path. A non-empty but unparseable proxyURL is rejected by the
// transport instead of falling back to the ambient proxy (or a direct dial): a
// malformed pool URL is an assigned egress that failed to parse, and silently
// answering from another route would hide the misconfiguration.
func NewSafeTransportForProxy(proxyURL string) *http.Transport {
	t := constants.DefaultHTTPTransportConfig.NewTransport()
	if proxyURL != "" {
		u, err := url.Parse(proxyURL)
		if err != nil || u.Host == "" {
			// No URL in the message: proxy URLs can carry credentials.
			t.Proxy = func(*http.Request) (*url.URL, error) {
				return nil, errors.New("malformed proxy URL")
			}
			t.DialContext = newSafeDialerForProxy(nil).DialContext
			return t
		}
		t.Proxy = http.ProxyURL(u)
		t.DialContext = newSafeDialerForProxyWithCache(newProxyAllowlist(proxyAllowlistHost(u)), sharedAddrCache).DialContext
		return t
	}
	t.Proxy = proxyFromEnvironment
	t.DialContext = newSafeDialerForProxyWithCache(ambientProxyAllowlist(), sharedAddrCache).DialContext
	return t
}
