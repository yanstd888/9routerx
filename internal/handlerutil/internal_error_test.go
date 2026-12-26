// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package handlerutil

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/log"
)

func TestWriteInternalErrorLogsDetailAndHidesIt(t *testing.T) {
	log.ClearConsoleLogs()
	t.Cleanup(log.ClearConsoleLogs)

	const detail = `sqlite: open C:\secret\9router.db: access denied`
	rec := httptest.NewRecorder()
	WriteInternalError(rec, "widgets", "failed to load widgets", errors.New(detail), "id", "w1")

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "failed to load widgets") {
		t.Errorf("body = %q, want the generic message", body)
	}
	for _, leak := range []string{"sqlite", "secret", "9router.db", "access denied"} {
		if strings.Contains(body, leak) {
			t.Errorf("body = %q leaks %q", body, leak)
		}
	}

	var logged strings.Builder
	for _, e := range log.ConsoleEntries() {
		logged.WriteString(e.Line)
		logged.WriteByte('\n')
	}
	if !strings.Contains(logged.String(), detail) {
		t.Errorf("log = %q, want the original error detail", logged.String())
	}
	if !strings.Contains(logged.String(), "w1") {
		t.Errorf("log = %q, want the request context field", logged.String())
	}
}
