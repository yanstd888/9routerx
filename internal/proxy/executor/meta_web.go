// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and
// modifications by the maintainers — https://t.me/aiclub_id
//
// Meta AI (meta.ai) web-session token module for the meta-web provider.
// HTTP-only half of the upstream muse-spark-web executor (OmniRoute v3.8.55
// @ cc595e50, MIT — attribution required per LICENSE).
//
// Chat with Meta AI is three steps in the reference: (1) a GraphQL warmup that
// initialises a conversation, (2) a GraphQL mode-switch, (3) a WebSocket
// protobuf lane that carries the actual prompt and streams the reply. Steps 1
// and 2 are plain HTTP and live here; step 3 is E3 (a separate PR).
//
// This module covers the HTTP credential surface only:
//   - normalising the pasted meta.ai cookie header (bare ecto_1_sess value or a
//     full DevTools cookie line, optionally carrying the WS `ecto1:...` token),
//   - refreshing ecto_1_sess via the Heisenberg GraphQL check (no JS challenge
//     on that endpoint — plain fetch works, unlike the main page which serves a
//     challenge to non-browser clients),
//   - extracting the WS authorization token from the cookie line if the operator
//     pasted it inline (`ecto1:ABCD...`), which is what E3's WS lane will need.
//
// The browser-pool token fetcher (headless Chromium page-load to harvest a
// fresh accessToken from the rendered DOM) is NOT here — that needs a browser
// runtime and belongs with the WS chat executor in E3.
package executor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	// metaAIGraphqlAPI is the GraphQL endpoint every Meta AI web call goes
	// through, including the Heisenberg cookie refresh.
	metaAIGraphqlAPI = "https://www.meta.ai/api/graphql"
	// metaAIDefaultCookie is the cookie Meta rebranded from abra_sess to
	// ecto_1_sess. A bare cookie value with no `name=` prefix is interpreted
	// as this cookie's value.
	metaAIDefaultCookie = "ecto_1_sess"
	// metaAIHeisenbergDocID is the persisted-query id for the Heisenberg
	// check — a no-op GraphQL mutation that returns a fresh Set-Cookie for
	// ecto_1_sess. It is how the browser keeps the session alive without a
	// reload.
	metaAIHeisenbergDocID = "954e9b193487fa4af750af87906e4313"
	// metaAIUserAgent matches the browser profile the reference executor
	// sends. Meta's anti-bot fingerprints UA mismatches between the page
	// load and the WS upgrade.
	metaAIUserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36"
	// metaAITokenTTL bounds the cached Heisenberg-refreshed cookie. Meta
	// sessions idle out on a similar window; refreshing at the 10-minute
	// mark avoids using one right at expiry.
	metaAITokenTTL = 10 * time.Minute
	// metaAITokenHTTPTimeout bounds one Heisenberg call. A hung refresh
	// must not block the chat that depends on it.
	metaAITokenHTTPTimeout = 15 * time.Second
)

// metaAiECTO1TokenRE matches the WebSocket authorization token the operator
// pasted inline. The reference executor reads it either from a separate
// providerSpecificData field or from the cookie line itself.
var metaAiECTO1TokenRE = regexp.MustCompile(`ecto1:[A-Za-z0-9_\-]+`)

// metaAiSessSetCookieRE pulls the fresh ecto_1_sess value out of a Set-Cookie
// response header.
var metaAiSessSetCookieRE = regexp.MustCompile(`ecto_1_sess=([^;]+)`)

// metaAITokenCacheEntry is one cached Heisenberg-refreshed cookie.
type metaAITokenCacheEntry struct {
	cookieHeader string
	expiresAt    time.Time
}

// metaAITokenCache caches Heisenberg-refreshed cookies keyed by the input
// cookie header's sha256 prefix. Different Meta AI connections (different
// accounts) get different keys and never collide.
var (
	metaAITokenCacheMu sync.Mutex
	metaAITokenCache   = map[string]metaAITokenCacheEntry{}
)

// normalizeMetaAiCookieHeader returns a Cookie header value for the given
// operator input. A bare value (no `=`) is prefixed with `ecto_1_sess=`;
// anything that already looks like a cookie line passes through untouched.
// This matches upstream's normalizeSessionCookieHeader contract: the constant
// only fills in the name when the operator pasted a raw token.
func normalizeMetaAiCookieHeader(input string) string {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return ""
	}
	if strings.Contains(trimmed, "=") {
		return trimmed
	}
	return metaAIDefaultCookie + "=" + trimmed
}

// extractMetaAiWSAuthorization pulls the WebSocket `ecto1:...` token out of a
// cookie line the operator pasted inline. Returns "" when none is present —
// the WS chat executor in E3 will need to fall back to a fresh browser token
// fetch in that case.
func extractMetaAiWSAuthorization(cookieHeader string) string {
	match := metaAiECTO1TokenRE.FindString(cookieHeader)
	return strings.TrimSpace(match)
}

