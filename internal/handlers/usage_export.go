// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package handlers

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/log"
)

// Usage log export.
//
// The dashboard shows requestDetails one page at a time, which is the right
// shape for looking at traffic and the wrong one for keeping it: an operator
// reconciling a month of spend, or handing a slice of history to someone else,
// wants a file. This handler streams the same rows the Details table pages
// through, as CSV or JSON.
//
// It reads the ledger through the same paged reader the dashboard uses, so the
// export cannot disagree with what the UI showed. The page size is the export
// chunk, not a row limit: a window with more rows than one page is walked in
// pages until the ledger is exhausted, and the response is streamed so a large
// window never has to fit in memory.

// exportPageSize is how many rows are read per ledger pass. It matches the
// dashboard's own page size so a window the UI can display is exported in the
// same units, and it bounds the memory one pass holds.
const exportPageSize = 100

// exportMaxRows bounds one export. A window with more rows than this is
// truncated rather than streamed forever: the response says so, because an
// export that silently stops early is worse than one that says it stopped.
const exportMaxRows = 100_000

// HandleUsageExport streams the request-details ledger as CSV or JSON.
//
// Query parameters, all optional:
//
//	format=csv|json  output shape (default csv)
//	period=<window> same resolver the dashboard uses: today, 24h, 7d, 30d,
//	                 all, or any <n>d / <n>h
//
// The response is an attachment, so a browser saves it rather than rendering
// it. CSV is the default because it opens in a spreadsheet, which is what an
// operator reconciling spend reaches for first.
func HandleUsageExport(repo *db.Repo) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
		if format == "" {
			format = "csv"
		}
		if format != "csv" && format != "json" {
			handlerutil.WriteJSONError(w, http.StatusBadRequest, "format must be csv or json")
			return
		}
		since := detailsSince(r.URL.Query().Get("period"), time.Now())
		stamp := time.Now().UTC().Format("2006-01-02")
		if format == "csv" {
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="9routerx-usage-%s.csv"`, stamp))
			writeUsageCSV(w, r, repo, since)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="9routerx-usage-%s.json"`, stamp))
		writeUsageJSON(w, r, repo, since)
	}
}

// writeUsageCSV streams the ledger as CSV. The header row is written first so a
// truncated export is still a well-formed file.
//
// The status line is already 200 by the time a row fails, so a failure cannot
// become an HTTP error. It becomes an explicit trailing comment instead: a
// short file that says why it stopped, rather than one that looks complete.
func writeUsageCSV(w http.ResponseWriter, r *http.Request, repo *db.Repo, since string) {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{
		"timestamp", "provider", "model", "connection", "status",
		"ttft_ms", "total_ms", "prompt_tokens", "completion_tokens", "cost_usd",
		"account", "combo", "protocol",
	})
	written, truncated, err := streamRows(r, repo, since, func(row db.RequestDetailListRow) error {
		return cw.Write([]string{
			row.Timestamp,
			sanitizeCSVCell(row.Provider),
			sanitizeCSVCell(row.Model),
			sanitizeCSVCell(row.ConnectionID),
			sanitizeCSVCell(row.Status),
			strconv.FormatInt(row.LatencyTTFT, 10),
			strconv.FormatInt(row.LatencyTotal, 10),
			sanitizeCSVCell(exportTokensField(row.TokensJSON, "prompt_tokens")),
			sanitizeCSVCell(exportTokensField(row.TokensJSON, "completion_tokens")),
			strconv.FormatFloat(row.Cost, 'f', 6, 64),
			sanitizeCSVCell(row.Account),
			sanitizeCSVCell(row.Combo),
			sanitizeCSVCell(row.Protocol),
		})
	})
	cw.Flush()
	if err == nil {
		err = cw.Error()
	}
	if err != nil {
		log.Error("usage-export", "CSV export aborted mid-stream", "error", err, "rows", written)
		_, _ = fmt.Fprintf(w, "\n# export aborted after %d rows: %s\n", written, exportErrorText)
		return
	}
	if truncated {
		_, _ = fmt.Fprintf(w, "\n# truncated at %d rows; narrow the period for the rest\n", written)
	}
}

