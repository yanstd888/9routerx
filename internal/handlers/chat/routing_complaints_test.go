// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/resilience"
)

// Complaint 8: usage meta always names serving provider+model+member, the
// combo, and why earlier members did not serve.
func TestUsageMetaJSONFallbackReason(t *testing.T) {
	rec := NewFallbackAttemptRecorder()
	rec.Record(FallbackAttempt{Provider: "antigravity", Model: "gemini-helium-medium", StatusCode: 429})
	rec.Record(FallbackAttempt{Provider: "gemini", Model: "gemini-helium", StatusCode: 200})
	ctx := WithComboDispatch(WithFallbackAttemptRecorder(context.Background(), rec), "combo-gemini-helium")
	info := &UsageLogInfo{Provider: "gemini", Model: "gemini-helium", ConnectionID: "c-tail", RequestedModel: "combo-gemini-helium"}
	meta := usageMetaJSON(ctx, info)
	for _, want := range []string{
		`"provider":"gemini"`, `"model":"gemini-helium"`, `"servedMember":"gemini/gemini-helium"`,
		`"combo":"combo-gemini-helium"`, `"fallbackReason":"antigravity/gemini-helium-medium=429"`,
		`"requestedModel":"combo-gemini-helium"`,
	} {
		if !strings.Contains(meta, want) {
			t.Errorf("meta missing %s; got %s", want, meta)
		}
	}
	if got := fallbackReasonFromAttempts(context.Background(), info); got != "" {
		t.Errorf("no-attempt reason = %q, want empty", got)
	}
}

// Hermes finding 4: a combo row whose head served first records
// fallbackReason "none" explicitly; absence must not be ambiguous with
// rows written before fallback tracking existed.
func TestUsageMetaJSONFallbackReasonNoneForComboHead(t *testing.T) {
	rec := NewFallbackAttemptRecorder()
	rec.Record(FallbackAttempt{Provider: "antigravity", Model: "gemini-helium-medium", StatusCode: 200})
	ctx := WithComboDispatch(WithFallbackAttemptRecorder(context.Background(), rec), "combo-gemini-helium")
	info := &UsageLogInfo{Provider: "antigravity", Model: "gemini-helium-medium", ConnectionID: "c-ag", RequestedModel: "combo-gemini-helium"}
	meta := usageMetaJSON(ctx, info)
	for _, want := range []string{
		`"servedMember":"antigravity/gemini-helium-medium"`,
		`"combo":"combo-gemini-helium"`, `"fallbackReason":"none"`,
	} {
		if !strings.Contains(meta, want) {
			t.Errorf("meta missing %s; got %s", want, meta)
		}
	}
	// A non-combo row carries no fallbackReason at all.
	plain := usageMetaJSON(context.Background(), &UsageLogInfo{Provider: "antigravity", Model: "gemini-helium"})
	if strings.Contains(plain, "fallbackReason") {
		t.Errorf("non-combo meta must omit fallbackReason; got %s", plain)
	}
}

// CodeRabbit minor: fallbackReason is combo-only. A non-combo request whose
// internal retry recorded a failed attempt must not carry the field, and a
// combo row with no attempt recorder at all must not guess "none".
func TestUsageMetaJSONFallbackReasonComboOnlyAndEvidenceBased(t *testing.T) {
	rec := NewFallbackAttemptRecorder()
	rec.Record(FallbackAttempt{Provider: "antigravity", Model: "gemini-helium-medium", StatusCode: 429})
	rec.Record(FallbackAttempt{Provider: "antigravity", Model: "gemini-helium-medium", StatusCode: 200})
	info := &UsageLogInfo{Provider: "antigravity", Model: "gemini-helium-medium", ConnectionID: "c-ag"}
	nonCombo := usageMetaJSON(WithFallbackAttemptRecorder(context.Background(), rec), info)
	if strings.Contains(nonCombo, "fallbackReason") {
		t.Errorf("non-combo meta leaked fallbackReason; got %s", nonCombo)
	}
	// Combo named and dispatch installed the recorder, but it is still
	// empty: usage is logged inside the forward, before the combo loop
	// records the serving attempt, so empty means no earlier member
	// failed — the head served, recorded as "none" (the real dispatch
	// path is pinned by TestComboDispatchFallbackReasonThroughRealPath).
	empty := usageMetaJSON(
		WithComboDispatch(WithFallbackAttemptRecorder(context.Background(), NewFallbackAttemptRecorder()), "combo-x"),
		info)
	if !strings.Contains(empty, `"fallbackReason":"none"`) {
		t.Errorf("combo meta with empty recorder = %s, want fallbackReason none", empty)
	}
	// Combo named, recorder absent entirely: same.
	absent := usageMetaJSON(WithComboDispatch(context.Background(), "combo-x"), info)
	if strings.Contains(absent, "fallbackReason") {
		t.Errorf("combo meta without recorder guessed fallbackReason; got %s", absent)
	}
}

