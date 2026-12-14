// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"9routerx/proxy/internal/db"
	json "9routerx/proxy/internal/fastjson"
	"9routerx/proxy/internal/proxy"
	"9routerx/proxy/internal/translator"
)

// A second call must reach the same upstream while the first model cools down.
func TestModelFailureKeepsSiblingAvailable(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		body   string
	}{
		{"invalid ID", 400, `{"error":{"message":"Invalid model ID"}}`},
		{"missing model", 404, `{"error":{"code":"model_not_found","message":"No such model"}}`},
		{"unsupported model", 401, `{"error":{"message":"Model model-a is not supported"}}`},
		{"model denial", 401, `{"error":{"message":"This model is not supported on your plan"}}`},
		{"paid model", 402, `{"error":{"message":"Insufficient account funds"}}`},
		{"paid model quota", 402, `{"error":{"message":"Quota exceeded for model-a"}}`},
		{"plan restriction", 403, `{"error":{"message":"Access denied","code":"model_not_in_plan"}}`},
		{"model access", 403, `{"error":{"message":"You do not have access to model-a"}}`},
		{"model disabled", 403, `{"error":{"message":"Model model-a is disabled"}}`},
		{"named throttle", 429, `{"error":{"message":"Rate limit reached for model-a on this account"}}`},
		{"plain text", 429, "Rate limit exceeded for model-a"},
		{"explicit scope", 429, `{"error":{"message":"Too many requests","scope":"model"}}`},
		{"numeric code", 429, `{"error":{"code":429,"message":"Too many requests","scope":"model"}}`},
		{"model field", 429, `{"error":{"model":"model-a","message":"Too many requests"}}`},
		{"per-model limit", 429, `{"error":{"message":"Per-model rate limit reached"}}`},
		{"model quota", 429, `{"error":{"message":"Quota exceeded for this model"}}`},
		{"model rate limit code", 429, `{"error":{"code":"model_rate_limit_exceeded","message":"Slow down"}}`},
		{"model capacity", 429, `{"error":{"message":"MODEL_CAPACITY_EXHAUSTED"}}`},
		{"named outage", 503, `{"error":{"message":"Unable to serve model-a"}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newModelFailureHandler(t, tt.status, tt.body)
			if cooling, _ := h.FreeResilience.IsCooling("groq"); cooling {
				t.Error("one model put the free provider in cooldown")
			}
			conn, err := h.Repo.GetProviderConnectionByID("shared")
			if err != nil || conn == nil {
				t.Fatalf("read connection: %v", err)
			}
			if conn.IsActive != 1 {
				t.Error("model error deactivated the key")
			}
			if _, cooling := db.ConnectionCooldownUntil(conn.Data); cooling {
				t.Error("model error set rateLimitedUntil on the key")
			}
			retryable := tt.status != 400 && tt.status != 404
			if retryable {
				assertModelError(t, conn.Data, tt.status)
			}
			rec := httptest.NewRecorder()
			body := []byte(`{"model":"model-b","messages":[{"role":"user","content":"hi"}]}`)
			if err := h.handleAccountFallback(t.Context(), rec, "groq", "model-b", "", body, false, false, "/v1/chat/completions"); err != nil {
				t.Fatalf("sibling request failed: %v", err)
			}
			if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
				t.Fatalf("sibling response = %d %s", rec.Code, rec.Body.String())
			}
			locked, err := h.Repo.IsConnectionModelLocked("shared", "model-a")
			if err != nil || locked != retryable {
				t.Errorf("model-a locked = %v after sibling success, err = %v", locked, err)
			}
		})
	}
}

func assertModelError(t *testing.T, raw string, status int) {
	t.Helper()
	var data struct {
		LastError struct {
			Model  string `json:"model"`
			Status int    `json:"status"`
		} `json:"lastError"`
	}
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		t.Fatal(err)
	}
	if data.LastError.Model != "model-a" || data.LastError.Status != status {
		t.Errorf("lastError = %+v, want model-a and %d", data.LastError, status)
	}
}

func TestKeyFailureStillParksConnection(t *testing.T) {
	for _, tt := range []struct {
		status int
		msg    string
	}{
		{401, "Invalid API key for model-a"},
		{402, "Account credits are exhausted"},
		{429, "API key rate limit exceeded while serving model-a"},
		{429, "Account quota exceeded while serving model-a"},
		{429, "Key-level rate limit reached for model-a"},
		{429, "Quota exceeded across all models including model-a"},
		{429, "Rate limit exceeded for model-abc"},
		{429, "Rate limit exceeded"},
	} {
		t.Run(tt.msg, func(t *testing.T) {
			h := newModelFailureHandler(t, tt.status, `{"error":{"message":"`+tt.msg+`"}}`)
			conn, err := h.Repo.GetProviderConnectionByID("shared")
			if err != nil || conn == nil {
				t.Fatalf("read connection: %v", err)
			}
			if until, ok := db.ConnectionCooldownUntil(conn.Data); !ok || !until.After(time.Now()) {
				t.Fatal("missing account cooldown")
			}
			var data struct {
				LastError struct {
					Message string `json:"message"`
					Status  int    `json:"status"`
				} `json:"lastError"`
			}
			if err := json.Unmarshal([]byte(conn.Data), &data); err != nil || data.LastError.Message != tt.msg || data.LastError.Status != tt.status {
				t.Fatalf("key error = %+v, err = %v", data.LastError, err)
			}
			if _, _, err := h.getBestConnection("groq", "", nil, "model-b"); err == nil {
				t.Error("key-wide failure still allowed model-b")
			}
			if err := h.Repo.ClearConnectionRateLimit("shared"); err != nil {
				t.Fatal(err)
			}
			if _, _, err := h.getBestConnection("groq", "", nil, "model-b"); err != nil {
				t.Errorf("clearing the key cooldown did not restore model-b: %v", err)
			}
		})
	}
}

func newModelFailureHandler(t *testing.T, status int, response string) *ChatHandler {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string `json:"model"`
		}
		if err := json.UnmarshalRead(r.Body, &req); err != nil {
			t.Errorf("read model: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Model {
		case "model-a":
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(response))
		case "model-b":
			_, _ = w.Write([]byte(chatCompletionBody))
		default:
			t.Errorf("unexpected upstream model %q", req.Model)
		}
	}))
	t.Cleanup(srv.Close)
	h, _ := newResilienceTestHandler(t)
	database := h.Repo.RawDB()
	dropCatalogSeededConns(t, database)
	seedConnDB(t, database, "groq", "shared", "test-key", srv.URL)
	ctx := proxy.WithSeatBudget(t.Context(), 100)
	body := []byte(`{"model":"model-a","messages":[{"role":"user","content":"hi"}]}`)
	err := h.handleAccountFallback(ctx, httptest.NewRecorder(), "groq", "model-a", "", body, false, false, "/v1/chat/completions")
	var ue *upstreamError
	if !errors.As(err, &ue) || ue.StatusCode != status || string(ue.Body) != response {
		t.Fatalf("first call = %v, want upstream %d with original body", err, status)
	}
	return h
}

func TestModelFailureBehindAliasSkipsBreaker(t *testing.T) {
	h, provider := newResilienceTestHandler(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"message":"Unable to serve model-a"}}`))
	}))
	t.Cleanup(srv.Close)
	cfg := resilienceTestConfig()
	cfg.BaseURL = srv.URL
	ctx := translator.WithRequestedModel(t.Context(), "public-alias")
	body := []byte(`{"model":"model-a","messages":[{"role":"user","content":"hi"}]}`)
	err := h.forwardRequest(ctx, httptest.NewRecorder(), cfg, "test-key", body, false, false, nil, srv.Client(), provider, false, false)
	var ue *upstreamError
	if !errors.As(err, &ue) || ue.StatusCode != http.StatusInternalServerError {
		t.Fatalf("expected upstream 500, got %v", err)
	}
	if count := h.Resilience.BreakerStatus(provider).FailureCount; count != 0 {
		t.Errorf("provider breaker failures = %d, want 0 for the resolved model", count)
	}
}

