// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package dashboard

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yanstd888/9routerx/internal/middleware"
)

const bodyLimitTestCap = 1024

func oversizedBody() *bytes.Reader {
	return bytes.NewReader(bytes.Repeat([]byte("x"), bodyLimitTestCap*2))
}

// TestBodyReadErrorMapsTo413 pins the ceiling contract of the handlers behind
// the global body-limit middleware: a body that tripped http.MaxBytesReader is
// a 413 naming the ceiling, never the generic 400 "failed to read request body".
func TestBodyReadErrorMapsTo413(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)
	if err := repo.CreateCombo("combo-1", "Combo", "smart", "[]", ""); err != nil {
		t.Fatalf("seed combo: %v", err)
	}

	tests := []struct {
		name    string
		handler http.HandlerFunc
		path    string
		id      string
	}{
		{"SaveModelHealth", h.HandleSaveModelHealth, "/api/model-health", ""},
		{"CreateGuardrailPolicy", h.HandleCreateGuardrailPolicy, "/api/guardrails/policies", ""},
		{"TestRTK", h.HandleTestRTK, "/api/tokensaver/rtk/test", ""},
		{"TestCaveman", h.HandleTestCaveman, "/api/tokensaver/caveman/test", ""},
		{"CreateTeam", h.HandleCreateTeam, "/api/teams", ""},
		{"SetApiKeyModels", h.HandleSetApiKeyModels, "/api/keys/k1/models", "k1"},
		{"SetApiKeyHiddenModels", h.HandleSetApiKeyHiddenModels, "/api/keys/k1/hidden-models", "k1"},
		{"UpdateProviderNodeLimits", h.HandleUpdateProviderNodeLimits, "/api/provider-nodes/pn-1/limits", "pn-1"},
		{"ComboSmartPreview", h.HandleComboSmartPreview, "/api/combos/combo-1/smart/preview", "combo-1"},
	}

	limited := middleware.MaxBodyByPath(bodyLimitTestCap, nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tt.path, oversizedBody())
			if tt.id != "" {
				req.SetPathValue("id", tt.id)
			}
			rec := httptest.NewRecorder()
			limited(tt.handler).ServeHTTP(rec, req)
			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("expected 413, got %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

// TestMutationHandlersCapBodyWithoutMiddleware pins that the mutation
// endpoints cap the body themselves: even a direct handler call (no route
// middleware, e.g. an embedded deployment) cannot buffer an unbounded body.
func TestMutationHandlersCapBodyWithoutMiddleware(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)

	tests := []struct {
		name     string
		handler  http.HandlerFunc
		path     string
		id       string
		provider string
	}{
		{"PostNotifications", h.HandlePostNotifications, "/api/notifications", "", ""},
		{"AckNotifications", h.HandleAckNotifications, "/api/notifications/ack", "", ""},
		{"CreateProviderNode", h.HandleCreateProviderNode, "/api/provider-nodes", "", ""},
		{"UpdateProviderNode", h.HandleUpdateProviderNode, "/api/provider-nodes/pn-1", "pn-1", ""},
		{"SaveCustomModel", h.HandleSaveCustomModel, "/api/models/custom", "", ""},
		{"SaveDisabledModels", h.HandleSaveDisabledModels, "/api/models/disabled", "", "openai"},
		{"SetModelAlias", h.HandleSetModelAlias, "/api/models/aliases", "", ""},
		{"CreatePlan", h.HandleCreatePlan, "/api/plans", "", ""},
		{"UpdatePlan", h.HandleUpdatePlan, "/api/plans/plan-1", "plan-1", ""},
		{"ToggleWebExec", h.HandleToggleWebExec, "/api/webexec/toggle", "", "global"},
		{"RefreshCurrencyRates", h.HandleRefreshCurrencyRates, "/api/currency/refresh", "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tt.path, oversizedBody())
			req = req.WithContext(middleware.WithBodyLimit(req.Context(), bodyLimitTestCap))
			if tt.id != "" {
				req.SetPathValue("id", tt.id)
			}
			if tt.provider != "" {
				req.SetPathValue("provider", tt.provider)
			}
			rec := httptest.NewRecorder()
			tt.handler(rec, req)
			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("expected 413, got %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
}
