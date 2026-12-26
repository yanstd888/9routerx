// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"context"
	"database/sql"
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yanstd888/9routerx/internal/db"
)

// Antigravity multi-account contract, reproduced hermetically (fake upstreams,
// no network — ROUTERX_BLOCK_NET=1 seals any dial that is not an httptest
// server):
//
//	1. Two Google accounts signed in => two distinct connection ids.
//	2. Under rotation every active account is used.
//	3. A 429/quota verdict on one account falls through to the next account and
//	   marks ONLY the account that failed.
//	4. Provider isolation: an antigravity request never lands on an opencode
//	   connection and an antigravity failure never locks one.

// seedAntigravityConn inserts an antigravity OAuth connection pointing at its
// own fake upstream, carrying the Google email the duplicate detector matches on.
func seedAntigravityConn(t *testing.T, database *sql.DB, id, email, token, baseURL string, priority int) {
	t.Helper()
	data, _ := json.Marshal(map[string]any{
		"apiKey":      token,
		"accessToken": token,
		"baseUrl":     baseURL,
		"projectId":   "proj-" + id,
		"email":       email,
		"expiresAt":   "2099-01-01T00:00:00Z",
		"providerSpecificData": map[string]any{
			"projectId": "proj-" + id,
			"email":     email,
		},
	})
	q := `INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt)
		VALUES (?, 'antigravity', 'oauth', ?, ?, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`
	if _, err := database.Exec(q, id, email, priority, string(data)); err != nil {
		t.Fatalf("seed antigravity connection %s: %v", id, err)
	}
}

// antigravityAnswerServer answers a Cloud Code generateContent call with the
// labelled candidate, and counts every hit so a test can tell which account
// served the turn.
func antigravityAnswerServer(t *testing.T, label string, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		resp := map[string]any{"response": map[string]any{
			"candidates": []map[string]any{{
				"content": map[string]any{
					"parts": []map[string]any{{"text": "ANSWER-FROM-" + label}},
					"role":  "model",
				},
				"finishReason": "STOP",
			}},
		}}
		b, _ := json.Marshal(resp)
		_, _ = w.Write(b)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// antigravityQuotaServer answers every call with the 429 RESOURCE_EXHAUSTED
// envelope Google returns when an account's quota is spent.
func antigravityQuotaServer(t *testing.T, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"code":429,"message":"Quota exceeded for quota metric 'generate_content_free_tier_requests'","status":"RESOURCE_EXHAUSTED"}}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// withFakeAntigravityQuota keeps the 429 path hermetic and points the live-quota
// discovery RPC at a local stub: on a 429 the fallback calls
// RefreshAntigravityQuota, which builds its own http.Client against
// antigravityQuotaBaseURL (cloudcode-pa.googleapis.com) — a dial the testnet
// seal does not cover. Clearing the package-level quota cache and strikes on
// both sides keeps one subtest's reading from leaking into the next.
func withFakeAntigravityQuota(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":{}}`))
	}))
	old := antigravityQuotaBaseURL
	antigravityQuotaBaseURL = srv.URL
	ClearAntigravityQuotaCache()
	t.Cleanup(func() {
		antigravityQuotaBaseURL = old
		srv.Close()
		ClearAntigravityQuotaCache()
		ClearAntigravityStrikes("conn-ag-a", "gemini-3.8-flash-high")
		ClearAntigravityStrikes("conn-ag-b", "gemini-3.8-flash-high")
		ClearAntigravityStrikes("conn-ag-c", "gemini-3.8-flash-high")
	})
}

// connJSON returns the stored data blob of a connection as a map, so a test can
// inspect the account-scoped cooldown the fallback writer set.
func connJSON(t *testing.T, repo *db.Repo, id string) map[string]any {
	t.Helper()
	c, err := repo.GetProviderConnectionByID(id)
	if err != nil || c == nil {
		t.Fatalf("GetProviderConnectionByID(%s): %v", id, err)
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(c.Data), &data); err != nil {
		t.Fatalf("decode connection %s data: %v", id, err)
	}
	return data
}

