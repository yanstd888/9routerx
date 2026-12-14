// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"net/http"
	"strings"

	"9routerx/proxy/internal/db"
	json "9routerx/proxy/internal/fastjson"
	"9routerx/proxy/internal/handlerutil"
	"9routerx/proxy/internal/log"
	"9routerx/proxy/internal/models"
	"9routerx/proxy/internal/providers"
)

// HandleSyncProviderModels handles POST /api/models/sync.
//
// It re-reads each connection's upstream catalogue and reconciles the result
// against the recorded deprecations: a model the provider still publishes is
// alive and loses its badge.
//
// A model the catalogue *omits* is deliberately not badged. Catalogues are
// frequently partial — a scoped key, a paginated feed, a node behind a feature
// flag — so absence is weak evidence, and acting on it would blacklist healthy
// models. A model is retired only when a live request gets a 410 naming it, or
// when one comes back by serving a request (#179).
//
// The provider query parameter is optional: "" syncs every provider that can
// list models.
func (h *DashboardHandler) HandleSyncProviderModels(w http.ResponseWriter, r *http.Request) {
	provider := strings.TrimSpace(r.URL.Query().Get("provider"))
	conns, err := h.Repo.GetProviderConnections(provider, true)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(conns) == 0 {
		handlerutil.WriteJSONError(w, http.StatusNotFound, "no active connections to sync")
		return
	}

	synced, failed, skipped, revived, added := 0, 0, 0, 0, 0
	var skippedProviders []string
	var lastErr error
	for _, conn := range conns {
		if conn == nil {
			continue
		}
		if !canListConnectionModels(conn.Provider) {
			// The provider has no catalogue endpoint at all. That is a
			// property of the provider, not a failed sync, and reporting it as
			// one would turn every Sync Models click on such a provider into a
			// 502 the operator cannot act on. The reason rides back to the
			// dashboard so it can say why nothing happened.
			skipped++
			skippedProviders = append(skippedProviders, conn.Provider)
			continue
		}
		live, ids, fetchErr := h.fetchLiveModelIDs(r, conn)
		if fetchErr != nil {
			failed++
			lastErr = fetchErr
			log.Warn("models-sync", "catalogue unreachable", "provider", conn.Provider, "conn", conn.ID, "error", fetchErr)
			continue
		}
		if len(live) == 0 {
			continue
		}
		cleared, clearErr := h.Repo.RetainLiveModels(conn.Provider, live)
		if clearErr != nil {
			failed++
			lastErr = clearErr
			continue
		}
		revived += cleared
		// A provider with no built-in list (PassthroughModels, e.g. WorkBuddy)
		// has nothing for RetainLiveModels to retain rows FOR: the live roster
		// is the whole catalog. Upsert it as custom-model rows in the exact
		// shape the dashboard writes, so the Available Models panel fills on
		// every successful sync instead of staying empty (W-5). Providers WITH
		// a curated catalog keep RetainLiveModels only — a sync must never
		// widen a curated catalog.
		created, upsertErr := h.upsertPassthroughRows(r.Context(), conn, ids)
		if upsertErr != nil {
			failed++
			lastErr = upsertErr
			log.Warn("models-sync", "passthrough row upsert failed", "provider", conn.Provider, "conn", conn.ID, "error", upsertErr)
			continue
		}
		synced++
		added += created
		log.Info("models-sync", "catalogue refreshed", "provider", conn.Provider, "models", len(live), "revived", cleared, "added", added)
	}

	if synced == 0 && skipped == 0 && failed > 0 {
		handlerutil.WriteJSONError(w, http.StatusBadGateway, "model sync failed: "+lastErr.Error())
		return
	}
	payload := map[string]any{
		"success":          true,
		"provider":         provider,
		"synced":           synced,
		"failed":           failed,
		"skipped":          skipped,
		"skippedProviders": skippedProviders,
		"revived":          revived,
		"added":            added,
		"lastError":        errText(lastErr),
		"catalogState":     providers.GetCatalogState(),
	}
	// The dashboard toasts success on anything but an error, so a no-op sync
	// needs a reason of its own or it reads as "Sync complete."
	switch {
	case synced > 0:
	case skipped > 0 && failed == 0:
		payload["message"] = "No models synced: " + strings.Join(skippedProviders, ", ") + " has no listable model catalog."
	case failed > 0:
		payload["message"] = "Model sync failed: " + errText(lastErr)
	default:
		payload["message"] = "The catalogue returned no models to sync."
	}
	handlerutil.WriteJSON(w, http.StatusOK, payload)
}

