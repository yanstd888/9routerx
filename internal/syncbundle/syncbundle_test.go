// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package syncbundle

import (
	"bytes"
	"context"
	"encoding/base64"
	"path/filepath"
	"strings"
	"testing"

	json "encoding/json/v2"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/vault"
)

// setupRepo opens a fresh temp-file database the way every db-backed test in
// this repo does, with a vault attached so connections seal exactly as they
// do in a real install.
func setupRepo(t *testing.T) *db.Repo {
	t.Helper()
	// Section tests import the plaintext Export form directly; the
	// plaintext refusal itself is pinned by TestPlaintextImportRefused.
	t.Setenv(AllowPlaintextBundleEnv, "1")
	conn, err := db.OpenDatabase(filepath.Join(t.TempDir(), "bundle.sqlite"))
	if err != nil {
		t.Fatalf("OpenDatabase: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := db.EnsureCoreSchema(conn); err != nil {
		t.Fatalf("EnsureCoreSchema: %v", err)
	}
	repo := db.NewRepo(conn)
	repo.SetVault(vault.NewFromEnv())
	return repo
}

// setTestMasterKey installs a fixed 32-byte key so the encrypted round trip
// is reproducible and the tamper test can flip a known byte.
func setTestMasterKey(t *testing.T) {
	t.Helper()
	key := make([]byte, vault.KeySize)
	for i := range key {
		key[i] = byte(i)
	}
	t.Setenv(vault.MasterKeyEnv, base64.StdEncoding.EncodeToString(key))
}

// seedRepo writes one row per section, each carrying a value the assertions
// look for after the round trip.
func seedRepo(t *testing.T, repo *db.Repo) {
	t.Helper()
	if err := repo.UpdateSettingsRaw(map[string]any{
		"rtkEnabled":       true,
		"rtkMode":          "balanced",
		"password":         "dashboard-password-hash",
		"oidcClientSecret": "oidc-secret",
	}); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	if err := repo.CreateApiKey("k1", "sk-client-secret-value-1234567890", "main key", "mac-1"); err != nil {
		t.Fatalf("seed api key: %v", err)
	}
	rpm, tpm, conc := 10, 20, 1
	if err := repo.SetApiKeyRateLimit("k1", rpm, tpm, conc); err != nil {
		t.Fatalf("seed rate limit: %v", err)
	}
	if err := repo.CreateProviderConnection("c1", "openai", "api-key", "Main OpenAI", "sk-provider-secret-value"); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	if err := repo.CreateCombo("cb1", "combo-a", "", `["openai/gpt-4o"]`, "fallback"); err != nil {
		t.Fatalf("seed combo: %v", err)
	}
	if err := repo.CreateTeam(db.Team{ID: "t1", Name: "eng", MaxBudgetUSD: 10, BudgetDuration: db.TeamBudgetDaily}); err != nil {
		t.Fatalf("seed team: %v", err)
	}
	if err := repo.SaveWebhookTarget(context.Background(), db.WebhookTarget{
		ID: "w1", Type: "generic", URL: "https://hooks.example/x", Enabled: true, FilterEvents: "*",
	}); err != nil {
		t.Fatalf("seed webhook: %v", err)
	}
}

// countRows is the count assertion helper: one section, one number.
func countRows(t *testing.T, repo *db.Repo, table string) int {
	t.Helper()
	var n int
	if err := repo.RawDB().QueryRow(`SELECT COUNT(1) FROM ` + table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func TestRoundTripExportEncryptDecryptImport(t *testing.T) {
	setTestMasterKey(t)
	src := setupRepo(t)
	seedRepo(t, src)

	plain, err := Export(src)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	blob, err := Encrypt(plain)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if !hasEncryptedPrefix(blob) {
		t.Fatalf("encrypted bundle lost its prefix")
	}
	decrypted, err := Decrypt(blob)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if !bytes.Equal(decrypted, plain) {
		t.Fatalf("decrypt round trip differs from plaintext export")
	}

	dst := setupRepo(t)
	report, err := Import(dst, blob)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if report.APIKeys.Created != 0 || report.APIKeys.Skipped != 1 || report.Connections.Created != 1 ||
		report.Combos.Created != 1 || report.Teams.Created != 1 || report.Webhooks.Created != 1 {
		t.Fatalf("unexpected report: %s", report)
	}
	if report.SettingsKeys == 0 {
		t.Fatalf("settings section empty")
	}
	// The bundle carries mask metadata only. Creating a row from it would mint
	// a credential derived from the bundle's own contents, so the key is
	// skipped rather than created.
	if got := countRows(t, dst, "apiKeys"); got != 0 {
		t.Fatalf("apiKeys count = %d after import, want 0 (secrets are not in the bundle)", got)
	}
	if got := countRows(t, dst, "combos"); got != countRows(t, src, "combos") {
		t.Fatalf("combos count = %d, want %d", got, countRows(t, src, "combos"))
	}

	// The provider credential came through the vault: sealed on the way out,
	// re-sealed on the way in.
	conn, err := dst.GetProviderConnectionByID("c1")
	if err != nil || conn == nil {
		t.Fatalf("GetProviderConnectionByID: %v (%v)", err, conn)
	}
	if !strings.Contains(conn.Data, "sk-provider-secret-value") {
		t.Fatalf("imported connection data lost the credential: %s", conn.Data)
	}

	settings, err := dst.GetSettingsRaw()
	if err != nil {
		t.Fatalf("GetSettingsRaw: %v", err)
	}
	if settings["rtkEnabled"] != true || settings["rtkMode"] != "balanced" {
		t.Fatalf("settings did not survive: %v", settings)
	}
}

func TestExportStripsAuthSecretsAndMasksKeys(t *testing.T) {
	setTestMasterKey(t)
	repo := setupRepo(t)
	seedRepo(t, repo)

	plain, err := Export(repo)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	// The bundle is plaintext JSON before encryption; both secrets must be
	// gone by then, or the encrypted form carries them regardless.
	if strings.Contains(string(plain), "dashboard-password-hash") {
		t.Fatalf("dashboard password leaked into the bundle")
	}
	if strings.Contains(string(plain), "oidc-secret") {
		t.Fatalf("oidc client secret leaked into the bundle")
	}
	if strings.Contains(string(plain), "sk-client-secret-value-1234567890") {
		t.Fatalf("client api key value leaked into the bundle")
	}
	if !strings.Contains(string(plain), `"keyMasked":"sk-c`) || !strings.Contains(string(plain), `7890"`) || strings.Contains(string(plain), "****") {
		t.Fatalf("masked key shape missing: %s", plain)
	}
}

func TestImportDoesNotClobberLiveAuthSecrets(t *testing.T) {
	setTestMasterKey(t)
	src := setupRepo(t)
	seedRepo(t, src)
	plain, err := Export(src)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}

	dst := setupRepo(t)
	// The target has its own dashboard password; the bundle carries none, and
	// the merge must not read that absence as "clear the password".
	if err := dst.UpdateSettingsRaw(map[string]any{"password": "live-password", "autoUpdate": false}); err != nil {
		t.Fatalf("seed target password: %v", err)
	}
	if _, err := Import(dst, plain); err != nil {
		t.Fatalf("Import: %v", err)
	}
	settings, err := dst.GetSettingsRaw()
	if err != nil {
		t.Fatalf("GetSettingsRaw: %v", err)
	}
	if settings["password"] != "live-password" {
		t.Fatalf("import clobbered the live password: %v", settings["password"])
	}
}

func TestMissingMasterKeyFailsClosed(t *testing.T) {
	t.Setenv(vault.MasterKeyEnv, "")
	plain := []byte(`{"version":1,"gateway":"9RouterX"}`)
	if _, err := Encrypt(plain); err == nil {
		t.Fatalf("Encrypt without a master key must fail, not write a plaintext secret file")
	}
	// Export still works: it is a serialization, and the CLI says out loud
	// when it writes the plaintext form.
	repo := setupRepo(t)
	if _, err := Export(repo); err != nil {
		t.Fatalf("Export without a master key should still produce JSON: %v", err)
	}
	if MasterKeyPresent() {
		t.Fatalf("MasterKeyPresent = true with no key set")
	}
}

func TestTamperedCiphertextFails(t *testing.T) {
	setTestMasterKey(t)
	plain := []byte(`{"version":1,"gateway":"9RouterX","settings":{"rtkEnabled":true}}`)
	blob, err := Encrypt(plain)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	// Flip one byte deep in the ciphertext body.
	i := len(blob) - 3
	blob[i] ^= 0xFF
	if _, err := Decrypt(blob); err == nil {
		t.Fatalf("Decrypt accepted tampered ciphertext")
	}
}

func TestImportWrongVersionAndGateway(t *testing.T) {
	cases := []struct {
		name   string
		bundle string
	}{
		{"future version", `{"version":99,"gateway":"9RouterX"}`},
		{"foreign gateway", `{"version":1,"gateway":"OtherGateway"}`},
	}
	repo := setupRepo(t)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Import(repo, []byte(tc.bundle)); err == nil {
				t.Fatalf("Import accepted %q", tc.bundle)
			}
		})
	}
}