// Two Antigravity accounts signed in: each has its own id and, under
// round-robin, every active account is used — no account is starved by the
// other. Table-driven over the served-turn count so a regression that pins one
// account is visible immediately.
func TestAntigravity_TwoAccounts_AllRotated(t *testing.T) {
	tests := []struct {
		name      string
		requests  int
		wantA     int32
		wantB     int32
		wantFirst string
	}{
		{name: "two turns alternate", requests: 2, wantA: 1, wantB: 1, wantFirst: "ANSWER-FROM-A"},
		{name: "four turns split evenly", requests: 4, wantA: 2, wantB: 2, wantFirst: "ANSWER-FROM-A"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var hitsA, hitsB atomic.Int32
			srvA := antigravityAnswerServer(t, "A", &hitsA)
			srvB := antigravityAnswerServer(t, "B", &hitsB)

			database, cleanup := setupChatTestDB(t)
			defer cleanup()
			if _, err := database.Exec(`DELETE FROM providerConnections`); err != nil {
				t.Fatalf("clear connections: %v", err)
			}
			seedAntigravityConn(t, database, "conn-ag-a", "alpha@gmail.com", "tok-a", srvA.URL, 1)
			seedAntigravityConn(t, database, "conn-ag-b", "beta@gmail.com", "tok-b", srvB.URL, 2)

			repo := db.NewRepo(database)
			if err := repo.SetProviderStrategy("antigravity", db.ProviderStrategy{
				RotateStrategy: "round-robin",
				StickyLimit:    1,
			}); err != nil {
				t.Fatalf("SetProviderStrategy: %v", err)
			}
			h := NewChatHandler(repo)

			// The two connections are distinct rows with distinct ids and
			// distinct Google account identities.
			conns, err := repo.GetProviderConnections("antigravity", true)
			if err != nil {
				t.Fatalf("GetProviderConnections: %v", err)
			}
			if len(conns) != 2 {
				t.Fatalf("active antigravity connections = %d, want 2", len(conns))
			}
			if conns[0].ID == conns[1].ID {
				t.Fatalf("two accounts share connection id %q", conns[0].ID)
			}

			body := []byte(`{"model":"gemini-3.8-flash-high","messages":[{"role":"user","content":"hi"}]}`)
			for i := 0; i < tt.requests; i++ {
				rec := httptest.NewRecorder()
				if err := h.handleAccountFallback(context.Background(), rec, "antigravity", "gemini-3.8-flash-high", "", body, false, false, "/v1/chat/completions"); err != nil {
					t.Fatalf("request %d: %v", i+1, err)
				}
				if rec.Code != http.StatusOK {
					t.Fatalf("request %d status = %d, body %s", i+1, rec.Code, rec.Body.String())
				}
				if i == 0 && !strings.Contains(rec.Body.String(), tt.wantFirst) {
					t.Errorf("first turn served by %q, want %q", rec.Body.String(), tt.wantFirst)
				}
			}
			if hitsA.Load() != tt.wantA || hitsB.Load() != tt.wantB {
				t.Errorf("upstream hits A=%d B=%d, want A=%d B=%d — both accounts must be rotated",
					hitsA.Load(), hitsB.Load(), tt.wantA, tt.wantB)
			}
		})
	}
}

