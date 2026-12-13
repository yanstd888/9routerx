// 9RouterX — port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestFreepiConversationAffinity pins FreePI's 24-hour conversation affinity:
// a conversation id keeps the same account fingerprint until the TTL expires,
// and a different conversation gets its own pin. Without this, switching
// accounts mid-conversation answers 403 "belongs to another free-pi".
func TestFreepiConversationAffinity(t *testing.T) {
	now := time.Unix(1000, 0)
	a := newFreepiAffinity(24*time.Hour, func() time.Time { return now })
	if got := a.Pin("conv-1", "acct-a"); got != "acct-a" {
		t.Fatalf("first pin = %q", got)
	}
	if got := a.Pin("conv-1", "acct-b"); got != "acct-a" {
		t.Fatalf("affinity broke: got %q, want acct-a", got)
	}
	if got := a.Pin("conv-2", "acct-b"); got != "acct-b" {
		t.Fatalf("distinct conversation = %q", got)
	}
	now = now.Add(23 * time.Hour)
	if got := a.Pin("conv-1", "acct-b"); got != "acct-a" {
		t.Fatalf("affinity broke inside TTL: %q", got)
	}
	now = now.Add(2 * time.Hour)
	if got := a.Pin("conv-1", "acct-b"); got != "acct-b" {
		t.Fatalf("affinity did not expire after 24h: %q", got)
	}
}

// TestFreepiAffinityBoundsPins pins more conversations than the map may hold:
// expired entries and then the oldest pins must be evicted, and a long id must
// not be stored whole.
func TestFreepiAffinityBoundsPins(t *testing.T) {
	now := time.Unix(1000, 0)
	a := newFreepiAffinity(24*time.Hour, func() time.Time { return now })
	for i := 0; i < freepiAffinityMaxPins+10; i++ {
		now = now.Add(time.Millisecond)
		a.Pin(fmt.Sprintf("conv-%d", i), "acct")
	}
	if got := len(a.pins); got > freepiAffinityMaxPins {
		t.Fatalf("affinity holds %d pins, want at most %d", got, freepiAffinityMaxPins)
	}
	if _, ok := a.pins["conv-0"]; ok {
		t.Fatal("the oldest pin was not evicted")
	}
	if _, ok := a.pins[fmt.Sprintf("conv-%d", freepiAffinityMaxPins+9)]; !ok {
		t.Fatal("the newest pin was evicted")
	}

	a.Pin(strings.Repeat("x", freepiAffinityMaxIDLen*2), "acct")
	for id := range a.pins {
		if len(id) > freepiAffinityMaxIDLen {
			t.Fatalf("stored a %d-byte conversation id, want at most %d", len(id), freepiAffinityMaxIDLen)
		}
	}
}
