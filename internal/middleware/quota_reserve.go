// 9routerx — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package middleware

import "sync"

// quotaReservations tracks, per API key, how many tokens have already been
// reserved against a quota in this process. It closes the F-R1 TOCTOU:
// quotaCheck reads a cached spend and admits on `used < quota`, but two
// concurrent requests both observe the same `used` and are both admitted, so a
// key can exceed its quota under concurrency. The reservation is the atomic half
// that prevents that.
type quotaReservations struct {
	mu    sync.Mutex
	byKey map[string]quotaReservation
}

// quotaReservation is one key's held reservation. It stores the admitted
// request's count AND the cached spend (`used`) it was admitted against, so the
// reservation can be reconciled against the key's CURRENT spend without any
// cross-package wiring: once the cached spend climbs past the baseline, the
// usage row that produced it has consumed the reservation.
type quotaReservation struct {
	count    int
	baseline int
}

// activeReservations is the process-wide reservation state the quota check uses.
// One instance shared across requests so concurrent admissions contend on the
// same counter.
var activeReservations = &quotaReservations{byKey: map[string]quotaReservation{}}

// outstandingLocked reports how many reserved tokens are still held for keyID
// given the key's CURRENT cached spend. Must run under activeReservations.mu.
//
// A reservation taken when the key had spent `baseline` is consumed by every
// token of recorded usage past that baseline. Clamping the consumed amount at
// zero is what makes a quota reset free the key: a reset rewinds the cached
// spend to 0 (a new usageHistory mark), so the old reservation's baseline is
// never reached again and the whole reservation evaporates instead of locking a
// just-reset key out — the failure the integration suite caught in the first
// cut, which drained nothing.
func (q *quotaReservations) outstandingLocked(keyID string, usedNow int) int {
	r, ok := q.byKey[keyID]
	if !ok {
		return 0
	}
	consumed := usedNow - r.baseline
	if consumed < 0 {
		consumed = 0
	}
	out := r.count - consumed
	if out < 0 {
		out = 0
	}
	return out
}

// reserveQuotaToken atomically claims amount tokens against a key's lifetime
// quota. It returns false when the key has no quota left to admit a request, in
// which case the caller writes the 403.
//
// amount is the request's own token cost (the prompt estimate), not a constant:
// holding one token per request would let N concurrent large prompts all pass
// `used < quota` and overrun the quota N times. The admission itself stays the
// documented one - a key that has not spent its quota is admitted even if this
// single request may overshoot it (the integration suite pins that: "a budget
// of one token: any real completion blows straight through it") - while the
// reservation makes the in-flight requests visible to the next admission.
//
// Reconciliation is implicit: the admission's baseline is the spend it saw, so a
// later call that observes a higher spend automatically drains the consumed
// portion. A request that is refused after this point, or that records no
// usage, gives its share back through releaseQuotaTokens.
func reserveQuotaToken(keyID string, quota, used, amount int) bool {
	if quota <= 0 {
		return false
	}
	if amount < 1 {
		amount = 1
	}
	activeReservations.mu.Lock()
	defer activeReservations.mu.Unlock()
	if used+activeReservations.outstandingLocked(keyID, used) >= quota {
		return false
	}
	prev := activeReservations.byKey[keyID]
	// Fold a prior, still-open reservation for this key into the new one. When
	// the spend is already past the prior baseline its reservation has been
	// consumed; start fresh rather than summing two disjoint windows.
	prevCount := prev.count
	if used > prev.baseline {
		prevCount -= used - prev.baseline
		if prevCount < 0 {
			prevCount = 0
		}
	}
	activeReservations.byKey[keyID] = quotaReservation{count: prevCount + amount, baseline: used}
	return true
}

// releaseQuotaTokens gives back amount reserved tokens for keyID. It is called
// for a request that was refused after the quota check, or that ended without
// recording any usage (a read-only route), so the reservation does not linger
// and shrink the key's usable quota until an operator resets it.
func releaseQuotaTokens(keyID string, amount int) {
	if keyID == "" || amount <= 0 {
		return
	}
	activeReservations.mu.Lock()
	defer activeReservations.mu.Unlock()
	r, ok := activeReservations.byKey[keyID]
	if !ok {
		return
	}
	r.count -= amount
	if r.count <= 0 {
		delete(activeReservations.byKey, keyID)
		return
	}
	activeReservations.byKey[keyID] = r
}

// quotaHold is one admitted request's share of a key's quota reservation. It is
// settled once the turn's real usage is known, or released when the request
// ends without producing any, so every admitted request ends exactly one way.
type quotaHold struct {
	mu       sync.Mutex
	keyID    string
	reserved int
	done     bool
}

// settle reconciles the hold with the turn's recorded usage. Recorded spend
// consumes the reservation through the baseline reconciliation, so only the
// part the turn did not spend is handed back here.
func (h *quotaHold) settle(actual int) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.done {
		return
	}
	h.done = true
	if actual < h.reserved {
		releaseQuotaTokens(h.keyID, h.reserved-actual)
	}
}

// releaseIfUnsettled hands the whole hold back when no usage was recorded for
// the request: a refusal after the quota check, a route that writes no usage
// row, or an upstream failure.
func (h *quotaHold) releaseIfUnsettled() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.done {
		return
	}
	h.done = true
	releaseQuotaTokens(h.keyID, h.reserved)
}

// ClearQuotaReservation drops every held reservation for a key. Called on a
// quota reset as belt-and-braces: the baseline reconciliation already frees a
// reset key (its spend rewinds below any baseline), so this only guarantees it
// and makes the intent explicit at the reset site.
func ClearQuotaReservation(keyID string) {
	if keyID == "" {
		return
	}
	activeReservations.mu.Lock()
	defer activeReservations.mu.Unlock()
	delete(activeReservations.byKey, keyID)
}
