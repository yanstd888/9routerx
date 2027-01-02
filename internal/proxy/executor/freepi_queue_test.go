// 9RouterX — port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

import (
	"context"
	json "encoding/json/v2"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestFreepiTokenQueueSerializes pins FreePI's single-concurrency contract:
// two requests for the same token never hold the slot at the same time, and a
// cancelled waiter frees its place without blocking the holder.
func TestFreepiTokenQueueSerializes(t *testing.T) {
	q := newFreepiTokenQueue(500 * time.Millisecond)
	var active, peak atomic.Int32
	release := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)
	for i := 0; i < 2; i++ {
		go func() {
			defer wg.Done()
			unlock, err := q.Acquire(context.Background(), "token-a")
			if err != nil {
				t.Errorf("acquire: %v", err)
				return
			}
			cur := active.Add(1)
			for {
				max := peak.Load()
				if cur <= max || peak.CompareAndSwap(max, cur) {
					break
				}
			}
			<-release
			active.Add(-1)
			unlock()
		}()
	}
	// Wait until one holder is active and the second is queued.
	deadline := time.Now().Add(2 * time.Second)
	for peak.Load() < 1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if got := peak.Load(); got != 1 {
		t.Fatalf("peak concurrent holders = %d, want 1", got)
	}
}

// TestFreepiTokenQueueSweepKeepsWaiterSlot pins the sweep/waiter race: a
// waiter that already resolved the token's channel but has not yet parked in
// Acquire's select must not lose the released permit to housekeeping.
func TestFreepiTokenQueueSweepKeepsWaiterSlot(t *testing.T) {
	q := newFreepiTokenQueue(time.Second)
	unlock, err := q.Acquire(context.Background(), "token")
	if err != nil {
		t.Fatal(err)
	}
	// The waiter has its channel from slot() but has not reached the select.
	s := q.slot("token")
	unlock()
	q.sweep(map[string]bool{})
	select {
	case <-s:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("sweep stole the released permit: waiter stays blocked until waitMax")
	}
}

func TestFreepiTokenQueueDistinctTokens(t *testing.T) {
	q := newFreepiTokenQueue(500 * time.Millisecond)
	u1, err := q.Acquire(context.Background(), "a")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	u2, err := q.Acquire(ctx, "b")
	if err != nil {
		t.Fatalf("distinct token should not block: %v", err)
	}
	u1()
	u2()
}

func TestFreepiClampMaxTokens(t *testing.T) {
	cases := []struct {
		in   string
		key  string
		want int
	}{
		{`{"model":"particle","max_tokens":30}`, "max_tokens", 256},
		{`{"model":"particle","max_completion_tokens":60}`, "max_completion_tokens", 256},
		{`{"model":"particle","max_tokens":1000}`, "max_tokens", 1000},
		{`{"model":"particle"}`, "", 0},
	}
	for _, tc := range cases {
		out, key, raised := clampFreepiMaxTokens([]byte(tc.in), 256, 4096)
		if tc.key == "" {
			if raised {
				t.Errorf("%s: unexpected raise", tc.in)
			}
			continue
		}
		if tc.want == 256 && !raised {
			t.Errorf("%s: expected raise", tc.in)
		}
		if tc.want != 256 && raised {
			t.Errorf("%s: unexpected raise", tc.in)
		}
		var doc map[string]any
		if err := json.Unmarshal(out, &doc); err != nil {
			t.Fatal(err)
		}
		if got, _ := doc[tc.key].(float64); int(got) != tc.want {
			t.Errorf("%s: %s = %v, want %d", tc.in, tc.key, got, tc.want)
		}
		_ = key
	}
}
