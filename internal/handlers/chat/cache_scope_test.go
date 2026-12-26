// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package chat

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/guardrails"
	"github.com/yanstd888/9routerx/internal/handlers/shared"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/middleware"
	"github.com/yanstd888/9routerx/internal/models"
	"github.com/yanstd888/9routerx/internal/promptcache"
	"github.com/yanstd888/9routerx/internal/semanticcache"
	"github.com/yanstd888/9routerx/internal/translator"
)

const promptScopeTestBody = `{"model":"gpt-4o","messages":[{"role":"user","content":"Ping 123"}],"stream":false}`

const promptScopeTestAnswer = `{"id":"chatcmpl-cached","choices":[{"message":{"role":"assistant","content":"Pong 123"}}]}`

// requestAs builds a non-streaming chat request authenticated as apiKeyID with
// an optional client session header.
func requestAs(apiKeyID, sessionID, body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	if sessionID != "" {
		req.Header.Set("x-session-id", sessionID)
	}
	ctx := context.WithValue(req.Context(), middleware.ApiKeyContextKey, &models.APIKey{ID: apiKeyID})
	return req.WithContext(ctx)
}

// The exact-prompt key must name its owner and session, the same inputs the
// semantic lane frames into its key.
func TestPromptCacheKeyScopedByOwnerAndSession(t *testing.T) {
	reqA := requestAs("key-a", "sess-1", promptScopeTestBody)
	reqB := requestAs("key-b", "sess-1", promptScopeTestBody)
	reqOtherSession := requestAs("key-a", "sess-2", promptScopeTestBody)
	reqSame := requestAs("key-a", "sess-1", promptScopeTestBody)

	// The handler installs the session header on the context before the cache
	// lanes run; mirror that here.
	withSession := func(req *http.Request) context.Context {
		return handlerutil.WithSessionID(req.Context(), handlerutil.ExtractSessionID(req))
	}

	keyA := promptCacheKey(reqA, withSession(reqA), "hash")
	keyB := promptCacheKey(reqB, withSession(reqB), "hash")
	keyOtherSession := promptCacheKey(reqOtherSession, withSession(reqOtherSession), "hash")
	keySame := promptCacheKey(reqSame, withSession(reqSame), "hash")

	if keyA == keyB {
		t.Fatalf("different API keys share prompt cache key %q", keyA)
	}
	if keyA == keyOtherSession {
		t.Fatalf("different sessions share prompt cache key %q", keyA)
	}
	if keyA != keySame {
		t.Fatalf("same owner/session produced different keys: %q vs %q", keyA, keySame)
	}
}

// A prompt-cache entry stored for one API key must not be served to another key
// that sends the identical body.
func TestPromptCacheDoesNotCrossAPIKeys(t *testing.T) {
	sem := semanticcache.New(semanticcache.Config{
		Enabled:    true,
		TTL:        time.Hour,
		MaxEntries: 100,
	}, semanticcache.NewLRUStore(10, time.Hour))
	prompt := promptcache.New(16, time.Hour)
	handler := &ChatHandler{Repo: newTestRepo(t), SemanticCache: sem, PromptCache: prompt}

	ownerReq := requestAs("key-a", "sess-1", promptScopeTestBody)
	hash, ok := promptcache.HashRequest("gpt-4o", []byte(promptScopeTestBody))
	if !ok {
		t.Fatal("HashRequest returned ok=false for a hashable body")
	}
	ownerCtx := handlerutil.WithSessionID(ownerReq.Context(), handlerutil.ExtractSessionID(ownerReq))
	prompt.Set(promptCacheKey(ownerReq, ownerCtx, hash), "gpt-4o", "application/json", http.StatusOK, []byte(promptScopeTestAnswer), false)

	// Same body, same session, different API key: must miss.
	otherReq := requestAs("key-b", "sess-1", promptScopeTestBody)
	otherRec := httptest.NewRecorder()
	handler.HandleChatCompletions(otherRec, otherReq)
	if otherRec.Header().Get("X-Prompt-Cache") == "exact" || otherRec.Body.String() == promptScopeTestAnswer {
		t.Fatalf("key-b was served key-a's prompt-cache entry (status %d, body %s)", otherRec.Code, otherRec.Body.String())
	}

	// Same owner, same session: hit.
	ownerRec := httptest.NewRecorder()
	handler.HandleChatCompletions(ownerRec, requestAs("key-a", "sess-1", promptScopeTestBody))
	if ownerRec.Code != http.StatusOK || ownerRec.Header().Get("X-Prompt-Cache") != "exact" {
		t.Fatalf("owner miss: status %d, headers %v, body %s", ownerRec.Code, ownerRec.Header(), ownerRec.Body.String())
	}
	if ownerRec.Body.String() != promptScopeTestAnswer {
		t.Fatalf("owner body = %q, want %q", ownerRec.Body.String(), promptScopeTestAnswer)
	}
}

