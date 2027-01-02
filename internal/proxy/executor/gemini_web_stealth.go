// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package executor

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/bogdanfinn/tls-client/profiles"

	"github.com/yanstd888/9routerx/internal/proxy"
)

// geminiWebRotateTimeout bounds one rotation call. The endpoint answers in
// well under a second, so a longer wait means the call is not going to
// happen.
const geminiWebRotateTimeout = 20 * time.Second

// geminiWebStealthClient is the TLS/HTTP2 stack this provider dials the site
// with, instead of Go's net/http.
//
// Why not net/http: Go writes TLS ClientHello and HTTP/2 frames its own way, and
// it sorts request headers alphabetically before sending them. Chrome does
// neither. The site is a logged-in Google product with anti-bot measures in
// front of it, so the request is made to look like the browser the site expects:
// Chrome's TLS extension order and cipher suites (JA3/JA4), Chrome's HTTP/2
// pseudo-header order, and Chrome's header order.
//
// This is pure Go — no cgo, and it cross-compiles to every target the release
// pipeline builds. The earlier refusal of this dependency was wrong: it was
// justified by a constraint ("CGO-free, no new Go dependency") that does not bar
// a pure-Go TLS library, and that was asserted rather than tested.
type geminiWebStealthClient struct {
	client tls_client.HttpClient
	// origin is the site this session belongs to. The session's cookies are
	// copied from here when another host has to carry them.
	origin string
}

// geminiWebTLSProfile is the Chrome build the fingerprint is taken from. It is
// named once so the UA string and the TLS profile cannot drift apart.
var geminiWebTLSProfile = profiles.Chrome_150_PSK

// newGeminiWebStealthClient builds the client for one session.
//
// The transport handed in by the chat path already has the connection's proxy
// pool resolved into it (handlers/chat/connections_proxy.go), so the proxy is
// read back off it and given to the tls-client. Without that the operator's
// egress assignment would silently not apply to this provider — the request
// would leave from the host IP while the dashboard showed it as proxied.
func newGeminiWebStealthClient(reference *http.Client, origin, credential string, jar tls_client.CookieJar) (*geminiWebStealthClient, error) {
	proxyURL, _ := geminiWebEgress(reference)
	// The dialer carries the gateway's SSRF guard: the TLS client dials the
	// site, the content-push service, and whatever upload URL the server names,
	// so each resolved address is judged at connect time (DNS rebinding is only
	// closed there). The operator's own egress proxy is exempted, since the
	// request never dials the target through it directly.
	dialer := net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	dialer.ControlContext = proxy.NewSafeDialerForProxy(proxyURL).ControlContext
	options := []tls_client.HttpClientOption{
		// The client's own overall timeout stays disabled: this provider streams,
		// and the two clocks that matter — first byte and idle — are enforced by
		// geminiWebLineReader, which can tell a slow answer from a stalled one.
		// An overall deadline here would cut a legitimately long answer short.
		tls_client.WithTimeoutSeconds(0),
		tls_client.WithClientProfile(geminiWebTLSProfile),
		// Chrome shuffles its TLS extension order per connection; a fingerprint
		// with a fixed order is itself distinctive.
		tls_client.WithRandomTLSExtensionOrder(),
		tls_client.WithCookieJar(jar),
		tls_client.WithDialer(dialer),
		// The site answers a magic-prefixed line stream, not a redirect chain;
		// following one would hide the real response behind a login page.
		tls_client.WithNotFollowRedirects(),
	}
	if proxyURL != "" {
		options = append(options, tls_client.WithProxyUrl(proxyURL))
	}
	client, err := tls_client.NewHttpClient(tls_client.NewNoopLogger(), options...)
	if err != nil {
		return nil, fmt.Errorf("gemini-web: build TLS client: %w", err)
	}
	stack := &geminiWebStealthClient{client: client, origin: origin}
	// The credential is seeded once, here, and never again: the jar is the one
	// place a cookie's current value lives. Re-seeding on each call would put the
	// value the user pasted back over one the site has since rotated.
	stack.seedCredential(origin, credential)
	return stack, nil
}

