// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package media

import (
	"database/sql"
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"9routerx/proxy/internal/db"
	"9routerx/proxy/internal/models"
)

// restrictKeyTo seeds the per-key model allowlist the way the dashboard does.
// The media fixtures build only the upstream core tables, so the Go-only
// allowlist table is created here.
func restrictKeyTo(t *testing.T, database *sql.DB, repo *db.Repo, keyID string, allowed ...string) {
	t.Helper()
	if _, err := database.Exec(`CREATE TABLE IF NOT EXISTS api_key_model_access (
		api_key_id TEXT NOT NULL, model TEXT NOT NULL, created_at TEXT NOT NULL,
		PRIMARY KEY (api_key_id, model))`); err != nil {
		t.Fatalf("create allowlist table: %v", err)
	}
	if err := repo.SetAllowedModels(keyID, allowed); err != nil {
		t.Fatalf("set allowlist: %v", err)
	}
}

func seedHaiperConn(t *testing.T, database *sql.DB, baseURL string) {
	t.Helper()
	data, _ := json.Marshal(map[string]any{"apiKey": "haiper-key", "baseUrl": baseURL})
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		('conn-haiper', 'haiper', 'apikey', 'Haiper Test', 1, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, string(data)); err != nil {
		t.Fatalf("seed haiper connection: %v", err)
	}
}

func seedElevenLabsConn(t *testing.T, database *sql.DB, baseURL string) {
	t.Helper()
	data, _ := json.Marshal(map[string]any{"apiKey": "xi-test", "baseUrl": baseURL})
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		('conn-elevenlabs', 'elevenlabs', 'apikey', 'ElevenLabs Test', 1, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, string(data)); err != nil {
		t.Fatalf("seed elevenlabs connection: %v", err)
	}
}

func restrictedKey(id string) *models.APIKey {
	return &models.APIKey{ID: id, Key: "sk-" + id, IsActive: 1}
}

// TestMiMoSpeechEnforcesModelAccess is red before the gate exists: the MiMo
// branch returns before the media funnel, so a key whose allowlist excludes the
// model still synthesizes speech.
func TestMiMoSpeechEnforcesModelAccess(t *testing.T) {
	var hits int32
	upstream := newCountingUpstream(t, &hits)
	defer upstream.Close()

	database, cleanup := setupMultimodalTestDB(t)
	defer cleanup()
	seedMiMoConn(t, database, upstream.URL+"/v1/chat/completions")
	repo := db.NewRepo(database)
	restrictKeyTo(t, database, repo, "key-restricted", "openai/some-other-model")
	handler := newTestMediaHandler(repo)

	body := `{"model":"mimo/mimo-v2.5-tts/冰糖","input":"hello"}`
	req := requestWithAPIKey(httptest.NewRequest(http.MethodPost, "/v1/audio/speech", strings.NewReader(body)), restrictedKey("key-restricted"))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.HandleAudioSpeech(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("MiMo speech from a key that may not call the model: expected 403, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := atomic.LoadInt32(&hits); got != 0 {
		t.Errorf("denied MiMo speech reached upstream %d time(s)", got)
	}
}

// TestHaiperVideoFastPathEnforcesModelAccess is red before the gate exists: the
// haiper branch of HandleVideoGenerations bypasses the funnel that applies the
// per-key model allowlist.
func TestHaiperVideoFastPathEnforcesModelAccess(t *testing.T) {
	var hits int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer upstream.Close()
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "true")

	database, cleanup := setupMultimodalTestDB(t)
	defer cleanup()
	seedHaiperConn(t, database, upstream.URL+"/v1")
	repo := db.NewRepo(database)
	restrictKeyTo(t, database, repo, "key-restricted", "openai/some-other-model")
	handler := newTestMediaHandler(repo)

	body := `{"model":"haiper/gen2","prompt":"a cat"}`
	req := requestWithAPIKey(httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(body)), restrictedKey("key-restricted"))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.HandleVideoGenerations(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("haiper video from a key that may not call the model: expected 403, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := atomic.LoadInt32(&hits); got != 0 {
		t.Errorf("denied haiper request reached upstream %d time(s)", got)
	}
}