// While an outbound policy applies, neither non-streaming cache lane may serve
// a stored answer: the replay skips the guardrail tap.
func TestCacheLanesSkipServeWhenOutboundPolicyActive(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, h *ChatHandler, req *http.Request)
		check func(t *testing.T, rec *httptest.ResponseRecorder)
	}{
		{
			name: "semantic",
			setup: func(t *testing.T, h *ChatHandler, req *http.Request) {
				var openAIReq translator.OpenAIRequest
				if err := json.Unmarshal([]byte(promptScopeTestBody), &openAIReq); err != nil {
					t.Fatalf("decode request: %v", err)
				}
				ctx := handlerutil.WithSessionID(req.Context(), handlerutil.ExtractSessionID(req))
				if err := h.SemanticCache.Store(ctx, &openAIReq, []byte(promptScopeTestAnswer), "application/json"); err != nil {
					t.Fatalf("seed semantic cache: %v", err)
				}
			},
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				if rec.Header().Get("X-Cache") == "HIT" || rec.Body.String() == promptScopeTestAnswer {
					t.Fatalf("semantic cache served while outbound policy active (status %d, body %s)", rec.Code, rec.Body.String())
				}
			},
		},
		{
			name: "exact prompt",
			setup: func(t *testing.T, h *ChatHandler, req *http.Request) {
				hash, ok := promptcache.HashRequest("gpt-4o", []byte(promptScopeTestBody))
				if !ok {
					t.Fatal("HashRequest returned ok=false for a hashable body")
				}
				ctx := handlerutil.WithSessionID(req.Context(), handlerutil.ExtractSessionID(req))
				h.PromptCache.Set(promptCacheKey(req, ctx, hash), "gpt-4o", "application/json", http.StatusOK, []byte(promptScopeTestAnswer), false)
			},
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				if rec.Header().Get("X-Prompt-Cache") == "exact" || rec.Body.String() == promptScopeTestAnswer {
					t.Fatalf("prompt cache served while outbound policy active (status %d, body %s)", rec.Code, rec.Body.String())
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sem := semanticcache.New(semanticcache.Config{
				Enabled:    true,
				TTL:        time.Hour,
				MaxEntries: 100,
			}, semanticcache.NewLRUStore(10, time.Hour))
			h := &ChatHandler{Repo: newTestRepo(t), SemanticCache: sem, PromptCache: promptcache.New(16, time.Hour)}

			seedReq := requestAs("key-a", "sess-1", promptScopeTestBody)
			tc.setup(t, h, seedReq)

			// A policy on the context is what outboundPolicyActive checks first.
			engine := guardrails.NewEngineWithCustom(nil, guardrails.ActionBlock, []guardrails.CustomPattern{
				{Name: "secret", Regex: "BLOCKME"},
			})
			guarded := requestAs("key-a", "sess-1", promptScopeTestBody)
			guarded = guarded.WithContext(guardrails.WithPolicy(guarded.Context(), &guardrails.Policy{Engine: engine}))

			rec := httptest.NewRecorder()
			h.HandleChatCompletions(rec, guarded)
			tc.check(t, rec)

			// Control: the same request without a policy is served from the
			// cache, so the guarded assertion above cannot pass vacuously.
			plain := httptest.NewRecorder()
			h.HandleChatCompletions(plain, requestAs("key-a", "sess-1", promptScopeTestBody))
			if plain.Body.String() != promptScopeTestAnswer {
				t.Fatalf("control request was not served from cache: status %d, body %s", plain.Code, plain.Body.String())
			}
		})
	}
}