// geminiWebProxyFrom recovers the proxy a connection was assigned.
//
// An egress that cannot be pinned is reported as "", but callers that dial must
// use geminiWebEgress and refuse the request instead: silently dialing direct
// would publish the operator's address.
func geminiWebProxyFrom(reference *http.Client) string {
	proxyURL, _ := geminiWebEgress(reference)
	return proxyURL
}

// geminiWebProxyResolver is the shape a pool transport exposes: the member it
// would dial rotates per request, so no single URL can be pinned.
type geminiWebProxyResolver interface {
	Proxy(*http.Request) (*url.URL, error)
}

// geminiWebEgress recovers the single egress a connection was assigned.
//
// ok is false when the client can only be honored per request (a rotating pool)
// or wraps one in a strict-proxy marker. The stealth client caches one TLS stack
// per session, so it cannot follow that rotation; refusing is the only truthful
// answer, and it keeps the request from falling back to the host's own IP.
func geminiWebEgress(reference *http.Client) (string, bool) {
	if reference == nil || reference.Transport == nil {
		return "", true
	}
	if proxy.ForbidsDirectReplay(reference) {
		return "", false
	}
	// The chat path wraps its transport in a fallback layer, so the egress is
	// read from what that layer dials first rather than from the wrapper.
	roundTripper := reference.Transport
	for {
		fallback, ok := roundTripper.(*proxy.FallbackTransport)
		if !ok {
			break
		}
		if fallback.Base == nil {
			return "", true
		}
		roundTripper = fallback.Base
	}
	if _, pooled := roundTripper.(geminiWebProxyResolver); pooled {
		return "", false
	}
	transport, ok := roundTripper.(*http.Transport)
	if !ok {
		return "", false
	}
	if transport.Proxy == nil {
		return "", true
	}
	// The proxy function is asked for a URL to a fixed placeholder target. It
	// resolves per scheme and host, and a single proxy's answer does not vary by
	// the upstream it is relaying to.
	target, err := url.Parse(geminiWebOrigin)
	if err != nil {
		return "", false
	}
	proxyURL, err := transport.Proxy(&http.Request{URL: target})
	if err != nil {
		return "", false
	}
	if proxyURL == nil {
		return "", true
	}
	return proxyURL.String(), true
}

// do issues one request through the stealth stack.
//
// The credential is seeded into the jar rather than written as a Cookie header,
// and the header is stripped before the call. Both halves are needed: fhttp
// inserts jar cookies with AddCookie, so a hand-written header is not replaced
// but appended to — one name, two values, the stale one first. The site rotates
// __Secure-1PSIDTS and treats a stale value as a cancelled session, so the
// appended duplicate is what turns a signed-in session into an anonymous one
// without any error to show for it.
//
// Seeding on every call keeps the jar's non-rotated entries in step with the
// configured credential, and lets the rotated ones — which only the jar has —
// survive.
func (s *geminiWebStealthClient) do(ctx *fhttp.Request) (*fhttp.Response, error) {
	// The Cookie header is left empty on purpose: the jar writes the cookie, and
	// it holds whatever the site last issued. A header written here would be
	// appended to rather than replaced, sending the name twice.
	ctx.Header.Del("cookie")
	return s.client.Do(ctx)
}

// seedCredential puts the configured credential into the jar for one host.
func (s *geminiWebStealthClient) seedCredential(origin, credential string) {
	if strings.TrimSpace(origin) == "" || strings.TrimSpace(credential) == "" {
		return
	}
	u, err := url.Parse(origin)
	if err != nil {
		return
	}
	// The jar is shared by every egress session for this credential, and the
	// site rotates __Secure-1PSIDTS in it. Only names the jar is missing are
	// seeded: writing the configured value back would undo a rotation.
	present := make(map[string]bool)
	for _, cookie := range s.client.GetCookies(u) {
		present[cookie.Name] = true
	}
	cookies := make([]*fhttp.Cookie, 0, 8)
	for _, part := range strings.Split(credential, ";") {
		name, value, found := strings.Cut(strings.TrimSpace(part), "=")
		if !found || strings.TrimSpace(name) == "" || present[strings.TrimSpace(name)] {
			continue
		}
		cookies = append(cookies, &fhttp.Cookie{
			Name:  strings.TrimSpace(name),
			Value: strings.TrimSpace(value),
			Path:  "/",
		})
	}
	if len(cookies) > 0 {
		s.client.SetCookies(u, cookies)
	}
}

