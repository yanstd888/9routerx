// 9RouterX - hermetic security tests for Antigravity multi-account routing:
// distinct connection ids, full rotation, per-account quota fallthrough and
// provider isolation (antigravity != opencode).
package chat

import (
	"context"
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/handlerutil"
)

// securitySeedAntigravity inserts an Antigravity OAuth connection whose upstream
// is the given fake server. The id comes from uuid.NewString(), which is what
// the dashboard add-connection path mints.
func securitySeedAntigravity(t *testing.T, info *db.Repo, id, email, token, baseURL string, priority int) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"apiKey":      token,
		"accessToken": token,
		"email":       email,
		"baseUrl":     baseURL,
		"projectId":   "proj-" + id[:8],
		"providerSpecificData": map[string]any{
			"projectId": "proj-" + id[:8],
		},
	})
	if err != nil {
		t.Fatalf("marshal connection data: %v", err)
	}
	if _, err := info.RawDB().Exec(
		`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt)
		 VALUES (?, 'antigravity', 'oauth', ?, ?, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
		id, email, priority, string(raw)); err != nil {
		t.Fatalf("seed antigravity connection %s: %v", id, err)
	}
}

// Two active Antigravity accounts must have distinct connection ids, and the
// default rotation must use BOTH of them (not pin every request on the
// highest-priority account until it fails).
func TestSecurityAntigravity_TwoAccountsDistinctIDsAndAllActiveUsed(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	dropSeededConn(t, database)
	ClearAntigravityQuotaCache()
	t.Cleanup(ClearAntigravityQuotaCache)

	repo := db.NewRepo(database)
	idA, idB := uuid.NewString(), uuid.NewString()
	securitySeedAntigravity(t, repo, idA, "alpha@gmail.com", "tok-alpha", "http://127.0.0.1:1", 1)
	securitySeedAntigravity(t, repo, idB, "bravo@gmail.com", "tok-bravo", "http://127.0.0.1:1", 2)
	if idA == idB {
		t.Fatal("test setup mints colliding ids")
	}

	rows, err := repo.GetProviderConnections("antigravity", true)
	if err != nil || len(rows) != 2 {
		t.Fatalf("active antigravity connections = %d (err %v), want 2", len(rows), err)
	}
	h := NewChatHandler(repo)

	// Distinct sessions under the default round-robin must alternate between
	// both active accounts (effective sticky limit is 1 per new session).
	picked := map[string]int{}
	for i := 0; i < 4; i++ {
		ctx := handlerutil.WithSessionID(context.Background(), uuid.NewString())
		conn, _, err := h.GetBestConnectionWithContext(ctx, "antigravity", "", nil, "")
		if err != nil || conn == nil {
			t.Fatalf("pick %d: %v", i+1, err)
		}
		picked[conn.ID]++
	}
	if picked[idA] == 0 || picked[idB] == 0 {
		t.Fatalf("rotation never used one of the two accounts: %v (ids %s / %s)", picked, idA, idB)
	}
	if picked[idA] != 2 || picked[idB] != 2 {
		t.Errorf("round-robin split = %v, want 2 picks each", picked)
	}
}

// A quota 429 on account A must fall through to account B, answer the client,
// and park ONLY account A. Account B's quota state and model lock must stay
// clean so it keeps serving the next request.
func TestSecurityAntigravity_Quota429FallsThroughMarksOnlyFailedAccount(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	dropSeededConn(t, database)
	ClearAntigravityQuotaCache()
	t.Cleanup(ClearAntigravityQuotaCache)

	var exhaustedHits, healthyHits atomic.Int32
	exhausted := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		exhaustedHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"code":429,"message":"Resource has been exhausted (e.g. check quota).","status":"RESOURCE_EXHAUSTED","details":[{"reason":"QUOTA_EXHAUSTED"}]}}`))
	}))
	defer exhausted.Close()
	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		healthyHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"OK from bravo"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":3}}}`))
	}))
	defer healthy.Close()

	// Hermetic quota discovery: report the model exhausted on the 429 account so
	// the per-connection quota cache records exactly what the real RPC would.
	resetAt := time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339)
	quotaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":{"gemini-3.8-flash-high":{"quotaInfo":{"remainingFraction":0,"resetTime":"` + resetAt + `"}}}}`))
	}))
	defer quotaSrv.Close()
	oldQuotaBase := antigravityQuotaBaseURL
	antigravityQuotaBaseURL = quotaSrv.URL
	defer func() { antigravityQuotaBaseURL = oldQuotaBase }()

	repo := db.NewRepo(database)
	idA, idB := uuid.NewString(), uuid.NewString()
	securitySeedAntigravity(t, repo, idA, "alpha@gmail.com", "tok-alpha", exhausted.URL, 1)
	securitySeedAntigravity(t, repo, idB, "bravo@gmail.com", "tok-bravo", healthy.URL, 2)

	h := NewChatHandler(repo)
	body := []byte(`{"model":"gemini-3.8-flash-high","messages":[{"role":"user","content":"ping"}]}`)
	rec := httptest.NewRecorder()
	if err := h.handleAccountFallback(context.Background(), rec, "antigravity", "gemini-3.8-flash-high", "", body, false, false, "/v1/chat/completions"); err != nil {
		t.Fatalf("fallback after quota 429 failed: %v", err)
	}
	if exhaustedHits.Load() < 1 {
		t.Fatal("exhausted account was never attempted")
	}
	if healthyHits.Load() != 1 {
		t.Fatalf("healthy account hits = %d, want 1 (must fall through to the next connection)", healthyHits.Load())
	}
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "OK from bravo") {
		t.Fatalf("client response = %d %q, want 200 serving the healthy account", rec.Code, rec.Body.String())
	}

	// Only the account that actually returned 429 is parked.
	runout, _ := repo.IsConnectionModelLocked(idA, "gemini-3.8-flash-high")
	if !runout {
		t.Error("429 account was not model-locked")
	}
	if blocked, _ := repo.IsConnectionModelLocked(idB, "gemini-3.8-flash-high"); blocked {
		t.Error("healthy account was model-locked by the other account's 429")
	}
	if !IsAntigravityModelBlocked(idA, "gemini-3.8-flash-high") {
		// The 429 carried a reset duration / quota marker and must park A in the quota cache.
		t.Error("429 account was not blocked in the antigravity quota cache")
	}
	if IsAntigravityModelBlocked(idB, "gemini-3.8-flash-high") {
		t.Error("healthy account was blocked in the antigravity quota cache by the other account's 429")
	}

	// The next request must land on the healthy account, never back on A.
	conn, _, err := h.GetBestConnection("antigravity", "", nil, "gemini-3.8-flash-high")
	if err != nil || conn == nil {
		t.Fatalf("next pick after fallthrough: %v", err)
	}
	if conn.ID != idB {
		t.Errorf("next request picked %q, want healthy account %q", conn.ID, idB)
	}
}

