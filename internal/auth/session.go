// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
// Package auth implements the dashboard login session: an HS256 JWT stored in
// an httpOnly `auth_token` cookie. Mirrors upstream src/lib/auth/dashboardSession.js
// so the Go dashboard can enforce login the way the Next dashboard does.
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"math"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	json "encoding/json/v2"

	"github.com/yanstd888/9routerx/internal/config"
	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/envcompat"
)

const (
	// CookieName is the dashboard session cookie name (upstream parity).
	CookieName = "auth_token"
	// TokenTTL is the session lifetime (upstream SESSION_MAX_AGE_SEC = 24h).
	TokenTTL = 24 * time.Hour
	// CLITokenHeader lets local CLI clients bypass the login gate, mirroring
	// upstream's x-9r-cli-token bypass in dashboardGuard.
	CLITokenHeader = "x-9r-cli-token"
)

// Secret returns the HS256 signing secret: JWT_SECRET if set, otherwise the
// persisted DATA_DIR/jwt-secret generated at config load.
func Secret() string {
	return config.LoadConfig().JWTSecret
}

// sessionRevocationFloor is the unix second at-or-before which no session
// token may claim it was issued. The dashboard session is a stateless JWT, so
// logout only cleared the cookie and a token that leaked stayed valid for its
// full 24h TTL (audit B-06). The floor is the stateless equivalent of a server
// side session table: every token signed before the floor's second stops
// verifying, and logout stamps it. RevokeSessionsAt writes it, SeedRevokedBefore
// restores it at boot from the persisted settings value, and SignWith clamps a
// fresh token's iat above the floor so the legitimate re-login that follows a
// logout is not refused by its own revocation.
var sessionRevocationFloor atomic.Int64

// RevokeSessionsAt invalidates every session issued at or before now's second.
// A token issued in that same second (iat == now) is also invalidated: the
// floor is stored as now+1 and verification rejects iat < floor.
func RevokeSessionsAt(now time.Time) int64 {
	floor := now.Unix() + 1
	sessionRevocationFloor.Store(floor)
	return floor
}

// SeedRevokedBefore restores the revocation floor persisted in settings at
// boot. A zero value is the "no revocation active" state an install that never
// logged out gets, so storing it unconditionally keeps the floor exactly what
// the settings row says.
func SeedRevokedBefore(unix int64) {
	sessionRevocationFloor.Store(unix)
}

// RevokedBefore reports the current floor (0 when no revocation is active).
func RevokedBefore() int64 {
	return sessionRevocationFloor.Load()
}

// sessionIssuedAfterFloor reports whether a token's iat claim survives the
// current revocation floor. A token without an iat cannot prove it was signed
// after a revocation, so an active floor rejects it.
func sessionIssuedAfterFloor(iat int64) bool {
	floor := sessionRevocationFloor.Load()
	if floor <= 0 {
		return true
	}
	return iat >= floor
}

// RequireLogin mirrors upstream's `settings.requireLogin !== false`: login is
// required unless the operator explicitly disabled it, and an unset value (or
// an unreadable settings row) means login is on.
func RequireLogin(repo *db.Repo) bool {
	raw, err := repo.GetSettingsRaw()
	if err != nil || raw == nil {
		return true
	}
	v, ok := raw["requireLogin"]
	if !ok {
		return true
	}
	b, ok := v.(bool)
	if !ok {
		return true
	}
	return b
}

