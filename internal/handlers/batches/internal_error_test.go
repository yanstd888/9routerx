// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package batches

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/log"
)

// A non-multipart request is a fixed client mistake: keep the actionable
// cause, unlike driver errors.
func TestHandleCreateFileKeepsMultipartValidation(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewFileHandler(repo)

	req := httptest.NewRequest(http.MethodPost, "/v1/files", strings.NewReader("hello"))
	req.Header.Set("Content-Type", "text/plain")
	rec := httptest.NewRecorder()
	h.HandleCreateFile(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "multipart/form-data") {
		t.Errorf("body = %q, want the actionable multipart cause", body)
	}
}

// TestHandleListBatchesHidesRepoError pins the 500 contract for the batch API:
// the client gets a fixed sentence, the driver error goes to the log.
func TestHandleListBatchesHidesRepoError(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewBatchHandler(repo)

	if err := repo.RawDB().Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	log.ClearConsoleLogs()
	t.Cleanup(log.ClearConsoleLogs)

	rec := httptest.NewRecorder()
	h.HandleListBatches(rec, httptest.NewRequest(http.MethodGet, "/v1/batches", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Failed to list batches") {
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
