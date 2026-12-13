// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package reversiblerecall

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"
	"time"
)

// MarkerPrefix is the bracketed token embedded in a compacted prompt in place of
// a large payload. The model reads it and echoes the id back into a
// get_original_context(id) tool call to fetch the original bytes.
const MarkerPrefix = "[9rx-ref:"

// entry is one stored payload and when it lapses.
type entry struct {
	body      string
	expiresAt time.Time
}

// Store keeps compacted payloads for recall behind a marker. It is the
// reversible half of compaction: instead of dropping a large tool output or
// file, the payload is parked here under a stable id and a compact marker
// replaces it in the prompt, so the model can pull the original bytes back
// through get_original_context(id) within the TTL.
//
// Safe for concurrent use.
type Store struct {
	mu    sync.RWMutex
	ttl   time.Duration
	items map[string]entry
	bytes int
}

// maxEntries and maxBytes bound what one store keeps. Entries lapse after the
// TTL, but a lapsed entry is only removed when something sweeps it, and the
// gateway's shared store lives as long as the process: without a cap it would
// hold every parked payload until restart.
const (
	maxEntries = 1024
	maxBytes   = 64 << 20
)

// NewStore returns a Store whose entries lapse after ttl.
func NewStore(ttl time.Duration) *Store {
	return &Store{
		ttl:   ttl,
		items: make(map[string]entry),
	}
}

// DefaultTTL is how long a parked payload stays recallable. After it lapses the
// recall tool answers with a clear "expired" message rather than stale content.
const DefaultTTL = 6 * time.Hour

var (
	sharedOnce sync.Once
	shared     *Store
)

// Shared returns the process-wide reversible-compaction store (B10). One store
// across requests so a marker written on an earlier turn still resolves on a
// later one carrying the same context. Uses DefaultTTL.
func Shared() *Store {
	sharedOnce.Do(func() {
		shared = NewStore(DefaultTTL)
	})
	return shared
}

// idFor derives a stable id from the payload content, so identical content maps
// to the same id and a marker re-resolves across requests carrying the same
// context.
func idFor(body string) string {
	sum := sha256.Sum256([]byte(body))
	return "9rx-ref:" + hex.EncodeToString(sum[:8])
}

// Store parks a payload and returns its id and the compact marker that replaces
// it in the prompt. Storing identical content twice returns the same id.
func (s *Store) Store(body string) (id, marker string) {
	id = idFor(body)
	now := time.Now()
	s.mu.Lock()
	s.makeRoomLocked(now, len(body))
	if old, ok := s.items[id]; ok {
		s.bytes -= len(old.body)
	}
	s.items[id] = entry{body: body, expiresAt: now.Add(s.ttl)}
	s.bytes += len(body)
	s.mu.Unlock()
	return id, Marker(id)
}

// makeRoomLocked drops expired entries and, when the store is still at a cap,
// the entries closest to expiry, so one payload of size incoming fits. A
// single payload larger than maxBytes is still stored: refusing it would
// silently lose content the caller already replaced with a marker.
// Caller holds the lock.
func (s *Store) makeRoomLocked(now time.Time, incoming int) {
	// A store call parks megabytes, so an O(entries) sweep is negligible and
	// keeps lapsed payloads from lingering until the cap forces them out.
	for id, e := range s.items {
		if now.After(e.expiresAt) {
			delete(s.items, id)
			s.bytes -= len(e.body)
		}
	}
	for len(s.items) >= maxEntries || s.bytes+incoming > maxBytes {
		var oldestID string
		var oldest time.Time
		for id, e := range s.items {
			if oldestID == "" || e.expiresAt.Before(oldest) {
				oldestID, oldest = id, e.expiresAt
			}
		}
		if oldestID == "" {
			return
		}
		s.bytes -= len(s.items[oldestID].body)
		delete(s.items, oldestID)
	}
}

// Marker renders the compact prompt token for an id.
func Marker(id string) string {
	return fmt.Sprintf("%s%s]", MarkerPrefix, id)
}

// Recall returns the original payload for an id and whether it was found. An
// expired or never-stored id reports a miss, so the caller can answer with a
// clear "expired / not found" message rather than stale or empty content.
func (s *Store) Recall(id string) (string, bool) {
	now := time.Now()
	s.mu.RLock()
	e, ok := s.items[id]
	s.mu.RUnlock()
	if !ok {
		return "", false
	}
	if now.After(e.expiresAt) {
		// Lazily evict so the store does not grow without bound on long-lived
		// processes.
		s.mu.Lock()
		if cur, ok := s.items[id]; ok {
			s.bytes -= len(cur.body)
			delete(s.items, id)
		}
		s.mu.Unlock()
		return "", false
	}
	return e.body, true
}
