// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package notifications

import (
	"testing"
	"time"
)

// TestStopBeforeStartAndTwice pins that Stop is safe before Start (it used to
// block forever on doneCh) and idempotent (the second call used to panic on a
// closed stopCh).
func TestStopBeforeStartAndTwice(t *testing.T) {
	s := NewScanner(nil)

	first := make(chan struct{})
	go func() {
		s.Stop()
		close(first)
	}()
	select {
	case <-first:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop before Start did not return")
	}

	s.Start()
	stopped := make(chan struct{})
	go func() {
		s.Stop()
		s.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop did not return after Start")
	}
}
