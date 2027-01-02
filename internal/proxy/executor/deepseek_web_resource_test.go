package executor

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/constants"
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

// TestDeepSeekDeleteQueueRearmsAfterTimerFiresDuringFlush holds one flush on a
// blocking delete, queues another session and lets its window timer fire while
// that flush is still running. The fired timer's callback is absorbed by the
// in-flight flush, so the end of that flush must still schedule a wakeup for
// the queued entry: a non-nil timer is not proof a timer is armed.
func TestDeepSeekDeleteQueueRearmsAfterTimerFiresDuringFlush(t *testing.T) {
	q := &deepSeekDeleteQueue{}
	previousBatch, previousWindow, previousGap := deepSeekDeleteBatchSize, deepSeekDeleteWindow, deepSeekDeleteGap
	var windowMu sync.Mutex
	window := time.Hour
	deepSeekDeleteBatchSize = func() int { return 1 << 30 }
	deepSeekDeleteWindow = func() time.Duration {
		windowMu.Lock()
		defer windowMu.Unlock()
		return window
	}
	deepSeekDeleteGap = func() time.Duration { return 0 }
	t.Cleanup(func() {
		deepSeekDeleteBatchSize, deepSeekDeleteWindow, deepSeekDeleteGap = previousBatch, previousWindow, previousGap
		q.mu.Lock()
		if q.timer != nil {
			q.timer.Stop()
		}
		q.mu.Unlock()
	})

	firstDelete := make(chan struct{})
	releaseFirst := make(chan struct{})
	var deletes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v0/users/current":
			_, _ = w.Write([]byte(`{"code":0,"data":{"biz_data":{"token":"access-token-1"}}}`))
		case "/api/v0/chat_session/delete":
			if deletes.Add(1) == 1 {
				close(firstDelete)
				<-releaseFirst
			}
			_, _ = w.Write([]byte(`{"code":0}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	userToken := fmt.Sprintf("user-token-queue-%d", time.Now().UnixNano())
	turn := newDeepSeekTurn(server.Client(), server.URL+deepSeekCompletionPath, deepSeekStealth{
		enabled:        true,
		maxConcurrency: 1,
	})
	entry := func(sessionID string) deepSeekDeleteQueueEntry {
		return deepSeekDeleteQueueEntry{turn: turn, userToken: userToken, sessionID: sessionID}
	}

	q.add(entry("first"))
	flushed := make(chan struct{})
	go func() {
		defer close(flushed)
		q.flush(context.Background())
	}()

	select {
	case <-firstDelete:
	case <-time.After(2 * time.Second):
		t.Fatal("first queued delete never started")
	}

	// The flush cleared the queue's timer when it started, so this entry arms a
	// short window timer. Let it fire while the flush is blocked, so its
	// callback is absorbed by the in-flight flush.
	windowMu.Lock()
	window = 10 * time.Millisecond
	windowMu.Unlock()
	q.add(entry("second"))
	time.Sleep(100 * time.Millisecond)

	close(releaseFirst)
	select {
	case <-flushed:
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight flush never finished")
	}

	deadline := time.Now().Add(2 * time.Second)
	for deletes.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := deletes.Load(); got != 2 {
		t.Fatalf("session deletes = %d, want 2: the entry queued while a flush was in flight must be retired without another add", got)
	}
}