// SessionClaims is the JWT payload. Upstream issues {authenticated:true} with a
// 24h expiry (plus oidc/saml identity claims on SSO logins); iat/exp are added
// here so a token can be validated statelessly.
type SessionClaims struct {
	Authenticated bool   `json:"authenticated"`
	Oidc          bool   `json:"oidc,omitempty"`
	OidcName      string `json:"oidcName,omitempty"`
	OidcEmail     string `json:"oidcEmail,omitempty"`
	Saml          bool   `json:"saml,omitempty"`
	SamlName      string `json:"samlName,omitempty"`
	SamlEmail     string `json:"samlEmail,omitempty"`
	Iat           int64  `json:"iat"`
	Exp           int64  `json:"exp"`
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// Sign creates a signed HS256 JWT carrying the `authenticated` claim.
func Sign(secret string, now time.Time) (string, error) {
	return SignWith(secret, now, SessionClaims{Authenticated: true})
}

// SignWith creates a signed HS256 JWT with extra claims (SSO login flows).
// The iat claim is clamped above the session revocation floor (see
// RevokeSessionsAt): the re-login that follows the logout that wrote the floor
// must not be refused by its own revocation.
func SignWith(secret string, now time.Time, extra SessionClaims) (string, error) {
	if secret == "" {
		return "", errors.New("no jwt secret available")
	}
	iat := now.Unix()
	if floor := sessionRevocationFloor.Load(); iat < floor {
		iat = floor
	}
	claims := SessionClaims{
		Authenticated: true,
		Oidc:          extra.Oidc,
		OidcName:      extra.OidcName,
		OidcEmail:     extra.OidcEmail,
		Saml:          extra.Saml,
		SamlName:      extra.SamlName,
		SamlEmail:     extra.SamlEmail,
		Iat:           iat,
		Exp:           now.Add(TokenTTL).Unix(),
	}
	return signClaims(secret, claims)
}

// signClaims signs an exact set of claims. Split out of SignWith so tests can
// pin the exp claim directly (SignWith always stamps now+TokenTTL).
func signClaims(secret string, claims SessionClaims) (string, error) {
	if secret == "" {
		return "", errors.New("no jwt secret available")
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	signingInput := b64([]byte(`{"alg":"HS256","typ":"JWT"}`)) + "." + b64(payload)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signingInput))
	return signingInput + "." + b64(mac.Sum(nil)), nil
}

// Verify checks a session token's signature, authenticated claim and expiry.
func Verify(token, secret string) bool {
	if token == "" || secret == "" {
		return false
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false
	}
	signingInput := parts[0] + "." + parts[1]
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signingInput))
	got, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || subtle.ConstantTimeCompare(mac.Sum(nil), got) != 1 {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	var claims SessionClaims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return false
	}
	if !claims.Authenticated {
		return false
	}
	// Fail closed on a missing or zero exp: a token that never expires is
	// exactly the property an attacker wants, so treat "no expiry" as expired
	// rather than letting it through (F-J3).
	if claims.Exp <= 0 || time.Now().Unix() > claims.Exp {
		return false
	}
	// A logout revocation floor invalidates every token signed before it
	// (audit B-06: the stateless session had no server-side revocation).
	if !sessionIssuedAfterFloor(claims.Iat) {
		return false
	}
	return true
}

// SessionValid reports whether the request carries a valid session cookie.
func SessionValid(r *http.Request) bool {
	c, err := r.Cookie(CookieName)
	if err != nil || c.Value == "" {
		return false
	}
	return Verify(c.Value, Secret())
}

// SessionClaimSet decodes the verified session payload, or nil when the
// request carries no valid auth_token cookie. The fields are the upstream SSO
// session payload (oidc/saml identity on SSO logins).
func SessionClaimSet(r *http.Request) *SessionClaims {
	c, err := r.Cookie(CookieName)
	if err != nil || c.Value == "" {
		return nil
	}
	return decodeClaims(c.Value, Secret())
}

// decodeClaims verifies the signature/expiry and returns the payload.
func decodeClaims(token, secret string) *SessionClaims {
	if token == "" || secret == "" {
		return nil
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil
	}
	signingInput := parts[0] + "." + parts[1]
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signingInput))
	got, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || subtle.ConstantTimeCompare(mac.Sum(nil), got) != 1 {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil
	}
	var claims SessionClaims
	if err := json.Unmarshal(raw, &claims); err != nil || !claims.Authenticated {
		return nil
	}
	// Fail closed on a missing or zero exp, exactly as Verify does: a token
	// that never expires is what an attacker wants, so "no expiry" is expired.
	if claims.Exp <= 0 || time.Now().Unix() > claims.Exp {
		return nil
	}
	// Same revocation floor Verify enforces; SessionClaimSet must not hand out
	// identity claims for a token the session gate would refuse.
	if !sessionIssuedAfterFloor(claims.Iat) {
		return nil
	}
	return &claims
}

