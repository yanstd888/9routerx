// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	json "encoding/json/v2"
	"math/rand/v2"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/yanstd888/9routerx/internal/constants"
	"github.com/yanstd888/9routerx/internal/translator"
)

const (
	minRetryJitterMs = 100
	maxRetryJitterMs = 400
)

// addRetryJitter adds a random jitter between minRetryJitterMs and maxRetryJitterMs
// to a positive duration to prevent thundering-herd collisions on retry.
func addRetryJitter(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	delta := maxRetryJitterMs - minRetryJitterMs
	var jitter int64
	if delta > 0 {
		jitter = minRetryJitterMs + rand.Int64N(int64(delta))
	} else {
		jitter = minRetryJitterMs
	}
	return d + time.Duration(jitter)*time.Millisecond
}

// brief429RetryTolerance is the longest wait a rate-limited upstream may ask
// for and still be worth repeating on the same client turn. It is the router's
// own base backoff (providers.BackoffConfig.BaseMs): at or under it the account
// is very likely free again by the time the next attempt runs, so an ordinary
// burst is absorbed instead of surfacing a 429. Above it the quota window is
// spent, and re-sending to the same account only deepens Google's backoff
// instead of letting the next account serve the turn.
const brief429RetryTolerance = 2 * time.Second

// comboRetryWaitCap bounds how long a fully-failed combo pass will hold the
// request before retrying. Longer upstream Retry-After values are surfaced via
// the Retry-After header instead so the client decides. A 429 is held to the
// stricter brief429RetryTolerance: unlike a transient 5xx, a long Retry-After
// on a 429 names a quota window that waiting out here cannot shorten.
const comboRetryWaitCap = 8 * time.Second

// deepSeekWebMaxMuteCooldown is the ceiling for a DeepSeek web mute the site
// announced. Its mute envelope names a real release time, and a shorter cap
// would re-pick the muted account long before the mute ends — which is how
// a brief mute becomes a longer one. It currently equals maxResetCooldown;
// the separate constant keeps the provider's own ceiling explicit if the
// generic one ever moves.
const deepSeekWebMaxMuteCooldown = 7 * 24 * time.Hour

// maxCooldownFor returns the ceiling for an announced wait on one provider.
// Every provider shares maxResetCooldown; deepseek-web is the exception because
// its enforcement payload carries the actual release time and clamping it
// defeats the purpose of reporting it.
func maxCooldownFor(provider string) time.Duration {
	if provider == "deepseek-web" {
		return deepSeekWebMaxMuteCooldown
	}
	return maxResetCooldown
}

// comboPassRetryWait returns how long to hold a fully-failed combo pass before
// repeating it, or 0 when the pass must not be repeated.
//
// earliest is the smallest Retry-After any candidate asked for; rateLimited
// reports whether a 429 was among the failures. When it was, only a wait
// inside brief429RetryTolerance earns another pass — a longer one means every
// candidate in the pool is out of quota, and retrying is what kept the same
// limited accounts absorbing the client's retries.
func comboPassRetryWait(earliest time.Duration, rateLimited bool) time.Duration {
	limit := comboRetryWaitCap
	if rateLimited {
		limit = brief429RetryTolerance
	}
	if earliest <= 0 || earliest > limit {
		return 0
	}
	return earliest
}

// retryableCooldownSec returns how long a failed account must stay out of
// rotation, in seconds, given the classifier's own backoff as the baseline.
//
// A 429 names the window the account is out for, in either direction: honour a
// long one and the next request no longer re-picks an exhausted account (the
// old code locked it for the classifier's 2s base, so the same limited account
// came back two seconds later and absorbed another failing request), and
// honour a short one and the bounded second pass below actually finds the
// account again instead of waiting out a lock it set itself. Every other
// status keeps the quota-reset reading it has always had. maxResetCooldown
// stops a hostile or nonsensical duration from parking an account forever.
func retryableCooldownSec(statusCode int, base time.Duration, ue *upstreamError, provider string) int {
	cooldown := base
	if statusCode == http.StatusTooManyRequests {
		if wait, ok := retryAfterWait(ue); ok {
			cooldown = wait
		}
	} else if dur, ok := extractResetDuration(ue.Body); ok {
		cooldown = dur
	}
	return ceilSeconds(min(cooldown, maxCooldownFor(provider)))
}

