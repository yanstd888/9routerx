// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"9routerx/proxy/internal/models"
)

type fakeUsageReader struct {
	usageCalls int
	mark       int
	total      int
}

func (f *fakeUsageReader) GetApiKeyTokenUsageByID(ctx context.Context, keyID string) (int, error) {
	f.usageCalls++
	return f.total, nil
}

func (f *fakeUsageReader) QuotaResetID(ctx context.Context, keyID string) (int, error) {
	return f.mark, nil
}

type errUsageReader struct{}

func (errUsageReader) GetApiKeyTokenUsageByID(ctx context.Context, keyID string) (int, error) {
	return 0, errors.New("boom")
}

func resetTokenUsageCache() {
	tokenUsageCache = &tokenUsageCacheTTLCache{ttl: tokenUsageCacheTTL, entries: map[string]tokenUsageCacheEntry{}}
	tokenUsageCacheResetMark = ""
}

// TestTokenUsageCache_HitWithinTTLCountsOneQuery pins BP-4: two reads inside
// the TTL run the history SUM once.
func TestTokenUsageCache_HitWithinTTLCountsOneQuery(t *testing.T) {
	resetTokenUsageCache()
	fake := &fakeUsageReader{total: 100, mark: 1}
	first, err := tokenUsageCache.lookup(context.Background(), fake, "key-1")
	if err != nil || first != 100 {
		t.Fatalf("first lookup = %d, %v", first, err)
	}
	second, err := tokenUsageCache.lookup(context.Background(), fake, "key-1")
	if err != nil || second != 100 {
		t.Fatalf("second lookup = %d, %v", second, err)
	}
	if fake.usageCalls != 1 {
		t.Errorf("usage reader called %d times, want 1 (second read cached)", fake.usageCalls)
	}
}

// TestTokenUsageCache_ResetInvalidates pins that a new reset mark invalidates
// the cached total, so a key's window reset is observed immediately.
func TestTokenUsageCache_ResetInvalidates(t *testing.T) {
	resetTokenUsageCache()
	fake := &fakeUsageReader{total: 100, mark: 1}
	if _, err := tokenUsageCache.lookup(context.Background(), fake, "key-1"); err != nil {
		t.Fatal(err)
	}
	fake.mark = 2
	fake.total = 5
	got, err := tokenUsageCache.lookup(context.Background(), fake, "key-1")
	if err != nil {
		t.Fatal(err)
	}
	if got != 5 {
		t.Errorf("after reset lookup = %d, want 5 (pre-reset total must not be served)", got)
	}
}

// TestTokenUsageCache_InvalidateAfterSpend pins the ledger hook: a usage insert
// drops the cache so the next check reads the new total. This is the regression
// the fullstack quota test caught.
func TestTokenUsageCache_InvalidateAfterSpend(t *testing.T) {
	resetTokenUsageCache()
	fake := &fakeUsageReader{total: 10, mark: 1}
	if got, _ := tokenUsageCache.lookup(context.Background(), fake, "k"); got != 10 {
		t.Fatalf("seed lookup = %d", got)
	}
	fake.total = 1010 // a spend landed
	InvalidateTokenUsageCache()
	got, err := tokenUsageCache.lookup(context.Background(), fake, "k")
	if err != nil {
		t.Fatal(err)
	}
	if got != 1010 {
		t.Errorf("after invalidation lookup = %d, want the post-spend 1010", got)
	}
}

// TestTokenUsageCache_ErrorNotCached pins that a read error is not cached.
func TestTokenUsageCache_ErrorNotCached(t *testing.T) {
	resetTokenUsageCache()
	if _, err := tokenUsageCache.lookup(context.Background(), errUsageReader{}, "key-err"); err == nil {
		t.Fatal("lookup swallowed a reader error")
	}
	if len(tokenUsageCache.entries) != 0 {
		t.Errorf("an errored read stored %d cache entries", len(tokenUsageCache.entries))
	}
}

// TestQuotaCheck_UsesCacheForRepeatChecks pins BP-4 at the caller: repeated
// quota checks for the same armed key within the TTL read the cached total.
func TestQuotaCheck_UsesCacheForRepeatChecks(t *testing.T) {
	resetTokenUsageCache()
	fake := &fakeUsageReader{total: 10, mark: 1}
	key := &models.APIKey{ID: "k-cache"}
	limits := Limits{TokenQuota: 100}
	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		if _, refused := quotaCheck(rec, httptest.NewRequest(http.MethodPost, "/v1/x", nil), key, limits, fake, 0); refused {
			t.Fatal("check under quota returned rejected")
		}
	}
	if fake.usageCalls != 1 {
		t.Errorf("usage reader called %d times for two checks, want 1", fake.usageCalls)
	}
}

// TestQuotaCheck_RejectsAfterSpendInvalidation pins the regression directly: a
// key under quota, then a spend pushes it over and invalidates the cache, then
// the next check must reject.
func TestQuotaCheck_RejectsAfterSpendInvalidation(t *testing.T) {
	resetTokenUsageCache()
	fake := &fakeUsageReader{total: 10, mark: 1}
	key := &models.APIKey{ID: "k-spend"}
	limits := Limits{TokenQuota: 1000}
	if _, refused := quotaCheck(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/v1/x", nil), key, limits, fake, 0); refused {
		t.Fatal("under quota rejected")
	}
	fake.total = 1100
	InvalidateTokenUsageCache()
	if _, refused := quotaCheck(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/v1/x", nil), key, limits, fake, 0); !refused {
		t.Fatal("over-budget check was served from a stale cached total")
	}
}
