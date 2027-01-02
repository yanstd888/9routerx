// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package middleware

import (
	"bytes"
	json "encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"github.com/yanstd888/9routerx/internal/auth"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/log"
	"github.com/yanstd888/9routerx/internal/models"
	"github.com/yanstd888/9routerx/internal/observ"
	"github.com/yanstd888/9routerx/internal/pricing"
	"github.com/yanstd888/9routerx/internal/securitylog"
)

// keypolicy.go enforces the serenhope per-key governance caps (port(serenhope))
// that are budgets rather than rate windows: the daily cost ceiling first, the
// per-interval request cap after it (added in the same file because both run
// at the same point of the chain). The middleware sits BEFORE
// RequireRateLimit, mirroring upstream's validateApiKey order — a cap check
// runs before any RPM/TPM admission, so an exhausted key never consumes a
// queue slot or a rate-limit stamp on its way to a refusal.

// utcDayKey returns the UTC date a moment belongs to — the same YYYY-MM-DD
// bucket upstream's utcDayKey() (apiKeysRepo.js) stamps into costDay. The day
// boundary is deliberately UTC rather than local: the cap must mean the same
// thing on every host, and the accumulator's lazy reset compares this exact
// string.
func utcDayKey(t time.Time) string {
	return t.UTC().Format("2006-01-02")
}

// nextUTCMidnight returns the moment the UTC day rolls over after t — the
// earliest moment waiting can help a cost-limited caller again.
func nextUTCMidnight(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1)
}

// CostReader reads a key's accumulated daily spend. It is an interface rather
// than a *db.Repo so the middleware tests can stand in a fake, the same
// decoupling TokenUsageReader gives the quota check.
type CostReader interface {
	ApiKeyCostToday(keyID, day string) (float64, error)
}

// KeyPolicy carries the dependencies the per-key budget gates share: the cost
// reader for the daily cap, the in-memory request-window tracker for the
// per-interval cap, and the clock the gates judge time with. The clock is a
// field rather than a direct time.Now call so a test can move the day
// boundary without sleeping.
type KeyPolicy struct {
	costs   CostReader
	windows *requestWindowTracker
	now     func() time.Time
}

// NewKeyPolicy builds the policy with the real clock and a fresh window
// tracker. The tracker lives on the policy rather than in package state so
// two instances — the server's and a test's — never share windows.
func NewKeyPolicy(costs CostReader) *KeyPolicy {
	return &KeyPolicy{costs: costs, windows: newRequestWindowTracker(), now: time.Now}
}

// RequireKeyPolicies mounts the per-key budget gates on a route group. A nil
// reader is allowed and simply disables the cost gate — installs that never
// configured a daily cost limit pay nothing.
func RequireKeyPolicies(costs CostReader) func(http.Handler) http.Handler {
	return NewKeyPolicy(costs).Middleware
}

// Middleware runs the gates in order: the IP whitelist first (no database
// read at all), then the endpoint permissions, then the daily cost cap, then
// the per-interval request cap. An unauthenticated request passes through
// untouched — the auth middleware answers it.
func (p *KeyPolicy) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiKey := GetAuthenticatedApiKey(r)
		if apiKey == nil {
			next.ServeHTTP(w, r)
			return
		}
		if refuseIPNotWhitelisted(w, r, apiKey) {
			return
		}
		if refuseDisallowedEndpoint(w, r, apiKey) {
			return
		}
		release, refused := p.refuseDailyCost(w, r, apiKey)
		if refused {
			return
		}
		if release != nil {
			defer release()
		}
		if p.refuseRequestLimit(w, r, apiKey) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

