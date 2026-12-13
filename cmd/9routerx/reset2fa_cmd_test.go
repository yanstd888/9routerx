// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package main

import (
	"os"
	"strings"
	"testing"
)

// Piped input stays supported: automation feeds the password on stdin, and the
// read must not require a terminal.
func TestReadPasswordFromPipe(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "password")
	if err != nil {
		t.Fatalf("temp file: %v", err)
	}
	defer f.Close()
	if _, err := f.WriteString("hunter2\n"); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatalf("seek: %v", err)
	}

	password, err := readPassword(f)
	if err != nil {
		t.Fatalf("readPassword: %v", err)
	}
	if strings.TrimSpace(password) != "hunter2" {
		t.Fatalf("password = %q, want hunter2", password)
	}
}
