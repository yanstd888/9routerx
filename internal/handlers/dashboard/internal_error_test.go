// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package dashboard

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/log"
)

// TestHandleListAuditLogsHidesRepoError pins the 500 contract: the client gets
// a fixed sentence, while the driver error stays in the server log.
func TestHandleListAuditLogsHidesRepoError(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)

	// Closing the handle makes any query fail with a driver error.
	if err := repo.RawDB().Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	log.ClearConsoleLogs()
	t.Cleanup(log.ClearConsoleLogs)

	rec := httptest.NewRecorder()
	h.HandleListAuditLogs(rec, httptest.NewRequest(http.MethodGet, "/api/audit-log", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "failed to list audit logs") {
		t.Errorf("body = %q, want the generic message", body)
	}
	if strings.Contains(body, "database is closed") {
		t.Errorf("body = %q leaks the driver error", body)
	}

	var logged strings.Builder
	for _, e := range log.ConsoleEntries() {
		logged.WriteString(e.Line)
		logged.WriteByte('\n')
	}
	if !strings.Contains(logged.String(), "database is closed") {
		t.Errorf("log = %q, want the driver error", logged.String())
	}
}