// refuseDisallowedEndpoint answers a key whose permissions column does not
// name the endpoint family the request path belongs to (port(serenhope)
// TASK-1.6). Empty permissions allow every family — the column stores a
// restriction list, not a grant list, so keys that predate it keep working.
// A path that maps to no family (headroom, usage streams, OAuth) is never
// permission-gated; the admin surface never passes through key auth at all.
// The response is upstream's exact sentence with the task-specified
// permission_denied code.
//
// A stored value that fails to parse fails OPEN and warns, the same contract
// the IP whitelist keeps: the dashboard refuses malformed values at write
// time, and a typo must not lock every endpoint of the key down at once.
func refuseDisallowedEndpoint(w http.ResponseWriter, r *http.Request, apiKey *models.APIKey) bool {
	if apiKey.Permissions == "" {
		return false
	}
	perms, err := models.ParseKeyPermissions(apiKey.Permissions)
	if err != nil {
		log.Warn("rate limit", "key permissions unparsable; allowing", "key", apiKey.ID, "error", err)
		return false
	}
	family, ok := models.EndpointFamilyForPath(r.URL.Path)
	if !ok {
		return false
	}
	if perms.AllowsEndpoint(family) {
		return false
	}
	clientIP := auth.LoginClientIP(r)
	log.Warn("rate limit", "endpoint family not permitted for key", "key", apiKey.ID,
		"path", r.URL.Path, "family", string(family))
	observ.IncRateLimitReject("permission", apiKey.ID)
	securitylog.Record(securitylog.Entry{
		Type:      "permission_denied",
		Severity:  "warn",
		IP:        clientIP,
		Actor:     apiKey.ID,
		Method:    r.Method,
		Path:      r.URL.Path,
		Status:    http.StatusForbidden,
		Detail:    fmt.Sprintf("Endpoint family %s not allowed for key", family),
		UserAgent: r.UserAgent(),
	})
	handlerutil.WriteJSONErrorCode(w, http.StatusForbidden, "permission_denied",
		"This API key does not have permission for this endpoint")
	return true
}

// refuseIPNotWhitelisted answers a caller whose address the key's whitelist
// does not name (port(serenhope) TASK-1.3).
//
// The stored list holds IP literals and CIDR ranges; the empty column allows
// every address, which is every key that predates the column. The client
// address comes from the same resolver the dashboard login limiter uses
// (auth.LoginClientIP): the immediate TCP peer unless the operator opted into
// trusting proxies — TRUSTED_PROXIES, TRUST_PROXY or TRUST_CLOUDFLARE — in
// which case X-Forwarded-For is walked right-to-left and only hops leaving a
// trusted peer are honored. With trust off, a spoofed X-Forwarded-For header
// is ignored and the real socket address decides.
//
// A stored value that fails to parse fails OPEN and warns: the dashboard
// refuses malformed entries at write time, so one that got here can only
// come from a restore or a hand edit, and a typo must not brick the key —
// the operator sees the validation error on the next dashboard edit.
func refuseIPNotWhitelisted(w http.ResponseWriter, r *http.Request, apiKey *models.APIKey) bool {
	if apiKey.IPWhitelist == "" {
		return false
	}
	prefixes, err := models.ParseIPWhitelist(apiKey.IPWhitelist)
	if err != nil {
		log.Warn("rate limit", "ip whitelist unparsable; allowing", "key", apiKey.ID, "error", err)
		return false
	}
	if len(prefixes) == 0 {
		return false
	}
	clientIP := auth.LoginClientIP(r)
	addr, err := netip.ParseAddr(clientIP)
	if err != nil {
		// An address that cannot be parsed cannot be proven to belong to the
		// whitelist, so it is refused — the resolver answers "unknown" only
		// when it has no socket address at all, and there is nothing to match.
		clientIPDeny(w, r, apiKey, clientIP)
		return true
	}
	if models.IPAllowed(addr, prefixes) {
		return false
	}
	clientIPDeny(w, r, apiKey, clientIP)
	return true
}

// clientIPDeny writes the shared 403 for a caller outside the key's
// whitelist: the envelope names the address it saw and nothing else — never
// the whitelist itself, which is policy data the client has no claim to.
func clientIPDeny(w http.ResponseWriter, r *http.Request, apiKey *models.APIKey, clientIP string) {
	log.Warn("rate limit", "ip not whitelisted for key", "key", apiKey.ID, "ip", clientIP)
	observ.IncRateLimitReject("ip_whitelist", apiKey.ID)
	securitylog.Record(securitylog.Entry{
		Type:      "guard_denied",
		Severity:  "warn",
		IP:        clientIP,
		Actor:     apiKey.ID,
		Method:    r.Method,
		Path:      r.URL.Path,
		Status:    http.StatusForbidden,
		Detail:    fmt.Sprintf("IP %s is not whitelisted for this key", clientIP),
		UserAgent: r.UserAgent(),
	})
	handlerutil.WriteJSONErrorCode(w, http.StatusForbidden, "ip_not_allowed",
		fmt.Sprintf("IP %s is not whitelisted for this key", clientIP))
}

