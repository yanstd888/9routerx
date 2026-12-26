// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package media

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	json "encoding/json/v2"
	"github.com/gorilla/websocket"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/handlers/chat"
	"github.com/yanstd888/9routerx/internal/providers"
)

// refillingReader serves n repeated bytes without allocating them, so a test
// can hand a lane far more than its cap and observe how much it really reads.
type refillingReader struct {
	remaining int
	read      int
}

func (r *refillingReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	n := min(len(p), r.remaining)
	for i := range p[:n] {
		p[i] = 'a'
	}
	r.remaining -= n
	r.read += n
	return n, nil
}

// cappedResponse is an upstream answer whose body is the given reader.
func cappedResponse(status int, body io.Reader) *http.Response {
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(body),
	}
}

// writeOversized streams more than n bytes from an httptest upstream.
func writeOversized(w http.ResponseWriter, n int) {
	chunk := make([]byte, 1<<20)
	for written := 0; written <= n; written += len(chunk) {
		if _, err := w.Write(chunk); err != nil {
			return
		}
	}
}

// F-0d70a4c1dd: the AI/ML Toolbox answer is decoded whole; a body past the cap
// must be refused after at most cap+1 bytes are read.
func TestSec2_AimlapiToolResponseIsCapped(t *testing.T) {
	rr := &refillingReader{remaining: 64 << 20} // far past the 32 MiB cap
	rt := &aimlapiFakeTransport{answer: func(r *http.Request) *http.Response {
		return cappedResponse(http.StatusOK, rr)
	}}
	h := newAimlapiToolsHandler(t, rt)
	if _, err := runAimlapiTool(t, h, "/v1/search", `{"query":"x"}`); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("err = %v, want a size-limit error", err)
	}
	if rr.read > (32<<20)+1 {
		t.Errorf("read %d bytes, want at most %d", rr.read, (32<<20)+1)
	}
}

// F-0d70a4c1dd: the antigravity lanes buffer generateContent whole; an answer
// past the cap is an error, not an allocation.
func TestSec2_AntigravityImageResponseIsCapped(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		writeOversized(w, 32<<20)
	}))
	defer upstream.Close()

	ag := providers.KnownProviders["antigravity"]
	origBase := ag.BaseURL
	ag.BaseURL = upstream.URL
	providers.KnownProviders["antigravity"] = ag
	t.Cleanup(func() {
		ag.BaseURL = origBase
		providers.KnownProviders["antigravity"] = ag
	})

	database, cleanup := setupMultimodalTestDB(t)
	defer cleanup()
	connData, _ := json.Marshal(map[string]any{"apiKey": "ag-token", "projectId": "proj"})
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		('conn-ag-cap', 'antigravity', 'oauth', 'Antigravity', 1, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, string(connData)); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	handler := newTestMediaHandler(db.NewRepo(database))

	body := `{"model":"antigravity/gemini-3.1-flash-image","prompt":"cat","n":1,"size":"auto"}`
	req := httptest.NewRequest("POST", "/v1/images/generations", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.HandleImages(rec, req)

	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "exceeds") {
		t.Fatalf("status %d body %q, want a 502 size-limit error", rec.Code, rec.Body.String())
	}
}

// F-0d70a4c1dd: a frame beyond the SSE frame cap is dropped whole, so a huge
// data: payload can neither grow the builder without bound nor become an image.
func TestSec2_CodexImageStreamDropsOversizedFrame(t *testing.T) {
	const frameCap = 8 << 20
	var stream strings.Builder
	stream.WriteString("event: response.output_item.done\n")
	stream.WriteString(`data: {"item":{"type":"image_generation_call","result":"small"}}` + "\n\n")

	// A valid JSON frame spread over many data: lines, larger than the cap.
	stream.WriteString("event: response.output_item.done\n")
	stream.WriteString(`data: {"item":{"type":"image_generation_call","result":"huge"},"pad":[`)
	line := `"` + strings.Repeat("a", 64<<10) + `",`
	for written := 0; written < frameCap+(1<<20); written += len(line) {
		stream.WriteString("\ndata: ")
		stream.WriteString(line)
	}
	stream.WriteString("\ndata: \"end\"]}\n\n")

	image, _, _ := parseCodexImageStream(strings.NewReader(stream.String()))
	if image != "small" {
		t.Fatalf("image = %q, want the small frame: the oversized frame must be dropped", image)
	}
}

// F-1576ed3cee: the Keenable answer is decoded whole; a body past the cap is
// refused after at most cap+1 bytes.
func TestSec2_KeenableResponseIsCapped(t *testing.T) {
	rr := &refillingReader{remaining: 64 << 20}
	rt := &aimlapiFakeTransport{answer: func(r *http.Request) *http.Response {
		return cappedResponse(http.StatusOK, rr)
	}}
	h := newKeenableHandler(t, rt, "")
	if _, err := runKeenable(t, h, "/v1/search", `{"query":"x"}`); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("err = %v, want a size-limit error", err)
	}
	if rr.read > (32<<20)+1 {
		t.Errorf("read %d bytes, want at most %d", rr.read, (32<<20)+1)
	}
}

