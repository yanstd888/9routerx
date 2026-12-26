// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package db

import (
	"errors"
	"strings"
	"testing"
)

// H-03 / AZ-03: the settings history snapshots every write. TOTP enrollment
// material and the tunnel/Cloudflare/Tailscale credentials must land masked,
// and rollback must refuse those keys instead of restoring an old secret.
func TestSettingsHistoryMasksTOTPAndTunnelSecrets(t *testing.T) {
	repo := openEphemeralSchemaDB(t)
	if err := EnsureKeiRouterTables(repo.RawDB()); err != nil {
		t.Fatalf("ensure keirouter tables: %v", err)
	}

	const (
		totpSecret   = "JBSWY3DPEHPK3PXP"
		tunnelSecret = "cf-tunnel-token-secret"
		cfAPISecret  = "cf-api-token-secret"
		tsSecret     = "tskey-auth-secret"
	)
	if err := repo.UpdateSettingsRaw(map[string]any{
		"totp":             map[string]any{"enabled": true, "secret": totpSecret},
		"tunnelToken":      tunnelSecret,
		"tunnelCfApiToken": cfAPISecret,
		"tailscaleAuthKey": tsSecret,
	}); err != nil {
		t.Fatalf("write secrets: %v", err)
	}

	entries, err := repo.GetSettingsHistory("", 50)
	if err != nil {
		t.Fatalf("read history: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("no history entries recorded")
	}
	for _, e := range entries {
		blob := e.OldValue + "\n" + e.NewValue
		for _, secret := range []string{totpSecret, tunnelSecret, cfAPISecret, tsSecret} {
			if strings.Contains(blob, secret) {
				t.Errorf("history entry for key %q leaked %q: %s", e.Key, secret, blob)
			}
		}
	}

	// A legacy row whose stored value is truncated is not restorable: the
	// handler must see a distinct sentinel and answer 400, not 500.
	if err := repo.UpdateSettingsRaw(map[string]any{"plainKey": "value"}); err != nil {
		t.Fatalf("write plain setting: %v", err)
	}
	plain, err := repo.GetSettingsHistory("plainKey", 1)
	if err != nil || len(plain) == 0 {
		t.Fatalf("read plain history: %v (%d entries)", err, len(plain))
	}
	if _, err := repo.RawDB().Exec(`UPDATE settingsHistory SET oldValue = ?, oldValueFull = '' WHERE id = ?`, "not-json", plain[0].ID); err != nil {
		t.Fatalf("truncate history row: %v", err)
	}
	if err := repo.RollbackSettingsKey(plain[0].ID, "test"); !errors.Is(err, ErrSettingsRollbackInvalidEntry) {
		t.Errorf("rollback err = %v, want ErrSettingsRollbackInvalidEntry", err)
	}

	// Rollback of a masked key is refused (it would restore the old secret).
	hist, err := repo.GetSettingsHistory("totp", 10)
	if err != nil {
		t.Fatalf("read totp history: %v", err)
	}
	if len(hist) == 0 {
		t.Fatal("no totp history entry recorded")
	}
	if err := repo.RollbackSettingsKey(hist[0].ID, "test"); err == nil {
		t.Error("rollback of a masked totp history row must be refused")
	}
}
