// 9RouterX — port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"
)

// freepiAffinity pins a conversation id to one account fingerprint for 24h.
// FreePI rejects a turn served by a different account mid-conversation with
// 403 "belongs to another free-pi"; the pin prevents that without touching
// routing's cache-optimized strategy (which keys on prompt prefix, not on the
// caller's conversation id).
type freepiAffinity struct {
	mu   sync.Mutex
	ttl  time.Duration
	now  func() time.Time
	pins map[string]freepiPin
}

type freepiPin struct {
	account string
	expires time.Time
}

const (
	// freepiAffinityMaxPins bounds the pins. The conversation ids are supplied
	// by the client, so an honest client's few conversations must not be the
	// only thing keeping the map small.
	freepiAffinityMaxPins = 4096
	// freepiAffinityMaxIDLen is the longest conversation id stored as-is;
	// longer ones are stored as their hash.
	freepiAffinityMaxIDLen = 256
)

func newFreepiAffinity(ttl time.Duration, now func() time.Time) *freepiAffinity {
	if now == nil {
		now = time.Now
	}
	return &freepiAffinity{ttl: ttl, now: now, pins: make(map[string]freepiPin)}
}

// Pin returns the account already bound to conversation, or binds candidate
// and returns it when no live pin exists.
func (a *freepiAffinity) Pin(conversation, candidate string) string {
	if conversation == "" {
		return candidate
	}
	if len(conversation) > freepiAffinityMaxIDLen {
		// Hash rather than truncate: two long ids that share a prefix must not
		// share a pin (one conversation would be sent to another's account).
		sum := sha256.Sum256([]byte(conversation))
		conversation = "sha256:" + hex.EncodeToString(sum[:])
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	if p, ok := a.pins[conversation]; ok && now.Before(p.expires) {
		return p.account
	}
	if _, ok := a.pins[conversation]; !ok && len(a.pins) >= freepiAffinityMaxPins {
		a.evictLocked(now)
	}
	a.pins[conversation] = freepiPin{account: candidate, expires: now.Add(a.ttl)}
	return candidate
}

// evictLocked makes room for one pin: expired entries go first, and when none
// are expired the pin closest to expiry (the oldest insert) is dropped.
func (a *freepiAffinity) evictLocked(now time.Time) {
	for id, p := range a.pins {
		if !now.Before(p.expires) {
			delete(a.pins, id)
		}
	}
	if len(a.pins) < freepiAffinityMaxPins {
		return
	}
	oldestID := ""
	var oldest time.Time
	for id, p := range a.pins {
		if oldestID == "" || p.expires.Before(oldest) {
			oldestID, oldest = id, p.expires
		}
	}
	delete(a.pins, oldestID)
}

// sweep drops expired pins so idle conversations cannot pin memory forever.
func (a *freepiAffinity) sweep() {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	for id, p := range a.pins {
		if !now.Before(p.expires) {
			delete(a.pins, id)
		}
	}
}
