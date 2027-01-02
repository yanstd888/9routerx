// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
// Package resilience holds provider-level admission control: a circuit breaker
// that stops hammering a provider that is failing, and a per-account semaphore
// that caps concurrent requests so one account cannot trigger a 429 cascade.
//
// Both are in-memory and process-local, mirroring VansRouter's
// open-sse/utils/circuitBreaker.js and open-sse/services/accountSemaphore.js.
// The existing per-connection model locks (db.LockConnectionModel) stay: they
// are per-account and persisted, this layer is per-provider and fast.
package resilience

import (
	"sync"
	"time"
)

// State is a circuit breaker state.
type State string

const (
	// StateClosed passes every request.
	StateClosed State = "CLOSED"
	// StateDegraded passes requests but logs a warning: failures are elevated
	// but the threshold has not been reached.
	StateDegraded State = "DEGRADED"
	// StateOpen short-circuits requests until the reset timeout elapses.
	StateOpen State = "OPEN"
	// StateHalfOpen admits a limited number of probe requests to test recovery.
	StateHalfOpen State = "HALF_OPEN"
)

// providerFailureCodes are the statuses that count toward the breaker. The
// FASE 5 task doc pins the set to EXACTLY these five: the umbrella 520/524
// this breaker used to also count are Cloudflare edge statuses, not provider
// failures, and charging them here tripped breakers for providers that were
// merely answering through a tuned edge.
//
// 429 is deliberately absent: it is per-account/per-model rate limiting (see
// IsRateLimitStatus and modellockout.go), and counting it would trip the
// breaker once a few accounts are individually throttled, blocking every
// healthy account with them.
var providerFailureCodes = map[int]bool{
	408: true, 500: true, 502: true, 503: true, 504: true,
}

// IsProviderFailureStatus reports whether an HTTP status counts as a
// provider-level failure for the breaker. The accepted set is exactly
// {408, 500, 502, 503, 504} plus transport errors (reported as status 0).
func IsProviderFailureStatus(status int) bool {
	return providerFailureCodes[status]
}

// IsRateLimitStatus reports whether an HTTP status is an upstream rate limit.
// Rate limits are handled by the per-key/per-model layers (BlockAccount and
// the model lockout), never by the provider breaker.
func IsRateLimitStatus(status int) bool {
	return status == 429
}

// BreakerOptions configures a breaker. Zero values fall back to the defaults.
type BreakerOptions struct {
	FailureThreshold int
	ResetTimeout     time.Duration
	HalfOpenRequests int
	// Backoff escalation: every failed OPEN→HALF_OPEN→OPEN probe cycle doubles
	// the reset timeout, capped at MaxBackoffMultiplier. Set
	// BackoffEscalationCount to require that many failed cycles per doubling
	// (1 by default, so each failed probe cycle doubles).
	MaxBackoffMultiplier   float64
	BackoffEscalationCount int
}

const (
	defaultFailureThreshold       = 5
	defaultResetTimeout           = 30 * time.Second
	defaultHalfOpenRequests       = 1
	defaultMaxBackoffMultiplier   = 8
	defaultBackoffEscalationCount = 1
)

func (o BreakerOptions) withDefaults() BreakerOptions {
	if o.FailureThreshold <= 0 {
		o.FailureThreshold = defaultFailureThreshold
	}
	if o.ResetTimeout <= 0 {
		o.ResetTimeout = defaultResetTimeout
	}
	if o.HalfOpenRequests <= 0 {
		o.HalfOpenRequests = defaultHalfOpenRequests
	}
	if o.MaxBackoffMultiplier <= 0 {
		o.MaxBackoffMultiplier = defaultMaxBackoffMultiplier
	}
	if o.BackoffEscalationCount <= 0 {
		o.BackoffEscalationCount = defaultBackoffEscalationCount
	}
	return o
}

