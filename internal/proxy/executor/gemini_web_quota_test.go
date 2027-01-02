// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

import "testing"

// TestGeminiWebQuotaWindowTotalsStableAcrossBucketOrder is the regression for
// the window pick: several per-model rows share the 5-hour window, so the
// result must not depend on which of them is last in the RPC's slice.
func TestGeminiWebQuotaWindowTotalsStableAcrossBucketOrder(t *testing.T) {
	flash := GeminiWebQuotaBucket{ID: "1-11", Unit: geminiWebQuotaWindowFiveHour, Total: 2400, Remaining: 1200}
	pro := GeminiWebQuotaBucket{ID: "1-4", Unit: geminiWebQuotaWindowFiveHour, Total: 2400, Remaining: 900}
	thinking := GeminiWebQuotaBucket{ID: "1-15", Unit: geminiWebQuotaWindowFiveHour, Total: 2400, Remaining: 300}
	weekly := GeminiWebQuotaBucket{ID: "2-11", Unit: geminiWebQuotaWindowWeekly, Total: 48384, Remaining: 40000}

	orders := [][]GeminiWebQuotaBucket{
		{flash, pro, thinking, weekly},
		{weekly, thinking, pro, flash},
		{pro, weekly, flash, thinking},
		{thinking, flash, weekly, pro},
	}
	for i, buckets := range orders {
		fiveHourTotal, fiveHourRemaining, weeklyTotal, weeklyRemaining := geminiWebQuotaWindowTotals(buckets)
		if fiveHourTotal != 2400 || fiveHourRemaining != 300 {
			t.Errorf("order %d: five-hour = %d/%d, want 2400/300", i, fiveHourTotal, fiveHourRemaining)
		}
		if weeklyTotal != 48384 || weeklyRemaining != 40000 {
			t.Errorf("order %d: weekly = %d/%d, want 48384/40000", i, weeklyTotal, weeklyRemaining)
		}
	}
}

// TestGeminiWebQuotaWindowTotalsFallsBackToMagnitude covers a row without a
// window id: the credit magnitude still classifies it, and the merge stays
// order independent.
func TestGeminiWebQuotaWindowTotalsFallsBackToMagnitude(t *testing.T) {
	buckets := []GeminiWebQuotaBucket{
		{ID: "unknown-a", Total: 2400, Remaining: 1000},
		{ID: "unknown-b", Total: 2400, Remaining: 500},
		{ID: "unknown-c", Total: 48384, Remaining: 40000},
	}
	reversed := []GeminiWebQuotaBucket{buckets[2], buckets[1], buckets[0]}

	for i, order := range [][]GeminiWebQuotaBucket{buckets, reversed} {
		fiveHourTotal, fiveHourRemaining, weeklyTotal, weeklyRemaining := geminiWebQuotaWindowTotals(order)
		if fiveHourTotal != 2400 || fiveHourRemaining != 500 {
			t.Errorf("order %d: five-hour = %d/%d, want 2400/500", i, fiveHourTotal, fiveHourRemaining)
		}
		if weeklyTotal != 48384 || weeklyRemaining != 40000 {
			t.Errorf("order %d: weekly = %d/%d, want 48384/40000", i, weeklyTotal, weeklyRemaining)
		}
	}
}
