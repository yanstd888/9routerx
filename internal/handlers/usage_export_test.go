// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package handlers

import (
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/db"
)

// exportTestRepo builds a repository with the tables the export walks and a
// handful of request-details rows spanning two days, so a windowed export can
// be told apart from an unbounded one.
func exportTestRepo(t *testing.T) (*db.Repo, func()) {
	t.Helper()
	database, cleanup := setupTestDB(t)
	repo := db.NewRepo(database)
	now := time.Now().UTC()
	rows := []struct {
		id      string
		age     time.Duration
		status  string
		payload string
	}{
		{"req-recent-1", -time.Hour, "success", `{"latency":{"ttft":120,"total":900},"tokens":{"prompt_tokens":100,"completion_tokens":50},"cost":0.0042,"account":"acct-a","combo":"","protocol":"openai"}`},
		{"req-recent-2", -2 * time.Hour, "error", `{"latency":{"ttft":0,"total":50},"tokens":{"prompt_tokens":10,"completion_tokens":0},"cost":0.0,"account":"acct-b","combo":"my-combo","protocol":"claude"}`},
		{"req-old-1", -72 * time.Hour, "success", `{"latency":{"ttft":80,"total":400},"tokens":{"prompt_tokens":999,"completion_tokens":999},"cost":9.9,"account":"acct-a","combo":"","protocol":"openai"}`},
	}
	for _, row := range rows {
		ts := now.Add(row.age).Format("2006-01-02T15:04:05.000Z")
		if err := repo.InsertRequestDetail(row.id, "openai", "gpt-4o", "conn-1", row.status, row.payload); err != nil {
			cleanup()
			t.Fatalf("InsertRequestDetail(%s): %v", row.id, err)
		}
		// InsertRequestDetail stamps "now", so the age is applied by hand.
		if _, err := database.Exec(`UPDATE requestDetails SET timestamp = ? WHERE id = ?`, ts, row.id); err != nil {
			cleanup()
			t.Fatalf("stamp %s: %v", row.id, err)
		}
	}
	return repo, cleanup
}

// usageExportEnvelope is the JSON export's wire shape: the streamed rows plus
// the export's own state, so a client can tell a complete file from a short one.
type usageExportEnvelope struct {
	Rows      []map[string]any `json:"rows"`
	RowCount  int              `json:"row_count"`
	Truncated bool             `json:"truncated"`
	Error     string           `json:"error"`
}