// Breaker is one provider's circuit breaker.
type Breaker struct {
	mu           sync.Mutex
	name         string
	opts         BreakerOptions
	state        State
	failureCount int
	successCount int
	// successStreak counts consecutive successes since the last failure. It is
	// separate from successCount (exported for the dashboard) so a DEGRADED
	// breaker needs fresh successes to close instead of closing on the first
	// one because of successes recorded before it degraded.
	successStreak int
	openedAt      time.Time
	// openCycleCount is how many OPEN→HALF_OPEN→OPEN probe cycles have failed
	// since the breaker last closed. It drives the backoff escalation and is
	// exposed in BreakerStatus for the dashboard.
	openCycleCount    int
	halfOpenRemaining int
	// halfOpenCycle identifies one HALF_OPEN window. A probe token carries the
	// cycle it was admitted in, so a late release from an older window cannot
	// return a slot to a newer one.
	halfOpenCycle uint64
	// halfOpenAt is when the last probe was admitted, used to detect a probe
	// that never reported back so the breaker cannot stall in HALF_OPEN.
	halfOpenAt  time.Time
	lastFailure time.Time
	// now is overridable in tests so time can be advanced without sleeping.
	now func() time.Time
}

// degradationThreshold is the failure count at which CLOSED becomes DEGRADED.
// It is 60% of the failure threshold, matching the upstream ratio.
func (b *Breaker) degradationThreshold() int {
	t := b.opts.FailureThreshold * 3 / 5
	if t < 1 {
		t = 1
	}
	return t
}

// State reports the current state.
func (b *Breaker) State() State {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state
}

// Allow reports whether a request may proceed, transitioning OPEN to HALF_OPEN
// once the (backed-off) reset timeout has elapsed.
func (b *Breaker) Allow() bool {
	allowed, _ := b.AllowProbe()
	return allowed
}

// ProbeToken identifies one admitted HALF_OPEN probe. Release returns its slot
// when the probe ended without an outcome; it is bound to the HALF_OPEN cycle
// it was admitted in, so a late release cannot free a slot in a later cycle.
type ProbeToken struct {
	breaker  *Breaker
	cycle    uint64
	released bool
}

// Release returns the probe slot without recording success or failure, for
// example because the client canceled the request. It is nil-safe and
// idempotent, and it does nothing once the breaker left the token's cycle.
func (p *ProbeToken) Release() {
	if p == nil || p.breaker == nil {
		return
	}
	b := p.breaker
	b.mu.Lock()
	defer b.mu.Unlock()
	if p.released {
		return
	}
	p.released = true
	if b.state != StateHalfOpen || b.halfOpenCycle != p.cycle {
		return
	}
	b.halfOpenRemaining++
}

// AllowProbe is Allow plus the HALF_OPEN probe token. Callers that can abandon
// a request before it reports an outcome release the token instead of leaving
// the breaker to time the probe out. A nil token means the request was not a
// probe.
func (b *Breaker) AllowProbe() (bool, *ProbeToken) {
	allowed, tok, opened := b.allowProbeLocked()
	if opened {
		fireOpen(b.name)
	}
	return allowed, tok
}

// allowProbeLocked is AllowProbe's body under mu. It reports whether the
// breaker opened, so the caller can notify after releasing mu.
func (b *Breaker) allowProbeLocked() (allowed bool, tok *ProbeToken, opened bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch b.state {
	case StateClosed, StateDegraded:
		return true, nil, false
	case StateOpen:
		if b.now().Sub(b.openedAt) >= b.effectiveTimeout() {
			b.transition(StateHalfOpen)
			b.halfOpenRemaining--
			return true, &ProbeToken{breaker: b, cycle: b.halfOpenCycle}, false
		}
		return false, nil, false
	case StateHalfOpen:
		if b.halfOpenRemaining > 0 {
			b.halfOpenRemaining--
			if b.halfOpenRemaining == 0 {
				b.halfOpenAt = b.now()
			}
			return true, &ProbeToken{breaker: b, cycle: b.halfOpenCycle}, false
		}
		// The admitted probe never reported an outcome (the caller returned
		// early, or the process stalled mid-request). Without this the breaker
		// would sit in HALF_OPEN forever admitting nothing. Treat the elapsed
		// reset timeout as the probe having failed to prove recovery.
		if b.now().Sub(b.halfOpenAt) >= b.effectiveTimeout() {
			b.openCycleCount++
			b.transition(StateOpen)
			return false, nil, true
		}
		return false, nil, false
	}
	return true, nil, false
}

// RecordSuccess reports a successful request, closing the breaker after a probe
// succeeds or a degraded provider recovers.
func (b *Breaker) RecordSuccess() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.recordSuccessLocked()
}