// Provider isolation: a pinned connection id belonging to another provider must
// be refused for Antigravity (the pin is forwarded from the client), and normal
// selection must never return an OpenCode row for an Antigravity request.
func TestSecurityAntigravity_ProviderIsolationHolds(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	dropSeededConn(t, database)
	ClearAntigravityQuotaCache()
	t.Cleanup(ClearAntigravityQuotaCache)

	repo := db.NewRepo(database)
	agID := uuid.NewString()
	opencodeID := uuid.NewString()
	securitySeedAntigravity(t, repo, agID, "alpha@gmail.com", "tok-alpha", "http://127.0.0.1:1", 1)
	if err := repo.CreateProviderConnection(opencodeID, "opencode", "apikey", "OpenCode Free",
		`{"apiKey":"oc-public-token","defaultModel":"deepseek-v4.1-flash-free"}`); err != nil {
		t.Fatalf("seed opencode connection: %v", err)
	}
	h := NewChatHandler(repo)

	// 1. A client-supplied pin to an OpenCode connection must be rejected.
	if conn, _, err := h.GetBestConnection("antigravity", opencodeID, nil, ""); err == nil {
		t.Fatalf("antigravity accepted a pinned opencode connection: %v", conn)
	}

	// 2. Antigravity selection only ever returns Antigravity rows.
	for i := 0; i < 4; i++ {
		conn, data, err := h.GetBestConnection("antigravity", "", nil, "")
		if err != nil || conn == nil {
			t.Fatalf("pick %d: %v", i+1, err)
		}
		if conn.ID != agID || conn.Provider != "antigravity" {
			t.Fatalf("antigravity pick %d returned %s/%s", i+1, conn.Provider, conn.ID)
		}
		if data != nil && data.AccessToken != "" && data.AccessToken != "tok-alpha" {
			t.Fatalf("antigravity pick %d carried foreign credential %q", i+1, data.AccessToken)
		}
	}

	// 3. OpenCode selection never returns the Antigravity row.
	oc, _, err := h.GetBestConnection("opencode", "", nil, "")
	if err != nil || oc == nil {
		t.Fatalf("opencode pick: %v", err)
	}
	if oc.ID != opencodeID || oc.Provider != "opencode" {
		t.Fatalf("opencode pick returned %s/%s", oc.Provider, oc.ID)
	}
	if conn, _, err := h.GetBestConnection("opencode", agID, nil, ""); err == nil {
		t.Fatalf("opencode accepted a pinned antigravity connection: %v", conn)
	}
}
