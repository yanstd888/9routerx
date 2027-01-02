// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package middleware

import (
	"strconv"
	"testing"
	"time"
)

// TestEvictionTriggersWithoutWindows pins that keys which only touch the
// concurrency or TPM maps are still bounded: the sweep used to trigger on the
// RPM window map alone, so a fleet of concurrency-only keys grew forever.
func TestEvictionTriggersWithoutWindows(t *testing.T) {
	rl := NewRateLimiter(time.Minute)
	rl.maxKeys = 10
	for i := 0; i < 100; i++ {
		key := "k" + strconv.Itoa(i)
		rl.active[key] = new(int32)
		rl.tokens[key] = &tokenBucket{}
	}
	rl.active["keep"] = new(int32)

	rl.mu.Lock()
	rl.evictIfNeededLocked("keep")
	rl.mu.Unlock()

	target := rl.maxKeys * 9 / 10
	if got := len(rl.active); got > target {
		t.Errorf("active map = %d entries, want <= %d", got, target)
	}
	if got := len(rl.tokens); got > target {
		t.Errorf("tokens map = %d entries, want <= %d", got, target)
	}
	if _, ok := rl.active["keep"]; !ok {
		t.Error("eviction dropped the admitting key")
	}
}
