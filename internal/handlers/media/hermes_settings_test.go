// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package media

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func decodeJSON(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("Unmarshal body %q: %v", rec.Body.String(), err)
	}
	return out
}

func postSettings(t *testing.T, h *HermesHandler, body any) *httptest.ResponseRecorder {
	t.Helper()
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/cli-tools/hermes-settings", strings.NewReader(string(payload)))
	rec := httptest.NewRecorder()
	h.HandlePost(rec, req)
	return rec
}

func TestHermesGet_InvalidProfileIs400(t *testing.T) {
	hermesTestHome(t)
	h := NewHermesHandler()

	req := httptest.NewRequest(http.MethodGet, "/api/cli-tools/hermes-settings?profile=..%2Fsecrets", nil)
	rec := httptest.NewRecorder()
	h.HandleGet(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body %q)", rec.Code, rec.Body.String())
	}
}

func TestHermesGet_MissingNamedProfileIs404(t *testing.T) {
	root := hermesTestHome(t)
	h := NewHermesHandler()

	req := httptest.NewRequest(http.MethodGet, "/api/cli-tools/hermes-settings?profile=ghost", nil)
	rec := httptest.NewRecorder()
	h.HandleGet(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %q)", rec.Code, rec.Body.String())
	}
	// The default profile must stay reachable even though the named one is not:
	// a missing profile is a dashboard-selection problem, not a missing install.
	if err := os.WriteFile(filepath.Join(root, "config.yaml"), []byte("telemetry: false\n"), 0o644); err != nil {
		t.Fatalf("seed default config: %v", err)
	}
	req2 := httptest.NewRequest(http.MethodGet, "/api/cli-tools/hermes-settings", nil)
	rec2 := httptest.NewRecorder()
	h.HandleGet(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("default profile status = %d, want 200 (body %q)", rec2.Code, rec2.Body.String())
	}
}

// GET is readable by a read-scoped token, so a literal api_key stored in the
// profile's config.yaml must not come back; an ${ENV} reference is not a
// credential and stays readable.
func TestHermesGet_RedactsLiteralAPIKey(t *testing.T) {
	root := hermesTestHome(t)
	writeProfile(t, root, "work", strings.Join([]string{
		"model:",
		`  default: "deepseek/chat"`,
		`  provider: "custom"`,
		`  base_url: "http://127.0.0.1:20128/v1"`,
		`  api_key: "sk-literal-provider-secret"`,
		"",
	}, "\n"))
	h := NewHermesHandler()

	req := httptest.NewRequest(http.MethodGet, "/api/cli-tools/hermes-settings?profile=work", nil)
	rec := httptest.NewRecorder()
	h.HandleGet(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "sk-literal-provider-secret") {
		t.Fatalf("GET returned the literal api_key: %s", rec.Body.String())
	}
	model, _ := decodeJSON(t, rec)["settings"].(map[string]any)["model"].(map[string]any)
	if masked, _ := model["api_key"].(string); masked == "" {
		t.Errorf("expected a redacted api_key marker, got %v", model)
	}
}

// A read-only directory makes the temp-file create fail; the existing config
// must survive untouched.
func TestWriteHermesConfig_ReadOnlyDirKeepsOldConfig(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions are not enforced on Windows")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("old: true\n"), 0o600); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	home := hermesHome{Name: "work", Dir: dir, ConfigPath: path}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("chmod dir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if probe, err := os.CreateTemp(dir, "probe-*"); err == nil {
		_ = probe.Close()
		_ = os.Remove(probe.Name())
		t.Skip("directory permissions are not enforced for this user")
	}

	if err := writeHermesConfig(home, "new: true\n"); err == nil {
		t.Fatal("writeHermesConfig into a read-only dir should fail")
	}
	if got := readFileString(t, path); got != "old: true\n" {
		t.Fatalf("config = %q, want the old content", got)
	}
}