func TestHandleUsageExport_CSV(t *testing.T) {
	repo, cleanup := exportTestRepo(t)
	defer cleanup()
	handler := HandleUsageExport(repo)
	req := httptest.NewRequest(http.MethodGet, "/api/usage/export?format=csv", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/csv; charset=utf-8" {
		t.Errorf("Content-Type = %q, want text/csv", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") || !strings.Contains(cd, ".csv") {
		t.Errorf("Content-Disposition = %q, want a .csv attachment", cd)
	}
	records, err := csv.NewReader(rec.Body).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	// Header plus the three seeded rows.
	if len(records) != 4 {
		t.Fatalf("got %d CSV records, want 4 (header + 3 rows)", len(records))
	}
	if records[0][0] != "timestamp" {
		t.Errorf("first header = %q, want timestamp", records[0][0])
	}
	// The recent row's cost must survive as a decimal, and its token counts
	// must come out of the stored JSON rather than as zeroes.
	found := false
	for _, rec := range records[1:] {
		if rec[0] == "" {
			continue
		}
		if rec[4] == "success" && rec[9] == "0.004200" {
			found = true
			if rec[7] != "100" || rec[8] != "50" {
				t.Errorf("tokens = %s/%s, want 100/50", rec[7], rec[8])
			}
		}
	}
	if !found {
		t.Error("the recent successful row with its cost was not exported")
	}
}

func TestHandleUsageExport_JSON(t *testing.T) {
	repo, cleanup := exportTestRepo(t)
	defer cleanup()
	handler := HandleUsageExport(repo)
	req := httptest.NewRequest(http.MethodGet, "/api/usage/export?format=json", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var env usageExportEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("parse JSON: %v", err)
	}
	if len(env.Rows) != 3 {
		t.Fatalf("got %d rows, want 3", len(env.Rows))
	}
	if env.RowCount != 3 {
		t.Errorf("row_count = %d, want 3", env.RowCount)
	}
	if env.Truncated {
		t.Error("truncated = true, want false for a complete export")
	}
	if env.Error != "" {
		t.Errorf("error = %q, want empty for a complete export", env.Error)
	}
	for _, row := range env.Rows {
		for _, key := range []string{"timestamp", "provider", "model", "status", "cost_usd"} {
			if _, ok := row[key]; !ok {
				t.Errorf("row missing %q: %v", key, row)
			}
		}
	}
}

// TestHandleUsageExport_WindowNarrows proves ?period is honoured: a 24h window
// must exclude the row seeded three days ago.
func TestHandleUsageExport_WindowNarrows(t *testing.T) {
	repo, cleanup := exportTestRepo(t)
	defer cleanup()
	handler := HandleUsageExport(repo)
	req := httptest.NewRequest(http.MethodGet, "/api/usage/export?format=json&period=24h", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	var env usageExportEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("parse JSON: %v", err)
	}
	if len(env.Rows) != 2 {
		t.Fatalf("got %d rows in a 24h window, want 2 (the 72h-old row excluded)", len(env.Rows))
	}
}

// TestHandleUsageExport_RejectsBadFormat proves an unknown format is a client
// error rather than a silent fallback to CSV.
func TestHandleUsageExport_RejectsBadFormat(t *testing.T) {
	repo, cleanup := exportTestRepo(t)
	defer cleanup()
	handler := HandleUsageExport(repo)
	req := httptest.NewRequest(http.MethodGet, "/api/usage/export?format=xml", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

// TestHandleUsageExport_EmptyLedger proves a fresh install exports a well-formed
// empty file rather than an error: a CSV with only its header, a JSON with an
// empty array.
func TestHandleUsageExport_EmptyLedger(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	handler := HandleUsageExport(db.NewRepo(database))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/usage/export?format=csv", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("CSV status = %d, want 200", rec.Code)
	}
	records, err := csv.NewReader(rec.Body).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	if len(records) != 1 {
		t.Errorf("got %d CSV records, want 1 (header only)", len(records))
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/usage/export?format=json", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("JSON status = %d, want 200", rec.Code)
	}
	var env usageExportEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("parse JSON: %v", err)
	}
	if len(env.Rows) != 0 {
		t.Errorf("got %d rows, want 0", len(env.Rows))
	}
}

// TestHandleUsageExport_ReportsLedgerError proves a ledger failure after the
// 200 and attachment headers are committed is still visible to the client: the
// CSV ends with an explicit abort comment and the JSON envelope carries an
// error, instead of both looking like a complete (but short) export.
func TestHandleUsageExport_ReportsLedgerError(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	handler := HandleUsageExport(repo)
	// A closed database makes every page read fail.
	if err := database.Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/usage/export?format=csv", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("CSV status = %d, want the already-committed 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "# export aborted after 0 rows") {
		t.Errorf("CSV body lacks the abort marker: %q", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/usage/export?format=json", nil))
	var env usageExportEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("parse JSON: %v (body %q)", err, rec.Body.String())
	}
	if env.Error == "" {
		t.Error("JSON envelope has no error after a ledger failure")
	}
	if env.RowCount != 0 || len(env.Rows) != 0 {
		t.Errorf("row_count = %d, rows = %d, want 0/0", env.RowCount, len(env.Rows))
	}
}

// TestStreamRows_ReturnsPageError proves a page read that fails mid-export is
// returned as an error, not reported as a normal short export.
func TestStreamRows_ReturnsPageError(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	if err := repo.InsertRequestDetail("req-1", "openai", "gpt-4o", "conn-1", "success", `{}`); err != nil {
		t.Fatalf("InsertRequestDetail: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/usage/export", nil)
	emitted := 0
	written, truncated, err := streamRows(req, repo, "", func(db.RequestDetailListRow) error {
		emitted++
		// Break the ledger after the first row so the next page read fails.
		_ = database.Close()
		return nil
	})
	if err == nil {
		t.Fatal("streamRows returned nil error after the page read failed")
	}
	if written != 1 || emitted != 1 {
		t.Errorf("written = %d, emitted = %d, want 1/1", written, emitted)
	}
	if truncated {
		t.Error("truncated = true, want false for an aborted export")
	}
}

// TestExportTokensField proves the token counts are read out of the stored
// usage JSON, and that an unreadable blob degrades to 0 rather than failing
// the whole export.
func TestExportTokensField(t *testing.T) {
	tests := []struct {
		name  string
		input string
		field string
		want  string
	}{
		{"float count", `{"prompt_tokens":1234}`, "prompt_tokens", "1234"},
		{"string count", `{"prompt_tokens":"77"}`, "prompt_tokens", "77"},
		{"missing field", `{"completion_tokens":5}`, "prompt_tokens", "0"},
		{"empty json", ``, "prompt_tokens", "0"},
		{"not json", `nope`, "prompt_tokens", "0"},
		{"null value", `{"prompt_tokens":null}`, "prompt_tokens", "0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := exportTokensField(tt.input, tt.field); got != tt.want {
				t.Errorf("exportTokensField(%q, %q) = %q, want %q", tt.input, tt.field, got, tt.want)
			}
		})
	}
}

// TestSanitizeCSVCell pins the formula-injection mitigation. Model ids, combo
// names and account labels are client-controlled strings; a cell whose first
// byte a spreadsheet evaluates as a formula would execute the moment an
// operator opened the export in Excel.
func TestSanitizeCSVCell(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"plain text untouched", "gpt-4o", "gpt-4o"},
		{"empty untouched", "", ""},
		{"equals prefix quoted", "=2+5+cmd|' /C calc'!A0", "'=2+5+cmd|' /C calc'!A0"},
		{"plus prefix quoted", "+SUM(A1)", "'+SUM(A1)"},
		{"minus prefix quoted", "-1+2", "'-1+2"},
		{"at prefix quoted", "@SUM(A1)", "'@SUM(A1)"},
		{"tab prefix quoted", "\tcmd", "'\tcmd"},
		{"carriage return quoted", "\rcmd", "'\rcmd"},
		{"formula char later is safe", "model=v2", "model=v2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sanitizeCSVCell(tt.input); got != tt.want {
				t.Errorf("sanitizeCSVCell(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}
