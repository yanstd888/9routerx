package executor

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"9routerx/proxy/internal/constants"
)

// TestDeepSeekDrainBoundsUpstreamBytes drives a stream larger than the
// upstream body cap through the drain path: without an io.LimitReader the
// accumulator keeps every fragment, so the retained content grows with the
// upstream's stream length.
func TestDeepSeekDrainBoundsUpstreamBytes(t *testing.T) {
	line := fmt.Sprintf("data: {\"p\":\"response/fragments/-1/content\",\"o\":\"APPEND\",\"v\":%q}\n\n",
		strings.Repeat("x", 1000))
	body := strings.Repeat(line, (16<<20)/len(line))

	accumulator := newDeepSeekStreamAccumulator("deepseek-chat")
	if err := deepSeekDrain(strings.NewReader(body), accumulator); err != nil {
		t.Fatalf("drain: %v", err)
	}
	if got := accumulator.content.Len(); got > int(constants.MaxUpstreamBodyBytes) {
		t.Fatalf("accumulated %d content bytes from a %d-byte upstream, want at most %d",
			got, len(body), constants.MaxUpstreamBodyBytes)
	}
}

// TestDeepSeekDeleteQueueBoundsPending queues more retirements than the cap:
// the oldest entries must be dropped so the queue cannot grow without bound.
func TestDeepSeekDeleteQueueBoundsPending(t *testing.T) {
	q := &deepSeekDeleteQueue{}
	previousBatch, previousWindow := deepSeekDeleteBatchSize, deepSeekDeleteWindow
	deepSeekDeleteBatchSize = func() int { return 1 << 30 }
	deepSeekDeleteWindow = func() time.Duration { return time.Hour }
	t.Cleanup(func() {
		deepSeekDeleteBatchSize, deepSeekDeleteWindow = previousBatch, previousWindow
		q.mu.Lock()
		if q.timer != nil {
			q.timer.Stop()
		}
		q.mu.Unlock()
	})

	const extra = 10
	for i := 0; i < deepSeekDeleteQueueMax+extra; i++ {
		q.add(deepSeekDeleteQueueEntry{sessionID: fmt.Sprintf("s-%d", i)})
	}

	q.mu.Lock()
	defer q.mu.Unlock()
	if got := len(q.pending); got > deepSeekDeleteQueueMax {
		t.Fatalf("queue holds %d entries, want at most %d", got, deepSeekDeleteQueueMax)
	}
	if got := q.pending[0].sessionID; got != fmt.Sprintf("s-%d", extra) {
		t.Fatalf("oldest entry = %q, want the evicted head at s-%d", got, extra)
	}
	if got := q.pending[len(q.pending)-1].sessionID; got != fmt.Sprintf("s-%d", deepSeekDeleteQueueMax+extra-1) {
		t.Fatalf("newest entry = %q, want the last added", got)
	}
}
