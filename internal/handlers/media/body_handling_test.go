// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package media

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/middleware"
)

// roundTripFunc adapts a function to http.RoundTripper for transport-level fakes.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jsonResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

// TestDoDirectOrClientRetryReplaysRequestBody pins that the direct retry sends
// the same payload again: Do consumes and closes the first body, so the retry
// must replay from a buffer instead of the spent reader.
func TestDoDirectOrClientRetryReplaysRequestBody(t *testing.T) {
	var retried string
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		_, _ = io.ReadAll(r.Body)
		_ = r.Body.Close()
		return nil, errors.New("connection reset")
	})}
	previous := directHTTPClient
	directHTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		retried = string(body)
		return jsonResponse(http.StatusOK, `{}`), nil
	})}
	t.Cleanup(func() { directHTTPClient = previous })

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://tts.test/synthesize", strings.NewReader("speak this"))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	resp, err := doDirectOrClient(t.Context(), client, req)
	if err != nil {
		t.Fatalf("doDirectOrClient: %v", err)
	}
	_ = resp.Body.Close()
	if retried != "speak this" {
		t.Fatalf("direct retry body = %q, want %q", retried, "speak this")
	}
}

// TestHandleCodexSTTKeepsRequestAliveWhileReadingBody pins that the timeout
// cancel runs after the caller consumed the body: a response whose body
// arrives after the headers must still be readable.
func TestHandleCodexSTTKeepsRequestAliveWhileReadingBody(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(150 * time.Millisecond):
			_, _ = w.Write([]byte(`{"text":"late but alive"}`))
		}
	}))
	defer upstream.Close()

	h := newCodexSTTHandler(t)
	withCodexSTTUpstream(t, upstream.URL)

	rec := buildCodexSTTRequest(t, h, nil, []byte{1})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "late but alive") {
		t.Fatalf("expected the flushed body to be read, got %d: %s", rec.Code, rec.Body.String())
	}
}

// TestParseCodexImageStreamReportsScannerError pins that a broken stream is an
// error, not an empty successful result that reads as "no image returned".
func TestParseCodexImageStreamReportsScannerError(t *testing.T) {
	sentinel := errors.New("upstream reset")
	_, _, err := parseCodexImageStream(iotest.ErrReader(sentinel))
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected scanner error %v, got %v", sentinel, err)
	}
}

// TestParseCodexImageStreamAcceptsLinesUpToFrameCeiling pins that the scanner's
// per-line cap matches the frame ceiling: a single data line between the old
// 4MB cap and the 8MB builder limit must parse instead of being dropped.
func TestParseCodexImageStreamAcceptsLinesUpToFrameCeiling(t *testing.T) {
	const resultLen = 5 << 20
	stream := "event: response.output_item.done\ndata: {\"item\":{\"type\":\"image_generation_call\",\"result\":\"" +
		strings.Repeat("A", resultLen) + "\"}}\n\n"
	image, _, err := parseCodexImageStream(strings.NewReader(stream))
	if err != nil {
		t.Fatalf("parseCodexImageStream: %v", err)
	}
	if len(image) != resultLen {
		t.Fatalf("image length = %d, want %d", len(image), resultLen)
	}
}

// TestHandleElevenLabsSTTFailureIsNotReportedAsSuccess pins that a locally
// refused attempt keeps the previous failure: with lastErr nil the pinned path
// returned nil and the client saw a 200 with no transcript.
func TestHandleElevenLabsSTTFailureIsNotReportedAsSuccess(t *testing.T) {
	database, cleanup := setupMultimodalTestDB(t)
	t.Cleanup(cleanup)
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		('conn-el-nokey', 'elevenlabs', 'apikey', 'ElevenLabs No Key', 1, 1, '{}', '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	handler := newTestMediaHandler(db.NewRepo(database))

	recorder := &handlerutil.ProbeConnectionRecorder{}
	recorder.Set("conn-earlier")
	recorder.KeepPreviousFailure()

	body, contentType := buildSTTMultipart(t, map[string]string{"model": "elevenlabs/scribe_v1"})
	req := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", body)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("x-connection-id", "conn-el-nokey")
	req = req.WithContext(handlerutil.WithProbeConnectionRecorder(req.Context(), recorder))
	rec := httptest.NewRecorder()

	handler.HandleAudioTranscriptions(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 for a failed pinned attempt, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "no API key") {
		t.Fatalf("expected the failure reason in the body, got %s", rec.Body.String())
	}
}

// TestHandleAudioMusicMapsOversizedBodyTo413 pins the 413 mapping of the music
// endpoint: the read error used to become a generic 400.
func TestHandleAudioMusicMapsOversizedBodyTo413(t *testing.T) {
	h := &MediaHandler{}
	limited := middleware.MaxBodyByPath(1024, nil)
	req := httptest.NewRequest(http.MethodPost, "/v1/music/generations", strings.NewReader(strings.Repeat("x", 2048)))
	rec := httptest.NewRecorder()

	limited(http.HandlerFunc(h.HandleAudioMusic)).ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413, got %d: %s", rec.Code, rec.Body.String())
	}
}

// TestDeployHandlersCapBody pins that the deploy endpoints cap the body
// themselves, even when called without the route middleware.
func TestDeployHandlersCapBody(t *testing.T) {
	h := &MediaHandler{}
	tests := []struct {
		name    string
		handler http.HandlerFunc
		path    string
	}{
		{"vercel", h.HandleVercelDeploy, "/api/proxy-pools/vercel-deploy"},
		{"deno", h.HandleDenoDeploy, "/api/proxy-pools/deno-deploy"},
		{"cloudflare", h.HandleCloudflareDeploy, "/api/proxy-pools/cloudflare-deploy"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tt.path, strings.NewReader(strings.Repeat("x", 2048)))
			req = req.WithContext(middleware.WithBodyLimit(req.Context(), 1024))
			rec := httptest.NewRecorder()
			tt.handler(rec, req)
			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("expected 413, got %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
}