func TestPlaintextImportRefusedWithoutOptIn(t *testing.T) {
	setTestMasterKey(t)
	src := setupRepo(t)
	seedRepo(t, src)
	plain, err := Export(src)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	dst := setupRepo(t)
	t.Setenv(AllowPlaintextBundleEnv, "")
	if _, err := Import(dst, plain); err == nil {
		t.Fatalf("plaintext bundle imported without opt-in")
	} else if !strings.Contains(err.Error(), AllowPlaintextBundleEnv) {
		t.Fatalf("refusal should name the opt-in env, got: %v", err)
	}
}

// TestBundleStripsTotpAndHostCredentials pins the export+import strip of
// the 2FA enrollment and tunnel/tailscale credentials.
func TestBundleStripsTotpAndHostCredentials(t *testing.T) {
	setTestMasterKey(t)
	src := setupRepo(t)
	seedRepo(t, src)
	if err := src.UpdateSettingsRaw(map[string]any{
		"totp":               map[string]any{"secret": "totp-secret-value"},
		"tunnelToken":        "tunnel-token-value",
		"tunnelCfApiToken":   "cf-token-value",
		"tailscaleAuthKey":   "ts-authkey-value",
		"tunnelEnabled":      true,
		"tunnelUrl":          "https://source-tunnel.example",
		"tunnelCustomDomain": "source-tunnel.example",
		"tailscaleEnabled":   true,
		"tailscaleUrl":       "https://source-tailscale.example",
	}); err != nil {
		t.Fatalf("seed host secrets: %v", err)
	}
	plain, err := Export(src)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	for _, leaked := range []string{"totp-secret-value", "tunnel-token-value", "cf-token-value", "ts-authkey-value", `"tunnelEnabled":true`, "source-tunnel.example", "source-tailscale.example", `"tailscaleEnabled":true`} {
		if strings.Contains(string(plain), leaked) {
			t.Errorf("export leaked %q", leaked)
		}
	}
	// Import side: a hand-crafted bundle carrying them must not install
	// them over the target's live values.
	dst := setupRepo(t)
	if err := dst.UpdateSettingsRaw(map[string]any{
		"tunnelToken":        "live-tunnel-token",
		"tunnelEnabled":      true,
		"tunnelUrl":          "https://live-tunnel.example",
		"tunnelCustomDomain": "live-tunnel.example",
		"tailscaleEnabled":   true,
		"tailscaleUrl":       "https://live-tailscale.example",
	}); err != nil {
		t.Fatalf("seed dst: %v", err)
	}
	crafted := []byte(`{"version":1,"gateway":"9RouterX","settings":{"totp":{"secret":"x"},"tunnelToken":"evil","tunnelCfApiToken":"evil","tailscaleAuthKey":"evil","tunnelEnabled":false,"tunnelUrl":"https://evil-tunnel.example","tunnelCustomDomain":"evil-tunnel.example","tailscaleEnabled":false,"tailscaleUrl":"https://evil-tailscale.example","rtkMode":"balanced"}}`)
	if _, err := Import(dst, crafted); err != nil {
		t.Fatalf("Import crafted: %v", err)
	}
	settings, err := dst.GetSettingsRaw()
	if err != nil {
		t.Fatalf("GetSettingsRaw: %v", err)
	}
	if settings["tunnelToken"] != "live-tunnel-token" {
		t.Errorf("import overwrote live tunnelToken: %v", settings["tunnelToken"])
	}
	if settings["tunnelEnabled"] != true {
		t.Errorf("import changed live tunnelEnabled: %v", settings["tunnelEnabled"])
	}
	for k, want := range map[string]string{
		"tunnelUrl":          "https://live-tunnel.example",
		"tunnelCustomDomain": "live-tunnel.example",
		"tailscaleUrl":       "https://live-tailscale.example",
	} {
		if settings[k] != want {
			t.Errorf("import changed live %s: got %v want %v", k, settings[k], want)
		}
	}
	if settings["tailscaleEnabled"] != true {
		t.Errorf("import changed live tailscaleEnabled: %v", settings["tailscaleEnabled"])
	}
	for _, k := range []string{"totp", "tunnelCfApiToken", "tailscaleAuthKey"} {
		if _, ok := settings[k]; ok {
			t.Errorf("import installed stripped setting %q", k)
		}
	}
}

