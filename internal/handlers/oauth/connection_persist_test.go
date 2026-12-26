// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/db"
)

// A failed persist used to be logged and answered "authorized" anyway: the
// one-shot token was burned with nothing stored and no way to recover. The
// response must be a 5xx so the client retries.
func TestSaveSpecialConnectionPersistFailureIsNotAuthorized(t *testing.T) {
	database, cleanup := setupTestDB(t)
	h := NewOAuthHandler(db.NewRepo(database))
	cleanup() // closed database: every write fails

	rec := httptest.NewRecorder()
	h.saveSpecialConnection(rec, "iflow", "iflow-test", "name", "user@example.com",
		map[string]any{"apiKey": "key"}, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "authorized") {
		t.Fatalf("failed persist answered authorized: %s", rec.Body.String())
	}
}

// The device flow returns the save error instead of a zero-value connection,
// so the poll handler can answer 5xx instead of "authorized".
func TestSaveDeviceConnectionPersistFailureReturnsError(t *testing.T) {
	database, cleanup := setupTestDB(t)
	h := NewOAuthHandler(db.NewRepo(database))
	cleanup()

	conn, err := h.saveDeviceConnection("codebuddy-cn", deviceTokens{access: "access", refresh: "refresh"})
	if err == nil {
		t.Fatal("expected an error when the connection cannot be stored")
	}
	if conn.id != "" {
		t.Fatalf("expected no connection on failure, got %q", conn.id)
	}
}
