package media

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// GS-04: models.json is written 0600 and an existing loose file is tightened.
func TestWritePiConfigTightensPermissions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := writePiConfig(path, map[string]any{"providers": map[string]any{}}); err != nil {
		t.Fatalf("writePiConfig: %v", err)
	}
	if runtime.GOOS == "windows" {
		return // chmod cannot express 0600 on Windows
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("models.json mode = %o, want 600", perm)
	}
}

// The write replaces the file whole and leaves no temp file behind.
func TestWritePiConfigReplacesAtomically(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	if err := os.WriteFile(path, []byte(`{"old":true}`), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := writePiConfig(path, map[string]any{"providers": map[string]any{}}); err != nil {
		t.Fatalf("writePiConfig: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if strings.Contains(string(got), "old") || !strings.Contains(string(got), "providers") {
		t.Fatalf("models.json not replaced: %s", got)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(dir, ".models-*")); len(leftovers) != 0 {
		t.Fatalf("temp files left behind: %v", leftovers)
	}
}

// A models.json symlink is a pointer to a managed config: the write must update
// the referent and keep the link, not replace it with a regular file.
func TestWritePiConfigKeepsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "managed.json")
	link := filepath.Join(dir, "models.json")
	if err := os.WriteFile(target, []byte(`{"old":true}`), 0o600); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if err := writePiConfig(link, map[string]any{"providers": map[string]any{}}); err != nil {
		t.Fatalf("writePiConfig: %v", err)
	}
	fi, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("lstat: %v", err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("models.json symlink was replaced by a regular file")
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read target: %v", err)
	}
	if strings.Contains(string(got), "old") || !strings.Contains(string(got), "providers") {
		t.Fatalf("referent not updated: %s", got)
	}
}

// A failure after the temp file is written (rename over a non-empty directory)
// leaves the previous target untouched and cleans the temp file up.
func TestWritePiConfigFailureKeepsTarget(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	oldPath := filepath.Join(path, "keep", "old.json")
	if err := os.MkdirAll(filepath.Dir(oldPath), 0o755); err != nil {
		t.Fatalf("seed dir: %v", err)
	}
	if err := os.WriteFile(oldPath, []byte("old"), 0o600); err != nil {
		t.Fatalf("seed file: %v", err)
	}
	if err := writePiConfig(path, map[string]any{"providers": map[string]any{}}); err == nil {
		t.Fatal("expected the rename over a directory to fail")
	}
	if got, err := os.ReadFile(oldPath); err != nil || string(got) != "old" {
		t.Fatalf("previous target changed: %q, %v", got, err)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(dir, ".models-*")); len(leftovers) != 0 {
		t.Fatalf("temp files left behind: %v", leftovers)
	}
}

// GS-05: config.yaml is written 0600 and the default profile dir is 0700.
func TestWriteHermesConfigPermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "profile")
	home := hermesHome{Dir: dir, ConfigPath: filepath.Join(dir, "config.yaml"), EnvPath: filepath.Join(dir, ".env"), IsDefault: true}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("seed dir: %v", err)
	}
	if err := os.WriteFile(home.ConfigPath, []byte("model: x\n"), 0o644); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	if err := writeHermesConfig(home, "model: y\n"); err != nil {
		t.Fatalf("writeHermesConfig: %v", err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	cfi, err := os.Stat(home.ConfigPath)
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}
	if perm := cfi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("config.yaml mode = %o, want 600", perm)
	}
	dfi, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if perm := dfi.Mode().Perm(); perm != 0o700 {
		t.Fatalf("profile dir mode = %o, want 700", perm)
	}
}