// passRetry is the rate-limit bookkeeping for one combo pass. The OpenAI and
// Claude combo loops need the same three answers — how long to hold before
// repeating the pass, what to tell the client, and whether a 429 was among the
// failures — and keeping them together stops the two endpoints from drifting
// apart on a contract only one of them would enforce.
type passRetry struct {
	earliest    time.Duration
	rateLimited bool
	// rawEarliest is the earliest Retry-After the pass collected BEFORE the
	// brief-429 cap in comboPassRetryWait clamps it. The bounded second pass only
	// ever waits a couple of seconds, but B2 quota-wait wants the REAL reset so
	// it can hold up to its own (longer) budget. Zero when no candidate reported
	// a reset.
	rawEarliest time.Duration
}

// note folds an upstream failure into the pass-wide wait.
func (p *passRetry) note(ue *upstreamError) {
	if ue.StatusCode == http.StatusTooManyRequests {
		p.rateLimited = true
	}
	if wait, ok := retryAfterWait(ue); ok {
		if p.earliest == 0 || wait < p.earliest {
			p.earliest = wait
		}
		// Keep the uncapped value for quota-wait (B2), which bounds by its own
		// operator-configured budget rather than the brief-429 tolerance.
		if p.rawEarliest == 0 || wait < p.rawEarliest {
			p.rawEarliest = wait
		}
	}
}

// reset starts a fresh pass: the previous one's exclusions and waits do not
// carry over.
func (p *passRetry) reset() { *p = passRetry{} }

// wait returns how long to hold before repeating the pass (with bounded random jitter),
// or 0 when the pass must not be repeated.
func (p *passRetry) wait() time.Duration {
	w := comboPassRetryWait(p.earliest, p.rateLimited)
	if w <= 0 {
		return 0
	}
	return addRetryJitter(w)
}

// quotaWaitHold returns how long to hold the request under B2 quota-wait, or 0
// when the historical bounded pass-retry wait already covers it (then the caller
// falls back to wait()).
//
// quota-wait only fires when quotaWaitEnabled is on AND this was a real quota
// exhaustion (rateLimited) AND a candidate reported a reset. It holds up to the
// operator's quotaWaitMaxSeconds budget (default 60s) — far longer than the
// brief-429 tolerance the normal wait() honours — so a combo whose connections
// all reset soon can be served rather than handed a hard 429.
func (p *passRetry) quotaWaitHold(maxWait time.Duration, now time.Time) time.Duration {
	out := quotaWaitDecision(quotaWaitInput{
		Enabled:     true,
		MaxWait:     maxWait,
		Earliest:    now.Add(p.rawEarliest),
		Now:         now,
		RateLimited: p.rateLimited,
	})
	if !out.Hold {
		return 0
	}
	return out.Until.Sub(now)
}