// exportErrorText is what a client sees when the export stops early. The real
// error goes to the log: a ledger failure can name tables and columns, which
// does not belong in a downloaded file.
const exportErrorText = "ledger read failed; the export is incomplete, see the server log"

// writeUsageJSON streams the ledger as a JSON envelope, one row object at a
// time, so a large window never has to be buffered to be encoded. The envelope
// carries the export's own state, because a truncated or aborted array alone
// looks exactly like a complete one.
func writeUsageJSON(w http.ResponseWriter, r *http.Request, repo *db.Repo, since string) {
	_, _ = w.Write([]byte(`{"rows":[`))
	first := true
	written, truncated, err := streamRows(r, repo, since, func(row db.RequestDetailListRow) error {
		if !first {
			_, _ = w.Write([]byte(","))
		}
		first = false
		obj := map[string]any{
			"timestamp":         row.Timestamp,
			"provider":          row.Provider,
			"model":             row.Model,
			"connection":        row.ConnectionID,
			"status":            row.Status,
			"ttft_ms":           row.LatencyTTFT,
			"total_ms":          row.LatencyTotal,
			"prompt_tokens":     exportTokensField(row.TokensJSON, "prompt_tokens"),
			"completion_tokens": exportTokensField(row.TokensJSON, "completion_tokens"),
			"cost_usd":          row.Cost,
			"account":           row.Account,
			"combo":             row.Combo,
			"protocol":          row.Protocol,
		}
		return json.NewEncoder(w).Encode(obj)
	})
	if err != nil {
		log.Error("usage-export", "JSON export aborted mid-stream", "error", err, "rows", written)
	}
	tail := fmt.Sprintf(`],"row_count":%d,"truncated":%t`, written, truncated)
	if err != nil {
		tail += `,"error":` + strconv.Quote(exportErrorText)
	}
	_, _ = w.Write([]byte(tail + "}\n"))
}

// streamRows walks the ledger in pages and hands each row to emit. It returns
// the number of rows handed over, whether the export hit the row ceiling, and
// the error that stopped it early (a failed page read or a failed emit).
//
// A read failure is returned rather than reported as a short export: the
// caller has already committed a 200, so only it can tell the client that the
// file is incomplete.
//
// The offset advances by the number of rows actually returned rather than by
// the page size, so a short page — the last one — cannot be re-read as an
// infinite loop of empty passes.
func streamRows(r *http.Request, repo *db.Repo, since string, emit func(db.RequestDetailListRow) error) (int, bool, error) {
	if repo == nil {
		return 0, false, nil
	}
	written := 0
	for {
		if written >= exportMaxRows {
			return written, true, nil
		}
		rows, _, err := repo.GetRequestDetailsPaged(r.Context(), exportPageSize, written, since)
		if err != nil {
			return written, false, err
		}
		if len(rows) == 0 {
			return written, false, nil
		}
		for _, row := range rows {
			if err := emit(row); err != nil {
				return written, false, err
			}
			written++
			if written >= exportMaxRows {
				return written, true, nil
			}
		}
	}
}

// sanitizeCSVCell neutralizes CSV formula injection. The model id, connection
// id, combo name and account label come from client-controlled strings — a
// model named `=2+5+cmd|' /C calc'!A0` or a combo named `@SUM(A1)` would
// execute inside Excel the moment an operator opened the export. The standard
// mitigation prefixes a cell whose first byte a spreadsheet evaluates as a
// formula (=, +, -, @, tab, CR) with a single quote, which Excel and friends
// then render as text.
func sanitizeCSVCell(v string) string {
	if v == "" {
		return v
	}
	switch v[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + v
	}
	return v
}

// exportTokensField reads one token count out of the row's stored tokens JSON.
// The ledger keeps the whole usage object there; the export surfaces the two
// counts an operator reconciles against. A row whose JSON is unreadable yields
// "0" rather than failing the whole export.
func exportTokensField(tokensJSON, field string) string {
	if tokensJSON == "" {
		return "0"
	}
	var tokens map[string]any
	if err := json.Unmarshal([]byte(tokensJSON), &tokens); err != nil {
		return "0"
	}
	switch v := tokens[field].(type) {
	case float64:
		return strconv.FormatInt(int64(v), 10)
	case string:
		return v
	default:
		return "0"
	}
}