// secureCookie mirrors upstream shouldUseSecureCookie: secure when forced by
// env, or when the request reached us over HTTPS via a reverse proxy.
func secureCookie(r *http.Request) bool {
	// L-02: a direct TLS connection marks the cookie Secure on its own.
	if r.TLS != nil {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("AUTH_COOKIE_SECURE")), "true") {
		return true
	}
	// A client-supplied header only counts when it came from a trusted proxy
	// (a loopback reverse proxy / tunnel, or TRUSTED_PROXIES / TRUST_PROXY=true):
	// otherwise anyone hitting the HTTP port directly could flip the flag and
	// lock the operator out of their own login.
	if !strings.EqualFold(r.Header.Get("x-forwarded-proto"), "https") {
		return false
	}
	return peerIsTrustedProxy(r)
}

// peerIsTrustedProxy reports whether the socket peer is loopback or inside the
// TRUSTED_PROXIES / TRUST_PROXY trusted set (the same sets ResolveClientIP
// uses for X-Forwarded-For).
func peerIsTrustedProxy(r *http.Request) bool {
	host := r.RemoteAddr
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		host = h
	}
	addr, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	if addr.IsLoopback() {
		return true
	}
	var trusted []netip.Prefix
	if raw := strings.TrimSpace(os.Getenv("TRUSTED_PROXIES")); raw != "" {
		trusted = ParseCIDRList(raw)
	} else if strings.EqualFold(strings.TrimSpace(os.Getenv("TRUST_PROXY")), "true") {
		trusted = DefaultTrustedProxies()
	}
	return IsIPInPrefixes(addr, trusted)
}

// ForwardedHeader returns the last hop of an X-Forwarded-* header, or "" when
// the peer is not a trusted proxy. Proxies append to these headers, so the
// first entry is client-controlled; the last one is the value the trusted
// proxy wrote. Ignoring the header from an untrusted peer keeps a direct
// client from spoofing the scheme or host used in redirects.
func ForwardedHeader(r *http.Request, name string) string {
	if r == nil || !peerIsTrustedProxy(r) {
		return ""
	}
	fields := r.Header.Values(name)
	for fi := len(fields) - 1; fi >= 0; fi-- {
		parts := strings.Split(fields[fi], ",")
		for i := len(parts) - 1; i >= 0; i-- {
			if v := strings.TrimSpace(parts[i]); v != "" {
				return v
			}
		}
	}
	return ""
}

// SetCookie writes the session cookie (httpOnly, SameSite=Lax, 24h max-age).
func SetCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   secureCookie(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(TokenTTL.Seconds()),
	})
}

