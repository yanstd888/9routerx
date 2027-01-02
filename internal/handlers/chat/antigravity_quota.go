// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"bytes"
	"context"
	"fmt"
	json "github.com/yanstd888/9routerx/internal/fastjson"
	"github.com/yanstd888/9routerx/internal/log"
	"github.com/yanstd888/9routerx/internal/translator"
	"io"
	"maps"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"
)

// AntigravityModelQuota represents live quota information for a single model on an Antigravity connection.
type AntigravityModelQuota struct {
	RemainingPercentage float64   `json:"remainingPercentage"`
	ResetAt             time.Time `json:"resetAt"`
}

// AntigravityWeeklyQuota holds parsed weekly quota values for a model family.
type AntigravityWeeklyQuota struct {
	Used                int       `json:"used"`
	Total               int       `json:"total"`
	RemainingPercentage float64   `json:"remainingPercentage"`
	ResetAt             time.Time `json:"resetAt"`
	DisplayName         string    `json:"displayName"`
}

// antigravityQuotaBaseURL hosts the v1internal:fetchAvailableModels discovery RPC.
// Discovery stays on PROD (parity with the Next.js reference); the daily host only
// serves chat traffic. A var (not const) so tests can point it at a local server.
var antigravityQuotaBaseURL = "https://cloudcode-pa.googleapis.com"

var (
	agQuotaMu    sync.RWMutex
	agQuotaCache = make(map[string]map[string]AntigravityModelQuota) // connectionID -> model -> quota
	// agRosterCache mirrors OMP dynamic-models-authoritative: the account's
	// served roster from fetchAvailableModels. Bundled catalog rows that
	// the account does not serve must be blocked before routing, or every
	// request to them 404s at Cloud Code.
	agRosterMu      sync.RWMutex
	agRosterCache   = make(map[string]map[string]struct{}) // connectionID -> served model id set
	agRosterAt      = make(map[string]time.Time)           // connectionID -> roster fetch timestamp
	agLastRefreshAt = make(map[string]time.Time)           // connectionID -> last refresh timestamp

	// agRosterTTL bounds how long a discovery snapshot may veto routing. A
	// roster fetched once after a 429 must not exclude a model forever: the
	// blocked request never reaches upstream, so nothing would refresh it
	// before a process restart. After the TTL the roster is treated as
	// unknown (fail open) and the next quota error refreshes it.
	agRosterTTL  = 5 * time.Minute
	agInflightMu sync.Mutex
	agInflight   = make(map[string]chan struct{}) // connectionID -> in-flight barrier channel

	// MinAntigravityQuotaRefreshInterval prevents hammering quota API during 429 bursts.
	MinAntigravityQuotaRefreshInterval = 30 * time.Second

	// Strike-breaker for optimistic quota (PR #3684): when quota reports >0 but we keep getting 429,
	// after 3 consecutive 429s within 60s, treat as exhausted for 15m.
	agStrikeMu            sync.Mutex
	agStrikes             = make(map[string][]time.Time) // key = connectionID|model -> 429 timestamps
	agStrikeBlocks        = make(map[string]time.Time)   // key -> blockUntil (15m strike block)
	agStrikeWindow        = 60 * time.Second
	agStrikeThreshold     = 3
	agStrikeBlockDuration = 15 * time.Minute

	// Explicit quota-error markers (parity with decolua/9router#4197): only
	// 429s carrying one of these count toward the strike-breaker. Generic or
	// content-triggered 429s must not synthesize 15m blocks while quota reads
	// optimistic. NOTE: bare "RESOURCE_EXHAUSTED" is deliberately NOT a
	// marker — both false-bucket and real-quota 429s carry it; real quota
	// errors additionally carry QUOTA_EXHAUSTED / "Individual quota reached".
	agQuotaErrorMarkers = []string{
		quotaMarkerRateLimitExceeded,
		quotaMarkerQuotaExhausted,
		quotaMarkerIndividualQuota,
	}
)
var (
	agWeeklyMu    sync.RWMutex
	agWeeklyCache = make(map[string]map[string]AntigravityWeeklyQuota) // cacheKey -> weekly quotas
	agWeeklyTTL   = 3 * time.Minute
	agWeeklyAt    = make(map[string]time.Time)
)