// A partial temp-file write must not touch the target or leave a temp file.
func TestWriteHermesEnv_ShortWriteKeepsOldEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("OLD=1\n"), 0o600); err != nil {
		t.Fatalf("seed env: %v", err)
	}
	home := hermesHome{Name: "work", Dir: dir, EnvPath: path}
	orig := writeTempData
	writeTempData = func(f *os.File, data []byte) error {
		if _, err := f.Write(data[:len(data)/2]); err != nil {
			return err
		}
		return io.ErrShortWrite
	}
	t.Cleanup(func() { writeTempData = orig })

	if err := writeHermesEnv(home, "sk-new"); err == nil {
		t.Fatal("writeHermesEnv with a short write should fail")
	}
	if got := readFileString(t, path); got != "OLD=1\n" {
		t.Fatalf("env = %q, want the old content", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("leftover files after a failed write: %v", entries)
	}
}

func TestWriteHermesEnv_RejectsNewlines(t *testing.T) {
	dir := t.TempDir()
	home := hermesHome{Name: "default", Dir: dir, IsDefault: true, EnvPath: filepath.Join(dir, ".env")}
	if err := writeHermesEnv(home, "sk-original"); err != nil {
		t.Fatalf("seed env: %v", err)
	}
	want := "OPENAI_API_KEY=sk-original\n"
	if got := readFileString(t, home.EnvPath); got != want {
		t.Fatalf("seeded env = %q, want %q", got, want)
	}

	for _, apiKey := range []string{
		"sk-bad\nTELEGRAM_BOT_TOKEN=evil",
		"sk-bad\rTELEGRAM_BOT_TOKEN=evil",
		"\n",
	} {
		if err := writeHermesEnv(home, apiKey); err == nil {
			t.Fatalf("writeHermesEnv(%q) should have been rejected", apiKey)
		}
		if got := readFileString(t, home.EnvPath); got != want {
			t.Fatalf("env changed after rejected value %q: got %q, want %q", apiKey, got, want)
		}
	}
}

func TestHermesPost_RejectsNewlineAPIKeyBeforeWrites(t *testing.T) {
	root := hermesTestHome(t)
	workDir := writeProfile(t, root, "work", "model:\n  default: \"deepseek/chat\"\n  provider: \"custom\"\n  base_url: \"https://old.example.com/v1\"\n")
	freshDir := writeProfile(t, root, "fresh", "telemetry: false\n")
	workConfig := readFileString(t, filepath.Join(workDir, "config.yaml"))
	freshConfig := readFileString(t, filepath.Join(freshDir, "config.yaml"))

	h := NewHermesHandler()
	for name, body := range map[string]map[string]any{
		"single": {
			"profile": "work",
			"baseUrl": "http://127.0.0.1:20130",
			"apiKey":  "sk-bad\nTELEGRAM_BOT_TOKEN=evil",
			"model":   "deepseek/chat",
		},
		"applyToAll": {
			"applyToAll": true,
			"baseUrl":    "http://127.0.0.1:20130",
			"apiKey":     "sk-bad\rTELEGRAM_BOT_TOKEN=evil",
			"model":      "deepseek/chat",
		},
	} {
		rec := postSettings(t, h, body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400 (body %q)", name, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "apiKey must not contain newline characters") {
			t.Errorf("%s: body = %q, want validation reason", name, rec.Body.String())
		}
		if got := readFileString(t, filepath.Join(workDir, "config.yaml")); got != workConfig {
			t.Errorf("%s: work config changed: %q", name, got)
		}
		if got := readFileString(t, filepath.Join(freshDir, "config.yaml")); got != freshConfig {
			t.Errorf("%s: fresh config changed: %q", name, got)
		}
		for _, dir := range []string{workDir, freshDir} {
			if _, err := os.Stat(filepath.Join(dir, ".env")); !os.IsNotExist(err) {
				t.Errorf("%s: %s/.env was created (err=%v)", name, dir, err)
			}
		}
	}
}