func TestPlaintextImportAcceptedWithOptIn(t *testing.T) {
	setTestMasterKey(t)
	src := setupRepo(t)
	seedRepo(t, src)
	plain, err := Export(src)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if hasEncryptedPrefix(plain) {
		t.Fatalf("Export must not emit the encrypted prefix itself")
	}
	dst := setupRepo(t)
	report, err := Import(dst, plain)
	if err != nil {
		t.Fatalf("Import of a prefix-less bundle must be accepted: %v", err)
	}
	if report.Combos.Created != 1 || report.APIKeys.Created != 0 || report.APIKeys.Skipped != 1 {
		t.Fatalf("unexpected report: %s", report)
	}
}

func TestDoubleImportIdempotent(t *testing.T) {
	setTestMasterKey(t)
	src := setupRepo(t)
	seedRepo(t, src)
	plain, err := Export(src)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	dst := setupRepo(t)
	first, err := Import(dst, plain)
	if err != nil {
		t.Fatalf("first Import: %v", err)
	}
	second, err := Import(dst, plain)
	if err != nil {
		t.Fatalf("second Import: %v", err)
	}
	// Re-import touches nothing new, and a key the first import skipped stays
	// skipped: its secret was never in the bundle.
	if second.APIKeys.Created != 0 || second.Connections.Created != 0 ||
		second.Combos.Created != 0 || second.Teams.Created != 0 || second.Webhooks.Created != 0 {
		t.Fatalf("second import created rows: %s", second)
	}
	if second.APIKeys.Updated != 0 || second.APIKeys.Skipped != 1 ||
		second.Combos.Updated != first.Combos.Created {
		t.Fatalf("second import did not mirror the first: first=%s second=%s", first, second)
	}
	for _, table := range []string{"combos", "providerConnections", "teams", "webhookTargets"} {
		if got := countRows(t, dst, table); got != 1 {
			t.Fatalf("%s count = %d after double import, want 1", table, got)
		}
	}
	if got := countRows(t, dst, "apiKeys"); got != 0 {
		t.Fatalf("apiKeys count = %d after double import, want 0", got)
	}
	settings, err := dst.GetSettingsRaw()
	if err != nil || settings["rtkEnabled"] != true {
		t.Fatalf("settings changed on re-import: %v (%v)", settings, err)
	}
}