// TestComboDispatchFallbackReasonThroughRealPath drives the actual combo
// dispatch (HandleChatCompletions -> handleComboFallback), where attempts
// are recorded with status 0 and the error: a serving head must produce
// fallbackReason "none", and a failed head must name only the failure —
// never the serving member as "=0".
func TestComboDispatchFallbackReasonThroughRealPath(t *testing.T) {
	run := func(t *testing.T, headStatus int) string {
		t.Helper()
		resilience.ResetModelLockouts()
		head := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if headStatus != http.StatusOK {
				w.WriteHeader(headStatus)
				_, _ = w.Write([]byte(`{"error":{"message":"head unavailable"}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"head answered"}}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`))
		}))
		defer head.Close()
		tail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"tail answered"}}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`))
		}))
		defer tail.Close()

		database, cleanup := setupChatTestDB(t)
		t.Cleanup(cleanup)
		database.Exec(`DELETE FROM providerConnections`)
		database.Exec(`DELETE FROM combos`)
		for _, conn := range []struct{ id, provider, url string }{
			{"conn-head", "openai", head.URL},
			{"conn-tail", "deepseek", tail.URL},
		} {
			data, _ := json.Marshal(map[string]any{"apiKey": "sk-mock", "baseUrl": conn.url})
			if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES (?, ?, 'apikey', ?, 0, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, conn.id, conn.provider, conn.id, string(data)); err != nil {
				t.Fatalf("seed connection %s: %v", conn.id, err)
			}
		}
		models, _ := json.Marshal([]string{"openai/gpt-4o", "deepseek/deepseek-chat"})
		if _, err := database.Exec(`INSERT INTO combos (id, name, kind, models, createdAt, updatedAt) VALUES ('c-fr', 'fr-combo', 'fallback', ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, string(models)); err != nil {
			t.Fatalf("seed combo: %v", err)
		}

		h := NewChatHandler(db.NewRepo(database))
		req := httptest.NewRequest(http.MethodPost, "/chat/completions", strings.NewReader(`{"model":"fr-combo","messages":[{"role":"user","content":"hi"}],"stream":false}`))
		rec := httptest.NewRecorder()
		h.HandleChatCompletions(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("dispatch status = %d: %s", rec.Code, rec.Body.String())
		}
		var meta string
		if err := database.QueryRow(`SELECT meta FROM usageHistory ORDER BY rowid DESC LIMIT 1`).Scan(&meta); err != nil {
			t.Fatalf("query usageHistory meta: %v", err)
		}
		return meta
	}

	t.Run("head serves", func(t *testing.T) {
		meta := run(t, http.StatusOK)
		if !strings.Contains(meta, `"fallbackReason":"none"`) {
			t.Errorf("meta = %s, want fallbackReason none", meta)
		}
		if strings.Contains(meta, "=0") {
			t.Errorf("meta = %s, serving member reported as failure", meta)
		}
	})
	t.Run("head fails tail serves", func(t *testing.T) {
		meta := run(t, http.StatusServiceUnavailable)
		if !strings.Contains(meta, `"fallbackReason":"openai/gpt-4o=503"`) {
			t.Errorf("meta = %s, want fallbackReason openai/gpt-4o=503 only", meta)
		}
		if strings.Contains(meta, "=0") {
			t.Errorf("meta = %s, serving member reported as failure", meta)
		}
	})
}