// A 429/quota verdict on the first Antigravity account must fall through to the
// next active Antigravity connection, succeed there, and mark ONLY the failing
// account — the healthy account must stay unlocked and keep serving the next
// turn without re-hitting the exhausted one.
func TestAntigravity_Quota429_FallsThroughAndMarksOnlyThatAccount(t *testing.T) {
	tests := []struct {
		name string
		// The quota verdict is account- or model-scoped depending on the body;
		// either way the failed account is locked and the healthy one is not.
		quotaBody string
	}{
		{name: "resource exhausted quota", quotaBody: `{"error":{"code":429,"message":"Quota exceeded for quota metric 'generate_content_free_tier_requests'","status":"RESOURCE_EXHAUSTED"}}`},
		{name: "plain rate limit", quotaBody: `{"error":{"code":429,"message":"rate limited"}}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withFakeAntigravityQuota(t)
			var hitsA, hitsB atomic.Int32
			srvA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hitsA.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(tt.quotaBody))
			}))
			t.Cleanup(srvA.Close)
			srvB := antigravityAnswerServer(t, "B", &hitsB)

			database, cleanup := setupChatTestDB(t)
			defer cleanup()
			if _, err := database.Exec(`DELETE FROM providerConnections`); err != nil {
				t.Fatalf("clear connections: %v", err)
			}
			seedAntigravityConn(t, database, "conn-ag-a", "alpha@gmail.com", "tok-a", srvA.URL, 1)
			seedAntigravityConn(t, database, "conn-ag-b", "beta@gmail.com", "tok-b", srvB.URL, 2)

			repo := db.NewRepo(database)
			h := NewChatHandler(repo)

			body := []byte(`{"model":"gemini-3.8-flash-high","messages":[{"role":"user","content":"hi"}]}`)
			rec := httptest.NewRecorder()
			if err := h.handleAccountFallback(context.Background(), rec, "antigravity", "gemini-3.8-flash-high", "", body, false, false, "/v1/chat/completions"); err != nil {
				t.Fatalf("first request must fall through to the second account, got: %v", err)
			}
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ANSWER-FROM-B") {
				t.Fatalf("first request served by %q (status %d), want ANSWER-FROM-B", rec.Body.String(), rec.Code)
			}
			if hitsA.Load() != 1 || hitsB.Load() != 1 {
				t.Fatalf("after 429 fallthrough: hits A=%d B=%d, want 1/1", hitsA.Load(), hitsB.Load())
			}

			// Only the failing account carries a lock.
			lockedA, err := repo.IsConnectionModelLocked("conn-ag-a", "gemini-3.8-flash-high")
			if err != nil {
				t.Fatalf("IsConnectionModelLocked(A): %v", err)
			}
			if !lockedA {
				t.Error("the 429 account conn-ag-a must be locked for the model")
			}
			lockedB, err := repo.IsConnectionModelLocked("conn-ag-b", "gemini-3.8-flash-high")
			if err != nil {
				t.Fatalf("IsConnectionModelLocked(B): %v", err)
			}
			if lockedB {
				t.Error("the healthy account conn-ag-b must not be locked by another account's 429")
			}
			if until, _ := connJSON(t, repo, "conn-ag-b")["rateLimitedUntil"].(string); until != "" {
				t.Errorf("conn-ag-b has an account-scoped cooldown %q, want none", until)
			}

			// Second turn: the exhausted account stays excluded, the healthy one
			// answers directly without re-hitting the 429 account.
			rec2 := httptest.NewRecorder()
			if err := h.handleAccountFallback(context.Background(), rec2, "antigravity", "gemini-3.8-flash-high", "", body, false, false, "/v1/chat/completions"); err != nil {
				t.Fatalf("second request: %v", err)
			}
			if !strings.Contains(rec2.Body.String(), "ANSWER-FROM-B") {
				t.Errorf("second request served by %q, want ANSWER-FROM-B", rec2.Body.String())
			}
			if hitsA.Load() != 1 {
				t.Errorf("the locked account was retried: hits A=%d, want 1", hitsA.Load())
			}
			if hitsB.Load() != 2 {
				t.Errorf("healthy account hits B=%d, want 2", hitsB.Load())
			}
		})
	}
}

// With no saved strategy at all the gateway must still use every active
// account: the default round-robin window (sticky 5) may serve a few turns per
// account, but a long enough run has to reach both — an account that is never
// selected is an account the operator added for nothing.
func TestAntigravity_DefaultStrategy_UsesEveryAccount(t *testing.T) {
	withFakeAntigravityQuota(t)
	var hitsA, hitsB atomic.Int32
	srvA := antigravityAnswerServer(t, "A", &hitsA)
	srvB := antigravityAnswerServer(t, "B", &hitsB)

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	if _, err := database.Exec(`DELETE FROM providerConnections`); err != nil {
		t.Fatalf("clear connections: %v", err)
	}
	seedAntigravityConn(t, database, "conn-ag-a", "alpha@gmail.com", "tok-a", srvA.URL, 1)
	seedAntigravityConn(t, database, "conn-ag-b", "beta@gmail.com", "tok-b", srvB.URL, 2)

	// No SetProviderStrategy call: this is the shipped default.
	h := NewChatHandler(db.NewRepo(database))
	body := []byte(`{"model":"gemini-3.8-flash-high","messages":[{"role":"user","content":"hi"}]}`)
	const requests = 12
	for i := 0; i < requests; i++ {
		rec := httptest.NewRecorder()
		if err := h.handleAccountFallback(context.Background(), rec, "antigravity", "gemini-3.8-flash-high", "", body, false, false, "/v1/chat/completions"); err != nil {
			t.Fatalf("request %d: %v", i+1, err)
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d status = %d, body %s", i+1, rec.Code, rec.Body.String())
		}
	}
	if hitsA.Load() == 0 || hitsB.Load() == 0 {
		t.Errorf("under the default strategy hits A=%d B=%d — every active account must be used",
			hitsA.Load(), hitsB.Load())
	}
	if total := hitsA.Load() + hitsB.Load(); total != requests {
		t.Errorf("upstream hits = %d, want %d", total, requests)
	}
}

// A quota verdict on the first Antigravity account must not stop at the second:
// the fallback ladder walks every remaining active connection, so three
// accounts with the first two exhausted still answer on the third — and only
// the two exhausted accounts are marked.
func TestAntigravity_Quota429_WalksEveryConnection(t *testing.T) {
	withFakeAntigravityQuota(t)
	var hitsA, hitsB, hitsC atomic.Int32
	srvA := antigravityQuotaServer(t, &hitsA)
	srvB := antigravityQuotaServer(t, &hitsB)
	srvC := antigravityAnswerServer(t, "C", &hitsC)

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	if _, err := database.Exec(`DELETE FROM providerConnections`); err != nil {
		t.Fatalf("clear connections: %v", err)
	}
	seedAntigravityConn(t, database, "conn-ag-a", "alpha@gmail.com", "tok-a", srvA.URL, 1)
	seedAntigravityConn(t, database, "conn-ag-b", "beta@gmail.com", "tok-b", srvB.URL, 2)
	seedAntigravityConn(t, database, "conn-ag-c", "gamma@gmail.com", "tok-c", srvC.URL, 3)

	repo := db.NewRepo(database)
	h := NewChatHandler(repo)
	body := []byte(`{"model":"gemini-3.8-flash-high","messages":[{"role":"user","content":"hi"}]}`)
	rec := httptest.NewRecorder()
	if err := h.handleAccountFallback(context.Background(), rec, "antigravity", "gemini-3.8-flash-high", "", body, false, false, "/v1/chat/completions"); err != nil {
		t.Fatalf("request must walk past both exhausted accounts: %v", err)
	}
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ANSWER-FROM-C") {
		t.Fatalf("served by %q (status %d), want ANSWER-FROM-C", rec.Body.String(), rec.Code)
	}
	if hitsA.Load() != 1 || hitsB.Load() != 1 || hitsC.Load() != 1 {
		t.Errorf("hits A=%d B=%d C=%d, want 1/1/1 — the ladder must walk every account",
			hitsA.Load(), hitsB.Load(), hitsC.Load())
	}
	for _, id := range []string{"conn-ag-a", "conn-ag-b"} {
		locked, err := repo.IsConnectionModelLocked(id, "gemini-3.8-flash-high")
		if err != nil {
			t.Fatalf("IsConnectionModelLocked(%s): %v", id, err)
		}
		if !locked {
			t.Errorf("exhausted account %s must be locked for the model", id)
		}
	}
	lockedC, err := repo.IsConnectionModelLocked("conn-ag-c", "gemini-3.8-flash-high")
	if err != nil {
		t.Fatalf("IsConnectionModelLocked(conn-ag-c): %v", err)
	}
	if lockedC {
		t.Error("the account that answered must not be locked")
	}
}

// Provider isolation (AGENTS.md §3): an Antigravity request must never be
// dispatched to an opencode connection, even when both hold the same Google
// account email — and an Antigravity 429 must not lock the opencode account.
func TestAntigravity_ProviderIsolation_OpencodeUntouched(t *testing.T) {
	withFakeAntigravityQuota(t)
	var hitsAgA, hitsAgB atomic.Int32
	var hitsOpencode atomic.Int32
	srvAgA := antigravityQuotaServer(t, &hitsAgA)
	srvAgB := antigravityAnswerServer(t, "AG-B", &hitsAgB)
	srvOpencode := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitsOpencode.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"oc","choices":[{"message":{"role":"assistant","content":"OPENCODE-ANSWER"}}]}`))
	}))
	t.Cleanup(srvOpencode.Close)

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	if _, err := database.Exec(`DELETE FROM providerConnections`); err != nil {
		t.Fatalf("clear connections: %v", err)
	}
	seedAntigravityConn(t, database, "conn-ag-a", "shared@gmail.com", "tok-ag-a", srvAgA.URL, 1)
	seedAntigravityConn(t, database, "conn-ag-b", "beta@gmail.com", "tok-ag-b", srvAgB.URL, 2)
	// An opencode connection for the SAME Google account email, with higher
	// priority than the second antigravity account: priority order alone must
	// not let it be selected for an antigravity request.
	ocData, _ := json.Marshal(map[string]any{
		"apiKey": "sk-opencode", "baseUrl": srvOpencode.URL, "email": "shared@gmail.com",
	})
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt)
		VALUES ('conn-oc-1', 'opencode', 'apikey', 'opencode shared', 0, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, string(ocData)); err != nil {
		t.Fatalf("seed opencode connection: %v", err)
	}

	repo := db.NewRepo(database)
	h := NewChatHandler(repo)

	body := []byte(`{"model":"gemini-3.8-flash-high","messages":[{"role":"user","content":"hi"}]}`)
	rec := httptest.NewRecorder()
	if err := h.handleAccountFallback(context.Background(), rec, "antigravity", "gemini-3.8-flash-high", "", body, false, false, "/v1/chat/completions"); err != nil {
		t.Fatalf("antigravity request: %v", err)
	}
	if !strings.Contains(rec.Body.String(), "ANSWER-FROM-AG-B") {
		t.Errorf("antigravity request served by %q, want ANSWER-FROM-AG-B", rec.Body.String())
	}
	if hitsOpencode.Load() != 0 {
		t.Errorf("opencode upstream was called %d times for an antigravity request — cross-provider hijack", hitsOpencode.Load())
	}
	if hitsAgA.Load() != 1 || hitsAgB.Load() != 1 {
		t.Errorf("antigravity hits A=%d B=%d, want 1/1", hitsAgA.Load(), hitsAgB.Load())
	}

	// The opencode account was neither used nor marked by the antigravity 429.
	ocLocked, err := repo.IsConnectionModelLocked("conn-oc-1", "gemini-3.8-flash-high")
	if err != nil {
		t.Fatalf("IsConnectionModelLocked(opencode): %v", err)
	}
	if ocLocked {
		t.Error("an antigravity 429 locked the opencode connection's model")
	}
	if until, _ := connJSON(t, repo, "conn-oc-1")["rateLimitedUntil"].(string); until != "" {
		t.Errorf("an antigravity 429 set an opencode cooldown %q, want none", until)
	}

	// And the reverse: an opencode request with the same account email must
	// still resolve to the opencode connection, never to antigravity.
	ocRec := httptest.NewRecorder()
	ocBody := []byte(`{"model":"some-model","messages":[{"role":"user","content":"hi"}]}`)
	if err := h.handleAccountFallback(context.Background(), ocRec, "opencode", "some-model", "", ocBody, false, false, "/v1/chat/completions"); err != nil {
		t.Logf("opencode request returned: %v", err)
	}
	if hitsOpencode.Load() == 0 && strings.Contains(ocRec.Body.String(), "ANSWER-FROM-AG") {
		t.Error("an opencode request resolved to an antigravity connection — cross-provider hijack")
	}
}