// F-c667d3224e: the NVIDIA TTS audio body is read whole; a provider streaming
// past the cap must fail the request instead of being buffered.
func TestSec2_NvidiaTTSResponseIsCapped(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/wav")
		w.WriteHeader(http.StatusOK)
		writeOversized(w, 32<<20)
	}))
	defer upstream.Close()

	database, cleanup := setupMultimodalTestDB(t)
	defer cleanup()
	connData, _ := json.Marshal(map[string]any{"apiKey": "nv-key", "baseUrl": upstream.URL})
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		('conn-nv-cap', 'nvidia', 'apikey', 'Nvidia', 1, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, string(connData)); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	repo := db.NewRepo(database)
	handler := newTestMediaHandler(repo)
	conn, err := repo.GetProviderConnectionByID("conn-nv-cap")
	if err != nil || conn == nil {
		t.Fatalf("fetch conn: %v", err)
	}
	var cd chat.ConnectionData
	if err := json.Unmarshal([]byte(conn.Data), &cd); err != nil {
		t.Fatalf("parse conn data: %v", err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/audio/speech", strings.NewReader(`{}`))
	modelInfo := &chat.ModelInfo{Provider: "nvidia", Model: "fastpitch/alloy"}
	status, msg, done := handler.tryNvidiaTTSConn(rec, req, []byte(`{}`), modelInfo, "hi", "alloy", "json", conn, &cd)
	if !done || status != http.StatusBadGateway || !strings.Contains(msg, "exceeds") {
		t.Fatalf("status=%d msg=%q done=%v, want a 502 size-limit error", status, msg, done)
	}
}

// F-fba4d3fe23: the Xquik search answer is decoded whole before the tweet list
// is truncated, so the body itself must be capped.
func TestSec2_XquikResponseIsCapped(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		writeOversized(w, 16<<20)
	}))
	defer upstream.Close()

	database, cleanup := setupMultimodalTestDB(t)
	defer cleanup()
	connData, _ := json.Marshal(map[string]any{"apiKey": "xq-key", "baseUrl": upstream.URL})
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		('conn-xq-cap', 'xquik', 'apikey', 'Xquik', 1, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, string(connData)); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	handler := newTestMediaHandler(db.NewRepo(database))

	body := `{"query":"go"}`
	req := httptest.NewRequest("POST", "/v1/search", strings.NewReader(body))
	rec := httptest.NewRecorder()
	err := handler.handleXquikSearch(rec, req, []byte(body), &chat.ModelInfo{Provider: "xquik", Model: "xquik"})
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("err = %v, want a size-limit error", err)
	}
}

// F-64e654f1aa: the ElevenLabs Scribe answer is read whole; an oversized body
// must be refused rather than buffered.
func TestSec2_ElevenLabsSTTResponseIsCapped(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		writeOversized(w, 32<<20)
	}))
	defer upstream.Close()

	overrideElevenLabsProvider(t, providers.ProviderConfig{
		BaseURL:    "https://api.elevenlabs.io",
		AuthHeader: "xi-api-key",
		AuthScheme: "raw",
		STTURL:     upstream.URL + "/v1/speech-to-text",
	})
	handler := newElevenLabsSTTHandler(t)
	body, contentType := buildSTTMultipart(t, map[string]string{"model": "elevenlabs/scribe_v1"})
	req := httptest.NewRequest("POST", "/v1/audio/transcriptions", body)
	req.Header.Set("Content-Type", contentType)
	rec := httptest.NewRecorder()
	handler.HandleAudioTranscriptions(rec, req)

	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "exceeds") {
		t.Fatalf("status %d body %q, want a 502 size-limit error", rec.Code, rec.Body.String())
	}
}