// recordSuccessLocked applies ordinary success accounting. Callers hold mu.
func (b *Breaker) recordSuccessLocked() {
	b.successCount++
	b.successStreak++
	switch b.state {
	case StateOpen:
		// A straggler admitted before the breaker opened must not alter its
		// state or failure streak; recovery goes through the probe.
		return
	case StateHalfOpen:
		// Only the admitted probe proves recovery. A straggler admitted before
		// the breaker opened must not close it; RecordProbeSuccess handles the
		// probe's own success.
		return
	case StateDegraded:
		// A success breaks the failure streak, so the next OPEN still needs a
		// full FailureThreshold of consecutive failures.
		b.failureCount = 0
		if b.successStreak >= b.opts.FailureThreshold {
			b.transition(StateClosed)
		}
	case StateClosed:
		b.failureCount = 0
	}
}

// RecordProbeSuccess reports a successful HALF_OPEN probe. It closes the
// breaker only when the token belongs to the current HALF_OPEN cycle, so a late
// success from an older probe cannot close a newer one. When the breaker has
// already left HALF_OPEN (an operator reset closed it), the success still gets
// ordinary accounting instead of being dropped.
func (b *Breaker) RecordProbeSuccess(p *ProbeToken) {
	if p == nil {
		b.RecordSuccess()
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if p.breaker != b {
		return
	}
	if b.state != StateHalfOpen {
		b.recordSuccessLocked()
		return
	}
	if p.cycle != b.halfOpenCycle {
		return
	}
	b.successCount++
	b.successStreak++
	p.released = true
	b.transition(StateClosed)
}

// RecordFailure reports a failed request. Callers must only pass failures that
// IsProviderFailureStatus accepted, or a transport error.
func (b *Breaker) RecordFailure() {
	b.mu.Lock()
	opened := b.recordFailureLocked()
	b.mu.Unlock()
	if opened {
		fireOpen(b.name)
	}
}

// recordFailureLocked applies failure accounting. Callers hold mu. It reports
// whether the breaker opened, so the caller can notify after unlocking.
func (b *Breaker) recordFailureLocked() (opened bool) {
	b.failureCount++
	b.successStreak = 0
	b.lastFailure = b.now()
	switch b.state {
	case StateHalfOpen:
		// The probe failed: reopen and back off further.
		b.openCycleCount++
		return b.transition(StateOpen)
	case StateOpen:
		return false
	}
	if b.failureCount >= b.opts.FailureThreshold {
		return b.transition(StateOpen)
	} else if b.failureCount >= b.degradationThreshold() && b.state == StateClosed {
		b.transition(StateDegraded)
	}
	return false
}

// RecordProbeFailure reports a failed HALF_OPEN probe. A failure from another
// request must not reopen a newer HALF_OPEN cycle, so the token must match the
// current cycle; failures arriving after the breaker left HALF_OPEN still get
// ordinary accounting.
func (b *Breaker) RecordProbeFailure(p *ProbeToken) {
	if p == nil {
		b.RecordFailure()
		return
	}
	b.mu.Lock()
	if p.breaker != b {
		b.mu.Unlock()
		return
	}
	if b.state == StateHalfOpen && p.cycle != b.halfOpenCycle {
		b.mu.Unlock()
		return
	}
	opened := b.recordFailureLocked()
	b.mu.Unlock()
	if opened {
		fireOpen(b.name)
	}
}

// transition moves to a new state and applies its bookkeeping. Callers hold mu.
// It reports whether the breaker opened, so the caller can fire the operator
// notification after releasing mu (the hook may re-enter the breaker or block
// on a DB/webhook, which would deadlock or stall every breaker operation).
func (b *Breaker) transition(next State) (opened bool) {
	b.state = next
	switch next {
	case StateOpen:
		b.openedAt = b.now()
		b.halfOpenRemaining = 0
		return true
	case StateHalfOpen:
		b.halfOpenCycle++
		b.halfOpenRemaining = b.opts.HalfOpenRequests
		b.halfOpenAt = b.now()
	case StateClosed:
		b.failureCount = 0
		b.successCount = 0
		b.successStreak = 0
		b.openCycleCount = 0
		b.openedAt = time.Time{}
	}
	return false
}

// onOpen is invoked when a breaker opens. It is a var so the wiring can attach
// an operator notification without importing the notifications package here
// (that would create an import cycle). nil by default = no notification, so the
// breaker's own behavior is unchanged when the hook is not wired.
var onOpen func(provider string, now time.Time)

// fireOpen runs the operator notification for a breaker that just opened. It
// must be called with b.mu released: the wired hook does synchronous DB/webhook
// work and may re-enter the breaker.
func fireOpen(provider string) {
	if onOpen != nil {
		onOpen(provider, time.Now())
	}
}

// effectiveTimeout is the reset timeout scaled by how many failed probe
// cycles have accumulated: every BackoffEscalationCount failures double it,
// capped at MaxBackoffMultiplier.
func (b *Breaker) effectiveTimeout() time.Duration {
	mult := 1.0
	if b.opts.BackoffEscalationCount > 0 {
		steps := b.openCycleCount / b.opts.BackoffEscalationCount
		for i := 0; i < steps && mult < b.opts.MaxBackoffMultiplier; i++ {
			mult *= 2
		}
	}
	if mult > b.opts.MaxBackoffMultiplier {
		mult = b.opts.MaxBackoffMultiplier
	}
	return time.Duration(float64(b.opts.ResetTimeout) * mult)
}

// RetryAfter is how long until the breaker admits a probe, or 0 when it is not
// OPEN.
func (b *Breaker) RetryAfter() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state != StateOpen {
		return 0
	}
	remaining := b.effectiveTimeout() - b.now().Sub(b.openedAt)
	if remaining < 0 {
		return 0
	}
	return remaining
}

