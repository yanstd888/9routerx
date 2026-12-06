// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package config

import "testing"

// TestLoadJWTSecret_RejectsWeakSecret pins the F-J1 fix: an operator-set
// JWT_SECRET below the 16-byte (128-bit) floor is rejected (returns empty, which
// makes the gateway generate a strong random secret instead) rather than being
// used verbatim for HS256 signing.
func TestLoadJWTSecret_RejectsWeakSecret(t *testing.T) {
	t.Setenv("JWT_SECRET", "secret") // 6 bytes — far below the floor
	got := loadJWTSecret(nil, t.TempDir())
	if got == "secret" {
		t.Fatal("weak JWT_SECRET was used verbatim; want it rejected so a strong random secret is generated")
	}
}

// TestLoadJWTSecret_AcceptsStrongSecret pins that a sufficiently long
// operator-set secret is honoured (an operator who deliberately sets a 16+ byte
// secret keeps control of it).
func TestLoadJWTSecret_AcceptsStrongSecret(t *testing.T) {
	strong := "this-is-a-strong-secret-key!!" // 29 bytes — above the 16-byte floor
	t.Setenv("JWT_SECRET", strong)
	got := loadJWTSecret(nil, t.TempDir())
	if got != strong {
		t.Fatalf("strong JWT_SECRET not honoured: got %d bytes, want the %d-byte secret verbatim", len(got), len(strong))
	}
}
