// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package main

import (
	"os"
	"strings"
	"testing"
)

// A non-object value is exactly what reset-2fa must repair; reading it as
// "nothing enrolled" is what left the login gate permanently blocked.
func TestTOTPEnrollmentCleared(t *testing.T) {
	cases := []struct {
		in   any
		want bool
	}{
		{nil, true},
		{map[string]any{"enabled": false}, true},
		{map[string]any{}, true},
		{map[string]any{"enabled": true}, false},
		{map[string]any{"secret": "JBSWY3DPEHPK3PXP"}, false},
		{map[string]any{"enabled": false, "backupCodes": []any{"hash"}}, false},
		// Present fields of the wrong type are malformed, not "off": reset-2fa
		// must repair them, because readTOTPConfig rejects the object.
		{map[string]any{"enabled": false, "secret": 123}, false},
		{map[string]any{"backupCodes": "not-a-list"}, false},
		{map[string]any{"enrolledAt": 123}, false},
		{"broken", false},
		{float64(1), false},
	}
	for _, c := range cases {
		if got := totpEnrollmentCleared(c.in); got != c.want {
			t.Errorf("totpEnrollmentCleared(%#v) = %v, want %v", c.in, got, c.want)
		}
	}
}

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
