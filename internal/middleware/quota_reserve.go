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
	byKey map[string]int
}

// activeReservations is the process-wide reservation counter the quota check
// uses. One instance shared across requests so concurrent admissions contend on
// the same counter.
var activeReservations = &quotaReservations{byKey: map[string]int{}}

// reserveQuotaToken atomically claims one token against a key's lifetime quota.
// It returns false when the key has no budget left, in which case the caller
// writes the 403. The reservation is in-memory and process-local, matching the
// short-TTL cached spend read it guards: it prevents the concurrent
// over-admission window without adding a ledger write to the hot path.
func reserveQuotaToken(keyID string, quota, used int) bool {
	if quota <= 0 {
		return false
	}
	activeReservations.mu.Lock()
	defer activeReservations.mu.Unlock()
	taken := activeReservations.byKey[keyID]
	if used+taken >= quota {
		return false
	}
	activeReservations.byKey[keyID] = taken + 1
	return true
}
