// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package media

import (
	"fmt"
	"testing"
	"time"
)

// Per-credential voice caches are bounded: storing more distinct keys than the
// cap evicts the oldest entries instead of growing forever, and expired
// entries are dropped on the next store.
func TestStoreVoiceCacheLockedBoundsAndExpires(t *testing.T) {
	cache := map[string]voiceCacheEntry{}
	now := time.Now()
	for i := range voicesCacheMaxEntries + 20 {
		storeVoiceCacheLocked(cache, fmt.Sprintf("key-%d", i), voiceCacheEntry{time: now.Add(time.Duration(i) * time.Millisecond)})
	}

	if len(cache) != voicesCacheMaxEntries {
		t.Fatalf("len = %d, want %d", len(cache), voicesCacheMaxEntries)
	}
	if _, ok := cache["key-0"]; ok {
		t.Errorf("oldest entry key-0 survived eviction")
	}
	newestKey := fmt.Sprintf("key-%d", voicesCacheMaxEntries+19)
	if _, ok := cache[newestKey]; !ok {
		t.Errorf("newest entry %s missing", newestKey)
	}

	// Expired entries are dropped on the next store.
	cache2 := map[string]voiceCacheEntry{
		"expired": {time: now.Add(-voicesCacheTTL - time.Minute)},
		"fresh":   {time: now},
	}
	storeVoiceCacheLocked(cache2, "new", voiceCacheEntry{time: now})
	if _, ok := cache2["expired"]; ok {
		t.Errorf("expired entry survived")
	}
	if len(cache2) != 2 {
		t.Errorf("len = %d, want 2", len(cache2))
	}
}
