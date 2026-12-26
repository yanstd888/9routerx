// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package chat

import (
	"context"
	"testing"
	"time"
)

// RefreshAntigravityQuota hands out a private copy of the cached quota map: a
// caller mutating the returned map must not change the shared cache.
func TestRefreshAntigravityQuotaCopiesOnRead(t *testing.T) {
	ClearAntigravityQuotaCache()
	defer ClearAntigravityQuotaCache()

	const connID = "conn-copy-test"
	agQuotaMu.Lock()
	agQuotaCache[connID] = map[string]AntigravityModelQuota{
		"m1": {RemainingPercentage: 50, ResetAt: time.Now().UTC().Add(time.Hour)},
	}
	agLastRefreshAt[connID] = time.Now().UTC()
	agQuotaMu.Unlock()

	got, err := RefreshAntigravityQuota(context.Background(), nil, connID, "token", "")
	if err != nil {
		t.Fatalf("RefreshAntigravityQuota: %v", err)
	}
	got["m1"] = AntigravityModelQuota{RemainingPercentage: 0}
	got["injected"] = AntigravityModelQuota{}

	agQuotaMu.RLock()
	stored := agQuotaCache[connID]
	_, injected := stored["injected"]
	remaining := stored["m1"].RemainingPercentage
	agQuotaMu.RUnlock()

	if remaining != 50 {
		t.Errorf("caller mutation reached cache: remaining = %v, want 50", remaining)
	}
	if injected {
		t.Errorf("caller addition reached cache")
	}
}

// FetchAntigravityWeeklyQuota hands out a private copy of the cached weekly
// quota map too.
func TestFetchAntigravityWeeklyQuotaCopiesOnRead(t *testing.T) {
	const token, project = "weekly-tok", "weekly-proj"
	cacheKey := token + "::" + project

	agWeeklyMu.Lock()
	oldCache, oldAt := agWeeklyCache, agWeeklyAt
	agWeeklyCache = map[string]map[string]AntigravityWeeklyQuota{
		cacheKey: {"family": {Used: 10, Total: 100, RemainingPercentage: 90}},
	}
	agWeeklyAt = map[string]time.Time{cacheKey: time.Now().UTC()}
	agWeeklyMu.Unlock()
	defer func() {
		agWeeklyMu.Lock()
		agWeeklyCache, agWeeklyAt = oldCache, oldAt
		agWeeklyMu.Unlock()
	}()

	got, err := FetchAntigravityWeeklyQuota(context.Background(), nil, token, project)
	if err != nil {
		t.Fatalf("FetchAntigravityWeeklyQuota: %v", err)
	}
	got["family"] = AntigravityWeeklyQuota{Used: 0, Total: 100, RemainingPercentage: 100}
	got["injected"] = AntigravityWeeklyQuota{}

	agWeeklyMu.RLock()
	stored := agWeeklyCache[cacheKey]
	_, injected := stored["injected"]
	used := stored["family"].Used
	agWeeklyMu.RUnlock()

	if used != 10 {
		t.Errorf("caller mutation reached cache: used = %v, want 10", used)
	}
	if injected {
		t.Errorf("caller addition reached cache")
	}
}
