// 9routerx — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"path/filepath"
	"testing"
)

// TestResolveBackupFile_ContainsTraversal pins the F-1 fix: a restore/delete
// "file" parameter cannot escape the backup directory via a `..` segment, and an
// absolute path is accepted only when it lives inside the backup directory.
//
// Platform note: `/etc/passwd` is NOT a reliable "outside" example on Windows
// (filepath.Clean("/etc/passwd") joins onto the current drive, which may be
// inside the temp dir), so the escape case is driven purely by `..` segments,
// which behave identically on every platform.
func TestResolveBackupFile_ContainsTraversal(t *testing.T) {
	backupDir := filepath.Clean(t.TempDir())
	cases := []struct {
		name   string
		in     string
		wantOK bool
	}{
		{"base name stays in dir", "snapshot.db", true},
		{"dot segment stays in dir", "./snapshot.db", true},
		{"absolute inside dir accepted", filepath.Join(backupDir, "snapshot.db"), true},
		{"absolute inside subdir accepted", filepath.Join(backupDir, "sub", "s.db"), true},
		{"parent traversal rejected", "../../etc/passwd", false},
		{"deep parent traversal rejected", "a/b/../../../etc/passwd", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := resolveBackupFile(backupDir, tc.in)
			if ok != tc.wantOK {
				t.Fatalf("resolveBackupFile(%q) ok=%v, want %v (got %q)", tc.in, ok, tc.wantOK, got)
			}
			if tc.wantOK && !hasPrefixDir(got, backupDir) {
				t.Fatalf("resolved %q escapes backup dir %q", got, backupDir)
			}
		})
	}
}
