// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package media

import (
	json "encoding/json/v2"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"9routerx/proxy/internal/handlerutil"
)

type comboTestModelsRequest struct {
	Models []string `json:"models"`
	Kind   string   `json:"kind"`
}

type comboModelTestItem struct {
	Skipped   bool   `json:"skipped,omitempty"`
	Model     string `json:"model"`
	OK        bool   `json:"ok"`
	LatencyMs int64  `json:"latencyMs"`
	Error     string `json:"error,omitempty"`
	Status    int    `json:"status,omitempty"`
	// The same verdict detail the single-model test returns. A blocked account
	// or a probe that never reached upstream is not a plain red failure, and
	// dropping these fields made the combo test paint one.
	Note         string `json:"note,omitempty"`
	Blocked      bool   `json:"blocked,omitempty"`
	ResetAt      string `json:"resetAt,omitempty"`
	Locked       bool   `json:"locked,omitempty"`
	LockedUntil  string `json:"lockedUntil,omitempty"`
	ConnectionID string `json:"connectionId,omitempty"`
}

// comboItemFromProbe carries one probe verdict into the combo response shape.
func comboItemFromProbe(model string, res testModelResult) comboModelTestItem {
	return comboModelTestItem{
		Model:        model,
		OK:           res.OK,
		Skipped:      res.Skipped || res.Blocked,
		LatencyMs:    res.LatencyMs,
		Error:        res.Error,
		Status:       res.Status,
		Note:         res.Note,
		Blocked:      res.Blocked,
		ResetAt:      res.ResetAt,
		Locked:       res.Locked,
		LockedUntil:  res.LockedUntil,
		ConnectionID: res.ConnectionID,
	}
}

type comboTestSummary struct {
	Skipped int `json:"skipped,omitempty"`
	Total   int `json:"total"`
	Alive   int `json:"alive"`
	Dead    int `json:"dead"`
}

type comboTestModelsResponse struct {
	ComboID string               `json:"comboId"`
	Summary comboTestSummary     `json:"summary"`
	Results []comboModelTestItem `json:"results"`
}

// HandleComboTestModels handles POST /api/combos/{id}/test-models.
// Probes models in a combo sequentially to avoid socket exhaustion.
// Supports both persisted combos and draft combos.
// Port of upstream open-sse / Next.js PR #5246.
func (h *MediaHandler) HandleComboTestModels(w http.ResponseWriter, r *http.Request) {
	comboID := chi.URLParam(r, "id")
	if comboID == "" {
		comboID = strings.TrimPrefix(r.URL.Path, "/api/combos/")
		comboID = strings.TrimSuffix(comboID, "/test-models")
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "failed to read body")
		return
	}
	defer func() { _ = r.Body.Close() }()

	var req comboTestModelsRequest
	if len(body) > 0 {
		_ = json.Unmarshal(body, &req)
	}

	kind := req.Kind
	if kind == "" {
		kind = "llm"
	}

	models := req.Models
	if len(models) == 0 && comboID != "" && comboID != "draft" {
		if h.Repo == nil {
			handlerutil.WriteJSONError(w, http.StatusNotFound, "Combo not found")
			return
		}
		combo, err := h.Repo.GetComboById(comboID)
		if err != nil || combo == nil {
			handlerutil.WriteJSONError(w, http.StatusNotFound, "Combo not found")
			return
		}
		if combo.Models != "" {
			_ = json.Unmarshal([]byte(combo.Models), &models)
		}
		if combo.Kind != nil && *combo.Kind != "" {
			kind = *combo.Kind
		}
	}

	if len(models) == 0 {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "No models in combo to test")
		return
	}
	// The same whitelist as the single-model test: a kind with no probe lane
	// would silently ride the chat endpoint and report a verdict for a lane
	// the model does not serve.
	if !isProbeKind(kind) {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "unsupported model kind: "+kind)
		return
	}

	results := make([]comboModelTestItem, 0, len(models))
	for _, m := range models {
		cleanModel := strings.TrimSpace(m)
		if cleanModel == "" {
			continue
		}
		probeRes := h.probeModel(r, cleanModel, kind)
		results = append(results, comboItemFromProbe(cleanModel, probeRes))
	}

	alive, skipped := 0, 0
	for _, res := range results {
		if res.Skipped {
			skipped++
		} else if res.OK {
			alive++
		}
	}
	dead := len(results) - alive - skipped

	resp := comboTestModelsResponse{
		ComboID: comboID,
		Summary: comboTestSummary{
			Total:   len(results),
			Alive:   alive,
			Dead:    dead,
			Skipped: skipped,
		},
		Results: results,
	}

	handlerutil.WriteJSON(w, http.StatusOK, resp)
}