// writeError answers the client with lastErr, publishing the earliest
// Retry-After the pass collected three ways: the Retry-After header, the
// human-readable suffix on the error message, and the reset_at / retry_after
// pair in the JSON error object. The body fields exist because a client that
// never surfaces headers — a browser SDK, a log-only integration — has no
// other way to learn when the combo becomes usable again.
//
// Without a usable reset the upstream body is forwarded untouched: an invented
// reset instant would send clients into a retry loop against a quota with no
// known end.
func (p *passRetry) writeError(cw *committedResponseWriter, lastErr *upstreamError) {
	// A client that asked for a stream must be answered with one. The body is
	// the same JSON either way; what changes is the envelope. Writing the bare
	// document under a text/event-stream Content-Type leaves the client with no
	// frame separator it can split on, and a strict SSE reader reports the
	// first backslash it meets as `Unrecognized token '\'` — the status, type
	// and code never reach it.
	if cw.stream {
		cw.Header().Set(constants.HeaderContentType, constants.ContentTypeEventStream)
		if cw.responsesClient {
			var errBody struct {
				Error map[string]any `json:"error"`
			}
			if err := json.Unmarshal(lastErr.Body, &errBody); err == nil && errBody.Error != nil {
				if code, _ := errBody.Error["code"].(string); code == "context_length_exceeded" {
					cw.WriteHeader(http.StatusOK)
					_, _ = cw.Write([]byte(translator.FormatResponsesFailedSSE(errBody.Error)))
					if f, ok := cw.ResponseWriter.(http.Flusher); ok {
						f.Flush()
					}
					return
				}
			}
		}
		cw.WriteHeader(lastErr.StatusCode)
		frame := append([]byte("data: "), lastErr.Body...)
		frame = append(frame, '\n', '\n')
		_, _ = cw.Write(frame)
		_, _ = cw.Write([]byte("data: [DONE]\n\n"))
		if f, ok := cw.ResponseWriter.(http.Flusher); ok {
			f.Flush()
		}
		return
	}
	// Set before any branch so the pass-through path below is a JSON body
	// too. The upstream content type is not trusted here: a 429 served as
	// text/html is what makes an SDK report a parse crash instead of a quota.
	cw.Header().Set(constants.HeaderContentType, constants.ContentTypeJSON)
	if p.earliest > 0 {
		sec := max(ceilSeconds(p.earliest), 1)
		cw.Header().Set("Retry-After", strconv.Itoa(sec))
		retryAt := time.Now().UTC().Add(p.earliest)
		retryHuman := formatRetryAfter(retryAt.Format(time.RFC3339))
		var errBody map[string]any
		if err := json.Unmarshal(lastErr.Body, &errBody); err == nil {
			if errObj, ok := errBody["error"].(map[string]any); ok {
				if msg, _ := errObj["message"].(string); msg != "" {
					errObj["message"] = msg + " (" + retryHuman + ")"
					// The instant has to travel as data, not only as prose:
					// only a human reads "reset after 2m 30s", and a client
					// that never surfaces the header has nothing else left.
					errObj["reset_at"] = retryAt.Format(time.RFC3339)
					errObj["retry_after"] = sec
					updated, _ := json.Marshal(errBody)
					cw.WriteHeader(lastErr.StatusCode)
					_, _ = cw.Write(updated)
					return
				}
			}
		}
	}
	cw.WriteHeader(lastErr.StatusCode)
	_, _ = cw.Write(lastErr.Body)
}

// retryAfterWait reports how long the upstream asked the client to wait before
// re-sending. It reads both carriers a rate limit uses — the Retry-After
// response header and the google.rpc.RetryInfo payload in the JSON body — plus
// the quota-reset forms extractRetryAfter already knows. The longest value wins,
// because a wait is only over when every source's window has passed.
func retryAfterWait(ue *upstreamError) (time.Duration, bool) {
	if ue == nil {
		return 0, false
	}
	var longest time.Duration
	found := false
	note := func(d time.Duration, ok bool) {
		if ok && d > longest {
			longest, found = d, true
		}
	}
	// An explicit retry instruction (Retry-After, retry-after-ms, RetryInfo)
	// is the provider naming the wait for the window that actually refused.
	// The x-ratelimit-reset-* headers describe every quota window, including
	// ones with capacity left, so they must not extend an explicit wait: a
	// 2s token-window limit would otherwise park the connection for the 3h
	// request-window reset.
	explicit := false
	noteExplicit := func(d time.Duration, ok bool) {
		if ok {
			explicit = true
		}
		note(d, ok)
	}
	noteExplicit(parseRetryAfterHeader(ue.Header.Get("Retry-After")))
	noteExplicit(retryAfterMsWait(ue.Header))
	noteExplicit(retryInfoDelay(ue.Body))
	if !explicit {
		note(rateLimitResetHeaderWait(ue.Header))
	}
	note(bodyResetWait(ue.Body))
	// extractRetryAfter already resolves quotaResetDelay, "Resets in X" and the
	// retryAfter/retry_after/resetsAt/resets_at string fields; re-reading its
	// string keeps one owner of those spellings.
	note(parseRetryAfterValue(extractRetryAfter(ue.Body)))
	return longest, found
}

