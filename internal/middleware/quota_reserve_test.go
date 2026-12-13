// 9routerx — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"9routerx/proxy/internal/models"
)

// TestReserveQuotaToken_NConcurrentNeverOverAdmits pins the F-R1 fix: N
// goroutines racing to reserve from a quota of Q, starting from a spend of
// `used`, must never admit more than Q-used total regardless of scheduling.
func TestReserveQuotaToken_NConcurrentNeverOverAdmits(t *testing.T) {
	const quota = 10
	const used = 0
	const goroutines = 50

	var admitted int
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if reserveQuotaToken("key-concurrent", quota, used, 1) {
				mu.Lock()
				admitted++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if admitted > quota-used {
		t.Fatalf("admitted %d from a quota of %d (over-admission)", admitted, quota)
	}
	if admitted != quota-used {
		t.Fatalf("admitted %d, want exactly %d (quota minus used)", admitted, quota-used)
	}
}

// TestReserveQuotaToken_ZeroQuotaAdmitsNothing pins that a zero quota admits
// nothing at all.
func TestReserveQuotaToken_ZeroQuotaAdmitsNothing(t *testing.T) {
	if reserveQuotaToken("key-zero", 0, 0, 1) {
		t.Fatal("zero quota admitted a request, want refusal")
	}
}

// TestReserveQuotaToken_ResetPerKey pins that reservations are keyed per API key,
// so one key's admissions never consume another key's quota. The per-key map is
// seeded through the exported reservation call, then reset via the package var.
func TestReserveQuotaToken_ResetPerKey(t *testing.T) {
	activeReservations.mu.Lock()
	activeReservations.byKey = map[string]quotaReservation{}
	activeReservations.mu.Unlock()

	if !reserveQuotaToken("key-a", 5, 0, 1) {
		t.Fatal("key-a first admission refused")
	}
	if !reserveQuotaToken("key-b", 5, 0, 1) {
		t.Fatal("key-b first admission refused by key-a's reservation")
	}
}

// resetQuotaReservations drops the process-wide reservation state so one test
// cannot inherit another's holds.
func resetQuotaReservations() {
	activeReservations.mu.Lock()
	activeReservations.byKey = map[string]quotaReservation{}
	activeReservations.mu.Unlock()
}

// quotaOutstanding reports the tokens still reserved for keyID against a spend
// of usedNow.
func quotaOutstanding(keyID string, usedNow int) int {
	activeReservations.mu.Lock()
	defer activeReservations.mu.Unlock()
	return activeReservations.outstandingLocked(keyID, usedNow)
}

// TestQuotaReservesPromptSize pins the reservation to the request's token cost:
// a key near its lifetime quota must not admit an arbitrarily large prompt
// because the reservation only ever holds one token.
func TestQuotaReservesPromptSize(t *testing.T) {
	InvalidateTokenUsageCache()
	resetQuotaReservations()

	rl := NewRateLimiter(time.Minute)
	served := false
	handler := RequireRateLimit(rl, nil, stubUsage{tokens: 0})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served = true
		w.WriteHeader(http.StatusOK)
	}))

	body := `{"model":"m","messages":[{"role":"user","content":"` + strings.Repeat("x", 4000) + `"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req = req.WithContext(withAPIKey(req, &models.APIKey{ID: "k-prompt-size", TokenQuota: new(100)}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if served {
		t.Fatal("served a ~1000-token prompt against a 100-token quota; the reservation did not cover the prompt")
	}
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

// TestQuotaReservationReleasedWhenLaterGateRefuses pins that a reservation
// taken by the quota check is given back when a later gate (here TPM) refuses
// the request: a never-released hold shrinks the key's usable quota until an
// operator resets it.
func TestQuotaReservationReleasedWhenLaterGateRefuses(t *testing.T) {
	InvalidateTokenUsageCache()
	resetQuotaReservations()

	rl := NewRateLimiter(time.Minute)
	handler := RequireRateLimit(rl, nil, stubUsage{tokens: 0})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	body := `{"messages":[{"role":"user","content":"` + strings.Repeat("x", 400) + `"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	key := &models.APIKey{ID: "k-release-refuse", TokenQuota: new(1000000), RateLimitTPM: new(1)}
	req = req.WithContext(withAPIKey(req, key))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429 from the TPM gate", rec.Code)
	}
	if left := quotaOutstanding(key.ID, 0); left != 0 {
		t.Fatalf("%d tokens still reserved after the TPM gate refused the request", left)
	}
}

// TestQuotaReservationReleasedWhenNoUsageRecorded pins the non-metered path:
// a route that serves without writing a usage row (a read-only /v1 call) must
// not leave its reservation behind.
func TestQuotaReservationReleasedWhenNoUsageRecorded(t *testing.T) {
	InvalidateTokenUsageCache()
	resetQuotaReservations()

	rl := NewRateLimiter(time.Minute)
	handler := RequireRateLimit(rl, nil, stubUsage{tokens: 0})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	body := `{"messages":[{"role":"user","content":"` + strings.Repeat("x", 400) + `"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	key := &models.APIKey{ID: "k-release-nometer", TokenQuota: new(1000000)}
	req = req.WithContext(withAPIKey(req, key))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if left := quotaOutstanding(key.ID, 0); left != 0 {
		t.Fatalf("%d tokens still reserved after a request that recorded no usage", left)
	}
}
