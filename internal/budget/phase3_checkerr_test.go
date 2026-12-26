// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package budget

import (
	"context"
	"errors"
	"testing"
	"time"
)

type phase3ErrReader struct{}

func (phase3ErrReader) SpendForKeySince(context.Context, string, string) (Spend, error) {
	return Spend{}, errors.New("ledger unavailable")
}

// Check keeps the per-key fail-open, but CheckErr must surface the read error
// so a caller that cannot spend against an unknown balance can refuse.
func TestPhase3CheckErrReportsLedgerError(t *testing.T) {
	limits := Limits{LimitMicros: 1_000_000, Period: PeriodDaily}
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	if d := Check(context.Background(), phase3ErrReader{}, "sk-test", limits, now); d.Refuse {
		t.Fatal("Check keeps the documented fail-open")
	}
	if _, err := CheckErr(context.Background(), phase3ErrReader{}, "sk-test", limits, now); err == nil {
		t.Fatal("CheckErr must return the ledger error")
	}
}