// TestHaiperVideoFastPathEnforcesMediaCaps is red before the guard exists: the
// haiper branch bypasses guardMediaInput, so an oversized media body reaches
// the provider lane.
func TestHaiperVideoFastPathEnforcesMediaCaps(t *testing.T) {
	var hits int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer upstream.Close()
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "true")
	lowerMediaCaps(t, 1, 1<<20)

	database, cleanup := setupMultimodalTestDB(t)
	defer cleanup()
	seedHaiperConn(t, database, upstream.URL+"/v1")
	handler := newTestMediaHandler(db.NewRepo(database))

	body := `{"model":"haiper/gen2","prompt":"a cat","image_url":["data:image/png;base64,AAAA","data:image/png;base64,BBBB"]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.HandleVideoGenerations(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("two media items with a cap of one: expected 413, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := atomic.LoadInt32(&hits); got != 0 {
		t.Errorf("oversized haiper request reached upstream %d time(s)", got)
	}
}

// TestAudioMusicEnforcesModelAccess is red before the gate exists: the body's
// model prefix picks the provider and spends that provider's credential
// without consulting the calling key's allowlist.
func TestAudioMusicEnforcesModelAccess(t *testing.T) {
	var hits int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "audio/mpeg")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ID3music"))
	}))
	defer upstream.Close()

	database, cleanup := setupMultimodalTestDB(t)
	defer cleanup()
	seedElevenLabsConn(t, database, upstream.URL)
	repo := db.NewRepo(database)
	restrictKeyTo(t, database, repo, "key-restricted", "openai/some-other-model")
	handler := newTestMediaHandler(repo)

	body := `{"prompt":"calm piano","model":"elevenlabs/music-v1"}`
	req := requestWithAPIKey(httptest.NewRequest(http.MethodPost, "/v1/audio/music", strings.NewReader(body)), restrictedKey("key-restricted"))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.HandleAudioMusic(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("music generation from a key that may not call the model: expected 403, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := atomic.LoadInt32(&hits); got != 0 {
		t.Errorf("denied music request reached upstream %d time(s)", got)
	}
}

// TestAudioSoundGenerationEnforcesModelAccess is the sound-generation twin of
// the music case: provider comes from the body model, and nothing gates it.
func TestAudioSoundGenerationEnforcesModelAccess(t *testing.T) {
	var hits int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "audio/mpeg")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ID3sound"))
	}))
	defer upstream.Close()

	database, cleanup := setupMultimodalTestDB(t)
	defer cleanup()
	seedElevenLabsConn(t, database, upstream.URL)
	repo := db.NewRepo(database)
	restrictKeyTo(t, database, repo, "key-restricted", "openai/some-other-model")
	handler := newTestMediaHandler(repo)

	body := `{"text":"door slam","model":"elevenlabs/sound-generation"}`
	req := requestWithAPIKey(httptest.NewRequest(http.MethodPost, "/v1/audio/sound-generation", strings.NewReader(body)), restrictedKey("key-restricted"))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.HandleAudioSoundGeneration(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("sound generation from a key that may not call the model: expected 403, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := atomic.LoadInt32(&hits); got != 0 {
		t.Errorf("denied sound request reached upstream %d time(s)", got)
	}
}

// TestMiMoSpeechUsesConnectionProxyClient is red before the lane uses the
// connection's client: with a proxy pool assigned that cannot serve traffic,
// the request still leaves directly from the host instead of failing.
func TestMiMoSpeechUsesConnectionProxyClient(t *testing.T) {
	var hits int32
	upstream := newCountingUpstream(t, &hits)
	defer upstream.Close()

	database, cleanup := setupMultimodalTestDB(t)
	defer cleanup()
	// A pool id that does not exist: the resolver must refuse rather than
	// silently go direct, which is the whole point of the assignment.
	data, _ := json.Marshal(map[string]any{
		"apiKey":      "sk-mimo",
		"baseUrl":     upstream.URL + "/v1/chat/completions",
		"proxyPoolId": "pool-missing",
	})
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		('conn-mimo', 'xiaomi-mimo', 'apikey', 'MiMo Test', 1, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, string(data)); err != nil {
		t.Fatalf("seed mimo connection: %v", err)
	}
	handler := newTestMediaHandler(db.NewRepo(database))

	body := `{"model":"mimo/mimo-v2.5-tts/冰糖","input":"hello"}`
	req := httptest.NewRequest(http.MethodPost, "/v1/audio/speech", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.HandleAudioSpeech(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("MiMo speech with an unusable assigned proxy pool: expected 502, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := atomic.LoadInt32(&hits); got != 0 {
		t.Errorf("request with an unusable assigned proxy pool reached upstream %d time(s); it must not go direct", got)
	}
}
