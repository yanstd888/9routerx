// 9routerx — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package middleware

import (
	"sync"
	"testing"
)

// TestReserveQuotaToken_NConcurrentNeverOverAdmits pins the F-R1 fix: N
// goroutines racing to reserve from a quota of Q, starting from a spend of
// `used`, must never admit more than Q-used total regardless of scheduling.
func TestReserveQuotaToken_NConcurrentNeverOverAdmits(t *testing.T) {
	const quota = 10
	const used = 0
	const goroutines = 50
	const perAdmission = 1

	var admitted int
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if reserveQuotaToken("key-concurrent", quota, used) {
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
	if reserveQuotaToken("key-zero", 0, 0) {
		t.Fatal("zero quota admitted a request, want refusal")
	}
}

// TestReserveQuotaToken_ResetPerKey pins that reservations are keyed per API key,
// so one key's admissions never consume another key's quota. The per-key map is
// seeded through the exported reservation call, then reset via the package var.
func TestReserveQuotaToken_ResetPerKey(t *testing.T) {
	activeReservations.mu.Lock()
	activeReservations.byKey = map[string]int{}
	activeReservations.mu.Unlock()

	if !reserveQuotaToken("key-a", 5, 0) {
		t.Fatal("key-a first admission refused")
	}
	if !reserveQuotaToken("key-b", 5, 0) {
		t.Fatal("key-b first admission refused by key-a's reservation")
	}
}
