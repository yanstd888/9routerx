// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"bytes"
	stdlog "log"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/models"
)

// Complaint 1: a roster/quota-locked member must be skipped loudly, with the
// reason and recovery time, never silently dropped to the combo tail.

func TestAvailableConnections_LogsLockedMemberSkip(t *testing.T) {
	ClearAntigravityQuotaCache()
	defer ClearAntigravityQuotaCache()
	reset := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Second)
	BlockAntigravityModelUntil("conn-ag-1", "gemini-helium-medium", reset)

	var buf bytes.Buffer
	stdlog.SetOutput(&buf)
	defer stdlog.SetOutput(os.Stderr)

	h := &ChatHandler{}
	conns := []*models.ProviderConnection{
		{ID: "conn-ag-1", Provider: "antigravity", IsActive: 1},
		{ID: "conn-ag-2", Provider: "antigravity", IsActive: 1},
	}
	locked := conns[0]
	eligible, _, _ := h.availableConnections(conns, "antigravity", "gemini-helium-medium", time.Now())
	if len(eligible) != 1 || eligible[0].ID != "conn-ag-2" {
		t.Fatalf("eligible = %v, want only conn-ag-2", eligible)
	}
	out := buf.String()
	for _, want := range []string{"member skipped", "conn-ag-1", "quota cache", reset.Format(time.RFC3339)} {
		if !strings.Contains(out, want) {
			t.Errorf("skip log missing %q; got: %s", want, out)
		}
	}

	reason, until, blocked := connectionModelBlockedReason(locked, "antigravity", "gemini-helium-medium")
	if !blocked || !until.Equal(reset) || !strings.Contains(reason, "quota") {
		t.Errorf("reason=%q until=%v blocked=%v, want quota until %v", reason, until, blocked, reset)
	}
}

// Complaint 1 (roster): the veto lifts at fetch+TTL and reports that time.
func TestAntigravityRosterBlockedUntil(t *testing.T) {
	ClearAntigravityQuotaCache()
	defer ClearAntigravityQuotaCache()
	fetched := time.Now().UTC().Truncate(time.Second)
	agRosterMu.Lock()
	agRosterCache["conn-r"] = map[string]struct{}{"gemini-3.8-flash": {}}
	agRosterAt["conn-r"] = fetched
	agRosterMu.Unlock()

	reason, until, blocked := AntigravityModelBlockedUntil("conn-r", "gemini-helium-medium")
	if !blocked || !strings.Contains(reason, "roster") {
		t.Fatalf("reason=%q blocked=%v, want roster veto", reason, blocked)
	}
	if want := fetched.Add(agRosterTTL); !until.Equal(want) {
		t.Errorf("until=%v, want roster expiry %v", until, want)
	}
}
