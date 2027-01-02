// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	"errors"
	"testing"
)

// A broken RNG must fail closed: no math/rand fallback, no partial value.
func TestRandomStringFailsClosed(t *testing.T) {
	orig := randRead
	t.Cleanup(func() { randRead = orig })
	randRead = func([]byte) (int, error) { return 0, errors.New("rng unavailable") }

	for _, n := range []int{1, 12, 32, 64} {
		s, err := randomString(n)
		if err == nil {
			t.Fatalf("randomString(%d) = %q, want error", n, s)
		}
		if s != "" {
			t.Fatalf("randomString(%d) returned %q on error, want empty", n, s)
		}
	}
}

// Bytes at or above the rejection limit must be resampled, not folded with %,
// so every character keeps the same probability.
func TestRandomStringRejectsBiasedBytes(t *testing.T) {
	orig := randRead
	t.Cleanup(func() { randRead = orig })
	calls := 0
	randRead = func(b []byte) (int, error) {
		calls++
		for i := range b {
			if calls == 1 {
				b[i] = 255 // >= 256-256%62: rejected
			} else {
				b[i] = byte(i)
			}
		}
		return len(b), nil
	}

	s, err := randomString(4)
	if err != nil {
		t.Fatalf("randomString: %v", err)
	}
	if len(s) != 4 {
		t.Fatalf("len(randomString(4)) = %d, want 4", len(s))
	}
	if calls != 2 {
		t.Fatalf("randRead calls = %d, want 2 (rejected bytes must be resampled)", calls)
	}
}