// liveCatalogKey hashes its seed: credential-derived material must never be
// retained verbatim as a process-global map key.
func TestLiveCatalogKeyIsHashedAndStable(t *testing.T) {
	conn := &models.ProviderConnection{ID: "conn-1", Data: `{"accessToken":"tok-secret","refreshToken":"refresh-secret"}`}
	data := &shared.ConnectionData{AccessToken: "tok-secret"}

	key := liveCatalogKey("kiro", conn, data)
	if len(key) != 64 || strings.Trim(key, "0123456789abcdef") != "" {
		t.Fatalf("key = %q, want 64 hex chars", key)
	}
	for _, secret := range []string{"tok-secret", "refresh-secret", "conn-1", "kiro"} {
		if strings.Contains(key, secret) {
			t.Errorf("key %q leaks raw value %q", key, secret)
		}
	}
	if again := liveCatalogKey("kiro", conn, data); again != key {
		t.Errorf("key not stable: %q vs %q", key, again)
	}
	if other := liveCatalogKey("kiro", &models.ProviderConnection{ID: "conn-2"}, data); other == key {
		t.Errorf("different connections share key %q", key)
	}

	// A profileArn identifies the bundle on its own; a rotating access token
	// must not change the key.
	arnData := &shared.ConnectionData{ProviderSpecificData: map[string]any{"profileArn": "arn:aws:profile/x"}}
	arnKey1 := liveCatalogKey("kiro", conn, arnData)
	arnData2 := &shared.ConnectionData{ProviderSpecificData: map[string]any{"profileArn": "arn:aws:profile/x"}, AccessToken: "rotated-token"}
	if arnKey2 := liveCatalogKey("kiro", conn, arnData2); arnKey2 != arnKey1 {
		t.Errorf("token rotation changed key: %q vs %q", arnKey1, arnKey2)
	}
	if strings.Contains(arnKey1, "arn:aws:profile/x") {
		t.Errorf("key %q leaks profileArn", arnKey1)
	}
}

// The catalog map is bounded: storing more than the cap drops the entry
// closest to expiry instead of growing without limit.
func TestLiveCatalogStoreIsBounded(t *testing.T) {
	liveCatalogStore.mu.Lock()
	oldEntries := liveCatalogStore.entries
	liveCatalogStore.entries = map[string]liveCatalogEntry{}
	liveCatalogStore.mu.Unlock()
	defer func() {
		liveCatalogStore.mu.Lock()
		liveCatalogStore.entries = oldEntries
		liveCatalogStore.mu.Unlock()
	}()

	liveCatalogStoreModels("oldest", []LiveModel{{ID: "m0"}})
	time.Sleep(2 * time.Millisecond)
	for i := 1; i < liveCatalogMaxEntries+10; i++ {
		liveCatalogStoreModels("key-"+strconv.Itoa(i), []LiveModel{{ID: "m"}})
	}
	liveCatalogStoreNegative("negative")

	liveCatalogStore.mu.RLock()
	n := len(liveCatalogStore.entries)
	_, oldestPresent := liveCatalogStore.entries["oldest"]
	liveCatalogStore.mu.RUnlock()

	if n > liveCatalogMaxEntries {
		t.Errorf("entries = %d, want <= %d", n, liveCatalogMaxEntries)
	}
	if oldestPresent {
		t.Errorf("oldest entry survived eviction")
	}
	if _, hit := liveCatalogCached("negative"); !hit {
		t.Errorf("newest entry was not stored")
	}
}