// applyActiveStrikeBlocks re-asserts active 15m strike blocks into quotas so a fresh
// optimistic quota reading cannot resurrect a pair we just circuit-broke (#3714).
func applyActiveStrikeBlocks(connectionID string, quotas map[string]AntigravityModelQuota) map[string]AntigravityModelQuota {
	now := time.Now().UTC()
	agStrikeMu.Lock()
	defer agStrikeMu.Unlock()
	for key, blockUntil := range agStrikeBlocks {
		if !strings.HasPrefix(key, connectionID+"|") {
			continue
		}
		if blockUntil.After(now) {
			model := strings.TrimPrefix(key, connectionID+"|")
			quotas[model] = AntigravityModelQuota{
				RemainingPercentage: 0,
				ResetAt:             blockUntil,
			}
		} else {
			delete(agStrikeBlocks, key)
			delete(agStrikes, key)
		}
	}
	return quotas
}

// SetAntigravityQuotaBaseURLForTest points the live-quota discovery RPC at a
// local stub and returns the function that restores the production endpoint.
//
// A 409/429 handler calls RefreshAntigravityQuota, which builds its own request
// against antigravityQuotaBaseURL. That request carries the connection's client
// rather than http.DefaultTransport, so internal/testnet's seal does not cover
// it: a test that provokes a quota error without this override dials
// cloudcode-pa.googleapis.com for real. Tests outside this package —
// internal/integration boots the production router — cannot reach the
// unexported var, which is why the hook is exported (same precedent as
// SetUsageWritesSynchronousForTest).
func SetAntigravityQuotaBaseURLForTest(url string) (restore func()) {
	old := antigravityQuotaBaseURL
	antigravityQuotaBaseURL = url
	ClearAntigravityQuotaCache()
	return func() {
		antigravityQuotaBaseURL = old
		ClearAntigravityQuotaCache()
	}
}

// cloneAntigravityQuotas returns a private copy of a quota map. The cache is
// process-global and its mutex is only held while the map is read, so handing
// out the stored map would let a caller mutate it without the lock.
func cloneAntigravityQuotas(quotas map[string]AntigravityModelQuota) map[string]AntigravityModelQuota {
	if quotas == nil {
		return nil
	}
	out := make(map[string]AntigravityModelQuota, len(quotas))
	for model, quota := range quotas {
		out[model] = quota
	}
	return out
}

// ClearAntigravityQuotaCache resets the in-memory cache (primarily for unit tests).
func ClearAntigravityQuotaCache() {
	agQuotaMu.Lock()
	defer agQuotaMu.Unlock()
	agQuotaCache = make(map[string]map[string]AntigravityModelQuota)
	agLastRefreshAt = make(map[string]time.Time)

	agRosterMu.Lock()
	agRosterCache = make(map[string]map[string]struct{})
	agRosterAt = make(map[string]time.Time)
	agRosterMu.Unlock()

	agWeeklyMu.Lock()
	agWeeklyCache = make(map[string]map[string]AntigravityWeeklyQuota)
	agWeeklyAt = make(map[string]time.Time)
	agWeeklyMu.Unlock()
}

// ClearAntigravityQuotaCacheFor drops every cached entry that belongs to one
// connection id (BP-2). It is called from the connection-delete path so a new
// connection reusing the same id cannot inherit a stale quota reading, strike
// block, or in-flight barrier. The weekly caches are keyed by token rather
// than connection id, so they are not touched here; they expire on their own.
func ClearAntigravityQuotaCacheFor(connectionID string) {
	if connectionID == "" {
		return
	}
	agQuotaMu.Lock()
	delete(agQuotaCache, connectionID)
	delete(agLastRefreshAt, connectionID)
	agQuotaMu.Unlock()

	agRosterMu.Lock()
	delete(agRosterCache, connectionID)
	delete(agRosterAt, connectionID)
	agRosterMu.Unlock()

	agInflightMu.Lock()
	delete(agInflight, connectionID)
	agInflightMu.Unlock()

	agStrikeMu.Lock()
	for key := range agStrikeBlocks {
		if strings.HasPrefix(key, connectionID+"|") {
			delete(agStrikeBlocks, key)
		}
	}
	for key := range agStrikes {
		if strings.HasPrefix(key, connectionID+"|") {
			delete(agStrikes, key)
		}
	}
	agStrikeMu.Unlock()
}

