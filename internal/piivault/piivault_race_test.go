// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package piivault

import (
	"fmt"
	"sync"
	"testing"
)

// TestNewDetokenizerCopiesUnderLock runs Tokenize and NewDetokenizer
// concurrently on the same session. The snapshot copy must happen while
// sessionsMu is held; run under -race to detect unsynchronized map access.
func TestNewDetokenizerCopiesUnderLock(t *testing.T) {
	SetMode("on")
	Reset()
	defer Reset()

	const session = "race-session"
	if _, ok := Tokenize(session, []byte(`{"email":"first@example.com"}`)); !ok {
		t.Fatal("initial tokenize did not match")
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 2000; i++ {
			Tokenize(session, []byte(fmt.Sprintf(`{"email":"user%d@example.com"}`, i)))
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 2000; i++ {
			if d := NewDetokenizer(session); d != nil {
				_ = d.Push([]byte("[PII:EMAIL:deadbeef]"))
			}
		}
	}()
	wg.Wait()
}