// geminiWebJars are the cookie jars shared by every egress session of one
// credential and origin. The TLS stacks must differ per egress; the cookies
// must not, or a rotation seen by one session is lost to the next.
//
// Callers hold geminiWebSessionMu. A jar with no session referencing it is
// stale (all its sessions were evicted, or a test reset the map) and is
// replaced on the next acquire.
var geminiWebJars = map[string]tls_client.CookieJar{}

func geminiWebJarFor(key string) tls_client.CookieJar {
	for _, session := range geminiWebSessions {
		if session != nil && session.jarKey == key {
			if jar := geminiWebJars[key]; jar != nil {
				return jar
			}
		}
	}
	delete(geminiWebJars, key)
	jar := tls_client.NewCookieJar()
	geminiWebJars[key] = jar
	return jar
}

func geminiWebReleaseJar(key string) {
	if key == "" {
		return
	}
	for _, session := range geminiWebSessions {
		if session != nil && session.jarKey == key {
			return
		}
	}
	delete(geminiWebJars, key)
}

// geminiWebSessionCookieNames are the Google session cookies the site's own
// client carries to the content-push service.
//
// The reference bridge sends the whole header it holds
// (azrinaldi/gemini-stealth-bridge internal/cookies/jar.go, EssentialNames),
// and this is that list. A cookie outside it is not a session cookie, and
// handing one to a second host is handing away something the user did not
// mean to share.
var geminiWebSessionCookieNames = map[string]bool{
	"SID": true, "HSID": true, "SSID": true, "APISID": true, "SAPISID": true,
	"__Secure-1PSID": true, "__Secure-1PAPISID": true,
	"__Secure-3PSID": true, "__Secure-3PAPISID": true,
	"__Secure-1PSIDTS": true, "__Secure-3PSIDTS": true,
	"SIDCC": true, "__Secure-1PSIDCC": true, "__Secure-3PSIDCC": true,
	"NID": true, "AEC": true,
}

// geminiWebSessionCarryingCookies are the cookies a renewal has to move for
// the session to have been renewed.
//
// The session is carried by the session id and its timestamp: a header
// without them is answered as an anonymous visitor's. The other cookies the
// site issues — `NID` above all — are refreshed on every answer, including a
// refusal, so they say nothing about whether a renewal happened.
var geminiWebSessionCarryingCookies = map[string]bool{
	"__Secure-1PSID":   true,
	"__Secure-1PSIDTS": true,
	"__Secure-3PSID":   true,
	"__Secure-3PSIDTS": true,
}

// geminiWebCredentialHosts are the hosts the session's cookies may be copied
// to, as a suffix match. The upload target is named by the server, so the
// public http(s) check alone is not enough: any public host would pass it and
// receive Google's session cookies. Google's own composer only ever carries
// them to its upload service, so the copy stays inside Google.
var geminiWebCredentialHosts = []string{"google.com", "googleapis.com"}

// geminiWebCredentialTargetAllowed reports whether the session's cookies may
// be copied to target: https, and a host under geminiWebCredentialHosts.
//
// Plain http is refused even for an allowed host: the cookies would travel in
// cleartext, and no Google endpoint the site names is http.
func geminiWebCredentialTargetAllowed(target *url.URL) bool {
	if target == nil || target.Scheme != "https" {
		return false
	}
	host := strings.ToLower(target.Hostname())
	for _, allowed := range geminiWebCredentialHosts {
		if host == allowed || strings.HasSuffix(host, "."+allowed) {
			return true
		}
	}
	return false
}

