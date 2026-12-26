// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"context"
	json "encoding/json/v2"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/yanstd888/9routerx/internal/budget"
	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/log"
	"github.com/yanstd888/9routerx/internal/middleware"
	"github.com/yanstd888/9routerx/internal/pricing"
)

// Combo spending budget (N3): a combo can carry its own spend ceiling —
// budgetLimitMicros + budgetPeriod on the combos row — enforced once per
// dispatch, before the member ladder is walked. The measurement is the same
// ledger the per-key budget reads, attributed by the comboName stamp the
// usage insert writes for requests that walked a combo. A storage error fails
// closed (503): spending an unknown amount against a ceiling is not safe.
//
// Breach behavior follows the operator's budget.breach_mode, the same knob
// the per-key budget obeys:
//
//	reject     — the generic 402, worded for the combo.
//	downgrade  — the ladder is restricted to the single cheapest member the
//	             pricing table knows, and the response flags the restriction.
//	             A combo whose members are all unpriced has no meaningful
//	             "cheapest", so the refusal stands instead of a guess.

// comboBudgetReader adapts the combo spend read to budget.Reader: the
// engine's Check signature is keyed by "rawKey", which here is the combo
// name.
type comboBudgetReader struct {
	repo *db.Repo
}

func (r comboBudgetReader) SpendForKeySince(ctx context.Context, comboName, since string) (budget.Spend, error) {
	return r.repo.SpendForComboSince(ctx, comboName, since)
}

// comboBudgetGate scores the combo's ceiling before dispatch. A refusal
// returns blocked=true and the response is already written; a downgrade
// returns the restricted member list. The returned release, when non-nil, must
// run once the request finishes: it gives back the in-flight reservation.
func (h *ChatHandler) comboBudgetGate(ctx context.Context, w http.ResponseWriter, comboName string, comboModels []string, body []byte) ([]string, bool, func()) {
	if h.Repo == nil || comboName == "" {
		return comboModels, false, nil
	}
	combo, err := h.Repo.GetComboByName(comboName)
	if err != nil {
		log.Error("combo-budget", "budget lookup failed", "combo", comboName, "error", err)
		handlerutil.WriteJSONError(w, http.StatusServiceUnavailable, "combo budget unavailable, try again")
		return comboModels, true, nil
	}
	if combo == nil || combo.BudgetLimitMicros <= 0 {
		return comboModels, false, nil
	}
	limits := budget.Limits{LimitMicros: combo.BudgetLimitMicros, Period: combo.BudgetPeriod, HardCutoff: true}
	d, err := budget.CheckErr(ctx, comboBudgetReader{h.Repo}, comboName, limits, time.Now())
	if err != nil {
		log.Error("combo-budget", "budget spend read failed", "combo", comboName, "error", err)
		handlerutil.WriteJSONError(w, http.StatusServiceUnavailable, "combo budget unavailable, try again")
		return comboModels, true, nil
	}
	var release func()
	if !d.Refuse {
		// The ledger only holds completed requests, so concurrent dispatches
		// all read the same spend and pass together. Reserving each admitted
		// request's estimated cost atomically closes that window; the estimate
		// is not a bill and is released when the request finishes.
		var ok bool
		release, ok = reserveComboSpend(comboName, limits.LimitMicros, d.Spend.Micros, estimateComboRequestCost(body, comboModels))
		if !ok {
			d.Refuse = true
		}
	}
	if !d.Refuse {
		return comboModels, false, release
	}
	if budget.BreachMode() == budget.BreachModeDowngrade {
		if restricted, ok := cheapestComboMembers(comboModels); ok {
			log.Warn("combo-budget", "downgrade",
				"combo", comboName,
				"spent", budget.FormatMicros(d.Spend.Micros),
				"limit", budget.FormatMicros(d.Limits.LimitMicros))
			w.Header().Set("X-Budget-Downgraded", "combo:"+comboName)
			return restricted, false, release
		}
	}
	rejectComboBudget(w, d, comboName)
	return comboModels, true, release
}

// comboReservations tracks combo spend admitted but not yet finished, per
// combo name. It mirrors the per-key daily-cost reservation
// (middleware.costReservations): process-local, and reconciled implicitly
// because each request releases its estimate when it finishes and by then the
// realized cost is in the ledger the next admission reads.
type comboReservations struct {
	mu      sync.Mutex
	byCombo map[string]int64 // combo name -> reserved micros
}

var activeComboReservations = &comboReservations{byCombo: map[string]int64{}}

