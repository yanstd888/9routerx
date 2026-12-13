// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package batches

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"

	"9routerx/proxy/internal/middleware"
	"9routerx/proxy/internal/models"
)

// withAPIKey attaches an authenticated key the way RequireApiKey does, so the
// handlers can scope stored files and batches to their owner.
func withAPIKey(r *http.Request, id string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), middleware.ApiKeyContextKey,
		&models.APIKey{ID: id, Key: "sk-" + id, IsActive: 1}))
}

// TestFilesAreScopedToTheUploadingKey is red before the owner column exists:
// one valid key can list, read and delete a file another key uploaded.
func TestFilesAreScopedToTheUploadingKey(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	router := setupTestRouter(repo)

	req, err := createMultipartRequest("/v1/files", map[string]string{"purpose": "batch"}, "private.txt", []byte("key-a secret"))
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, withAPIKey(req, "key-a"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("key-a upload: expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var upload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &upload); err != nil {
		t.Fatalf("decode upload: %v", err)
	}
	fileID := upload["id"].(string)

	// key-b must not see it in a listing.
	req = withAPIKey(httptest.NewRequest(http.MethodGet, "/v1/files", nil), "key-b")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("key-b list: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var list map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if data, _ := list["data"].([]any); len(data) != 0 {
		t.Fatalf("key-b listed %d file(s) uploaded by key-a", len(data))
	}

	// Nor read the metadata, the content, or delete it.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/v1/files/" + fileID},
		{http.MethodGet, "/v1/files/" + fileID + "/content"},
		{http.MethodDelete, "/v1/files/" + fileID},
	} {
		req = withAPIKey(httptest.NewRequest(tc.method, tc.path, nil), "key-b")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("key-b %s %s: expected 404, got %d: %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// key-a still owns it.
	req = withAPIKey(httptest.NewRequest(http.MethodGet, "/v1/files/"+fileID+"/content", nil), "key-a")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "key-a secret" {
		t.Fatalf("key-a content: expected 200 with its bytes, got %d: %q", rec.Code, rec.Body.String())
	}
}

// TestBatchesAreScopedToTheCreatingKey is red before the owner column exists:
// one valid key can list, read and cancel another key's batch.
func TestBatchesAreScopedToTheCreatingKey(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	router := setupTestRouter(repo)

	batchBody := []byte(`{"input_file_id":"file-x","endpoint":"/v1/chat/completions","completion_window":"24h"}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/batches", bytes.NewReader(batchBody))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, withAPIKey(req, "key-a"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("key-a create batch: expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var created map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode batch: %v", err)
	}
	batchID := created["id"].(string)

	// key-b must not see it in a listing.
	req = withAPIKey(httptest.NewRequest(http.MethodGet, "/v1/batches", nil), "key-b")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	var list map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if data, _ := list["data"].([]any); len(data) != 0 {
		t.Fatalf("key-b listed %d batch(es) created by key-a", len(data))
	}

	// Nor read it, nor cancel it.
	req = withAPIKey(httptest.NewRequest(http.MethodGet, "/v1/batches/"+batchID, nil), "key-b")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("key-b get batch: expected 404, got %d: %s", rec.Code, rec.Body.String())
	}

	req = withAPIKey(httptest.NewRequest(http.MethodPost, "/v1/batches/"+batchID+"/cancel", nil), "key-b")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("key-b cancel batch: expected 404, got %d: %s", rec.Code, rec.Body.String())
	}

	// key-a can still read and cancel its own batch.
	req = withAPIKey(httptest.NewRequest(http.MethodGet, "/v1/batches/"+batchID, nil), "key-a")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("key-a get batch: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	req = withAPIKey(httptest.NewRequest(http.MethodPost, "/v1/batches/"+batchID+"/cancel", nil), "key-a")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("key-a cancel batch: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
}
