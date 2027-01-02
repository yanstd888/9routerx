// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/.
package media

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	json "encoding/json/v2"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/handlers/chat"
	"github.com/yanstd888/9routerx/internal/proxy/executor"
)

// musatCall captures what the handler passed to the executor.
type musatCall struct {
	cookie, prompt, kind, size, image string
	seconds                           float64
	n                                 int
}

// setupMusatMediaHandler seeds one musat-web connection and swaps the executor
// for a mock, so the handler runs with no browser and no network.
func setupMusatMediaHandler(t *testing.T) (*MediaHandler, *musatCall, *[]executor.MusatMediaResult, *error) {
	t.Helper()
	database, cleanup := setupEmbeddingsTestDB(t)
	t.Cleanup(cleanup)
	data, _ := json.Marshal(map[string]any{"apiKey": "hatch_sess=test-cookie"})
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		('conn-musat', 'musat-web', 'cookie', 'Muse Test', 1, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, string(data)); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	handler := newTestMediaHandler(db.NewRepo(database))

	call := &musatCall{}
	results := &[]executor.MusatMediaResult{}
	mockErr := new(error)
	original := musatGenerateMedia
	t.Cleanup(func() { musatGenerateMedia = original })
	musatGenerateMedia = func(_ context.Context, _ *http.Client, cookieRaw, prompt, kind, size string, seconds float64, image string, n int) ([]executor.MusatMediaResult, error) {
		*call = musatCall{cookie: cookieRaw, prompt: prompt, kind: kind, size: size, seconds: seconds, image: image, n: n}
		if *mockErr != nil {
			return nil, *mockErr
		}
		return *results, nil
	}
	return handler, call, results, mockErr
}

// TestHandleImages_MusatWeb_Delegates pins the image lane: model resolver
// branch, n/size mapping, and the b64_json response shape.
func TestHandleImages_MusatWeb_Delegates(t *testing.T) {
	handler, call, results, _ := setupMusatMediaHandler(t)
	*results = []executor.MusatMediaResult{
		{B64: "QUJD", Mime: "image/png"},
		{B64: "REVG", Mime: "image/png"},
	}
	body := `{"model":"musat-web/muse-image","prompt":"a cat","n":2,"size":"1024x1024"}`
	req := httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.HandleImages(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if call.kind != "image" || call.prompt != "a cat" || call.size != "1024x1024" || call.n != 2 {
		t.Errorf("executor call = %+v, want image a cat 1024x1024 n=2", call)
	}
	if call.cookie != "hatch_sess=test-cookie" {
		t.Errorf("cookie = %q", call.cookie)
	}
	var resp struct {
		Data []struct {
			B64JSON  string `json:"b64_json"`
			MimeType string `json:"mime_type"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("parse response: %v", err)
	}
	if len(resp.Data) != 2 || resp.Data[0].B64JSON != "QUJD" || resp.Data[0].MimeType != "image/png" {
		t.Errorf("data = %+v", resp.Data)
	}
}

// TestHandleVideoGenerations_MusatWeb pins the video lane: size/seconds/image
// mapping and the shared media attachment response.
func TestHandleVideoGenerations_MusatWeb(t *testing.T) {
	handler, call, results, _ := setupMusatMediaHandler(t)
	*results = []executor.MusatMediaResult{{B64: "VklE", Mime: "video/mp4"}}
	body := `{"model":"musat-web/muse-video","prompt":"animate","size":"16:9","seconds":5,"image":"aGVsbG8="}`
	req := httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.HandleVideoGenerations(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if call.kind != "video" || call.prompt != "animate" || call.size != "16:9" || call.seconds != 5 || call.image != "aGVsbG8=" || call.n != 1 {
		t.Errorf("executor call = %+v", call)
	}
	var resp struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("parse response: %v", err)
	}
	if len(resp.Data) != 1 || resp.Data[0]["b64_json"] != "VklE" {
		t.Errorf("data = %+v", resp.Data)
	}
}

// TestMusatMediaErrorMapping pins the status/code table the sibling handlers
// use: quota 429, auth 401, timeout 504, upstream 502, policy 403.
func TestMusatMediaErrorMapping(t *testing.T) {
	handler, _, _, mockErr := setupMusatMediaHandler(t)
	tests := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"quota", &executor.MusatMediaError{Kind: executor.MusatMediaQuota, Message: "out of quota"}, http.StatusTooManyRequests, "muse_web_quota"},
		{"auth", &executor.MusatMediaError{Kind: executor.MusatMediaAuth, Message: "bad cookie"}, http.StatusUnauthorized, "muse_web_auth"},
		{"timeout", &executor.MusatMediaError{Kind: executor.MusatMediaTimeout, Message: "timed out"}, http.StatusGatewayTimeout, "muse_web_timeout"},
		{"upstream", &executor.MusatMediaError{Kind: executor.MusatMediaUpstream, Message: "boom"}, http.StatusBadGateway, "muse_web_upstream"},
		{"policy", &executor.MusatMediaError{Kind: executor.MusatMediaPolicy, Message: "disabled"}, http.StatusForbidden, "muse_web_disabled"},
		{"plain", errors.New("plain failure"), http.StatusBadGateway, "plain failure"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			*mockErr = tc.err
			body := `{"model":"musat-web/muse-image","prompt":"x","n":1}`
			req := httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			handler.HandleImages(rec, req)
			if rec.Code != tc.status {
				t.Errorf("status = %d, want %d: %s", rec.Code, tc.status, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.code) {
				t.Errorf("body %q missing %q", rec.Body.String(), tc.code)
			}
		})
	}
}

// TestMusatWeb_InvalidBody_400 pins triage 177: a malformed body or a missing
// prompt is a client error answered here, not a 502 from the dispatch fallback.
func TestMusatWeb_InvalidBody_400(t *testing.T) {
	handler, _, _, _ := setupMusatMediaHandler(t)
	tests := []struct {
		name string
		call func(w http.ResponseWriter, r *http.Request, body []byte, modelInfo *chat.ModelInfo) error
		body string
		want string
	}{
		{"image malformed", handler.handleMusatWebImage, `{"prompt":`, "invalid JSON body"},
		{"video malformed", handler.handleMusatWebVideo, `{"prompt":`, "invalid JSON body"},
		{"image missing prompt", handler.handleMusatWebImage, `{"model":"musat-web/muse-image"}`, "missing required field: prompt"},
		{"video missing prompt", handler.handleMusatWebVideo, `{"model":"musat-web/muse-video"}`, "missing required field: prompt"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			if err := tc.call(rec, req, []byte(tc.body), nil); err != nil {
				t.Fatalf("handler returned error instead of a 400: %v", err)
			}
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.want) {
				t.Errorf("body %q missing %q", rec.Body.String(), tc.want)
			}
		})
	}
}