// shareCredentialTo copies the session's cookies to another host.
//
// The content-push service the image is uploaded to is a different host from
// the site, and Google's own composer carries the session cookie across to
// it. A jar is per-host, so the site's cookies are not there to be sent: an
// upload made without them belongs to no session, and a signed-in account
// whose upload is anonymous gets an attachment the model cannot resolve.
//
// The values are read back out of the jar rather than from the configured
// credential, so a cookie the site has since rotated is the one that travels.
func (s *geminiWebStealthClient) shareCredentialTo(target string) {
	if s.origin == "" || strings.TrimSpace(target) == "" {
		return
	}
	source, err := url.Parse(s.origin)
	if err != nil {
		return
	}
	destination, err := url.Parse(target)
	if err != nil {
		return
	}
	if source.Host == destination.Host {
		return
	}
	// The target is named by the server: the session's cookies go only to a
	// Google host over https, and only once the SSRF check has passed too. A
	// refusal here is silent on purpose (the caller has no error path); the
	// dial itself is guarded as well.
	if !geminiWebCredentialTargetAllowed(destination) {
		return
	}
	if geminiWebAssertServerURLAllowed(target) != nil {
		return
	}
	shared := make([]*fhttp.Cookie, 0, 8)
	for _, cookie := range s.client.GetCookies(source) {
		if geminiWebSessionCookieNames[cookie.Name] {
			shared = append(shared, cookie)
		}
	}
	if len(shared) == 0 {
		return
	}
	s.client.SetCookies(destination, shared)
}

// postRotate issues the renewal request the site's own page makes.
//
// The endpoints are on accounts.google.com, so the request carries that
// origin and refers to that page rather than to the site's — a request that
// named gemini.google.com as its origin while posting to accounts.google.com
// is not a request the site made.
func (s *geminiWebStealthClient) postRotate(ctx context.Context, target, body string) (int, []*fhttp.Cookie, error) {
	requestCtx, cancel := context.WithTimeout(ctx, geminiWebRotateTimeout)
	defer cancel()
	request, err := fhttp.NewRequestWithContext(requestCtx, http.MethodPost, target, strings.NewReader(body))
	if err != nil {
		return 0, nil, fmt.Errorf("gemini-web: build rotation request: %w", err)
	}
	values := map[string]string{
		"content-type":   "application/json",
		"origin":         geminiWebRotateOrigin,
		"referer":        geminiWebRotateOrigin + "/",
		"sec-fetch-site": "same-origin",
		"user-agent":     geminiWebUserAgent,
	}
	geminiWebSetOrdered(request.Header, geminiWebCORSOrder, values)
	request.Header[fhttp.PHeaderOrderKey] = geminiWebPseudoHeaderOrder
	response, err := s.do(request)
	if err != nil {
		return 0, nil, fmt.Errorf("gemini-web: rotation request: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	return response.StatusCode, response.Cookies(), nil
}

// getRotatePage reads the page the browser's rotation iframe loads.
//
// Its body carries the rotation id the renew request has to quote, and the
// interval the site wants between renewals.
func (s *geminiWebStealthClient) getRotatePage(ctx context.Context) (int, []*fhttp.Cookie, string, error) {
	requestCtx, cancel := context.WithTimeout(ctx, geminiWebRotateTimeout)
	defer cancel()
	request, err := fhttp.NewRequestWithContext(requestCtx, http.MethodGet, geminiWebRotatePageURL, nil)
	if err != nil {
		return 0, nil, "", fmt.Errorf("gemini-web: build rotation page request: %w", err)
	}
	values := map[string]string{
		"user-agent":     geminiWebUserAgent,
		"accept":         "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8",
		"sec-fetch-site": "same-site",
		"sec-fetch-mode": "navigate",
		"sec-fetch-dest": "iframe",
		"referer":        geminiWebOrigin + "/",
	}
	geminiWebSetOrdered(request.Header, geminiWebNavigationOrder, values)
	request.Header[fhttp.PHeaderOrderKey] = geminiWebPseudoHeaderOrder
	response, err := s.do(request)
	if err != nil {
		return 0, nil, "", fmt.Errorf("gemini-web: rotation page: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return response.StatusCode, nil, "", fmt.Errorf("gemini-web: read rotation page: %w", err)
	}
	return response.StatusCode, response.Cookies(), string(body), nil
}

// closeIdleConnections drops pooled connections whose TLS session may have been
// retired upstream.
func (s *geminiWebStealthClient) closeIdleConnections() {
	s.client.CloseIdleConnections()
}