// ClearCookie expires the session cookie (logout). It carries the same Secure
// attribute as SetCookie for the same request, so browsers that scope a Secure
// cookie separately actually drop the one that was set (L-02).
func ClearCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   secureCookie(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// Login lockout mirrors upstream src/lib/auth/loginLimiter.js: 5 failures
// inside a 1h window locks one client bucket for 30s, then 2m, 10m, 30m.
// Buckets reset on success (or process restart) and on 1h of silence.
const (
	maxLoginFailsBeforeLock = 5
	loginFailWindow         = time.Hour
)

var loginLockSteps = []time.Duration{
	30 * time.Second,
	2 * time.Minute,
	10 * time.Minute,
	30 * time.Minute,
}

type loginAttempt struct {
	fails     int
	lockUntil time.Time
	lockLevel int
	lastFail  time.Time
}

var (
	loginMu       sync.Mutex
	loginAttempts = map[string]*loginAttempt{}
)

// LoginLocked reports whether the client bucket is currently locked and how
// many whole seconds remain. Unknown state reads as unlocked.
func LoginLocked(ip string) (bool, int) {
	loginMu.Lock()
	defer loginMu.Unlock()
	e := loginEntryLocked(ip)
	if e == nil || e.lockUntil.IsZero() {
		return false, 0
	}
	remaining := time.Until(e.lockUntil)
	if remaining <= 0 {
		return false, 0
	}
	return true, int(math.Ceil(remaining.Seconds()))
}

// maxLoginBuckets caps scanner-driven growth: one-off probes from thousands
// of unique IPs must not grow the map forever (pruning is otherwise only
// opportunistic per-IP on repeat visits).
const maxLoginBuckets = 5000

// RecordLoginFail bumps the failure bucket, locking it once the threshold is
// hit, and returns attempts left before the next lockout.
func RecordLoginFail(ip string) int {
	loginMu.Lock()
	defer loginMu.Unlock()
	e := loginEntryForWriteLocked(ip)
	e.fails++
	e.lastFail = time.Now()
	if e.fails >= maxLoginFailsBeforeLock {
		step := loginLockSteps[min(e.lockLevel, len(loginLockSteps)-1)]
		e.lockUntil = time.Now().Add(step)
		e.lockLevel++
		e.fails = 0
	}
	return max(maxLoginFailsBeforeLock-e.fails, 0)
}

// ReserveLoginAttempt atomically checks the lockout and counts one attempt
// against the bucket BEFORE the password is verified. Checking and recording
// after bcrypt left a window: a parallel burst all passed the check before the
// first failure landed, so N guesses ran where the limiter intends five. The
// request that reaches the threshold still verifies (it returns false), which
// keeps the sequential behavior where the fifth failure is the one answered
// with 429.
func ReserveLoginAttempt(ip string) (locked bool, retryAfter int) {
	locked, retryAfter, _ = ReserveLoginAttemptCancelable(ip)
	return locked, retryAfter
}

// ReserveLoginAttemptCancelable is ReserveLoginAttempt plus a cancel func for
// callers that hit an infrastructure error after reserving but before the
// credential was judged. Cancelling undoes exactly this reservation, so a 503
// does not consume one of the client's five attempts or install a lock.
func ReserveLoginAttemptCancelable(ip string) (locked bool, retryAfter int, cancel func()) {
	loginMu.Lock()
	defer loginMu.Unlock()
	e := loginEntryLocked(ip)
	if e != nil && !e.lockUntil.IsZero() {
		if remaining := time.Until(e.lockUntil); remaining > 0 {
			return true, int(math.Ceil(remaining.Seconds())), func() {}
		}
	}
	e = loginEntryForWriteLocked(ip)
	prev := *e
	now := time.Now()
	e.fails++
	e.lastFail = now
	installedLock := false
	var lockUntil time.Time
	if e.fails >= maxLoginFailsBeforeLock {
		step := loginLockSteps[min(e.lockLevel, len(loginLockSteps)-1)]
		e.lockUntil = now.Add(step)
		e.lockLevel++
		e.fails = 0
		installedLock = true
		lockUntil = e.lockUntil
	}
	var once sync.Once
	cancel = func() {
		once.Do(func() {
			loginMu.Lock()
			defer loginMu.Unlock()
			current, ok := loginAttempts[ip]
			if !ok {
				return
			}
			if installedLock {
				if current.lockUntil.Equal(lockUntil) && current.fails == 0 &&
					current.lockLevel == prev.lockLevel+1 {
					*current = prev
				}
				return
			}
			// Undo this reservation even when a later request has since updated
			// the bucket: the count is a sum of reservations, so removing ours
			// never erases theirs.
			if current.fails > 0 {
				current.fails--
				if current.lastFail.Equal(now) {
					current.lastFail = prev.lastFail
				}
			}
		})
	}
	return false, 0, cancel
}

// LoginAttemptsLeft reports the attempts left before the next lockout without
// changing the bucket.
func LoginAttemptsLeft(ip string) int {
	loginMu.Lock()
	defer loginMu.Unlock()
	e := loginEntryLocked(ip)
	if e == nil {
		return maxLoginFailsBeforeLock
	}
	return max(maxLoginFailsBeforeLock-e.fails, 0)
}

// RecordLoginSuccess clears the client bucket after a good login.
func RecordLoginSuccess(ip string) {
	loginMu.Lock()
	defer loginMu.Unlock()
	delete(loginAttempts, ip)
}

// ResetLoginLimiter drops every login bucket. Tests only.
func ResetLoginLimiter() {
	loginMu.Lock()
	defer loginMu.Unlock()
	loginAttempts = map[string]*loginAttempt{}
}

// sweepLoginBucketsLocked drops every bucket silent for a full window.
// Caller must hold loginMu.
func sweepLoginBucketsLocked() {
	now := time.Now()
	for ip, e := range loginAttempts {
		if !e.lastFail.IsZero() && now.Sub(e.lastFail) > loginFailWindow &&
			(now.After(e.lockUntil) || e.lockUntil.IsZero()) {
			delete(loginAttempts, ip)
		}
	}
}

// evictOldestLoginBucketLocked drops the stalest bucket to stay under cap.
// Caller must hold loginMu.
func evictOldestLoginBucketLocked() {
	var oldestIP string
	var oldest time.Time
	first := true
	for ip, e := range loginAttempts {
		if first || e.lastFail.Before(oldest) {
			oldestIP, oldest, first = ip, e.lastFail, false
		}
	}
	if !first {
		delete(loginAttempts, oldestIP)
	}
}

// loginEntryLocked returns the live bucket, pruning entries silent for a full
// window while unlocked (upstream FAIL_WINDOW_MS auto-reset).
func loginEntryLocked(ip string) *loginAttempt {
	e, ok := loginAttempts[ip]
	if !ok {
		return nil
	}
	if !e.lastFail.IsZero() &&
		time.Since(e.lastFail) > loginFailWindow &&
		(time.Now().After(e.lockUntil) || e.lockUntil.IsZero()) {
		delete(loginAttempts, ip)
		return nil
	}
	return e
}

// loginEntryForWriteLocked returns the bucket to record against, creating it
// within the cap. Caller must hold loginMu.
func loginEntryForWriteLocked(ip string) *loginAttempt {
	if e := loginEntryLocked(ip); e != nil {
		return e
	}
	if len(loginAttempts) >= maxLoginBuckets {
		// Evict buckets silent for a full window; if still full (active
		// distributed scan), drop the oldest lastFail to stay bounded.
		sweepLoginBucketsLocked()
		if len(loginAttempts) >= maxLoginBuckets {
			evictOldestLoginBucketLocked()
		}
	}
	e := &loginAttempt{}
	loginAttempts[ip] = e
	return e
}

// ParseCIDRList parses comma-separated CIDR strings or single IPs (/32 or /128).
func ParseCIDRList(raw string) []netip.Prefix {
	var list []netip.Prefix
	for _, part := range strings.Split(raw, ",") {
		s := strings.TrimSpace(part)
		if s == "" {
			continue
		}
		if p, err := netip.ParsePrefix(s); err == nil {
			list = append(list, p)
			continue
		}
		if addr, err := netip.ParseAddr(s); err == nil {
			addr = addr.Unmap()
			bits := 32
			if addr.Is6() {
				bits = 128
			}
			list = append(list, netip.PrefixFrom(addr, bits))
		}
	}
	return list
}

// DefaultCloudflareCIDRs returns standard Cloudflare CIDRs (both IPv4 and IPv6).
func DefaultCloudflareCIDRs() []netip.Prefix {
	cidrs := []string{
		"173.245.48.0/20",
		"103.21.244.0/22",
		"103.22.200.0/22",
		"103.31.4.0/22",
		"141.101.64.0/18",
		"108.162.192.0/18",
		"190.93.240.0/20",
		"188.114.96.0/20",
		"197.234.240.0/22",
		"198.41.128.0/17",
		"162.158.0.0/15",
		"104.16.0.0/13",
		"104.24.0.0/14",
		"172.64.0.0/13",
		"131.0.72.0/22",
		"2400:cb00::/32",
		"2606:4700::/32",
		"2803:f800::/32",
		"2405:b500::/32",
		"2405:8100::/32",
		"2a06:98c0::/29",
		"2c0f:f248::/32",
	}
	res := make([]netip.Prefix, 0, len(cidrs))
	for _, c := range cidrs {
		if p, err := netip.ParsePrefix(c); err == nil {
			res = append(res, p)
		}
	}
	return res
}

// DefaultTrustedProxies returns default loopback and private CIDRs.
func DefaultTrustedProxies() []netip.Prefix {
	cidrs := []string{
		"127.0.0.0/8",
		"10.0.0.0/8",
		"172.16.0.0/12",
		"192.168.0.0/16",
		"169.254.0.0/16",
		"::1/128",
		"fc00::/7",
		"fe80::/10",
	}
	res := make([]netip.Prefix, 0, len(cidrs))
	for _, c := range cidrs {
		if p, err := netip.ParsePrefix(c); err == nil {
			res = append(res, p)
		}
	}
	return res
}

// IsIPInPrefixes checks if unmapped IP matches any prefix.
func IsIPInPrefixes(ip netip.Addr, prefixes []netip.Prefix) bool {
	ip = ip.Unmap()
	for _, p := range prefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// ResolveClientIP resolves client IP from direct socket address and forwarded headers.
func ResolveClientIP(r *http.Request, trustedCIDRs []netip.Prefix, trustCloudflare bool, cfCIDRs []netip.Prefix) string {
	remoteHost, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		remoteHost = r.RemoteAddr
	}
	remoteIP, err := netip.ParseAddr(strings.TrimSpace(remoteHost))
	if err != nil {
		return remoteHost
	}
	remoteIP = remoteIP.Unmap()

	if trustCloudflare && IsIPInPrefixes(remoteIP, cfCIDRs) {
		if cf := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cf != "" {
			if addr, err := netip.ParseAddr(cf); err == nil {
				return addr.Unmap().String()
			}
		}
	}

	if !IsIPInPrefixes(remoteIP, trustedCIDRs) {
		return remoteIP.String()
	}

	if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
		parts := strings.Split(strings.Join(xff, ","), ",")
		for i := len(parts) - 1; i >= 0; i-- {
			raw := strings.TrimSpace(parts[i])
			if raw == "" {
				continue
			}
			addr, err := netip.ParseAddr(raw)
			if err != nil {
				return remoteIP.String() // Fail closed on malformed hop
			}
			addr = addr.Unmap()
			if !IsIPInPrefixes(addr, trustedCIDRs) {
				return addr.String()
			}
		}
	}
	return remoteIP.String()
}

