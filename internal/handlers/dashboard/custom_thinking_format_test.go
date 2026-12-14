// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestSaveCustomModelThinkingFormat pins TH-2: the single save rejects an
// unknown thinking format with a typed 400 and accepts the valid values.
func TestSaveCustomModelThinkingFormat(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	router := setupTestRouter(repo)

	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/models/custom", bytes.NewReader([]byte(body)))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// Invalid value is refused before anything is stored.
	bad := post(`{"providerAlias":"acme","id":"m1","type":"llm","thinkingFormat":"gibberish"}`)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("gibberish thinkingFormat = %d, want 400: %s", bad.Code, bad.Body)
	}
	if !bytes.Contains(bad.Body.Bytes(), []byte("INVALID_THINKING_FORMAT")) {
		t.Errorf("400 must carry code INVALID_THINKING_FORMAT: %s", bad.Body)
	}
	// The dashboard sends the saved fields inside the key/value envelope.
	wrapped := post(`{"key":"acme|m2|llm","value":{"providerAlias":"acme","id":"m2","type":"llm","thinkingFormat":"gibberish"}}`)
	if wrapped.Code != http.StatusBadRequest || !bytes.Contains(wrapped.Body.Bytes(), []byte("INVALID_THINKING_FORMAT")) {
		t.Errorf("invalid dashboard thinking format = %d, want typed 400: %s", wrapped.Code, wrapped.Body)
	}

	// A valid value is stored and read back.
	ok := post(`{"providerAlias":"acme","id":"m1","type":"llm","thinkingFormat":"openai"}`)
	if ok.Code != http.StatusOK {
		t.Fatalf("openai thinkingFormat = %d, want 200: %s", ok.Code, ok.Body)
	}
	models, err := repo.GetCustomModels()
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	var found bool
	for _, m := range models {
		if m.ID == "m1" {
			found = true
			if m.ThinkingFormat != "openai" {
				t.Errorf("stored ThinkingFormat = %q, want openai", m.ThinkingFormat)
			}
		}
	}
	if !found {
		t.Error("m1 was not stored")
	}
}
