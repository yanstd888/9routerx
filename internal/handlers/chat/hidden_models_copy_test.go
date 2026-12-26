// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package chat

import (
	"testing"
	"time"
)

// The hidden-policy cache is shared across requests: a caller must get a
// private copy so mutating it cannot corrupt the cache or race another reader.
func TestHiddenPolicyCacheCopiesOnReadAndWrite(t *testing.T) {
	c := newHiddenPolicyCache(time.Minute, 8)

	input := []string{"pattern-a", "pattern-b"}
	c.set("key-1", input)

	// Mutating the caller's input after set must not change the cache.
	input[0] = "mutated-after-set"
	got, ok := c.get("key-1")
	if !ok {
		t.Fatal("get missed right after set")
	}
	if got[0] != "pattern-a" {
		t.Fatalf("cache holds caller's later mutation: %v", got)
	}

	// Mutating the returned slice must not change the cache.
	got[0] = "mutated-after-get"
	got2, ok := c.get("key-1")
	if !ok {
		t.Fatal("second get missed")
	}
	if got2[0] != "pattern-a" {
		t.Fatalf("cache changed through returned slice: %v", got2)
	}
}
