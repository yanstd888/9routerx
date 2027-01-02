// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package db

import (
	"context"
	"fmt"
	"strings"

	"github.com/yanstd888/9routerx/internal/budget"
)

// Per-period budget spend (F-2).
//
// The lifetime token quota measures from a row-id high-water mark on the key
// row, because a lifetime sum never needs a window. A per-period budget does:
// it is the same ledger read bounded by a timestamp floor instead, which is
// what ResolveWindow produces for daily/weekly/monthly. "total" is the one
// period with no floor, and it reads the whole ledger exactly as the lifetime
// quota does.
//
// The attribution terms are the spellings the lifetime reader already
// matches — the kid identity and historical masks in clientKey, plus the
// raw and masked spellings in apiKey — so a row written by the upstream
// Next.js dashboard counts here too rather than silently dropping out of
// the budget, and two short keys sharing a mask no longer share spend on
// rows written under their kid identities.
//
// Cost is converted to integer micros exactly once, here. usageHistory.cost
// is a float in USD; the engine that refuses a request compares integers, so
// no float reaches the decision.

// budgetSpendQuery renders the spend sum for one key's spellings. The
// predicate is the same OR across clientKey and apiKey the token-quota reader
// uses, which idx_uh_clientkey_tok and idx_uh_apikey_tok answer; the timestamp
// floor is served by idx_uh_ts, so the statement is answered from indexes
// rather than a ledger scan.
func budgetSpendQuery(sp ledgerSpellings) (string, []any) {
	var terms []string
	var args []any
	for _, s := range sp.client {
		terms = append(terms, "clientKey = ?")
		args = append(args, s)
	}
	for _, s := range sp.api {
		terms = append(terms, "apiKey = ?")
		args = append(args, s)
	}
	return `SELECT
  COALESCE(SUM(CAST(ROUND(COALESCE(cost, 0.0) * 1000000) AS INTEGER)), 0),
  COALESCE(SUM(COALESCE(promptTokens,0) + COALESCE(completionTokens,0)), 0)
FROM usageHistory
WHERE (` + strings.Join(terms, " OR ") + `)`, args
}

// comboBudgetSpendQuery sums cost and tokens attributed to one combo inside
// a window. The comboName stamp is written by InsertUsageHistory when the
// request walked a combo (WithComboDispatch), so the sum answers the same
// ledger the key budget reads. The stamp column is probed (idx_uh_combo_ts
// serves the pair) — a database the additive pass never reached fails the
// read, and the engine's fail-open turns that into "no budget measured"
// rather than a refusal.
const comboBudgetSpendQuery = `SELECT
  COALESCE(SUM(CAST(ROUND(COALESCE(cost, 0.0) * 1000000) AS INTEGER)), 0),
  COALESCE(SUM(COALESCE(promptTokens,0) + COALESCE(completionTokens,0)), 0)
FROM usageHistory
WHERE comboName = ?`

// SpendForComboSince returns the combo's cost and token spend since the
// given timestamp floor. An empty since reads the whole ledger. A combo with
// no history is zero spend, not an error — that is a fresh combo.
func (r *Repo) SpendForComboSince(ctx context.Context, comboName, since string) (budget.Spend, error) {
	if r == nil || r.db == nil || comboName == "" {
		return budget.Spend{}, nil
	}
	query := comboBudgetSpendQuery
	args := []any{comboName}
	if since != "" {
		query += ` AND timestamp >= ?`
		args = append(args, since)
	}
	var s budget.Spend
	if err := r.db.QueryRowContext(ctx, query, args...).Scan(&s.Micros, &s.Tokens); err != nil {
		return budget.Spend{}, fmt.Errorf("budget spend for combo: %w", err)
	}
	return s, nil
}

// SpendForKeySince returns the key's cost and token spend since the given
// timestamp floor. An empty since reads the whole ledger.
//
// A key with no history is zero spend, not an error — that is a fresh key.
func (r *Repo) SpendForKeySince(ctx context.Context, rawKey, since string) (budget.Spend, error) {
	if r == nil || r.db == nil || rawKey == "" {
		return budget.Spend{}, nil
	}
	// rawKey may be a kid ledger identity (the limiter passes
	// db.LedgerKeyID), a raw secret, or a stored mask; resolve it to the
	// row's full spelling set so historical rows keep counting.
	sp, _ := r.resolveLedgerSpellings(rawKey)
	if len(sp.client) == 0 && len(sp.api) == 0 {
		return budget.Spend{}, nil
	}
	query, args := budgetSpendQuery(sp)
	if since != "" {
		query += ` AND timestamp >= ?`
		args = append(args, since)
	}
	var s budget.Spend
	if err := r.db.QueryRowContext(ctx, query, args...).Scan(&s.Micros, &s.Tokens); err != nil {
		return budget.Spend{}, fmt.Errorf("budget spend for key: %w", err)
	}
	return s, nil
}
