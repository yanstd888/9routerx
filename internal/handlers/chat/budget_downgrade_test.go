// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"9routerx/proxy/internal/budget"
	"9routerx/proxy/internal/db"
	"9routerx/proxy/internal/middleware"
	"9routerx/proxy/internal/models"
	"9routerx/proxy/internal/providers"
)

func budgetTestDecision() budget.Decision {
	return budget.Decision{
		Refuse:  true,
		Axis:    "cost",
		Spend:   budget.Spend{Micros: 5_000_000},
		Limits:  budget.Limits{LimitMicros: 4_000_000},
		ResetAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
	}
}

// TestApplyBudgetDowngradeReroutesToCheapest pins the downgrade: a refused
// budget reroutes the body to the cheapest model that fits, with the flag
// header set.
func TestApplyBudgetDowngradeReroutesToCheapest(t *testing.T) {
	prevMode := budget.BreachMode()
	budget.SetBreachMode(budget.BreachModeDowngrade)
	t.Cleanup(func() { budget.SetBreachMode(prevMode) })

	InvalidateHiddenModelsCache()
	h := NewChatHandler(nil)
	rec := httptest.NewRecorder()
	ctx := budget.WithBudgetDowngrade(context.Background(), budgetTestDecision())
	body := []byte(`{"model":"deepseek-reasoner","messages":[{"role":"user","content":"hi"}]}`)

	newBody, handled := h.applyBudgetDowngrade(ctx, rec, body, "deepseek", "deepseek-reasoner")
	if !handled {
		t.Fatal("marked refusal not handled")
	}
	if got := rec.Header().Get("X-Budget-Downgraded"); !strings.HasPrefix(got, "deepseek-reasoner->") {
		t.Errorf("X-Budget-Downgraded = %q, want deepseek-reasoner-><cheaper>", got)
	}
	newStr := string(newBody)
	if !strings.Contains(newStr, `"model":"`) || strings.Contains(newStr, `"model":"deepseek-reasoner"`) {
		t.Errorf("rerouted body still names the expensive model: %s", newStr)
	}
}

// TestApplyBudgetDowngradeNoCandidateWritesGeneric402 pins the refusal
// contract: when no candidate fits, the generic 402 wording the middleware
// writes is the answer.
func TestApplyBudgetDowngradeNoCandidateWritesGeneric402(t *testing.T) {
	prevMode := budget.BreachMode()
	budget.SetBreachMode(budget.BreachModeDowngrade)
	t.Cleanup(func() { budget.SetBreachMode(prevMode) })

	rec := httptest.NewRecorder()
	ctx := budget.WithBudgetDowngrade(context.Background(), budgetTestDecision())
	body := []byte(`{"model":"deepseek-reasoner","messages":[{"role":"user","content":"hi"}]}`)

	// A provider with no registry models offers no candidate.
	h := NewChatHandler(nil)
	newBody, handled := h.applyBudgetDowngrade(ctx, rec, body, "provider-without-models", "whatever")
	if !handled {
		t.Fatal("marked refusal not handled")
	}
	if rec.Code != 402 {
		t.Errorf("status = %d, want 402", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Budget exhausted for this API key") {
		t.Errorf("body = %s, want the generic wording", rec.Body.String())
	}
	_ = newBody
}

// TestBudgetDowngradeRespectsKeyAllowlist is the red test for the downgrade
// bypass: the cheapest model is chosen after the entry-point access gate ran,
// so it must be checked against the key's policy before the body is rewritten
// and dispatched.
func TestBudgetDowngradeRespectsKeyAllowlist(t *testing.T) {
	var upstreamHits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&upstreamHits, 1)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"downgraded answered"}}]}`))
	}))
	defer srv.Close()

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	if _, err := database.Exec(`DELETE FROM providerConnections`); err != nil {
		t.Fatalf("clear connections: %v", err)
	}
	seedConnDB(t, database, "deepseek", "conn-dg", "sk-dg", srv.URL)
	repo := db.NewRepo(database)
	InvalidateHiddenModelsCache()

	// Pick a requested model that the downgrade will not land on, so the
	// cheapest model is genuinely a different (and denied) one.
	body := []byte(`{"model":"placeholder","messages":[{"role":"user","content":"hi"}]}`)
	cheapest, _, ok := cheapestModelFor("deepseek", providers.ProviderModels["deepseek"], estimatePromptTokens(body))
	if !ok {
		t.Fatal("no cheapest model for deepseek")
	}
	original := ""
	for _, m := range providers.ProviderModels["deepseek"] {
		if !strings.EqualFold(m, cheapest) {
			original = m
			break
		}
	}
	if original == "" {
		t.Fatal("no second deepseek model to request")
	}
	body = []byte(`{"model":"` + original + `","messages":[{"role":"user","content":"hi"}]}`)
	if err := repo.SetAllowedModels("1", []string{original}); err != nil {
		t.Fatalf("SetAllowedModels: %v", err)
	}

	ctx := budget.WithBudgetDowngrade(context.Background(), budgetTestDecision())
	ctx = context.WithValue(ctx, middleware.ApiKeyContextKey, &models.APIKey{ID: "1"})
	h := NewChatHandler(repo)
	rec := httptest.NewRecorder()
	_ = h.handleAccountFallback(ctx, rec, "deepseek", original, "", body, false, false, "/v1/chat/completions")

	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("status = %d, want 402 (cheapest model %q is outside the key's allowlist); body: %s", rec.Code, cheapest, rec.Body.String())
	}
	if got := atomic.LoadInt32(&upstreamHits); got != 0 {
		t.Fatalf("denied downgrade model was dispatched %d time(s)", got)
	}
}

// TestBreachModeContract pins the mode holder: reject is the default,
// downgrade round-trips, and an unknown value falls back to reject — the
// middleware only marks a refusal in downgrade mode, so the chat-side
// downgrade path is unreachable under reject.
func TestBreachModeContract(t *testing.T) {
	t.Cleanup(func() { budget.SetBreachMode(budget.BreachModeReject) })
	if budget.BreachMode() != budget.BreachModeReject {
		t.Errorf("default breach mode = %q, want reject", budget.BreachMode())
	}
	budget.SetBreachMode(budget.BreachModeDowngrade)
	if budget.BreachMode() != budget.BreachModeDowngrade {
		t.Errorf("BreachMode = %q after set, want downgrade", budget.BreachMode())
	}
	budget.SetBreachMode("garbage")
	if budget.BreachMode() != budget.BreachModeReject {
		t.Errorf("unknown mode = %q, want reject fallback", budget.BreachMode())
	}
}