// reserveComboSpend atomically claims estimate against the combo's ceiling.
// It returns whether the request may proceed and, when it reserved something,
// the release to run once the request finishes.
func reserveComboSpend(comboName string, limit, spent, estimate int64) (release func(), ok bool) {
	if estimate <= 0 {
		// Nothing to reserve (no body or no priced member): the plain check
		// stands.
		return nil, spent < limit
	}
	activeComboReservations.mu.Lock()
	defer activeComboReservations.mu.Unlock()
	reserved := activeComboReservations.byCombo[comboName]
	if spent+reserved+estimate >= limit {
		return nil, false
	}
	activeComboReservations.byCombo[comboName] = reserved + estimate
	return func() {
		activeComboReservations.mu.Lock()
		defer activeComboReservations.mu.Unlock()
		left := activeComboReservations.byCombo[comboName] - estimate
		if left <= 0 {
			delete(activeComboReservations.byCombo, comboName)
			return
		}
		activeComboReservations.byCombo[comboName] = left
	}, true
}

// comboReserveDefaultCompletionTokens is the completion allowance for a
// request that names none, matching the per-key reservation's default.
const comboReserveDefaultCompletionTokens = 4096

// estimateComboRequestCost sizes one request for the combo reservation: the
// prompt tokens the TPM limiter estimates plus the completion allowance the
// body asks for, priced against the most expensive priced member of the
// ladder (the strategy has not chosen one yet, and the ceiling should not be
// overshot by whichever member ends up serving). No priced member means 0,
// which leaves the plain ledger check in charge.
func estimateComboRequestCost(body []byte, comboModels []string) int64 {
	if len(body) == 0 || len(comboModels) == 0 {
		return 0
	}
	var payload struct {
		MaxTokens           int `json:"max_tokens"`
		MaxCompletionTokens int `json:"max_completion_tokens"`
	}
	_ = json.Unmarshal(body, &payload)
	completion := payload.MaxTokens
	if payload.MaxCompletionTokens > completion {
		completion = payload.MaxCompletionTokens
	}
	if completion <= 0 {
		completion = comboReserveDefaultCompletionTokens
	}
	counts := pricing.TokenCounts{
		PromptTokens:     middleware.EstimatePromptTokens(body),
		CompletionTokens: completion,
	}
	var worst int64
	for _, entry := range comboModels {
		parts := strings.SplitN(entry, "/", 2)
		if len(parts) != 2 {
			continue
		}
		if _, known := pricing.GetPricingForModel(parts[0], parts[1]); !known {
			continue
		}
		if micros := int64(pricing.EstimateCost(parts[0], parts[1], counts) * 1_000_000); micros > worst {
			worst = micros
		}
	}
	return worst
}

// cheapestComboMembers narrows the ladder to the single cheapest member the
// pricing table knows, ranked by the same blended per-1M rate the per-key
// downgrade ranks by. Unpriced members are skipped: pricing is what makes
// "cheapest" decidable. Ties break deterministically by entry spelling.
func cheapestComboMembers(members []string) ([]string, bool) {
	best := ""
	var bestRate float64
	found := false
	for _, entry := range members {
		parts := strings.SplitN(entry, "/", 2)
		if len(parts) != 2 {
			continue
		}
		p, known := pricing.GetPricingForModel(parts[0], parts[1])
		if !known {
			continue
		}
		rate := p.InputPer1M + p.OutputPer1M
		if !found || rate < bestRate || (rate == bestRate && entry < best) {
			best, bestRate, found = entry, rate, true
		}
	}
	if !found {
		return nil, false
	}
	return []string{best}, true
}

// rejectComboBudget writes the refusal — the per-key wording's shape, so the
// client contract holds across both budget kinds.
func rejectComboBudget(w http.ResponseWriter, d budget.Decision, comboName string) {
	if !d.ResetAt.IsZero() {
		secs := int(time.Until(d.ResetAt).Seconds())
		if secs < 1 {
			secs = 1
		}
		w.Header().Set("Retry-After", fmt.Sprint(secs))
	}
	w.Header().Set("X-Budget-Limit", budget.FormatMicros(d.Limits.LimitMicros))
	w.Header().Set("X-Budget-Spent", budget.FormatMicros(d.Spend.Micros))
	handlerutil.WriteJSONError(w, http.StatusPaymentRequired,
		fmt.Sprintf("Budget exhausted for combo %q ($%s of $%s this period).",
			comboName, budget.FormatMicros(d.Spend.Micros), budget.FormatMicros(d.Limits.LimitMicros)))
}