// metaAITokenCacheKey derives a stable short cache key from a cookie header.
// The full header is not stored as the key (it leaks into every map
// iteration dump); a 16-hex-char sha256 prefix is enough to separate
// accounts without retaining the secret.
func metaAITokenCacheKey(cookieHeader string) string {
	sum := sha256.Sum256([]byte(cookieHeader))
	return hex.EncodeToString(sum[:])[:16]
}

// lookupCachedMetaAiCookie returns the cached refreshed cookie for key, or
// "" when the entry is missing or expired.
func lookupCachedMetaAiCookie(key string) string {
	metaAITokenCacheMu.Lock()
	defer metaAITokenCacheMu.Unlock()
	entry, ok := metaAITokenCache[key]
	if !ok || time.Now().After(entry.expiresAt) {
		return ""
	}
	return entry.cookieHeader
}

// rememberMetaAiCookie stores a refreshed cookie under key with the module's
// TTL.
func rememberMetaAiCookie(key, cookieHeader string) {
	metaAITokenCacheMu.Lock()
	defer metaAITokenCacheMu.Unlock()
	metaAITokenCache[key] = metaAITokenCacheEntry{
		cookieHeader: cookieHeader,
		expiresAt:    time.Now().Add(metaAITokenTTL),
	}
}

// resetMetaAiTokenCacheForTest drops every cached entry. Test-only.
func resetMetaAiTokenCacheForTest() {
	metaAITokenCacheMu.Lock()
	defer metaAITokenCacheMu.Unlock()
	metaAITokenCache = map[string]metaAITokenCacheEntry{}
}

// metaAiHeisenbergRefresh performs the Heisenberg GraphQL check for the given
// cookie header and returns a possibly-updated Cookie header. The GraphQL
// endpoint answers with a Set-Cookie that carries a fresh ecto_1_sess value;
// when present, the input cookie's ecto_1_sess segment is replaced in place
// and the rest of the cookie line (including any `ecto1:` WS token the
// operator pasted) rides along unchanged.
//
// The refresh is best-effort: a network error, a non-200, or a body without a
// usable Set-Cookie returns the input header unchanged rather than failing —
// the WS chat in E3 decides whether a stale cookie is fatal.
func metaAiHeisenbergRefresh(ctx context.Context, client *http.Client, cookieHeader string) string {
	if cookieHeader == "" || client == nil {
		return cookieHeader
	}

	body := `{"doc_id":"` + metaAIHeisenbergDocID + `","variables":{}}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, metaAIGraphqlAPI, strings.NewReader(body))
	if err != nil {
		return cookieHeader
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cookie", cookieHeader)
	req.Header.Set("User-Agent", metaAIUserAgent)
	req.Header.Set("Origin", "https://meta.ai")

	resp, err := client.Do(req)
	if err != nil {
		return cookieHeader
	}
	defer func() { _ = resp.Body.Close() }()
	// Drain whatever body came back so the connection can be reused.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))

	setCookie := strings.Join(resp.Header.Values("Set-Cookie"), "; ")
	match := metaAiSessSetCookieRE.FindStringSubmatch(setCookie)
	if len(match) < 2 || match[1] == "" {
		return cookieHeader
	}
	fresh := metaAiSessSetCookieValueRE.ReplaceAllString(cookieHeader, "ecto_1_sess="+match[1])
	if fresh == cookieHeader {
		// The input had no ecto_1_sess= segment (bare-value normalization
		// case); append the fresh one.
		if strings.Contains(cookieHeader, "=") {
			return cookieHeader + "; ecto_1_sess=" + match[1]
		}
		return "ecto_1_sess=" + match[1]
	}
	return fresh
}

// metaAiSessSetCookieValueRE matches an existing ecto_1_sess= segment inside a
// Cookie header so it can be replaced in place by the refreshed value.
var metaAiSessSetCookieValueRE = regexp.MustCompile(`ecto_1_sess=[^;]+`)

// FetchMetaAiFreshCookie returns a possibly-refreshed Cookie header for the
// given operator-pasted input. It first normalises the input, then consults
// the process-local cache, and falls back to a Heisenberg GraphQL refresh on
// a miss. The returned cookie is what every downstream Meta AI HTTP call (the
// warmup, mode-switch, and E3's WS upgrade) must carry.
//
// The client parameter lets callers inject a custom *http.Client (the proxy
// pool honours it); a nil client falls back to a short-timeout default so the
// refresh cannot hang the chat that depends on it.
func FetchMetaAiFreshCookie(ctx context.Context, client *http.Client, rawCookieInput string) string {
	normalized := normalizeMetaAiCookieHeader(rawCookieInput)
	if normalized == "" {
		return ""
	}
	key := metaAITokenCacheKey(normalized)
	if cached := lookupCachedMetaAiCookie(key); cached != "" {
		return cached
	}

	if client == nil {
		client = &http.Client{Timeout: metaAITokenHTTPTimeout}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	refreshed := metaAiHeisenbergRefresh(ctx, client, normalized)
	if refreshed != normalized {
		// Only cache a refresh that actually changed the cookie. Caching a
		// failed refresh would pin the stale cookie for the whole TTL and
		// suppress every retry after one transient error.
		rememberMetaAiCookie(key, refreshed)
	}
	return refreshed
}