// errText renders an optional error for a JSON field.
func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// upsertPassthroughRows writes the live roster as custom-model rows, in the
// exact shape the dashboard's own bulk save writes them, so the Available
// Models panel fills after a sync. It applies only to providers with no
// built-in list (PassthroughModels, e.g. WorkBuddy): there the fetched roster
// IS the catalog, so without this a successful sync left the panel empty.
//
// Providers WITH a curated catalog never reach here — RetainLiveModels alone
// handles them, because a sync must never widen a curated catalog.
//
// Missing models stay untouched because a connection's catalogue can be partial.
func (h *DashboardHandler) upsertPassthroughRows(ctx context.Context, conn *models.ProviderConnection, ids []string) (int, error) {
	if !providers.ProviderRegistry[conn.Provider].PassthroughModels {
		return 0, nil
	}
	existing, err := h.Repo.GetKVScope("customModels")
	if err != nil {
		return 0, err
	}
	alias := conn.Provider
	writes := make([]db.KVEntry, 0, len(ids))
	for _, modelID := range ids {
		// The upstream controls this id. An id the dashboard's own save paths
		// would reject (a "|" that breaks the key split, whitespace, reserved
		// characters, over-length) must not be persisted here either.
		if invalidModelIDReason(modelID) != "" {
			continue
		}
		modelType := "llm"
		key := customModelKey(alias, modelID, modelType)
		if _, exists := existing[key]; exists {
			continue
		}
		value, err := json.Marshal(map[string]any{
			"providerAlias": alias,
			"id":            modelID,
			"type":          modelType,
			"name":          modelID,
			"caps":          map[string]any{"vision": false, "reasoning": false},
			"contextWindow": 0,
			"maxOutput":     0,
		})
		if err != nil {
			return 0, fmt.Errorf("encode synced model: %w", err)
		}
		writes = append(writes, db.KVEntry{Key: key, Value: string(value)})
		existing[key] = "" // Also skip repeats within this response.
	}
	if err := h.Repo.SetKVMany(ctx, "customModels", writes); err != nil {
		return 0, fmt.Errorf("save synced models: %w", err)
	}
	return len(writes), nil
}

// Catalogs may return a bare ID or an object. Decode only the fields used
// by Check Latest Models, even when the provider returns large metadata blocks.
type catalogModelID string

func (id *catalogModelID) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		return json.Unmarshal(data, (*string)(id))
	}
	var row struct {
		ID              string `json:"id"`
		UpstreamModelID string `json:"upstreamModelId"`
		Model           string `json:"model"`
		Name            string `json:"name"`
	}
	if err := json.Unmarshal(data, &row); err != nil {
		return fmt.Errorf("decode catalog model: %w", err)
	}
	// Only unwrap an explicitly routed ID. An alias can point at a different
	// upstream ID and must keep its own name.
	if _, local, routed := strings.Cut(row.ID, "/"); routed && local != "" && local == row.UpstreamModelID {
		row.ID = local
	}
	*id = catalogModelID(cmp.Or(row.ID, row.Model, row.Name))
	return nil
}

// fetchLiveModelIDs keeps case-insensitive deprecation keys separate from the
// exact upstream IDs used for storage and routing.
//
// The caller checks canListConnectionModels first, so a non-200 here is a real
// failure: a 400 means the connection is misconfigured (no base URL, no
// credential), not that the provider cannot list models. Folding that into
// "skipped" hid an actionable misconfiguration behind a success response.
func (h *DashboardHandler) fetchLiveModelIDs(r *http.Request, conn *models.ProviderConnection) (map[string]bool, []string, error) {
	capture := newModelsCapture()
	h.writeConnectionModels(capture, r, conn.ID)
	if capture.status != http.StatusOK {
		return nil, nil, fmt.Errorf("catalogue unavailable (%d): %s", capture.status, probeProviderErrorMessage(capture.body.Bytes(), http.StatusText(capture.status)))
	}

	var resp struct {
		Models []catalogModelID `json:"models"`
	}
	if err := json.Unmarshal(capture.body.Bytes(), &resp); err != nil {
		return nil, nil, fmt.Errorf("invalid catalogue response: %w", err)
	}

	live := make(map[string]bool, len(resp.Models))
	ids := make([]string, 0, len(resp.Models))
	for _, m := range resp.Models {
		if m == "" {
			continue
		}
		live[providers.DeprecationKey(conn.Provider, string(m))] = true
		ids = append(ids, string(m))
	}
	return live, ids, nil
}

// modelsCapture is a ResponseWriter that keeps what the discovery handler wrote
// instead of sending it anywhere, so sync can reuse that handler and read the
// catalogue off it.
type modelsCapture struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func newModelsCapture() *modelsCapture {
	return &modelsCapture{header: make(http.Header), status: http.StatusOK}
}

func (c *modelsCapture) Header() http.Header { return c.header }

func (c *modelsCapture) Write(p []byte) (int, error) { return c.body.Write(p) }

func (c *modelsCapture) WriteHeader(status int) { c.status = status }