// BlockAntigravityModelUntil caches an exhausted model quota in memory until resetAt.
func BlockAntigravityModelUntil(connectionID, model string, resetAt time.Time) {
	if connectionID == "" || model == "" || resetAt.IsZero() {
		return
	}
	checkModels := []string{model}
	if canonical, exists := translator.AntigravityModelSynonyms[model]; exists && canonical != model {
		checkModels = append(checkModels, canonical)
	}
	if lockKey := canonicalLockModel("antigravity", model); lockKey != "" && lockKey != model {
		checkModels = append(checkModels, lockKey)
	}

	agQuotaMu.Lock()
	defer agQuotaMu.Unlock()
	if _, ok := agQuotaCache[connectionID]; !ok {
		agQuotaCache[connectionID] = make(map[string]AntigravityModelQuota)
	}
	for _, m := range checkModels {
		agQuotaCache[connectionID][m] = AntigravityModelQuota{
			RemainingPercentage: 0,
			ResetAt:             resetAt,
		}
	}
	shortConn := shortConnID(connectionID)
	log.Warn("ag_quota", "model locked until reset", "connection", shortConn, "model", model, "resetAt", resetAt.Format(time.RFC3339))
}

// antigravityModelFamilyKeys expands a model id into the identities the
// discovery roster may use for the same lane: the id itself, its canonical
// synonym, and the untiered family id. fetchAvailableModels can list either
// the family id (`gemini-helium`) or a tier id (`gemini-helium-high`), and a
// quota is shared by the family, so an exact-string roster check would veto a
// served lane.
func antigravityModelFamilyKeys(model string) map[string]struct{} {
	keys := make(map[string]struct{}, 3)
	if model == "" {
		return keys
	}
	add := func(id string) {
		if id != "" {
			keys[id] = struct{}{}
		}
	}
	add(model)
	canonical := model
	if c, exists := translator.AntigravityModelSynonyms[model]; exists {
		canonical = c
		add(canonical)
	}
	for _, id := range []string{model, canonical} {
		for _, suffix := range []string{"-xhigh", "-high", "-medium", "-low"} {
			if base, ok := strings.CutSuffix(id, suffix); ok {
				add(base)
				break
			}
		}
	}
	return keys
}

// IsAntigravityModelServed reports whether the account's roster lists model.
// Absence is false only when the roster is fresh; an unknown or expired
// roster lets the request through so a missing/stale discovery cannot blank
// an account. Matching is family-aware because the roster and the requested
// id may name different tiers of the same model.
func IsAntigravityModelServed(connectionID, model string) bool {
	agRosterMu.RLock()
	roster, ok := agRosterCache[connectionID]
	fetchedAt := agRosterAt[connectionID]
	agRosterMu.RUnlock()
	if !ok || len(roster) == 0 {
		return true
	}
	if !fetchedAt.IsZero() && time.Since(fetchedAt) > agRosterTTL {
		return true
	}
	wanted := antigravityModelFamilyKeys(model)
	for served := range roster {
		for key := range antigravityModelFamilyKeys(served) {
			if _, match := wanted[key]; match {
				return true
			}
		}
	}
	return false
}

