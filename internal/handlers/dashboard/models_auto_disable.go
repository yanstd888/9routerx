// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	json "encoding/json/v2"
	"io"
	"net/http"
	"sort"
	"strings"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/handlerutil"
)

// autoDisableRequest is the body of POST /api/models/auto-disable.
//
// `models` is the list the caller already knows is dead — the dashboard runs
// the probes and sends the ids, rather than this handler running a second
// sweep. That keeps one probe per model per operator action: a "Test all"
// followed by "disable the dead ones" costs one round of requests, not two.
//
// `dryRun` reports what would be disabled without writing anything, so the
// button can show the count before the operator commits to it.
type autoDisableRequest struct {
	Provider string   `json:"provider"`
	Models   []string `json:"models"`
	DryRun   bool     `json:"dryRun"`
}

// autoDisableResult reports what the call did, per model.
type autoDisableResult struct {
	Provider        string   `json:"provider"`
	Disabled        []string `json:"disabled"`
	AlreadyDisabled []string `json:"alreadyDisabled"`
	Total           int      `json:"total"`
	DryRun          bool     `json:"dryRun"`
}

// HandleAutoDisableModels handles POST /api/models/auto-disable.
//
// It folds a caller-supplied list of dead model ids into the provider's
// disabledModels KV row, leaving everything already in that row alone. The
// point of the endpoint is the merge: a caller that already holds the full
// list (the dashboard does, from the row it rendered) can PUT it directly,
// but a caller holding only "these three just failed" would otherwise have to
// read, merge and write — and a read-modify-write from the browser is how two
// tabs disable each other's models.
//
// A model that is already disabled is reported separately rather than
// silently dropped, so the response can say "2 newly disabled, 1 already off"
// instead of a count that does not match what the operator selected.
func (h *DashboardHandler) HandleAutoDisableModels(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "failed to read body")
		return
	}

	var req autoDisableRequest
	if err := json.Unmarshal(body, &req); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	// The read already finished, so a close error here cannot change the
	// answer — but errcheck still flags the bare defer, and the six files that
	// spell the discard out are the ones that pass the gate.
	defer func() { _ = r.Body.Close() }()
	req.Provider = strings.TrimSpace(req.Provider)
	if req.Provider == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing provider")
		return
	}

	// Normalise the incoming ids: trimmed, deduped, empties dropped. The
	// caller sends ids it read off its own list, so a duplicate means the
	// operator selected the same row twice, not that two models are dead.
	want := make([]string, 0, len(req.Models))
	seen := make(map[string]bool, len(req.Models))
	for _, id := range req.Models {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		want = append(want, id)
	}
	sort.Strings(want)

	result := autoDisableResult{
		Provider:        req.Provider,
		Disabled:        []string{},
		AlreadyDisabled: []string{},
		Total:           len(want),
		DryRun:          req.DryRun,
	}

	// The preview reads without writing, so it can fill the result straight from
	// the current row.
	if req.DryRun {
		current, err := h.disabledModelsFor(req.Provider)
		if err != nil {
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		_, result.Disabled, result.AlreadyDisabled = mergeDisabledModels(current, want)
		handlerutil.WriteJSON(w, http.StatusOK, result)
		return
	}

	// The merge runs on the row as stored inside one transaction: a read here and
	// a write later would let a concurrent run disable a model in between, and
	// this write would put the stale list back. The callback can run again after
	// a SQLITE_BUSY retry, so it rebuilds the result slices from this attempt's
	// row instead of appending to the previous attempt's.
	err = h.Repo.MutateKV("disabledModels", req.Provider, func(old string) (string, error) {
		merged, disabled, already := mergeDisabledModels(disabledModelIDs(old), want)
		result.Disabled = disabled
		result.AlreadyDisabled = already
		if len(disabled) == 0 {
			// Everything named is already off: leave the row byte-for-byte alone.
			return "", db.ErrNoChange
		}
		encoded, err := json.Marshal(merged)
		if err != nil {
			return "", err
		}
		return string(encoded), nil
	})
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(result.Disabled) > 0 {
		// A model that just left the listing has to leave every combo it was in,
		// the same way a manual disable does.
		h.reconcileSmartCombosBestEffort(r.Context(), "models auto-disabled")
	}
	handlerutil.WriteJSON(w, http.StatusOK, result)
}

// disabledModelIDs parses one stored disabled list, tolerating a missing or
// malformed row (written by an older build) by answering an empty list rather
// than an error — the caller is about to rewrite it anyway.
func disabledModelIDs(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var ids []string
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			out = append(out, id)
		}
	}
	return out
}

// mergeDisabledModels folds want into current and reports the sorted union plus
// which wanted ids were new and which were already off. It is pure so the
// handler's retryable callback and its dry-run preview decide the same way.
func mergeDisabledModels(current, want []string) (merged, disabled, already []string) {
	merged = make([]string, 0, len(current)+len(want))
	merged = append(merged, current...)
	disabled = []string{}
	already = []string{}
	inCurrent := make(map[string]bool, len(current))
	for _, id := range current {
		inCurrent[id] = true
	}
	for _, id := range want {
		if inCurrent[id] {
			already = append(already, id)
			continue
		}
		inCurrent[id] = true
		merged = append(merged, id)
		disabled = append(disabled, id)
	}
	sort.Strings(merged)
	return merged, disabled, already
}

// disabledModelsFor reads one provider's disabled list from the KV scope.
func (h *DashboardHandler) disabledModelsFor(provider string) ([]string, error) {
	kv, err := h.Repo.GetKVScope("disabledModels")
	if err != nil {
		return nil, err
	}
	return disabledModelIDs(kv[provider]), nil
}