// F-64e654f1aa: same for the music lane's audio answer.
func TestSec2_ElevenLabsMusicResponseIsCapped(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.WriteHeader(http.StatusOK)
		writeOversized(w, 50<<20)
	}))
	defer upstream.Close()

	overrideElevenLabsProvider(t, providers.ProviderConfig{BaseURL: upstream.URL, AuthHeader: "xi-api-key", AuthScheme: "raw"})
	database, cleanup := setupEmbeddingsTestDB(t)
	defer cleanup()
	connData, _ := json.Marshal(map[string]any{"apiKey": "sk-el"})
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		('conn-el-music-cap', 'elevenlabs', 'apikey', 'ElevenLabs', 1, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, string(connData)); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	handler := newTestMediaHandler(db.NewRepo(database))

	req := httptest.NewRequest("POST", "/v1/audio/music", strings.NewReader(`{"prompt":"jazz"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.HandleAudioMusic(rec, req)

	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "exceeds") {
		t.Fatalf("status %d body %q, want a 502 size-limit error", rec.Code, rec.Body.String())
	}
}

// drainLiveTurn reads the client's media chunks and flushing turn so the
// server script can answer once the client is parked in its read loop.
func drainLiveTurn(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var frame map[string]any
		if err := json.Unmarshal(data, &frame); err != nil {
			continue
		}
		if cc, ok := frame["clientContent"].(map[string]any); ok {
			if done, _ := cc["turnComplete"].(bool); done {
				return
			}
		}
	}
}

// F-e41b1f698d: a single server frame past the read limit is rejected by the
// socket, so it neither becomes a transcript nor grows without bound.
func TestSec2_GeminiLiveFrameIsCapped(t *testing.T) {
	srv := newLiveSTTServer(t, func(conn *websocket.Conn) {
		sendFrame(t, conn, map[string]any{"serverContent": map[string]any{"setupComplete": true}})
		drainLiveTurn(t, conn)
		// Valid JSON, but larger than the 1 MiB read limit.
		_ = conn.WriteJSON(map[string]any{"serverContent": map[string]any{
			"inputTranscription": map[string]any{"text": strings.Repeat("a", 2<<20)},
		}})
	})
	srv.upgrader.CheckOrigin = func(*http.Request) bool { return true }

	result, err := transcribeGeminiLive(context.Background(),
		"ws://"+strings.TrimPrefix(srv.URL, "http://")+"/v1beta/models",
		"live-model", "key-1", []byte{0x01, 0x02}, "audio/wav", nil)
	if err == nil {
		t.Fatalf("expected the oversized frame to be rejected, got a %d-byte transcript", len(result.text))
	}
}

// F-e41b1f698d: many in-limit frames must not accumulate the transcript
// without bound.
func TestSec2_GeminiLiveTranscriptIsCapped(t *testing.T) {
	srv := newLiveSTTServer(t, func(conn *websocket.Conn) {
		sendFrame(t, conn, map[string]any{"serverContent": map[string]any{"setupComplete": true}})
		drainLiveTurn(t, conn)
		delta := strings.Repeat("a", 600<<10)
		for i := 0; i < 2; i++ {
			sendFrame(t, conn, map[string]any{"serverContent": map[string]any{
				"inputTranscription": map[string]any{"text": delta},
			}})
		}
		sendFrame(t, conn, map[string]any{"serverContent": map[string]any{"turnComplete": true}})
	})
	srv.upgrader.CheckOrigin = func(*http.Request) bool { return true }

	result, err := transcribeGeminiLive(context.Background(),
		"ws://"+strings.TrimPrefix(srv.URL, "http://")+"/v1beta/models",
		"live-model", "key-1", []byte{0x01, 0x02}, "audio/wav", nil)
	if err == nil {
		t.Fatalf("expected the transcript cap to stop the run, got %d bytes", len(result.text))
	}
}

// F-fb78650b85: the MiniMax voice cache is keyed on a caller-chosen
// voice_type; it must stay bounded no matter how many distinct values arrive.
func TestSec2_MinimaxVoiceCacheIsBounded(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"base_resp":{"status_code":0},"system_voice":[]}`))
	}))
	defer upstream.Close()

	origURL := minimaxVoiceURL
	minimaxVoiceURL = upstream.URL
	t.Cleanup(func() { minimaxVoiceURL = origURL })
	voiceCacheMu.Lock()
	minimaxVoiceCache = map[string]voiceCacheEntry{}
	voiceCacheMu.Unlock()
	t.Cleanup(func() {
		voiceCacheMu.Lock()
		minimaxVoiceCache = map[string]voiceCacheEntry{}
		voiceCacheMu.Unlock()
	})

	database, cleanup := setupMultimodalTestDB(t)
	defer cleanup()
	connData, _ := json.Marshal(map[string]any{"apiKey": "mm-key"})
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		('conn-mm-cap', 'minimax', 'apikey', 'MiniMax', 1, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, string(connData)); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	handler := NewMediaHandler(db.NewRepo(database), nil, nil)
	handler.Client = upstream.Client()

	for i := 0; i < 100; i++ {
		if _, err := handler.fetchMinimaxVoices(context.Background(), "minimax", fmt.Sprintf("voice-%d", i)); err != nil {
			t.Fatalf("fetch %d: %v", i, err)
		}
	}

	voiceCacheMu.Lock()
	size := len(minimaxVoiceCache)
	voiceCacheMu.Unlock()
	if size > 64 {
		t.Errorf("cache holds %d entries, want at most the 64-entry cap", size)
	}
}