// IsAntigravityModelBlocked reports whether connectionID has an exhausted quota for model until resetAt.
func IsAntigravityModelBlocked(connectionID, model string) bool {
	if connectionID == "" || model == "" {
		return false
	}
	if !IsAntigravityModelServed(connectionID, model) {
		return true
	}

	agQuotaMu.RLock()
	modelsMap, ok := agQuotaCache[connectionID]
	if !ok || len(modelsMap) == 0 {
		agQuotaMu.RUnlock()
		return false
	}

	// Resolve synonym if present
	checkModels := []string{model}
	if canonical, exists := translator.AntigravityModelSynonyms[model]; exists && canonical != model {
		checkModels = append(checkModels, canonical)
	}
	if model == "gemini-4-argon" {
		checkModels = append(checkModels, "gemini-4-argon-high", "gemini-4-argon-medium")
	}

	now := time.Now().UTC()
	for _, m := range checkModels {
		if q, exists := modelsMap[m]; exists {
			if quotaEntryExhausted(q, now) {
				agQuotaMu.RUnlock()
				return true
			}
		}
	}

	// Check family weekly + 5h-session quotas (parity with
	// decolua/9router#4209: session exhaustion blocks the family even when
	// weekly remains).
	if strings.Contains(model, "argon") {
		for _, key := range []string{"argon_weekly", "argon_session"} {
			if wq, exists := modelsMap[key]; exists {
				if quotaEntryExhausted(wq, now) {
					agQuotaMu.RUnlock()
					return true
				}
			}
		}
	} else if strings.HasPrefix(model, "gemini-") {
		for _, key := range []string{"gemini_weekly", "gemini_session"} {
			if wq, exists := modelsMap[key]; exists {
				if quotaEntryExhausted(wq, now) {
					agQuotaMu.RUnlock()
					return true
				}
			}
		}
	} else if strings.HasPrefix(model, "claude-") || strings.HasPrefix(model, "gpt-") {
		for _, key := range []string{"claude_gpt_weekly", "claude_gpt_session"} {
			if wq, exists := modelsMap[key]; exists {
				if quotaEntryExhausted(wq, now) {
					agQuotaMu.RUnlock()
					return true
				}
			}
		}
	}
	agQuotaMu.RUnlock()

	return false
}

// AntigravityModelBlockedUntil returns why and until when the quota/roster
// cache parks this connection+model, so selection can log the skip with a
// recovery time. Roster vetoes lift at fetch+TTL (fail-open); quota vetoes
// lift at the entry reset.
func AntigravityModelBlockedUntil(connectionID, model string) (string, time.Time, bool) {
	if connectionID == "" || model == "" {
		return "", time.Time{}, false
	}
	if !IsAntigravityModelServed(connectionID, model) {
		agRosterMu.RLock()
		fetchedAt := agRosterAt[connectionID]
		agRosterMu.RUnlock()
		return "antigravity roster cache (model not in served roster)", fetchedAt.Add(agRosterTTL), true
	}
	agQuotaMu.RLock()
	defer agQuotaMu.RUnlock()
	now := time.Now().UTC()
	for _, m := range antigravityQuotaCheckModels(model) {
		if q, exists := agQuotaCache[connectionID][m]; exists && quotaEntryExhausted(q, now) {
			return "antigravity quota cache exhausted", q.ResetAt, true
		}
	}
	return "", time.Time{}, false
}

// antigravityQuotaCheckModels expands a model to the cache keys that can
// park it: itself, its canonical synonym, and family quota buckets.
func antigravityQuotaCheckModels(model string) []string {
	models := []string{model}
	if canonical, exists := translator.AntigravityModelSynonyms[model]; exists && canonical != model {
		models = append(models, canonical)
	}
	switch {
	case strings.Contains(model, "argon"):
		// Family buckets park every Argon tier; the high/medium model keys
		// only park the bare ID, so an exhausted high tier does not block
		// explicit medium/low requests (upstream parity).
		models = append(models, "argon_weekly", "argon_session")
		if model == "gemini-4-argon" {
			models = append(models, "gemini-4-argon-high", "gemini-4-argon-medium")
		}
	case strings.HasPrefix(model, "gemini-"):
		models = append(models, "gemini_weekly", "gemini_session")
	case strings.HasPrefix(model, "claude-"), strings.HasPrefix(model, "gpt-"):
		models = append(models, "claude_gpt_weekly", "claude_gpt_session")
	}
	return models
}

// quotaEntryExhausted reports whether a cached quota entry means "do not route
// here until reset".
func quotaEntryExhausted(q AntigravityModelQuota, now time.Time) bool {
	return q.RemainingPercentage <= 0 && !q.ResetAt.IsZero() && q.ResetAt.After(now)
}