// LoginClientIP buckets login attempts. The stamped x-9r-real-ip is trusted
// only with the per-process peer proof (upstream trustedPeer); a TRUST_PROXY
// or TRUSTED_PROXIES is honored with right-to-left multi-hop CIDR validation.
func LoginClientIP(r *http.Request) string {
	if token := envcompat.Getenv("9ROUTERX_PEER_TOKEN", "NINEROUTER_PEER_TOKEN"); token != "" {
		if subtle.ConstantTimeCompare(
			[]byte(r.Header.Get("x-9r-peer-token")),
			[]byte(token),
		) == 1 {
			if ip := strings.TrimSpace(r.Header.Get("x-9r-real-ip")); ip != "" {
				return ip
			}
		}
	}

	var trusted []netip.Prefix
	if raw := strings.TrimSpace(os.Getenv("TRUSTED_PROXIES")); raw != "" {
		trusted = ParseCIDRList(raw)
	} else if strings.EqualFold(strings.TrimSpace(os.Getenv("TRUST_PROXY")), "true") {
		trusted = DefaultTrustedProxies()
	}

	trustCF := strings.EqualFold(strings.TrimSpace(os.Getenv("TRUST_CLOUDFLARE")), "true") ||
		strings.EqualFold(strings.TrimSpace(os.Getenv("TRUST_PROXY")), "true")
	cfCIDRs := DefaultCloudflareCIDRs()

	ip := ResolveClientIP(r, trusted, trustCF, cfCIDRs)
	if ip == "" {
		return "unknown"
	}
	return ip
}
