// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package handlers

import (
	"os"
	"testing"
)

// ALLOW_PRIVATE_NETWORKING lets the handler tests reach their own httptest
// servers; the SSRF tests override it per case.
func TestMain(m *testing.M) {
	os.Setenv("ALLOW_PRIVATE_NETWORKING", "true")
	os.Exit(m.Run())
}
