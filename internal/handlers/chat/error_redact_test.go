// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"9routerx/proxy/internal/db"
	json "9routerx/proxy/internal/fastjson"
)

func TestRedactUpstreamErrorBody(t *testing.T) {
	tests := []struct {
		name   string
		body   string
		secret string
		want   string
	}{
		{"exact credential", `{"error":"bad key sk-live-1234567890"}`, "sk-live-1234567890", `{"error":"bad key [REDACTED]"}`},
		{"bearer token", `{"error":"Authorization: Bearer abcdefghijklmnop"}`, "", `{"error":"Authorization: Bearer [REDACTED]"}`},
		{"credential field", `{"error":{"api_key":"plainvalue123"}}`, "", `{"error":{"api_key":"[REDACTED]"}}`},
		{"known prefix", `{"error":"rejected gsk_abcdefghijklmnop"}`, "", `{"error":"rejected [REDACTED]"}`},
		{"url userinfo", `{"error":"dial http://user:pass@proxy:8080 failed"}`, "", `{"error":"dial http://proxy:8080 failed"}`},
		{"ordinary text kept", `{"error":{"message":"model not found"}}`, "", `{"error":{"message":"model not found"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var secrets []string
			if tt.secret != "" {
				secrets = append(secrets, tt.secret)
			}
			if got := string(RedactUpstreamErrorBody([]byte(tt.body), secrets...)); got != tt.want {
				t.Errorf("RedactUpstreamErrorBody() = %s, want %s", got, tt.want)
			}
		})
	}
}

// An upstream that echoes the credential it was presented must not hand that
// credential to the /v1 client through the relayed error body.
func TestUpstreamErrorBodyRedactsConnectionCredential(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	const credential = "sk-live-abcdef1234567890"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":{"message":"invalid api key ` + credential + `","type":"auth_error"}}`))
	}))
	defer upstream.Close()
	connData, _ := json.Marshal(map[string]any{
		"apiKey":  credential,
		"baseUrl": upstream.URL,
	})
	_, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		('conn-leak', 'deepseek', 'apikey', 'Leak', 0, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
		string(connData))
	if err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	handler := NewChatHandler(db.NewRepo(database))
	body := []byte(`{"model":"deepseek-chat","messages":[{"role":"user","content":"hello"}]}`)
	rec := httptest.NewRecorder()
	result := handler.handleAccountFallback(context.Background(), rec, "deepseek", "deepseek-chat", "conn-leak", body, false, false, "/v1/chat/completions")

	var ue *upstreamError
	if errors.As(result, &ue) && strings.Contains(string(ue.Body), credential) {
		t.Fatalf("upstream error body relays the connection credential: %s", ue.Body)
	}
	if strings.Contains(rec.Body.String(), credential) {
		t.Fatalf("/v1 response relays the connection credential: %s", rec.Body.String())
	}
}