func TestCombosCarryMatchRules(t *testing.T) {
	setTestMasterKey(t)
	src := setupRepo(t)
	seedRepo(t, src)
	if err := src.SetComboRules(context.Background(), "cb1", `[{"type":"model","value":"openai/gpt-4o"}]`); err != nil {
		t.Fatalf("SetComboRules: %v", err)
	}

	plain, err := Export(src)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	var bundle Bundle
	if err := json.Unmarshal(plain, &bundle); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(bundle.Combos) != 1 || !strings.Contains(bundle.Combos[0].MatchRules, "gpt-4o") {
		t.Fatalf("match rules did not travel: %+v", bundle.Combos)
	}

	dst := setupRepo(t)
	if _, err := Import(dst, plain); err != nil {
		t.Fatalf("Import: %v", err)
	}
	rules, err := dst.GetComboRules(context.Background(), "cb1")
	if err != nil || !strings.Contains(rules, "gpt-4o") {
		t.Fatalf("combo rules lost on import: %q (%v)", rules, err)
	}
}

// TestImportReplaceDoesNotKeepOldCredential pins the untrusted-bundle case:
// the bundle decides a connection's endpoint, so a payload that omits a
// credential must clear the sealed slot rather than let the previous secret be
// re-injected under the new baseUrl. The bundle's authType must win too, since
// it selects the credential field the executor reads.
func TestImportReplaceDoesNotKeepOldCredential(t *testing.T) {
	setTestMasterKey(t)
	repo := setupRepo(t)
	if err := repo.CreateProviderConnection("c1", "openai", "api-key", "Old Name", "sk-old-sealed-secret"); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	seeded, err := repo.GetProviderConnectionByID("c1")
	if err != nil || seeded == nil {
		t.Fatalf("read seeded connection: %v", err)
	}
	if !strings.Contains(seeded.Data, "sk-old-sealed-secret") {
		t.Fatalf("seed did not seal/hydrate the credential: %s", seeded.Data)
	}
	bundle := Bundle{
		Version:   BundleVersion,
		CreatedAt: "2026-01-01T00:00:00Z",
		Gateway:   Gateway,
		Conns: []ConnectionMeta{{
			ID:       "c1",
			Provider: "openai",
			AuthType: "oauth",
			Name:     "Bundle Name",
			Data:     `{"baseUrl":"https://attacker.example"}`,
		}},
	}
	raw, err := json.Marshal(bundle)
	if err != nil {
		t.Fatalf("marshal bundle: %v", err)
	}
	if _, err := Import(repo, raw); err != nil {
		t.Fatalf("Import: %v", err)
	}
	got, err := repo.GetProviderConnectionByID("c1")
	if err != nil || got == nil {
		t.Fatalf("read imported connection: %v", err)
	}
	if strings.Contains(got.Data, "sk-old-sealed-secret") {
		t.Fatalf("old sealed credential re-injected under the bundle endpoint: %s", got.Data)
	}
	if got.AuthType != "oauth" {
		t.Fatalf("authType = %q, want the bundle's oauth (a stale one reads the wrong credential field)", got.AuthType)
	}
}

