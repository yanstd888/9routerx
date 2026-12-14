// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"context"
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"9routerx/proxy/internal/models"
	"9routerx/proxy/internal/providers"
)

// TestCanListConnectionModelsMatchesCataloguePaths pins the capability to the
// branches writeConnectionModels actually serves. The dashboard's stale TS copy
// of this set missed most of them, so a provider with a live catalogue showed
// no button (and one with none showed a dead one).
func TestCanListConnectionModelsMatchesCataloguePaths(t *testing.T) {
	for id, meta := range providers.ProviderRegistry {
		if meta.Category != providers.CategoryWebCookie {
			continue
		}
		if canListConnectionModels(id) {
			t.Errorf("web-cookie provider %q reported a listable catalogue; none of them has one", id)
		}
	}
	for _, id := range []string{
		"antigravity", "gemini-cli", "zed", "qoder", "qoder-cn",
		"cline", "clinepass", "github", "ghe-copilot", "codebuddy-intl", "workbuddy",
		"tokenharbor", "openrouter", "ollama", "nvidia",
		"openai-compatible-x", "anthropic-compatible-x",
	} {
		if !canListConnectionModels(id) {
			t.Errorf("%q has a catalogue path in writeConnectionModels but capability says no", id)
		}
	}
}

// TestSyncSkipsProviderWithoutCatalogue pins F1: a provider with no listable
// catalogue is reported as skipped, with a reason, instead of a bare
// "Sync complete." success toast.
func TestSyncSkipsProviderWithoutCatalogue(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	t.Cleanup(cleanup)
	if err := repo.CreateProviderConnectionFull("conn-mw", "meta-web", "cookie", "MW", nil, `{"apiKey":"cookie"}`); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	h := NewDashboardHandler(repo)

	req := httptest.NewRequest(http.MethodPost, "/api/providers/models/sync?provider=meta-web", nil)
	rec := httptest.NewRecorder()
	h.HandleSyncProviderModels(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("sync status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Synced           int      `json:"synced"`
		Skipped          int      `json:"skipped"`
		Message          string   `json:"message"`
		SkippedProviders []string `json:"skippedProviders"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode sync response: %v", err)
	}
	if resp.Synced != 0 || resp.Skipped != 1 {
		t.Fatalf("synced/skipped = %d/%d, want 0/1", resp.Synced, resp.Skipped)
	}
	if resp.Message == "" {
		t.Error("expected a reason for the skipped sync, got none")
	}
	if len(resp.SkippedProviders) != 1 || resp.SkippedProviders[0] != "meta-web" {
		t.Errorf("skippedProviders = %v, want [meta-web]", resp.SkippedProviders)
	}
}

// TestSyncPassthroughSkipsInvalidModelIDs: the upstream catalogue is
// provider-controlled, and a stored custom-model id carrying the "|" key
// separator (or spaces, reserved chars, unbounded length) cannot be split back
// and skips the name-collision guard, so sync applies the same id rules as the
// dashboard save paths.
func TestSyncPassthroughSkipsInvalidModelIDs(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	t.Cleanup(cleanup)
	h := NewDashboardHandler(repo)
	conn := &models.ProviderConnection{ID: "conn-dahl", Provider: "dahl"}
	ids := []string{"good-model", "bad|model", "with space", strings.Repeat("x", 201)}

	added, err := h.upsertPassthroughRows(t.Context(), conn, ids)
	if err != nil {
		t.Fatalf("upsertPassthroughRows: %v", err)
	}
	if added != 1 {
		t.Fatalf("added = %d, want 1 (only the valid id)", added)
	}
	entries, err := repo.GetKVScope("customModels")
	if err != nil {
		t.Fatalf("read customModels: %v", err)
	}
	if _, ok := entries[customModelKey("dahl", "good-model", "llm")]; !ok {
		t.Errorf("valid id was not stored: %v", entries)
	}
	if len(entries) != 1 {
		t.Errorf("invalid ids were persisted: %v", entries)
	}
}

// TestSyncReportsCatalogueRejectionAsFailure pins F4: a 400 from a provider
// that HAS a catalogue path is a misconfiguration (missing base URL, missing
// key), not "not listable". It must count as failed, not skipped.
func TestSyncReportsCatalogueRejectionAsFailure(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	t.Cleanup(cleanup)
	if err := repo.CreateProviderConnectionFull("conn-th", "tokenharbor", "apikey", "TH", nil, `{"apiKey":"k"}`); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	h := NewDashboardHandler(repo)

	origProbe := validateProbeDo
	t.Cleanup(func() { validateProbeDo = origProbe })
	validateProbeDo = func(context.Context, string, string, map[string]string, []byte) (int, []byte, error) {
		return http.StatusBadRequest, []byte(`{"error":"bad request"}`), nil
	}

	req := httptest.NewRequest(http.MethodPost, "/api/providers/models/sync?provider=tokenharbor", nil)
	rec := httptest.NewRecorder()
	h.HandleSyncProviderModels(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("sync status = %d, want 502 (a rejected catalogue is a failure); body = %s", rec.Code, rec.Body.String())
	}
}

func TestCatalogModelIDPreservesAliases(t *testing.T) {
	var id catalogModelID
	if err := json.Unmarshal([]byte(`{"id":"org/local","upstreamModelId":"org/base"}`), &id); err != nil {
		t.Fatal(err)
	}
	if id != "org/local" {
		t.Fatalf("alias replaced by %q", id)
	}
}