// RefreshAntigravityQuota fetches live quota for a connection from v1internal:fetchAvailableModels.
func RefreshAntigravityQuota(ctx context.Context, client *http.Client, connectionID, accessToken, projectID string) (map[string]AntigravityModelQuota, error) {
	if connectionID == "" || accessToken == "" {
		return nil, fmt.Errorf("missing connectionID or accessToken")
	}

	now := time.Now().UTC()

	// In-flight refresh coalescing
	agInflightMu.Lock()
	if ch, ok := agInflight[connectionID]; ok {
		agInflightMu.Unlock()
		// Wait for existing in-flight call to finish
		select {
		case <-ch:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		agQuotaMu.RLock()
		res := cloneAntigravityQuotas(agQuotaCache[connectionID])
		agQuotaMu.RUnlock()
		return res, nil
	}

	// Check 30s throttle
	agQuotaMu.RLock()
	lastRef := agLastRefreshAt[connectionID]
	cached := cloneAntigravityQuotas(agQuotaCache[connectionID])
	agQuotaMu.RUnlock()

	if now.Sub(lastRef) < MinAntigravityQuotaRefreshInterval && cached != nil {
		agInflightMu.Unlock()
		return cached, nil
	}

	barrier := make(chan struct{})
	agInflight[connectionID] = barrier
	agInflightMu.Unlock()

	defer func() {
		agInflightMu.Lock()
		delete(agInflight, connectionID)
		close(barrier)
		agInflightMu.Unlock()
	}()

	agQuotaMu.Lock()
	agLastRefreshAt[connectionID] = now
	agQuotaMu.Unlock()

	quotaURL := antigravityQuotaBaseURL + "/v1internal:fetchAvailableModels"

	reqBodyMap := map[string]any{}
	if projectID != "" {
		reqBodyMap["project"] = projectID
	}
	bodyBytes, _ := json.Marshal(reqBodyMap)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, quotaURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("create quota request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "antigravity/1.0.0")
	req.Header.Set("X-Client-Name", "antigravity")

	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}

	resp, err := client.Do(req)
	if err != nil {
		log.Warn("ag_quota", "refresh failed", "connection", connectionID[:min(8, len(connectionID))], "error", err)
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		log.Warn("ag_quota", "quota API auth error", "connection", connectionID[:min(8, len(connectionID))], "status", resp.StatusCode)
		return nil, nil
	}

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		log.Warn("ag_quota", "quota API non-200", "connection", connectionID[:min(8, len(connectionID))], "status", resp.StatusCode, "body", string(respBody))
		return nil, fmt.Errorf("quota API returned status %d", resp.StatusCode)
	}

	var data struct {
		Models map[string]struct {
			IsInternal bool `json:"isInternal"`
			QuotaInfo  *struct {
				RemainingFraction float64 `json:"remainingFraction"`
				ResetTime         string  `json:"resetTime"`
			} `json:"quotaInfo"`
		} `json:"models"`
	}

	raw, err := readAntigravityBody(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("decode quota response: %w", err)
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("decode quota response: %w", err)
	}

	quotas := make(map[string]AntigravityModelQuota)
	for modelKey, modelData := range data.Models {
		if modelData.QuotaInfo == nil || modelData.IsInternal {
			continue
		}
		var resetAt time.Time
		if modelData.QuotaInfo.ResetTime != "" {
			if t, err := time.Parse(time.RFC3339, modelData.QuotaInfo.ResetTime); err == nil {
				resetAt = t.UTC()
			}
		}
		quotas[modelKey] = AntigravityModelQuota{
			RemainingPercentage: modelData.QuotaInfo.RemainingFraction * 100,
			ResetAt:             resetAt,
		}
	}

	// If no model quotas found (e.g. Free-tier accounts have weekly quotas only),
	// best-effort fetch weekly quota summary (parity with Next.js open-sse/services/usage/google.js #3892)
	if len(quotas) == 0 {
		if weekly, err := FetchAntigravityWeeklyQuota(ctx, client, accessToken, projectID); err == nil && len(weekly) > 0 {
			for k, wq := range weekly {
				quotas[k] = AntigravityModelQuota{
					RemainingPercentage: wq.RemainingPercentage,
					ResetAt:             wq.ResetAt,
				}
			}
		}
	}

	// Re-assert active strike blocks so optimistic quota cannot resurrect blocked pair
	quotas = applyActiveStrikeBlocks(connectionID, quotas)

	// Roster-authoritative: the discovery RPC lists what this account is
	// actually served; bundled rows absent from it are dropped from the
	// cache so routing never sends a request Cloud Code will 404.
	roster := make(map[string]struct{}, len(data.Models))
	for modelKey := range data.Models {
		roster[modelKey] = struct{}{}
	}
	if len(roster) > 0 {
		agRosterMu.Lock()
		agRosterCache[connectionID] = roster
		agRosterAt[connectionID] = time.Now().UTC()
		agRosterMu.Unlock()
	}

	// Clone before releasing the lock: once published, routing and the strike
	// breaker may mutate the shared map in place.
	agQuotaMu.Lock()
	agQuotaCache[connectionID] = quotas
	snapshot := cloneAntigravityQuotas(quotas)
	agQuotaMu.Unlock()

	return snapshot, nil
}