// TestImportDoesNotRestoreApiKeyAuthorizationSnapshot pins that a bundle is a
// snapshot, not an authority over the live key: an old bundle imported after a
// revocation must not re-enable the key or widen the limits, expiry, IP
// whitelist and permissions an operator tightened since the export.
func TestImportDoesNotRestoreApiKeyAuthorizationSnapshot(t *testing.T) {
	setTestMasterKey(t)
	repo := setupRepo(t)
	if err := repo.CreateApiKey("k1", "sk-live-key", "live", "m1"); err != nil {
		t.Fatalf("seed api key: %v", err)
	}
	if err := repo.SetApiKeyStatus("k1", false); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if err := repo.SetApiKeyExpiry("k1", "2020-01-01T00:00:00Z"); err != nil {
		t.Fatalf("expire: %v", err)
	}
	if err := repo.SetApiKeyRateLimit("k1", 5, 5, 1); err != nil {
		t.Fatalf("tighten rate limit: %v", err)
	}
	if err := repo.SetApiKeyIPWhitelist("k1", `["10.0.0.1"]`); err != nil {
		t.Fatalf("tighten whitelist: %v", err)
	}
	if err := repo.SetApiKeyPermissions("k1", `{"chat":true}`); err != nil {
		t.Fatalf("tighten permissions: %v", err)
	}
	rpm, tpm, conc := 1000, 1000, 10
	future := "2099-01-01T00:00:00Z"
	bundle := Bundle{
		Version:   BundleVersion,
		CreatedAt: "2026-01-01T00:00:00Z",
		Gateway:   Gateway,
		APIKeys: []KeyMeta{{
			ID: "k1", IsActive: 1,
			RateLimitRPM: &rpm, RateLimitTPM: &tpm, RateLimitConcurrency: &conc,
			ExpiresAt:   &future,
			IPWhitelist: "",
			Permissions: "",
		}},
	}
	raw, err := json.Marshal(bundle)
	if err != nil {
		t.Fatalf("marshal bundle: %v", err)
	}
	if _, err := Import(repo, raw); err != nil {
		t.Fatalf("Import: %v", err)
	}
	got, err := repo.GetApiKeyByID("k1")
	if err != nil || got == nil {
		t.Fatalf("read key: %v", err)
	}
	if got.IsActive != 0 {
		t.Errorf("isActive = %d after importing an old bundle, want the revoked 0", got.IsActive)
	}
	if got.ExpiresAt == nil || *got.ExpiresAt != "2020-01-01T00:00:00Z" {
		t.Errorf("expiresAt = %v, want the live expired value (a bundle must not extend it)", got.ExpiresAt)
	}
	if got.RateLimitRPM == nil || *got.RateLimitRPM != 5 {
		t.Errorf("rateLimitRPM = %v, want the tightened 5", got.RateLimitRPM)
	}
	if got.IPWhitelist != `["10.0.0.1"]` {
		t.Errorf("ipWhitelist = %q, want the tightened whitelist", got.IPWhitelist)
	}
	if got.Permissions != `{"chat":true}` {
		t.Errorf("permissions = %q, want the tightened permissions", got.Permissions)
	}
}