// rateLimitResetHeaderWait reads the reset headers OpenAI-compatible
// gateways (Synthetic among them) send instead of Retry-After:
// x-ratelimit-reset-requests / -tokens as a duration ("6m0s"),
// x-ratelimit-reset as an epoch instant, and the IETF ratelimit-reset as
// delta-seconds. The longest usable value wins, like every other carrier
// in retryAfterWait — except a window whose matching remaining header is
// still positive: that window did not refuse the request, so its reset
// must not park the connection. With no remaining header the reset-only
// behavior is kept.
func rateLimitResetHeaderWait(header http.Header) (time.Duration, bool) {
	if header == nil {
		return 0, false
	}
	var longest time.Duration
	found := false
	// Scan rather than Get: an upstreamError built in-process can carry any
	// spelling, and the canonical form of x-ratelimit-reset is
	// "X-Ratelimit-Reset" — a Get with "X-RateLimit-Reset" silently misses.
	for key, values := range header {
		name := strings.ToLower(key)
		switch name {
		case "x-ratelimit-reset", "x-ratelimit-reset-requests", "x-ratelimit-reset-tokens",
			"ratelimit-reset":
		default:
			continue
		}
		if rateLimitWindowHasCapacity(header, name) {
			continue
		}
		for _, v := range values {
			if d, ok := parseResetValue(v); ok && d > longest {
				longest, found = d, true
			}
		}
	}
	return longest, found
}

// rateLimitWindowHasCapacity reports whether the remaining header matching
// a reset header is present and positive.
func rateLimitWindowHasCapacity(header http.Header, resetName string) bool {
	var remainingName string
	switch resetName {
	case "x-ratelimit-reset-requests":
		remainingName = "x-ratelimit-remaining-requests"
	case "x-ratelimit-reset-tokens":
		remainingName = "x-ratelimit-remaining-tokens"
	case "x-ratelimit-reset":
		remainingName = "x-ratelimit-remaining"
	case "ratelimit-reset":
		remainingName = "ratelimit-remaining"
	default:
		return false
	}
	for key, values := range header {
		if strings.ToLower(key) != remainingName {
			continue
		}
		for _, v := range values {
			if n, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && n > 0 {
				return true
			}
		}
	}
	return false
}

// retryAfterMsWait reads the retry-after-ms header, an explicit retry
// instruction in milliseconds.
func retryAfterMsWait(header http.Header) (time.Duration, bool) {
	var longest time.Duration
	found := false
	for key, values := range header {
		if strings.ToLower(key) != "retry-after-ms" {
			continue
		}
		for _, v := range values {
			if d, ok := parseMillisValue(v); ok && d > longest {
				longest, found = d, true
			}
		}
	}
	return longest, found
}