// Quota-error marker constants backing agQuotaErrorMarkers.
const (
	quotaMarkerRateLimitExceeded = "RATE_LIMIT_EXCEEDED"
	quotaMarkerQuotaExhausted    = "QUOTA_EXHAUSTED"
	quotaMarkerIndividualQuota   = "Individual quota reached"
)

// AntigravityQuotaError bundles the inputs to HandleAntigravityQuotaError.
// Kept as a struct: the handler takes 8 inputs and positional calls proved
// error-prone to extend (see the #4197 port).
type AntigravityQuotaError struct {
	Ctx          context.Context
	Client       *http.Client
	ConnectionID string
	Status       int
	Model        string
	AccessToken  string
	ProjectID    string
	// ErrorMessage is the raw upstream error body/text: strikes require an
	// explicit quota marker in it; generic/content-triggered 429s return nil
	// without striking (#4197 parity).
	ErrorMessage string
}

// isExplicitQuotaError reports whether an upstream error message explicitly
// indicates quota/rate limiting (parity with decolua/9router#4197).
func isExplicitQuotaError(errorMessage string) bool {
	for _, marker := range agQuotaErrorMarkers {
		if strings.Contains(errorMessage, marker) {
			return true
		}
	}
	return false
}

// HandleAntigravityQuotaError handles Antigravity 409/429 errors by refreshing live quota and returning model resetAt.
// Inputs arrive as AntigravityQuotaError: 429s only feed the optimistic
// strike-breaker when ErrorMessage carries an explicit quota marker;
// generic/content-triggered 429s return nil without striking (#4197 parity).
func HandleAntigravityQuotaError(p AntigravityQuotaError) *time.Time {
	if p.Status != http.StatusConflict && p.Status != http.StatusTooManyRequests {
		return nil
	}

	shortConn := shortConnID(p.ConnectionID)
	log.Info("ag_quota", "refreshing quota on error", "connection", shortConn, "status", p.Status, "model", p.Model)

	quotas, err := RefreshAntigravityQuota(p.Ctx, p.Client, p.ConnectionID, p.AccessToken, p.ProjectID)
	if err != nil || len(quotas) == 0 {
		return nil
	}

	checkModels := []string{p.Model}
	if canonical, exists := translator.AntigravityModelSynonyms[p.Model]; exists && canonical != p.Model {
		checkModels = append(checkModels, canonical)
	}

	now := time.Now().UTC()
	for _, m := range checkModels {
		if q, ok := quotas[m]; ok {
			if quotaEntryExhausted(q, now) {
				log.Warn("ag_quota", "quota exhausted; CACHE_BLOCK until reset", "connection", shortConn, "model", m, "resetAt", q.ResetAt.Format(time.RFC3339))
				res := q.ResetAt
				return &res
			}
			// Optimistic quota strike-breaker (PR #3684, gated by #4197):
			// remaining >0 but still 429. Generic/content-triggered 429s
			// (no explicit quota marker) must not contribute strikes.
			if p.Status == http.StatusTooManyRequests && !isExplicitQuotaError(p.ErrorMessage) && q.RemainingPercentage > 0 {
				return nil
			}
			if q.RemainingPercentage > 0 && isExplicitQuotaError(p.ErrorMessage) {
				key := p.ConnectionID + "|" + m
				agStrikeMu.Lock()
				// Prune strikes outside window
				cutoff := now.Add(-agStrikeWindow)
				strikes := agStrikes[key]
				var kept []time.Time
				for _, t := range strikes {
					if t.After(cutoff) {
						kept = append(kept, t)
					}
				}
				kept = append(kept, now)
				agStrikes[key] = kept
				shouldBlock := len(kept) >= agStrikeThreshold
				if shouldBlock {
					blockUntil := now.Add(agStrikeBlockDuration)
					agStrikeBlocks[key] = blockUntil
					agStrikeMu.Unlock()
					// Store blocked quota so IsAntigravityModelBlocked sees it even after optimistic refresh
					agQuotaMu.Lock()
					if _, ok := agQuotaCache[p.ConnectionID]; !ok {
						agQuotaCache[p.ConnectionID] = make(map[string]AntigravityModelQuota)
					}
					agQuotaCache[p.ConnectionID][m] = AntigravityModelQuota{
						RemainingPercentage: 0,
						ResetAt:             blockUntil,
					}
					agQuotaMu.Unlock()
					log.Warn("ag_quota", "optimistic quota strike-break: 3x429 within 60s while quota>0, CACHE_BLOCK 15m", "connection", shortConn, "model", m, "blockUntil", blockUntil.Format(time.RFC3339))
					return &blockUntil
				}
				agStrikeMu.Unlock()
			}
		}
	}

	return nil
}

