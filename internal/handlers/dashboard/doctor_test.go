// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"9routerx/proxy/internal/db"
)

// The backup directory can be writable by a local user with fewer privileges
// than the gateway. The probe must create its own unique file instead of
// opening a fixed name that a planted symlink can point at the database.
func TestDoctorProbeDoesNotFollowSymlink(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim.txt")
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
		t.Fatalf("seed victim: %v", err)
	}
	plant := filepath.Join(dir, ".doctor-probe")
	if err := os.Symlink(victim, plant); err != nil {
		// Windows without developer mode cannot create symlinks; a hard link
		// exercises the same "fixed name opens someone else's file" defect.
		if err := os.Link(victim, plant); err != nil {
			t.Skipf("links unsupported here: %v", err)
		}
	}
	if err := repo.SetAutoBackupConfig(context.Background(), db.AutoBackupConfig{Destination: dir}); err != nil {
		t.Fatalf("set backup destination: %v", err)
	}

	rec := httptest.NewRecorder()
	NewDashboardHandler(repo).HandleGetDoctor(rec, httptest.NewRequest(http.MethodGet, "/api/doctor", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got, err := os.ReadFile(victim)
	if err != nil {
		t.Fatalf("read victim: %v", err)
	}
	if string(got) != "keep" {
		t.Fatalf("probe followed the symlink and overwrote %s: %q", victim, got)
	}
}
