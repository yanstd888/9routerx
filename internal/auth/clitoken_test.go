// 9RouterX — regression tests.
package auth

import "testing"

// TestCLITokenLength128Bit pins the token at 32 hex chars and the
// legacy 16-char form rejected unless explicitly opted in.
func TestCLITokenLength128Bit(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	token, err := CLITokenE()
	if err != nil {
		t.Fatalf("CLITokenE: %v", err)
	}
	if len(token) != 32 {
		t.Fatalf("token length = %d, want 32 hex chars (128-bit)", len(token))
	}
	if !ValidCLIToken(token) {
		t.Fatal("full token rejected")
	}
	if ValidCLIToken(token[:16]) {
		t.Fatal("legacy 16-char token accepted without opt-in")
	}
	t.Setenv("9ROUTERX_CLI_TOKEN_LEGACY", "1")
	if !ValidCLIToken(token[:16]) {
		t.Fatal("legacy 16-char token rejected with opt-in")
	}
}