// refuseDailyCost answers a key that has spent its USD-per-day ceiling.
//
// The check is read-per-request rather than cached on the key object: the
// accumulator moves after every response, so a snapshot taken at auth time
// would let a burst of concurrent requests overshoot the ceiling by
// everything that lands inside the auth cache TTL.
//
// The read alone still cannot see requests that are in flight: they have not
// been charged yet, so they all read the same accumulator value. Each admitted
// request therefore reserves its estimated cost atomically until it finishes
// (reserveDailyCost), which is what stops the burst.
//
// A read failure degrades to allowing, the same contract budgetCheck keeps
// for its spend reader: upstream reads the row inside the transaction that
// validates the key, where a failure fails the request, but a data-plane-wide
// refusal because one accounting query hiccuped would take the whole gateway
// down with the database. The cap re-arms on the very next successful read.
func (p *KeyPolicy) refuseDailyCost(w http.ResponseWriter, r *http.Request, apiKey *models.APIKey) (release func(), refused bool) {
	if apiKey.DailyCostLimit <= 0 || p.costs == nil {
		return nil, false
	}
	now := p.now()
	spent, err := p.costs.ApiKeyCostToday(apiKey.ID, utcDayKey(now))
	if err != nil {
		log.Warn("rate limit", "daily cost read failed; allowing", "key", apiKey.ID, "error", err)
		return nil, false
	}
	estimate, billable := estimateRequestCost(r)
	release, ok, contention := reserveDailyCost(apiKey.ID, utcDayKey(now), apiKey.DailyCostLimit, spent, estimate, billable)
	if ok {
		return release, false
	}

	// A rejection caused only by in-flight reservations is transient: the
	// spent accumulator is still below the limit and the holds release as
	// soon as those requests finish. Do not tell the client to wait until
	// UTC midnight in that case.
	resetAt := nextUTCMidnight(now)
	secs := int(resetAt.Sub(now).Seconds())
	if secs < 1 {
		secs = 1
	}
	costLimitHeader := "exceeded"
	errMessage := "API key daily cost limit exceeded"
	detail := fmt.Sprintf("Daily cost limit exceeded ($%v/$%v)", spent, apiKey.DailyCostLimit)
	if contention {
		secs = 1
		resetAt = now.Add(time.Second)
		costLimitHeader = "reserved"
		errMessage = "API key daily cost limit temporarily reserved, retry shortly"
		detail = fmt.Sprintf("Daily cost limit busy with in-flight requests ($%v/$%v)", spent, apiKey.DailyCostLimit)
	}
	clientIP := auth.LoginClientIP(r)
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	w.Header().Set("X-Cost-Limit", costLimitHeader)
	w.Header().Set("X-Cost-Limit-Limit", strconv.FormatFloat(apiKey.DailyCostLimit, 'f', -1, 64))
	w.Header().Set("X-Cost-Limit-Spent", strconv.FormatFloat(spent, 'f', -1, 64))
	w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(resetAt.Unix(), 10))
	log.Warn("rate limit", "daily cost limit exceeded", "key", apiKey.ID,
		"spent", spent, "limit", apiKey.DailyCostLimit, "contention", contention)
	observ.IncRateLimitReject("daily_cost", apiKey.ID)
	securitylog.Record(securitylog.Entry{
		Type:      "rate_limit_exceeded",
		Severity:  "warn",
		IP:        clientIP,
		Actor:     apiKey.ID,
		Method:    r.Method,
		Path:      r.URL.Path,
		Status:    http.StatusTooManyRequests,
		Detail:    detail,
		UserAgent: r.UserAgent(),
	})
	handlerutil.WriteJSONError(w, http.StatusTooManyRequests, errMessage)
	return nil, true
}

// costReservations tracks the cost admitted but not yet finished, per API key.
// It mirrors the token quota reservation (quota_reserve.go): process-local,
// keyed by API key id, and reconciled implicitly because each request releases
// its estimate when it finishes and by then the realized cost is in the
// accumulator the next admission reads.
type costReservations struct {
	mu    sync.Mutex
	byKey map[string]costReservation
}

type costReservation struct {
	day      string
	reserved float64
}

var activeCostReservations = &costReservations{byKey: map[string]costReservation{}}