func TestHermesPost_ApplyIsScopedToOneProfile(t *testing.T) {
	root := hermesTestHome(t)
	workDir := writeProfile(t, root, "work", "")
	h := NewHermesHandler()

	rec := postSettings(t, h, map[string]any{
		"profile": "work",
		"baseUrl": "http://127.0.0.1:20130",
		"apiKey":  "sk-test-key",
		"model":   "deepseek/deepseek-chat",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}

	work := readFileString(t, filepath.Join(workDir, "config.yaml"))
	if !strings.Contains(work, `default: "deepseek/deepseek-chat"`) {
		t.Errorf("work config missing model block:\n%s", work)
	}
	if !strings.Contains(work, `base_url: "http://127.0.0.1:20130/v1"`) {
		t.Errorf("base_url not normalized to /v1:\n%s", work)
	}
	if env := readFileString(t, filepath.Join(workDir, ".env")); !strings.Contains(env, "OPENAI_API_KEY=sk-test-key") {
		t.Errorf("work .env missing key: %q", env)
	}

	// The default home must be untouched — applying to one profile is not a
	// reason to configure every profile.
	if _, err := os.Stat(filepath.Join(root, "config.yaml")); !os.IsNotExist(err) {
		t.Fatalf("default profile was written by a scoped apply (err=%v)", err)
	}
}

func TestHermesPost_KeepsForeignConfigInSameFile(t *testing.T) {
	root := hermesTestHome(t)
	dir := writeProfile(t, root, "work", "telemetry: false\ndelegation:\n  model: \"openrouter/x\"\n  provider: \"openrouter\"\n")
	h := NewHermesHandler()

	// Only the default slot is requested: a scoped apply writes what it was
	// asked to write and leaves every other block in the file alone. Handing
	// a foreign model to the delegation slot is an explicit request, and the
	// written block is 9router's to own from then on.
	rec := postSettings(t, h, map[string]any{
		"profile":    "work",
		"baseUrl":    "http://127.0.0.1:20130/v1",
		"selections": []map[string]string{{"role": "default", "model": "deepseek/chat"}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}

	got := readFileString(t, filepath.Join(dir, "config.yaml"))
	if !strings.Contains(got, "telemetry: false") {
		t.Errorf("unrelated key lost:\n%s", got)
	}
	if !strings.Contains(got, `model: "openrouter/x"`) {
		t.Errorf("foreign delegation block rewritten:\n%s", got)
	}
}

func TestHermesDelete_KeepsBlocksOwnedByOtherProviders(t *testing.T) {
	root := hermesTestHome(t)
	dir := writeProfile(t, root, "work", strings.Join([]string{
		"telemetry: false",
		"model:",
		`  default: "deepseek/chat"`,
		`  provider: "openrouter"`,
		`  base_url: "https://openrouter.ai/api/v1"`,
		"delegation:",
		`  model: "deepseek/sub"`,
		`  provider: "custom"`,
		`  base_url: "http://127.0.0.1:20130/v1"`,
		"auxiliary:",
		"  compression:",
		`    provider: "custom"`,
		`    model: "deepseek/c"`,
		"  review:",
		`    provider: "openrouter"`,
		`    model: "openrouter/r"`,
		"",
	}, "\n"))
	h := NewHermesHandler()

	req := httptest.NewRequest(http.MethodDelete, "/api/cli-tools/hermes-settings", strings.NewReader(`{"profile":"work"}`))
	rec := httptest.NewRecorder()
	h.HandleDelete(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}

	body := decodeJSON(t, rec)
	removed, _ := body["removed"].(map[string]any)
	if removed["model"] != false {
		t.Errorf("foreign model block must not be removed, got %v", removed["model"])
	}
	if removed["delegation"] != true {
		t.Errorf("custom delegation must be removed, got %v", removed["delegation"])
	}
	aux, _ := removed["auxiliary"].([]any)
	if len(aux) != 1 || aux[0] != "compression" {
		t.Errorf("removed auxiliary = %v, want [compression]", aux)
	}

	got := readFileString(t, filepath.Join(dir, "config.yaml"))
	// The fixture's own quoting is reproduced exactly: the surviving file is
	// the input minus our blocks, not a re-serialized document.
	for _, want := range []string{"telemetry: false", `provider: "openrouter"`, `default: "deepseek/chat"`, "  review:"} {
		if !strings.Contains(got, want) {
			t.Errorf("user-owned content %q was destroyed:\n%s", want, got)
		}
	}
	for _, gone := range []string{`model: "deepseek/sub"`, `model: "deepseek/c"`} {
		if strings.Contains(got, gone) {
			t.Errorf("9router block %q survived the reset:\n%s", gone, got)
		}
	}
}

func TestHermesDelete_MissingConfigIsNotAnError(t *testing.T) {
	hermesTestHome(t)
	h := NewHermesHandler()

	req := httptest.NewRequest(http.MethodDelete, "/api/cli-tools/hermes-settings", nil)
	rec := httptest.NewRecorder()
	h.HandleDelete(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if msg := decodeJSON(t, rec)["message"]; msg != "No config file to reset" {
		t.Fatalf("message = %v", msg)
	}
}

func TestHermesPost_ApplyToAllReportsPerProfile(t *testing.T) {
	root := hermesTestHome(t)
	// routed: already on 9router, keeps its own model
	writeProfile(t, root, "routed", "model:\n  default: \"deepseek/keepme\"\n  provider: \"custom\"\n  base_url: \"https://old.example.com/v1\"\n")
	// foreign: someone else's provider, must be reported and left alone
	writeProfile(t, root, "foreign", "model:\n  default: \"openrouter/x\"\n  provider: \"openrouter\"\n  base_url: \"https://openrouter.ai/api/v1\"\n")
	// fresh: no model yet, gets the requested one
	writeProfile(t, root, "fresh", "")
	h := NewHermesHandler()

	rec := postSettings(t, h, map[string]any{
		"applyToAll": true,
		"baseUrl":    "http://127.0.0.1:20130",
		"apiKey":     "sk-test-key",
		"model":      "deepseek/chat",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	body := decodeJSON(t, rec)
	if body["bulk"] != true {
		t.Fatalf("bulk = %v, want true", body["bulk"])
	}
	// default, routed and fresh are updated; foreign is reported as skipped.
	if body["updated"] != float64(3) {
		t.Errorf("updated = %v, want 3", body["updated"])
	}
	if body["skipped"] != float64(1) {
		t.Errorf("skipped = %v, want 1", body["skipped"])
	}

	byProfile := map[string]map[string]any{}
	results, _ := body["results"].([]any)
	for _, raw := range results {
		entry, _ := raw.(map[string]any)
		name, _ := entry["profile"].(string)
		byProfile[name] = entry
	}
	if got := byProfile["routed"]["status"]; got != "updated" {
		t.Errorf("routed status = %v, want updated", got)
	}
	if got := byProfile["routed"]["model"]; got != "deepseek/keepme" {
		t.Errorf("routed model = %v, want its own deepseek/keepme", got)
	}
	if got := byProfile["foreign"]["status"]; got != "skipped" {
		t.Errorf("foreign status = %v, want skipped", got)
	}
	if reason, _ := byProfile["foreign"]["reason"].(string); !strings.Contains(reason, "openrouter") {
		t.Errorf("foreign reason = %q, want it to name the blocking provider", reason)
	}
	if got := byProfile["fresh"]["status"]; got != "updated" {
		t.Errorf("fresh status = %v, want updated", got)
	}

	routedYAML := readFileString(t, filepath.Join(root, "profiles", "routed", "config.yaml"))
	if !strings.Contains(routedYAML, `base_url: "http://127.0.0.1:20130/v1"`) {
		t.Errorf("routed endpoint not refreshed:\n%s", routedYAML)
	}
	foreignYAML := readFileString(t, filepath.Join(root, "profiles", "foreign", "config.yaml"))
	if strings.Contains(foreignYAML, "127.0.0.1") {
		t.Errorf("a foreign profile was rewritten:\n%s", foreignYAML)
	}
}

func TestHermesProfiles_EndpointListsEveryProfile(t *testing.T) {
	root := hermesTestHome(t)
	writeProfile(t, root, "work", "")
	h := NewHermesHandler()

	req := httptest.NewRequest(http.MethodGet, "/api/cli-tools/hermes-profiles", nil)
	rec := httptest.NewRecorder()
	h.HandleProfiles(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	profiles, _ := decodeJSON(t, rec)["profiles"].([]any)
	if len(profiles) != 2 {
		t.Fatalf("got %d profiles, want 2", len(profiles))
	}
	first, _ := profiles[0].(map[string]any)
	if first["name"] != "default" || first["isDefault"] != true {
		t.Errorf("default entry = %+v", first)
	}
}