// ClearAntigravityStrikes clears strike history for a connection/model (called on success).
func ClearAntigravityStrikes(connectionID, model string) {
	if connectionID == "" || model == "" {
		return
	}
	agStrikeMu.Lock()
	defer agStrikeMu.Unlock()
	delete(agStrikes, connectionID+"|"+model)
	delete(agStrikeBlocks, connectionID+"|"+model)
	if canonical, exists := translator.AntigravityModelSynonyms[model]; exists {
		delete(agStrikes, connectionID+"|"+canonical)
		delete(agStrikeBlocks, connectionID+"|"+canonical)
	}
}

// ParseWeeklyQuotaSummary parses retrieveUserQuotaSummary response JSON into family quotas.
func ParseWeeklyQuotaSummary(raw []byte) map[string]AntigravityWeeklyQuota {
	var payload struct {
		Groups []struct {
			DisplayName string `json:"displayName"`
			Buckets     []struct {
				BucketID          string   `json:"bucketId"`
				DisplayName       string   `json:"displayName"`
				Window            string   `json:"window"`
				Disabled          bool     `json:"disabled"`
				RemainingFraction *float64 `json:"remainingFraction"`
				ResetTime         string   `json:"resetTime"`
			} `json:"buckets"`
		} `json:"groups"`
		QuotaSummary *struct {
			Groups []struct {
				DisplayName string `json:"displayName"`
				Buckets     []struct {
					BucketID          string   `json:"bucketId"`
					DisplayName       string   `json:"displayName"`
					Window            string   `json:"window"`
					Disabled          bool     `json:"disabled"`
					RemainingFraction *float64 `json:"remainingFraction"`
					ResetTime         string   `json:"resetTime"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"quotaSummary"`
	}

	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil
	}

	groups := payload.Groups
	if len(groups) == 0 && payload.QuotaSummary != nil {
		groups = payload.QuotaSummary.Groups
	}
	if len(groups) == 0 {
		return nil
	}

	result := make(map[string]AntigravityWeeklyQuota)
	for _, g := range groups {
		gName := g.DisplayName
		isArgon := strings.Contains(strings.ToLower(gName), "argon")
		isGemini := !isArgon && strings.Contains(strings.ToLower(gName), "gemini")
		isClaudeGPT := strings.Contains(strings.ToLower(gName), "claude") || strings.Contains(strings.ToLower(gName), "gpt")
		if !isArgon && !isGemini && !isClaudeGPT {
			continue
		}

		for _, b := range g.Buckets {
			// Classify weekly vs 5h-session buckets (parity with
			// decolua/9router#4209). A disabled session bucket is kept at
			// 0 (upstream marks it disabled when weekly is hit); disabled
			// weekly buckets are truly disabled and skipped.
			windowType := strings.ToLower(b.Window)
			bText := strings.ToLower(b.BucketID + " " + b.DisplayName)
			isWeekly := windowType == "weekly" || strings.Contains(bText, "weekly")
			isSession := windowType == "5h" || windowType == "daily" ||
				strings.Contains(bText, "five hour") ||
				strings.Contains(bText, "5h") ||
				strings.Contains(bText, "daily")
			if !isWeekly && !isSession {
				continue
			}
			if b.Disabled && isWeekly {
				continue
			}
			var frac float64
			if b.Disabled {
				frac = 0
			} else if b.RemainingFraction != nil {
				frac = *b.RemainingFraction
			} else {
				// null or missing: skip the bucket so the quota stays unknown
				// rather than being reported as exhausted.
				continue
			}
			if frac < 0 {
				frac = 0
			}
			if frac > 1 {
				frac = 1
			}
			total := 1000
			remaining := int(math.Round(float64(total) * frac))
			used := total - remaining
			if used < 0 {
				used = 0
			}

			var resetAt time.Time
			if b.ResetTime != "" {
				if t, err := time.Parse(time.RFC3339, b.ResetTime); err == nil {
					resetAt = t.UTC()
				}
			}

			key := "gemini_weekly"
			dName := "Gemini (Weekly)"
			if isArgon {
				key = "argon_weekly"
				dName = "Gemini 4 Argon (Weekly)"
			} else if isClaudeGPT {
				key = "claude_gpt_weekly"
				dName = "Claude & GPT (Weekly)"
			}
			if !isWeekly {
				if isArgon {
					key = "argon_session"
					dName = "Gemini 4 Argon (5h)"
				} else if strings.HasPrefix(key, "gemini") {
					key = "gemini_session"
					dName = "Gemini (5h)"
				} else {
					key = "claude_gpt_session"
					dName = "Claude & GPT (5h)"
				}
			}

			// First matching bucket per type wins (no break: one group can
			// yield both a weekly and a session bucket).
			if _, exists := result[key]; !exists {
				result[key] = AntigravityWeeklyQuota{
					Used:                used,
					Total:               total,
					RemainingPercentage: frac * 100,
					ResetAt:             resetAt,
					DisplayName:         dName,
				}
			}
		}
	}
	return result
}

// FetchAntigravityWeeklyQuota fetches the weekly quota summary from Google's retrieveUserQuotaSummary endpoint.
func FetchAntigravityWeeklyQuota(ctx context.Context, client *http.Client, accessToken, projectID string) (map[string]AntigravityWeeklyQuota, error) {
	cacheKey := accessToken + "::" + projectID
	now := time.Now().UTC()

	agWeeklyMu.RLock()
	cached, ok := agWeeklyCache[cacheKey]
	cachedAt := agWeeklyAt[cacheKey]
	agWeeklyMu.RUnlock()
	if ok {
		if now.Sub(cachedAt) < agWeeklyTTL {
			// Copy on read: the cache is shared across requests and its mutex
			// is not held after this point.
			return maps.Clone(cached), nil
		}
		// Lazy eviction: token-rotated keys must not accumulate forever
		// (OAuth tokens refresh hourly, minting a fresh key each time).
		agWeeklyMu.Lock()
		if at, ok := agWeeklyAt[cacheKey]; ok && at.Equal(cachedAt) {
			delete(agWeeklyCache, cacheKey)
			delete(agWeeklyAt, cacheKey)
		}
		agWeeklyMu.Unlock()
	}

	url := antigravityQuotaBaseURL + "/v1internal:retrieveUserQuotaSummary"
	reqBody := map[string]any{}
	if projectID != "" {
		reqBody["project"] = projectID
	}
	bodyBytes, _ := json.Marshal(reqBody)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "antigravity/1.0.0")
	req.Header.Set("X-Client-Name", "antigravity")
	req.Header.Set("X-Client-Version", "0.1.0")

	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("retrieveUserQuotaSummary returned %d", resp.StatusCode)
	}

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}

	res := ParseWeeklyQuotaSummary(respBytes)
	if len(res) > 0 {
		agWeeklyMu.Lock()
		agWeeklyCache[cacheKey] = res
		agWeeklyAt[cacheKey] = now
		// Opportunistic sweep: drop entries older than 2x TTL so dead
		// token keys drain without a dedicated goroutine.
		cutoff := now.Add(-2 * agWeeklyTTL)
		for k, at := range agWeeklyAt {
			if at.Before(cutoff) {
				delete(agWeeklyCache, k)
				delete(agWeeklyAt, k)
			}
		}
		agWeeklyMu.Unlock()
	}
	return res, nil
}