// reserveDailyCost atomically claims estimate against keyID's daily ceiling.
// spent is the accumulator value the caller just read; the reservation covers
// the requests between that read and this request's own realized cost. It
// returns whether the request may proceed, and when it reserved something, the
// release to run once the request finishes. contention reports a refusal
// caused only by in-flight reservations while spent is still below limit, as
// opposed to an exhausted daily budget. billable is false for bodyless
// requests, which are never reserved against the ceiling.
func reserveDailyCost(keyID, day string, limit, spent, estimate float64, billable bool) (release func(), ok bool, contention bool) {
	if !billable {
		// No request body means nothing can be billed (GET /v1/models, file
		// listings, batch polls): do not hold or require reservation
		// headroom, the plain spend check stands.
		return nil, spent < limit, false
	}
	activeCostReservations.mu.Lock()
	defer activeCostReservations.mu.Unlock()
	res := activeCostReservations.byKey[keyID]
	if res.day != day {
		// Yesterday's holds belong to a closed accumulator.
		res = costReservation{day: day}
	}
	reserve := estimate
	if estimate <= 0 {
		// Nothing could be priced (unpriced model, unscannable body). Reserve
		// the whole remaining headroom so at most one such request is in
		// flight: without a hold a concurrent burst all reads the same
		// accumulator and overshoots the cap by its whole size.
		if spent >= limit || res.reserved > 0 {
			activeCostReservations.byKey[keyID] = res
			return nil, false, spent < limit && res.reserved > 0
		}
		reserve = limit - spent
	} else if spent+res.reserved+estimate >= limit {
		activeCostReservations.byKey[keyID] = res
		return nil, false, spent < limit && res.reserved > 0 && spent+estimate < limit
	}
	res.reserved += reserve
	activeCostReservations.byKey[keyID] = res
	return func() {
		activeCostReservations.mu.Lock()
		defer activeCostReservations.mu.Unlock()
		cur := activeCostReservations.byKey[keyID]
		if cur.day != day {
			return
		}
		cur.reserved -= reserve
		if cur.reserved <= 1e-9 {
			delete(activeCostReservations.byKey, keyID)
		} else {
			activeCostReservations.byKey[keyID] = cur
		}
	}, true, false
}

// costReserveDefaultCompletionTokens is the completion allowance for a request
// that names none. The reservation is an estimate, not a bill: it only has to
// be in the right range to stop a burst, and both directions are a trade-off
// (over-estimating refuses a request that would have fit, under-estimating
// lets the overshoot back in).
const costReserveDefaultCompletionTokens = 4096

// estimateRequestCost sizes one request for the daily-cost reservation: the
// prompt tokens the TPM limiter already estimates plus the completion
// allowance the body asks for, priced with the model table. billable is false
// only when there is no request body; an unscannable body or an unpriced model
// is billable with an estimate of 0 so it still reserves headroom.
func estimateRequestCost(r *http.Request) (estimate float64, billable bool) {
	if r == nil {
		return 0, false
	}
	body := readBodyForCost(r)
	if len(body) == 0 {
		return 0, false
	}
	var payload struct {
		Model               string `json:"model"`
		MaxTokens           int    `json:"max_tokens"`
		MaxCompletionTokens int    `json:"max_completion_tokens"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		// A body that cannot be scanned is still a billable-shaped request:
		// billable is true so it reserves headroom with a zero estimate.
		return 0, true
	}
	completion := payload.MaxTokens
	if payload.MaxCompletionTokens > completion {
		completion = payload.MaxCompletionTokens
	}
	if completion <= 0 {
		completion = costReserveDefaultCompletionTokens
	}
	return pricing.EstimateCost("", payload.Model, pricing.TokenCounts{
		PromptTokens:     estimatePromptTokens(body),
		CompletionTokens: completion,
	}), true
}

// readBodyForCost reads up to maxTokenScanBody of the request body and puts it
// back, so the reservation can size the request without consuming it for the
// handler. The same bound and restore the TPM estimate uses.
func readBodyForCost(r *http.Request) []byte {
	if r.Body == nil || r.Body == http.NoBody || r.ContentLength > maxTokenScanBody {
		return nil
	}
	original := r.Body
	body, err := io.ReadAll(io.LimitReader(original, maxTokenScanBody))
	r.Body = &combinedReadCloser{Reader: io.MultiReader(bytes.NewReader(body), original), Closer: original}
	if err != nil {
		return nil
	}
	return body
}