// bodyResetWait reads the reset carriers extractRetryAfter's string-typed
// struct cannot: numeric retry_after/retryAfter (delta-seconds),
// retry_after_ms, epoch or RFC3339 resets_at/reset_at instants (top level
// or nested under error), Google's quotaResetTimeStamp ErrorInfo metadata,
// and GLM's prose reset instant. A numeric field used to fail the whole
// string unmarshal, so the wait vanished even when a sibling field carried
// it as a string.
func bodyResetWait(body []byte) (time.Duration, bool) {
	if len(body) == 0 {
		return 0, false
	}
	var longest time.Duration
	found := false
	note := func(d time.Duration, ok bool) {
		if ok && d > longest {
			longest, found = d, true
		}
	}
	note(glmProseResetWait(body))
	note(quotaResetTimestampWait(body))

	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return longest, found
	}
	scopes := []map[string]any{root}
	if errObj, ok := root["error"].(map[string]any); ok {
		scopes = append(scopes, errObj)
	}
	for _, scope := range scopes {
		for _, field := range []string{"retry_after", "retryAfter"} {
			note(deltaSecondsValue(scope[field]))
		}
		for _, field := range []string{"retry_after_ms", "retryAfterMs"} {
			if n, ok := scope[field].(float64); ok {
				note(parseMillisValue(strconv.FormatFloat(n, 'f', -1, 64)))
			}
		}
		for _, field := range []string{"resets_at", "resetsAt", "reset_at", "resetAt"} {
			note(instantValue(scope[field]))
		}
	}
	return longest, found
}

// glmProseResetRegex matches the reset instant Z.AI prints in the GLM
// Coding Plan quota refusals (codes 1308/1310 "Your limit will reset at
// 2026-01-05 07:12:05", 1316-1321 "Resets at ..."). The timestamp is naive
// and in UTC+8 — the same reading the CodeBuddy date fallback in
// extractResetDuration already applies, but anchored to the reset wording
// so an unrelated date elsewhere in the body cannot park the account.
var glmProseResetRegex = regexp.MustCompile(`(?i)resets?\s+at\s+(\d{4}-\d{2}-\d{2})[ T](\d{2}:\d{2}:\d{2})`)

func glmProseResetWait(body []byte) (time.Duration, bool) {
	m := glmProseResetRegex.FindSubmatch(body)
	if len(m) < 3 {
		return 0, false
	}
	cst := time.FixedZone("CST", 8*3600)
	when, err := time.ParseInLocation("2006-01-02 15:04:05", string(m[1])+" "+string(m[2]), cst)
	if err != nil {
		return 0, false
	}
	if d := time.Until(when); d > 0 {
		return d, true
	}
	return 0, false
}

