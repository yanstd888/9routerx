// 9routerx — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"path/filepath"
	"testing"
)

// TestResolveBackupFile_ContainsTraversal pins the F-1 fix: a restore/delete
// "file" parameter cannot escape the backup directory via an absolute path or a
// `..` segment. resolveBackupFile returns the contained path and whether it was
// accepted.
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
		{"absolute outside dir rejected", "/etc/passwd", false},
		{"parent traversal rejected", "../../../etc/passwd", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := resolveBackupFile(backupDir, tc.in)
			if ok != tc.wantOK {
				t.Fatalf("resolveBackupFile(%q) ok=%v, want %v", tc.in, ok, tc.wantOK)
			}
			if tc.wantOK && !hasPrefixDir(got, backupDir) {
				t.Fatalf("resolved %q escapes backup dir %q", got, backupDir)
			}
		})
	}
}