// Reset forces the breaker closed. Used by the dashboard and tests.
func (b *Breaker) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.transition(StateClosed)
}

// BreakerStatus is a snapshot for the dashboard.
type BreakerStatus struct {
	Name         string `json:"name"`
	State        State  `json:"state"`
	FailureCount int    `json:"failureCount"`
	SuccessCount int    `json:"successCount"`
	RetryAfterMs int64  `json:"retryAfterMs"`
	OpenedAt     string `json:"openedAt,omitempty"`
	// OpenCycleCount is how many OPEN→HALF_OPEN→OPEN probe cycles have failed
	// since the breaker last closed — the backoff escalation level.
	OpenCycleCount int `json:"openCycleCount,omitempty"`
}

// Status returns a snapshot of the breaker.
func (b *Breaker) Status() BreakerStatus {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := BreakerStatus{
		Name:           b.name,
		State:          b.state,
		FailureCount:   b.failureCount,
		SuccessCount:   b.successCount,
		OpenCycleCount: b.openCycleCount,
	}
	if b.state == StateOpen {
		remaining := b.effectiveTimeout() - b.now().Sub(b.openedAt)
		if remaining > 0 {
			st.RetryAfterMs = remaining.Milliseconds()
		}
		st.OpenedAt = b.openedAt.UTC().Format(time.RFC3339)
	}
	return st
}

// registry holds one breaker per provider key. A single mutex guards the map;
// individual breakers lock themselves.
var (
	registryMu sync.Mutex
	registry   = map[string]*Breaker{}
)

// BreakerFor returns the breaker for a provider, creating it on first use with
// the given options. Later calls do not change an existing breaker's options,
// so a provider's threshold stays stable once it has state.
func BreakerFor(provider string, opts BreakerOptions) *Breaker {
	registryMu.Lock()
	defer registryMu.Unlock()
	if b, ok := registry[provider]; ok {
		return b
	}
	b := &Breaker{
		name:  provider,
		opts:  opts.withDefaults(),
		state: StateClosed,
		now:   time.Now,
	}
	registry[provider] = b
	return b
}

// AllBreakerStatuses returns a snapshot of every breaker, for the dashboard.
func AllBreakerStatuses() []BreakerStatus {
	registryMu.Lock()
	breakers := make([]*Breaker, 0, len(registry))
	for _, b := range registry {
		breakers = append(breakers, b)
	}
	registryMu.Unlock()
	out := make([]BreakerStatus, 0, len(breakers))
	for _, b := range breakers {
		out = append(out, b.Status())
	}
	return out
}

// ResetAllBreakers closes every breaker. Used by the dashboard and tests.
func ResetAllBreakers() {
	registryMu.Lock()
	breakers := make([]*Breaker, 0, len(registry))
	for _, b := range registry {
		breakers = append(breakers, b)
	}
	registryMu.Unlock()
	for _, b := range breakers {
		b.Reset()
	}
}

// SetOnOpen wires the operator-facing notification that fires when a breaker
// opens (A6). Passing nil disables it (the default, opt-in-off state).
func SetOnOpen(fn func(provider string, now time.Time)) {
	onOpen = fn
}
