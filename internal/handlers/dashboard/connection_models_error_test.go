// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package dashboard

import (
	"context"
	json "encoding/json/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestConnectionModelsErrorClassification(t *testing.T) {
	tests := []struct {
		name           string
		probeErr       error
		expectedStatus int
		expectedSubstr string
	}{
		{
			name:           "Timeout error returns 504 Gateway Timeout",
			probeErr:       osTimeoutError{},
			expectedStatus: http.StatusGatewayTimeout,
			expectedSubstr: "Request timeout",
		},
		{
			name:           "DeadlineExceeded returns 504 Gateway Timeout",
			probeErr:       context.DeadlineExceeded,
			expectedStatus: http.StatusGatewayTimeout,
			expectedSubstr: "Request timeout",
		},
		{
			name:           "Connection refused returns 502 Bad Gateway",
			probeErr:       syscall.ECONNREFUSED,
			expectedStatus: http.StatusBadGateway,
			expectedSubstr: "Connection refused",
		},
		{
			name:           "DNS error returns 502 Bad Gateway",
			probeErr:       &net.DNSError{Err: "no such host", Name: "example.com"},
			expectedStatus: http.StatusBadGateway,
			expectedSubstr: "DNS lookup failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			origProbe := validateProbeDo
			defer func() { validateProbeDo = origProbe }()

			validateProbeDo = func(ctx context.Context, method, rawURL string, headers map[string]string, body []byte) (int, []byte, error) {
				return 0, nil, tt.probeErr
			}

			repo, cleanup := setupTestDB(t)
			defer cleanup()

			connID := "conn-test"
			if _, err := repo.RawDB().Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
				(?, 'antigravity', 'oauth', 'AG', 1, 1, '{"accessToken":"tok"}', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, connID); err != nil {
				t.Fatalf("failed to seed connection: %v", err)
			}

			h := NewDashboardHandler(repo)
			r := chi.NewRouter()
			r.Get("/api/providers/{id}/models", h.HandleGetConnectionModels)

			req := httptest.NewRequest(http.MethodGet, "/api/providers/"+connID+"/models", nil)
			rec := httptest.NewRecorder()

			r.ServeHTTP(rec, req)

			if rec.Code != tt.expectedStatus {
				t.Errorf("expected status %d, got %d (body: %s)", tt.expectedStatus, rec.Code, rec.Body.String())
			}
			if bodyStr := rec.Body.String(); !contains(bodyStr, tt.expectedSubstr) {
				t.Errorf("expected body to contain %q, got %q", tt.expectedSubstr, bodyStr)
			}
		})
	}
}

type osTimeoutError struct{}

func (osTimeoutError) Error() string   { return "i/o timeout" }
func (osTimeoutError) Timeout() bool   { return true }
func (osTimeoutError) Temporary() bool { return true }

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(substr) == 0 || searchSubstr(s, substr))
}

func searchSubstr(s, sub string) bool {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestCatalogRejectionKeepsProviderMessage(t *testing.T) {
	for _, provider := range []string{"nous", "tokenharbor"} {
		t.Run(provider, func(t *testing.T) {
			repo, cleanup := setupTestDB(t)
			t.Cleanup(cleanup)
			if err := repo.CreateProviderConnectionFull("c", provider, "apikey", "Test", nil, `{"apiKey":"placeholder"}`); err != nil {
				t.Fatal(err)
			}
			original := validateProbeDo
			t.Cleanup(func() { validateProbeDo = original })
			validateProbeDo = func(context.Context, string, string, map[string]string, []byte) (int, []byte, error) {
				return http.StatusUnauthorized, []byte(`{"error":{"message":"Account suspended for placeholder","code":"disabled"}}`), nil
			}
			h := NewDashboardHandler(repo)
			router := chi.NewRouter()
			router.Get("/api/providers/{id}/models", h.HandleGetConnectionModels)
			router.Post("/api/models/sync", h.HandleSyncProviderModels)
			for _, req := range []*http.Request{
				httptest.NewRequest(http.MethodGet, "/api/providers/c/models", nil),
				httptest.NewRequest(http.MethodPost, "/api/models/sync?provider="+provider, nil),
			} {
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				var out struct {
					Error struct {
						Message string `json:"message"`
					} `json:"error"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
					t.Fatal(err)
				}
				message := out.Error.Message
				if rec.Code != 502 || !strings.Contains(message, "401") || !strings.Contains(message, "Account suspended") {
					t.Errorf("%s status %d, want 502 with upstream status and message", req.Method, rec.Code)
				}
				if strings.Contains(message, "placeholder") || strings.Contains(message, `{"error"`) {
					t.Error("provider error leaked a credential or a raw envelope")
				}
			}
		})
	}
}

func TestConnectionModels_Nous(t *testing.T) {
	origProbe := validateProbeDo
	defer func() { validateProbeDo = origProbe }()

	validateProbeDo = func(_ context.Context, method, rawURL string, headers map[string]string, body []byte) (int, []byte, error) {
		if rawURL != "https://inference-api.nousresearch.com/v1/models" {
			t.Errorf("expected URL https://inference-api.nousresearch.com/v1/models, got %s", rawURL)
		}
		resp := `{"data":[{"id":"poolside/laguna-s-2.1:free","name":"Laguna S","context_length":262144,"architecture":{"output_modalities":["text"]}},{"id":"vendor/embedding","architecture":{"output_modalities":["embeddings"]}}]}`
		return http.StatusOK, []byte(resp), nil
	}

	repo, cleanup := setupTestDB(t)
	defer cleanup()

	connID := "conn-nous-1"
	if err := repo.CreateProviderConnectionFull(connID, "nous", "apikey", "Nous Test", nil, `{"apiKey":"test-key"}`); err != nil {
		t.Fatalf("failed to create connection: %v", err)
	}

	h := &DashboardHandler{Repo: repo}
	r := chi.NewRouter()
	r.Get("/api/providers/{id}/models", h.HandleGetConnectionModels)

	req := httptest.NewRequest(http.MethodGet, "/api/providers/"+connID+"/models", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Provider     string `json:"provider"`
		ConnectionID string `json:"connectionId"`
		Models       []struct {
			ID              string `json:"id"`
			UpstreamModelID string `json:"upstreamModelId"`
		} `json:"models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	if out.Provider != "nous" || out.ConnectionID != connID {
		t.Errorf("unexpected provider/connectionId: %+v", out)
	}
	if len(out.Models) != 1 {
		t.Fatalf("expected 1 model (embeddings filtered), got %d: %+v", len(out.Models), out.Models)
	}
	if out.Models[0].ID != "nous/poolside/laguna-s-2.1:free" {
		t.Errorf("expected routed ID nous/poolside/laguna-s-2.1:free, got %q", out.Models[0].ID)
	}
	if out.Models[0].UpstreamModelID != "poolside/laguna-s-2.1:free" {
		t.Errorf("expected upstreamModelId poolside/laguna-s-2.1:free, got %q", out.Models[0].UpstreamModelID)
	}
}
