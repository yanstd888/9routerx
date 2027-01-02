// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	"os"
)

// RefreshDeferralEnabled reports whether auth refresh deferral (A7) is on.
// Default OFF: an unset variable keeps the current blocking RunRefresh behavior
// byte-identical.
func RefreshDeferralEnabled() bool {
	return os.Getenv("9ROUTERX_REFRESH_DEFERRAL") == "1"
}

// RunRefreshDeferred is the A7 deferral variant of RunRefresh. Instead of a
// caller queuing on the connection's refresh mutex while another goroutine
// performs the exchange, it tries the lock once:
//
//   - gate OFF, or TryLock won: this caller runs the exchange itself exactly as
//     the blocking path does (RunRefresh), so the wire behavior is unchanged.
//   - TryLock lost (a refresh is already in-flight): this caller returns
//     immediately with the token it ARRIVED with and does not wait — the
//     in-flight winner completes the exchange and persists it, and the next
//     request adopts the fresh token via the existing adoption path.
//
// The iFlow/Kiro passthrough is preserved: a caller that keeps its own
// credential is never handed the stored token. The 60s IsExpired grace means the
// non-waiting caller still carries a valid token, not a dead one.
func RunRefreshDeferred(connectionID string, deferralOn bool, needsFn func() (bool, error), refreshFn func() (string, error)) RefreshOutcome {
	if connectionID == "" {
		needs, err := needsFn()
		if err != nil || !needs {
			return RefreshOutcome{Err: err, Led: true}
		}
		token, rerr := refreshFn()
		return RefreshOutcome{Token: token, Err: rerr, Led: true}
	}

	slot := SlotFor(connectionID)

	// Deferred mode: try the lock without blocking.
	if deferralOn {
		if !slot.Mu.TryLock() {
			// A refresh is already in-flight for this connection. Hand back the
			// caller's own arrival token without waiting (Led=false marks that
			// this caller did not perform the exchange).
			return RefreshOutcome{Led: false}
		}
		defer slot.Mu.Unlock()
		needs, err := needsFn()
		if err != nil || !needs {
			// Token is already fresh (another goroutine refreshed while we
			// held the lock) or this caller arrived with a valid credential.
			// Return no token, exactly like RunRefresh's leader path: the
			// caller keeps its own credential and its adoption path decides
			// whether the stored token is safe to use (iFlow/Kiro sign with
			// their own apiKey-style secret and must never be handed it).
			return RefreshOutcome{Err: err, Led: true}
		}
		token, rerr := refreshFn()
		slot.Token = token
		slot.Err = rerr
		return RefreshOutcome{Token: token, Err: rerr, Led: true}
	}

	// Blocking mode: the current path, byte-identical.
	return RunRefresh(connectionID, needsFn, refreshFn)
}
