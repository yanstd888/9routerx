// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package resilience

import (
	"testing"
	"time"
)

// TestOnOpenHookRunsOutsideLock pins triage 379: the onOpen hook must run with
// the breaker's mutex released. The wired hook does synchronous DB/webhook work
// and may re-enter the breaker, so holding mu across it would deadlock or stall
// every breaker operation.
func TestOnOpenHookRunsOutsideLock(t *testing.T) {
	b := BreakerFor("prov-lock", BreakerOptions{FailureThreshold: 3})
	orig := onOpen
	t.Cleanup(func() { onOpen = orig })

	hookState := make(chan State, 1)
	onOpen = func(_ string, _ time.Time) {
		// State() takes mu: this deadlocks if the hook still runs under it.
		hookState <- b.State()
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < b.opts.FailureThreshold; i++ {
			b.RecordFailure()
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("RecordFailure deadlocked: onOpen ran while the breaker mutex was held")
	}
	if got := <-hookState; got != StateOpen {
		t.Errorf("state seen by hook = %v, want OPEN", got)
	}
}

// TestSlowOnOpenHookDoesNotBlockOtherBreakerOps pins the other half of 379: a
// slow hook must not block breaker calls from other goroutines.
func TestSlowOnOpenHookDoesNotBlockOtherBreakerOps(t *testing.T) {
	b := BreakerFor("prov-slow", BreakerOptions{FailureThreshold: 3})
	orig := onOpen
	t.Cleanup(func() { onOpen = orig })

	release := make(chan struct{})
	inHook := make(chan struct{})
	onOpen = func(_ string, _ time.Time) {
		close(inHook)
		<-release
	}

	go func() {
		for i := 0; i < b.opts.FailureThreshold; i++ {
			b.RecordFailure()
		}
	}()
	<-inHook

	allowDone := make(chan struct{})
	go func() {
		defer close(allowDone)
		b.Allow()
	}()
	select {
	case <-allowDone:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("Allow blocked while a slow onOpen hook was running")
	}
	close(release)
}
