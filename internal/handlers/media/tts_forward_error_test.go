package media

import (
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestForwardNvidiaTTS_TerminalFailureWritesError(t *testing.T) {
	h, repo, modelInfo, _, req := setupNvidiaTTS(t)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("nvidia unavailable: secret-upstream-detail"))
	}))
	defer upstream.Close()

	data, err := json.Marshal(map[string]any{"apiKey": "test-nv-key", "baseUrl": upstream.URL})
	if err != nil {
		t.Fatalf("marshal connection data: %v", err)
	}
	if _, err := repo.RawDB().Exec(`UPDATE providerConnections SET data = ? WHERE id = 'conn-nv'`, string(data)); err != nil {
		t.Fatalf("point connection at failing upstream: %v", err)
	}

	rec := httptest.NewRecorder()
	h.forwardNvidiaTTS(rec, req, []byte(`{}`), modelInfo, "hello", "alloy", "json")

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 for terminal upstream failure, got %d body=%q", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() == 0 {
		t.Fatal("expected an error body for terminal upstream failure, got empty response")
	}
	if strings.Contains(rec.Body.String(), "secret-upstream-detail") {
		t.Fatalf("client response leaked raw upstream diagnostics: %q", rec.Body.String())
	}
}
