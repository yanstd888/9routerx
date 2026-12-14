// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"9routerx/proxy/internal/models"
)

// A connection proxy URL may embed user:password; the sanitized read must not
// hand that to a read-scoped dashboard token.
func TestSanitizeProviderConnection_ProxyURLUserInfo(t *testing.T) {
	conn := &models.ProviderConnection{
		ID:       "test-conn",
		Provider: "openai",
		AuthType: "apikey",
		IsActive: 1,
		Data:     `{"providerSpecificData":{"connectionProxyEnabled":true,"connectionProxyUrl":"http://user:pass@proxy.example:8080"}}`,
	}
	psd, _ := sanitizeProviderConnection(conn)["providerSpecificData"].(map[string]any)
	proxyURL, _ := psd["connectionProxyUrl"].(string)
	if strings.Contains(proxyURL, "pass") || strings.Contains(proxyURL, "user:") {
		t.Fatalf("proxy credentials left the server: %q", proxyURL)
	}
	if !strings.Contains(proxyURL, "proxy.example:8080") {
		t.Errorf("proxy host lost: %q", proxyURL)
	}
}

// The reorder response lists the provider's connections; it must carry the
// same sanitized shape as every other connection read, not the raw rows.
func TestReorderConnectionDoesNotReturnSecrets(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)
	r := chi.NewRouter()
	r.Post("/api/connections/{id}/reorder", h.HandleReorderConnection)

	for _, id := range []string{"conn-a", "conn-b"} {
		_, err := repo.RawDB().Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
			(?, 'openai', 'apikey', ?, 0, 1, '{"apiKey":"sk-reorder-secret","baseUrl":"https://upstream.example"}', '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, id, id)
		if err != nil {
			t.Fatalf("seed connection %s: %v", id, err)
		}
	}

	req := httptest.NewRequest(http.MethodPost, "/api/connections/conn-a/reorder", strings.NewReader(`{"direction":"down"}`))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "sk-reorder-secret") {
		t.Fatalf("reorder response returned a provider credential: %s", rec.Body.String())
	}
}

func TestSanitizeProviderConnection_LastErrorAttribution(t *testing.T) {
	tests := []struct {
		name                string
		jsonData            string
		wantLastError       string
		wantLastErrorModel  any
		wantLastErrorSource any
	}{
		{
			name:                "map lastError with model and source emits both",
			jsonData:            `{"lastError":{"message":"Model is not supported","status":401,"model":"mimo-v2.5-free","source":"chat"}}`,
			wantLastError:       "Model is not supported",
			wantLastErrorModel:  "mimo-v2.5-free",
			wantLastErrorSource: "chat",
		},
		{
			name:                "nested provider error keeps attribution",
			jsonData:            `{"lastError":{"error":{"message":"Quota exceeded","code":429},"model":"org/chat","source":"chat"}}`,
			wantLastError:       "Quota exceeded",
			wantLastErrorModel:  "org/chat",
			wantLastErrorSource: "chat",
		},
		{
			name:                "map lastError without model leaves lastErrorModel absent",
			jsonData:            `{"lastError":{"message":"Invalid API key","status":401}}`,
			wantLastError:       "Invalid API key",
			wantLastErrorModel:  nil,
			wantLastErrorSource: nil,
		},
		{
			name:                "string lastError from probe leaves lastErrorModel absent",
			jsonData:            `{"lastError":"Connection timed out"}`,
			wantLastError:       "Connection timed out",
			wantLastErrorModel:  nil,
			wantLastErrorSource: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn := &models.ProviderConnection{
				ID:       "test-conn",
				Provider: "openrouter",
				AuthType: "api_key",
				IsActive: 1,
				Data:     tt.jsonData,
			}
			sanitized := sanitizeProviderConnection(conn)

			if got := sanitized["lastError"]; got != tt.wantLastError {
				t.Errorf("lastError = %v, want %v", got, tt.wantLastError)
			}
			if got := sanitized["lastErrorModel"]; got != tt.wantLastErrorModel {
				t.Errorf("lastErrorModel = %v, want %v", got, tt.wantLastErrorModel)
			}
			if got := sanitized["lastErrorSource"]; got != tt.wantLastErrorSource {
				t.Errorf("lastErrorSource = %v, want %v", got, tt.wantLastErrorSource)
			}
		})
	}
}
