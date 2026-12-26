// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package oauth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReadOptionalJSONBody(t *testing.T) {
	var v struct {
		A string `json:"a"`
	}

	// Empty body is allowed: many OAuth endpoints accept no body.
	rec := httptest.NewRecorder()
	if !readOptionalJSONBody(rec, httptest.NewRequest(http.MethodPost, "/", nil), &v) {
		t.Fatal("empty body must be accepted")
	}

	// Valid JSON decodes.
	rec = httptest.NewRecorder()
	if !readOptionalJSONBody(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"a":"x"}`)), &v) {
		t.Fatalf("valid JSON rejected: %s", rec.Body.String())
	}
	if v.A != "x" {
		t.Fatalf("decoded A = %q, want x", v.A)
	}

	// Invalid JSON is a client error, not a silently empty body.
	rec = httptest.NewRecorder()
	if readOptionalJSONBody(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{`)), &v) {
		t.Fatal("invalid JSON must be rejected")
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}
