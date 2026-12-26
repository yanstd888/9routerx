// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package dashboard

import (
	"context"
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/yanstd888/9routerx/internal/semanticcache"
	"github.com/yanstd888/9routerx/internal/translator"
)

// A huge staleMs used to overflow time.Duration into a negative value, which
// moved the cutoff into the future and invalidated the whole cache; huge
// page/limit used to overflow the slice offset inside ListEntries.
func TestCacheHandlersClampStaleMsAndPagination(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()

	sc := semanticcache.New(semanticcache.Config{
		Enabled:    true,
		TTL:        1 * time.Hour,
		MaxEntries: 100,
	}, nil)
	for i := range 2 {
		req := &translator.OpenAIRequest{
			Model:    "gpt-4o",
			Messages: []translator.OpenAIMessage{{Role: "user", Content: string(rune('a' + i))}},
		}
		if err := sc.Store(context.Background(), req, []byte(`{"id":"chatcmpl"}`), "application/json"); err != nil {
			t.Fatalf("seed entry %d: %v", i, err)
		}
	}

	r := chi.NewRouter()
	dashH := NewDashboardHandler(database)
	dashH.SemanticCache = sc
	RegisterRoutes(r, dashH)

	staleReq := httptest.NewRequest(http.MethodDelete, "/api/cache?staleMs=9223372036854775807", nil)
	staleRec := httptest.NewRecorder()
	r.ServeHTTP(staleRec, staleReq)
	if staleRec.Code != http.StatusOK {
		t.Fatalf("staleMs status = %d, body = %s", staleRec.Code, staleRec.Body.String())
	}
	if got := sc.Len(); got != 2 {
		t.Errorf("entries after staleMs overflow = %d, want 2 (clamped to %d ms)", got, maxStaleMs)
	}

	listReq := httptest.NewRequest(http.MethodGet, "/api/cache/entries?page=9223372036854775807&limit=9223372036854775807", nil)
	listRec := httptest.NewRecorder()
	r.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("entries status = %d, body = %s", listRec.Code, listRec.Body.String())
	}
	var resp CacheEntriesResponse
	if err := json.Unmarshal(listRec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal entries: %v", err)
	}
	if resp.Pagination.Page != maxCachePage || resp.Pagination.Limit != maxCachePageLimit {
		t.Errorf("pagination = %d/%d, want %d/%d", resp.Pagination.Page, resp.Pagination.Limit, maxCachePage, maxCachePageLimit)
	}
	if len(resp.Entries) != 0 {
		t.Errorf("entries on clamped far page = %d, want 0", len(resp.Entries))
	}

	// A staleMs that actually fits still invalidates as before.
	oldReq := &translator.OpenAIRequest{
		Model:    "gpt-4o",
		Messages: []translator.OpenAIMessage{{Role: "user", Content: "old"}},
	}
	if err := sc.Store(context.Background(), oldReq, []byte(`{"id":"chatcmpl-old"}`), "application/json"); err != nil {
		t.Fatalf("seed old entry: %v", err)
	}
	time.Sleep(5 * time.Millisecond)
	smallReq := httptest.NewRequest(http.MethodDelete, "/api/cache?staleMs=1", nil)
	smallRec := httptest.NewRecorder()
	r.ServeHTTP(smallRec, smallReq)
	if smallRec.Code != http.StatusOK {
		t.Fatalf("small staleMs status = %d, body = %s", smallRec.Code, smallRec.Body.String())
	}
	if got := sc.Len(); got != 0 {
		t.Errorf("entries after staleMs=1 = %d, want 0", got)
	}
}
