// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

import (
	"sync"
	"sync/atomic"
	"testing"
)

// TestGeminiWebWarnedNoAtIsAtomic pins the once-per-session no-at warning to an
// atomic decision.
//
// streamTurn runs per turn, while geminiWebSessions hands every turn of one
// credential the same geminiWebSession: a plain read-then-write of warnedNoAt is
// a data race between those turns. The race detector needs cgo and is not
// available on every build host, so the property is asserted directly: the flag
// must expose a compare-and-swap, and concurrent turns must yield exactly one
// winner.
func TestGeminiWebWarnedNoAtIsAtomic(t *testing.T) {
	session := &geminiWebSession{}
	swapper, ok := any(&session.warnedNoAt).(interface{ CompareAndSwap(old, new bool) bool })
	if !ok {
		t.Fatalf("warnedNoAt is %T; turns share one session, so it must be an atomic.Bool", &session.warnedNoAt)
	}

	var winners atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if swapper.CompareAndSwap(false, true) {
				winners.Add(1)
			}
		}()
	}
	wg.Wait()
	if got := winners.Load(); got != 1 {
		t.Fatalf("the no-at warning fired %d times; want exactly once per session", got)
	}
}
