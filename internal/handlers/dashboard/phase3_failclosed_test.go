// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/auth"
)

// A storage failure must not be read as "no password stored yet": that path
// falls back to the bootstrap password and would accept it on a broken DB.
func TestPhase3VerifyDashboardPasswordFailsClosedOnSettingsError(t *testing.T) {
	authTestEnv(t)
	auth.ResetLoginLimiter()
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := &DashboardHandler{Repo: repo}

	if !h.verifyDashboardPassword(defaultInitialPassword) {
		t.Fatal("healthy bootstrap install must still accept the initial password")
	}

	if err := repo.RawDB().Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}
	if h.verifyDashboardPassword(defaultInitialPassword) {
		t.Error("settings read failure must not fall back to the initial password")
	}
	if rec := postLogin(t, h, defaultInitialPassword); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("login on settings read failure = %d %s, want 503", rec.Code, rec.Body.String())
	}
	if left := auth.LoginAttemptsLeft("192.0.2.1"); left != 5 {
		t.Errorf("503 consumed a login attempt: %d left, want 5", left)
	}
	if _, err := h.readTOTPConfig(); err == nil {
		t.Error("readTOTPConfig must report a storage error instead of returning a zero config")
	}
}

// A malformed stored TOTP blob must be reported to the operator, not silently
// treated as "2FA disabled".
func TestPhase3TOTPStatusRejectsMalformedConfig(t *testing.T) {
	authTestEnv(t)
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	if err := repo.UpdateSettingsRaw(map[string]any{"totp": "broken"}); err != nil {
		t.Fatalf("seed malformed totp: %v", err)
	}
	h := NewDashboardHandler(repo)
	rec := httptest.NewRecorder()
	h.HandleTOTPStatus(rec, httptest.NewRequest(http.MethodGet, "/api/auth/totp/status", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d %s, want 503", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "two-factor configuration unreadable") {
		t.Errorf("missing operator message: %s", rec.Body.String())
	}
}

// The live copy must not mask a malformed stored value: after a restart the
// live copy is gone and the broken value is what the gate reads.
func TestPhase3TOTPRejectsMalformedStoredConfigEvenWhenLiveEnabled(t *testing.T) {
	authTestEnv(t)
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	if err := repo.UpdateSettingsRaw(map[string]any{"totp": "broken"}); err != nil {
		t.Fatalf("seed malformed totp: %v", err)
	}
	auth.SetTOTPConfig(auth.TOTPConfig{Enabled: true, Secret: "JBSWY3DPEHPK3PXP"})
	defer auth.SetTOTPConfig(auth.TOTPConfig{})
	h := NewDashboardHandler(repo)
	if _, err := h.readTOTPConfig(); err == nil {
		t.Fatal("live enabled config must not hide a malformed stored value")
	}
}

// boolToInt turns a malformed hardCutoff into 0 (cutoff off). Import must reject
// it before that conversion runs.
func TestPhase3ImportRejectsMalformedHardCutoff(t *testing.T) {
	for _, bad := range []any{"true", float64(2), int64(5)} {
		payload := map[string]any{"apiKeys": []any{map[string]any{"id": "k1", "hardCutoff": bad}}}
		if err := validateImportRows(payload); err == nil {
			t.Errorf("hardCutoff %#v accepted, want error", bad)
		}
	}
	for _, good := range []any{nil, true, false, float64(0), float64(1)} {
		payload := map[string]any{"apiKeys": []any{map[string]any{"id": "k1", "hardCutoff": good}}}
		if err := validateImportRows(payload); err != nil {
			t.Errorf("hardCutoff %#v rejected: %v", good, err)
		}
	}
}

// Unknown backup shapes default to disabled; only a real true/1 enables a row.
func TestPhase3BoolToIntDefaultsToDeny(t *testing.T) {
	cases := []struct {
		in   any
		want int
	}{
		{true, 1},
		{false, 0},
		{float64(1), 1},
		{float64(0), 0},
		{float64(2), 0},
		{int64(5), 0},
		{"true", 0},
		{nil, 0},
	}
	for _, c := range cases {
		if got := boolToInt(c.in); got != c.want {
			t.Errorf("boolToInt(%#v) = %d, want %d", c.in, got, c.want)
		}
	}
}