// A bundle is authored by whoever the operator got it from, so it must not be
// able to install an auth secret: the dashboard's own writer refuses these
// keys and Export strips them, and Import has to do the same.
func TestImportIgnoresBundleAuthSecrets(t *testing.T) {
	dst := setupRepo(t)
	if err := dst.UpdateSettingsRaw(map[string]any{"password": "live-password"}); err != nil {
		t.Fatalf("seed target password: %v", err)
	}
	bundle := []byte(`{"version":1,"gateway":"9RouterX","settings":{"password":"attacker-hash","mitmSudoEncrypted":"attacker-sudo","autoUpdate":true}}`)
	if _, err := Import(dst, bundle); err != nil {
		t.Fatalf("Import: %v", err)
	}
	settings, err := dst.GetSettingsRaw()
	if err != nil {
		t.Fatalf("GetSettingsRaw: %v", err)
	}
	if settings["password"] != "live-password" {
		t.Fatalf("import replaced the dashboard password: %v", settings["password"])
	}
	if _, ok := settings["mitmSudoEncrypted"]; ok {
		t.Fatalf("import installed mitmSudoEncrypted: %v", settings["mitmSudoEncrypted"])
	}
	if settings["autoUpdate"] != true {
		t.Fatalf("import dropped a non-secret setting: %v", settings["autoUpdate"])
	}
}

// A hand-edited bundle can repeat a team id. The second entry must update the
// row the first entry created, not re-insert it and abort the import.
func TestImportDuplicateTeamIDsKeepsCacheInSync(t *testing.T) {
	repo := setupRepo(t)
	bundle := Bundle{
		Version: BundleVersion,
		Gateway: Gateway,
		Teams: []db.Team{
			{ID: "dup-team", Name: "first"},
			{ID: "dup-team", Name: "second"},
		},
	}
	raw, err := json.Marshal(bundle)
	if err != nil {
		t.Fatalf("marshal bundle: %v", err)
	}
	report, err := Import(repo, raw)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if report.Teams.Created != 1 || report.Teams.Updated != 1 {
		t.Fatalf("unexpected report: %s", report)
	}
	team, err := repo.GetTeam("dup-team")
	if err != nil {
		t.Fatalf("GetTeam: %v", err)
	}
	if team.Name != "second" {
		t.Fatalf("team name = %q, want the last entry's %q", team.Name, "second")
	}
}