func TestModelFailureSkipsCodexAccountCache(t *testing.T) {
	ClearCodexQuotaCache()
	t.Cleanup(ClearCodexQuotaCache)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"Quota exceeded for this model","type":"usage_limit_reached","resets_in_seconds":600}}`))
	}))
	t.Cleanup(srv.Close)
	h, _ := newResilienceTestHandler(t)
	seedCodexConn(t, h.Repo.RawDB(), "shared-cx", "providerSpecificData", []string{codexAstra, codexLuna}, srv.URL+"/v1/responses")
	body := []byte(`{"model":"` + codexLuna + `","input":[{"role":"user","content":"hi"}]}`)
	err := h.handleAccountFallback(t.Context(), httptest.NewRecorder(), "codex", codexLuna, "", body, false, false, "/v1/responses")
	var ue *upstreamError
	if !errors.As(err, &ue) || ue.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected upstream 429, got %v", err)
	}
	if IsCodexConnectionExhausted("shared-cx") {
		t.Error("model quota cached as an exhausted Codex account")
	}
	if _, _, err := h.getBestConnection("codex", "", nil, codexAstra); err != nil {
		t.Errorf("sibling selection failed: %v", err)
	}
}

func TestModelFailureScope(t *testing.T) {
	for _, tt := range []struct {
		status int
		body   string
		want   bool
	}{
		{400, `{"error":{"message":"Invalid model ID"}}`, true},
		{404, `{"error":{"message":"Model not found"}}`, true},
		{404, `{"error":{"message":"Endpoint not found"}}`, false},
		{429, `{"error":{"message":"Too many requests for model-a","scope":"key"}}`, false},
		{429, `{"error":{"message":"Model quota reached","code":"invalid_api_key"}}`, false},
		{429, `{"error":{"message":"Rate limit for 'model-a' in organization test"}}`, true},
		{503, `{"error":{"message":"Capacity exhausted, model=model-a"}}`, true},
		{503, `{"error":{"message":"Service unavailable"}}`, false},
	} {
		t.Run(extractErrorText([]byte(tt.body)), func(t *testing.T) {
			body := []byte(tt.body)
			if got := isModelScopedError(tt.status, extractErrorText(body), "vendor/model-a", body); got != tt.want {
				t.Errorf("model-scoped = %v, want %v", got, tt.want)
			}
		})
	}
}
