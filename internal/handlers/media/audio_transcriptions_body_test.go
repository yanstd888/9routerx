package media

import (
	"bytes"
	json "encoding/json/v2"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yanstd888/9routerx/internal/db"
)

func TestHandleAudioTranscriptions_ForwardsMultipartBodyWithRewrittenModel(t *testing.T) {
	const audio = "fake-mp3-bytes\x00\x01"
	var upstreamModel, upstreamFile string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("parse upstream multipart: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		upstreamModel = r.FormValue("model")
		f, _, err := r.FormFile("file")
		if err != nil {
			t.Errorf("upstream missing file: %v", err)
		} else {
			b, err := io.ReadAll(f)
			if err != nil {
				t.Errorf("read upstream file: %v", err)
			}
			upstreamFile = string(b)
			_ = f.Close()
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"ok"}`))
	}))
	defer upstream.Close()

	database, cleanup := setupMultimodalTestDB(t)
	defer cleanup()
	seedOpenAIConn(t, database, upstream.URL)

	handler := newTestMediaHandler(db.NewRepo(database))
	entrypoints := []struct {
		name   string
		handle func(http.ResponseWriter, *http.Request)
	}{
		{"chat handler", handler.ChatH.HandleAudioTranscriptions},
		{"media route", handler.HandleAudioTranscriptions},
	}

	for _, ep := range entrypoints {
		t.Run(ep.name, func(t *testing.T) {
			upstreamModel, upstreamFile = "", ""
			var body bytes.Buffer
			mw := multipart.NewWriter(&body)
			if err := mw.WriteField("model", "openai/whisper-1"); err != nil {
				t.Fatalf("write model field: %v", err)
			}
			part, err := mw.CreateFormFile("file", "clip.mp3")
			if err != nil {
				t.Fatalf("create file field: %v", err)
			}
			if _, err := part.Write([]byte(audio)); err != nil {
				t.Fatalf("write file: %v", err)
			}
			if err := mw.Close(); err != nil {
				t.Fatalf("close multipart writer: %v", err)
			}

			req := httptest.NewRequest("POST", "/v1/audio/transcriptions", &body)
			req.Header.Set("Content-Type", mw.FormDataContentType())
			rec := httptest.NewRecorder()
			ep.handle(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
			}
			var resp map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("parse response: %v", err)
			}
			if resp["text"] != "ok" {
				t.Errorf("expected text 'ok', got %v", resp["text"])
			}
			if upstreamModel != "whisper-1" {
				t.Errorf("expected upstream model 'whisper-1', got %q", upstreamModel)
			}
			if upstreamFile != audio {
				t.Errorf("expected upstream file %q, got %q", audio, upstreamFile)
			}
		})
	}
}