// quotaResetTimestampWait reads the quotaResetTimeStamp ErrorInfo metadata
// Google/Antigravity attaches beside quotaResetDelay: an RFC3339 instant,
// where the delay is a duration. The media lane already honours it; the
// chat cooldown path only read the delay.
func quotaResetTimestampWait(body []byte) (time.Duration, bool) {
	var rpcErr struct {
		Error struct {
			Details []struct {
				Metadata map[string]string `json:"metadata"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &rpcErr); err != nil {
		return 0, false
	}
	for _, d := range rpcErr.Error.Details {
		raw := strings.TrimSpace(d.Metadata["quotaResetTimeStamp"])
		if raw == "" {
			continue
		}
		if when, err := time.Parse(time.RFC3339, raw); err == nil {
			if wait := time.Until(when); wait > 0 {
				return wait, true
			}
		}
	}
	return 0, false
}

// deltaSecondsValue reads a JSON retry_after value: a number is
// delta-seconds, a string goes through the shared string spellings.
func deltaSecondsValue(v any) (time.Duration, bool) {
	switch n := v.(type) {
	case float64:
		if n <= 0 {
			return 0, false
		}
		return time.Duration(n * float64(time.Second)), true
	case string:
		return parseRetryAfterValue(n)
	}
	return 0, false
}

// instantValue reads a JSON resets_at/reset_at value: a number is an epoch
// instant (seconds, or milliseconds past the 1e12 threshold), a string is
// an RFC3339/HTTP-date instant or a numeric epoch.
func instantValue(v any) (time.Duration, bool) {
	switch n := v.(type) {
	case float64:
		return epochWait(n)
	case string:
		return parseResetValue(n)
	}
	return 0, false
}

// parseResetValue reads one reset carrier string in every spelling the
// wild sends: a Go duration ("6m0s"), an RFC3339 or HTTP-date instant, an
// epoch instant (seconds or milliseconds), or bare delta-seconds. The
// epoch/delta split is by magnitude: a delta past 1e9 seconds (~31 years)
// is not a schedule anyone means, and an epoch before 2001 is not a reset
// still to come.
func parseResetValue(v string) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	if d, ok := parseDurationString(v); ok && strings.ContainsAny(v, "hms") {
		return d, true
	}
	if when, err := time.Parse(time.RFC3339, v); err == nil {
		if d := time.Until(when); d > 0 {
			return d, true
		}
		return 0, false
	}
	if when, err := http.ParseTime(v); err == nil {
		if d := time.Until(when); d > 0 {
			return d, true
		}
		return 0, false
	}
	if n, err := strconv.ParseFloat(v, 64); err == nil {
		return epochWait(n)
	}
	return 0, false
}

// epochWait converts a numeric reset value to a wait: epoch milliseconds
// at/above 1e12, epoch seconds at/above 1e9, delta-seconds below that. A
// past instant or a non-positive delta carries no usable wait.
func epochWait(n float64) (time.Duration, bool) {
	switch {
	case n >= 1e12:
		if d := time.Until(time.UnixMilli(int64(n))); d > 0 {
			return d, true
		}
	case n >= 1e9:
		if d := time.Until(time.Unix(int64(n), 0)); d > 0 {
			return d, true
		}
	case n > 0:
		return time.Duration(n * float64(time.Second)), true
	}
	return 0, false
}

func parseMillisValue(v string) (time.Duration, bool) {
	n, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	return time.Duration(n * float64(time.Millisecond)), true
}

// retryInfoDelay reads the google.rpc.RetryInfo detail a rate-limited Gemini
// request carries. retryDelay sits on the detail itself, not inside ErrorInfo
// metadata, so extractResetDuration (which only looks for quotaResetDelay there)
// never sees it — and Google's most common carrier of the wait was therefore
// invisible to the whole cooldown/failover path.
func retryInfoDelay(body []byte) (time.Duration, bool) {
	if len(body) == 0 {
		return 0, false
	}
	var rpcErr struct {
		Error struct {
			Details []struct {
				Type        string `json:"@type"`
				RetryDelay  string `json:"retryDelay"`
				MetadataMap struct {
					RetryDelay string `json:"retryDelay"`
				} `json:"metadata"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &rpcErr); err != nil {
		return 0, false
	}
	for _, d := range rpcErr.Error.Details {
		if !strings.Contains(d.Type, "RetryInfo") && d.RetryDelay == "" && d.MetadataMap.RetryDelay == "" {
			continue
		}
		if dur, ok := parseDurationString(d.RetryDelay); ok {
			return dur, true
		}
		if dur, ok := parseDurationString(d.MetadataMap.RetryDelay); ok {
			return dur, true
		}
	}
	return 0, false
}

// parseRetryAfterHeader reads an RFC 9110 Retry-After value: delta-seconds or
// an HTTP-date. Anything else — an empty header, a bare word, a date already in
// the past — carries no usable wait.
func parseRetryAfterHeader(v string) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs <= 0 {
			return 0, false
		}
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d, true
		}
	}
	return 0, false
}

// parseRetryAfterValue reads a Retry-After carried in a JSON body, which
// upstreams spell as an RFC3339 timestamp, a Go duration ("120s") or bare
// seconds ("120").
func parseRetryAfterValue(v string) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		if d := time.Until(t); d > 0 {
			return d, true
		}
		return 0, false
	}
	return parseDurationString(v)
}

func parseDurationString(v string) (time.Duration, bool) {
	v = strings.TrimRight(strings.TrimSpace(v), ".")
	if v == "" {
		return 0, false
	}
	if d, err := time.ParseDuration(v); err == nil {
		return d, d > 0
	}
	if secs, err := strconv.Atoi(v); err == nil {
		return time.Duration(secs) * time.Second, secs > 0
	}
	return 0, false
}

func ceilSeconds(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	return int((d + time.Second - 1) / time.Second)
}
