// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	// Clean env values we'll test to ensure test predictability
	origPort := os.Getenv("PORT")
	origDataDir := os.Getenv("DATA_DIR")
	origJwtSecret := os.Getenv("JWT_SECRET")
	origInitialPassword := os.Getenv("INITIAL_PASSWORD")

	defer func() {
		os.Setenv("PORT", origPort)
		os.Setenv("DATA_DIR", origDataDir)
		os.Setenv("JWT_SECRET", origJwtSecret)
		os.Setenv("INITIAL_PASSWORD", origInitialPassword)
	}()

	// Create temp directory for DATA_DIR testing
	tempDir, err := os.MkdirTemp("", "test_config_dir_*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	// Set test environment variables
	os.Setenv("PORT", "20129")
	os.Setenv("DATA_DIR", tempDir)
	os.Setenv("JWT_SECRET", "test-secret-value-123456")
	os.Setenv("INITIAL_PASSWORD", "custom-password")

	cfg := LoadConfig()

	if cfg.Port != 20129 {
		t.Errorf("expected port 20129, got %d", cfg.Port)
	}
	expectedDbPath := filepath.Join(tempDir, "db", "data.sqlite")
	if cfg.DatabasePath != expectedDbPath {
		t.Errorf("expected db path %s, got %s", expectedDbPath, cfg.DatabasePath)
	}
	if cfg.JWTSecret != "test-secret-value-123456" {
		t.Errorf("expected jwt secret, got %s", cfg.JWTSecret)
	}
	if cfg.InitialPassword != "custom-password" {
		t.Errorf("expected custom-password, got %s", cfg.InitialPassword)
	}
}

func TestLoadConfigDefaults(t *testing.T) {
	// Clean env values we'll test to ensure test predictability
	origPort := os.Getenv("PORT")
	origDataDir := os.Getenv("DATA_DIR")
	origJwtSecret := os.Getenv("JWT_SECRET")
	origInitialPassword := os.Getenv("INITIAL_PASSWORD")

	defer func() {
		os.Setenv("PORT", origPort)
		os.Setenv("DATA_DIR", origDataDir)
		os.Setenv("JWT_SECRET", origJwtSecret)
		os.Setenv("INITIAL_PASSWORD", origInitialPassword)
	}()

	// Clear out environment to test defaults
	os.Setenv("PORT", "")
	os.Setenv("JWT_SECRET", "")
	os.Setenv("INITIAL_PASSWORD", "")

	// Create temp directory for DATA_DIR testing
	tempDir, err := os.MkdirTemp("", "test_config_defaults_*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)
	os.Setenv("DATA_DIR", tempDir)

	cfg := LoadConfig()

	if cfg.Port != 20128 { // Default port
		t.Errorf("expected default port 20128, got %d", cfg.Port)
	}
	if cfg.InitialPassword != "" {
		t.Errorf("expected no default password (operator must set INITIAL_PASSWORD), got %s", cfg.InitialPassword)
	}

	// Verify JWT secret is auto-generated and saved to file
	jwtSecretFile := filepath.Join(tempDir, "jwt-secret")
	if _, err := os.Stat(jwtSecretFile); os.IsNotExist(err) {
		t.Error("expected jwt-secret file to be created")
	}

	// Loading again should read the saved secret
	cfg2 := LoadConfig()
	if cfg2.JWTSecret != cfg.JWTSecret {
		t.Errorf("expected second load to return same jwt secret %s, got %s", cfg.JWTSecret, cfg2.JWTSecret)
	}
}

func TestLoadConfigInvalidPort(t *testing.T) {
	origPort := os.Getenv("PORT")
	defer os.Setenv("PORT", origPort)

	os.Setenv("PORT", "abc") // invalid number
	cfg := LoadConfig()
	if cfg.Port != 20128 {
		t.Errorf("expected fallback port 20128 for invalid port, got %d", cfg.Port)
	}

	os.Setenv("PORT", "-1") // negative port
	cfg2 := LoadConfig()
	if cfg2.Port != 20128 {
		t.Errorf("expected fallback port 20128 for negative port, got %d", cfg2.Port)
	}
}

// TestLoadConfigLegacyPortEnvOverride guards the default-port change: an
// operator whose .env still says PORT=888 (the pre-20128 default) keeps the
// old behavior — the explicit env value wins over the new DefaultPort.
func TestLoadConfigLegacyPortEnvOverride(t *testing.T) {
	// Hermetic: an operator shell or CI runner with PORT exported would win
	// over the .env this test is about, so clear it before loading.
	t.Setenv("PORT", "")
	t.Setenv("DATA_DIR", "")
	t.Setenv("JWT_SECRET", "")
	tempDir := t.TempDir()
	tempDataDir := filepath.Join(tempDir, "data")
	envContent := `PORT=888
DATA_DIR=` + tempDataDir + `
JWT_SECRET=legacy-port-jwt-secret
`
	envFile := filepath.Join(tempDir, ".env")
	if err := os.WriteFile(envFile, []byte(envContent), 0600); err != nil {
		t.Fatalf("failed to write test .env file: %v", err)
	}

	v := NewViperWithFile(envFile)
	cfg := LoadConfigFromViper(v)

	if cfg.Port != 888 {
		t.Errorf("expected .env PORT=888 to win over the new 20128 default, got %d", cfg.Port)
	}
}

func TestLoadConfigFromDotEnv(t *testing.T) {
	// Hermetic: an ambient PORT would take precedence over the .env values
	// this test asserts (env beats file — see TestEnvPrecedenceOverDotEnv).
	t.Setenv("PORT", "")
	t.Setenv("DATA_DIR", "")
	t.Setenv("JWT_SECRET", "")
	tempDir := t.TempDir()
	tempDataDir := filepath.Join(tempDir, "data")
	envContent := `PORT=20140
DATA_DIR=` + tempDataDir + `
JWT_SECRET=dotenv-jwt-secret
INITIAL_PASSWORD=dotenv-initial-password
RTK_ENABLED=false
CAVEMAN_ENABLED=true
PONYTAIL_ENABLED=true
ADHD_ENABLED=true
`
	envFile := filepath.Join(tempDir, ".env")
	if err := os.WriteFile(envFile, []byte(envContent), 0600); err != nil {
		t.Fatalf("failed to write test .env file: %v", err)
	}

	v := NewViperWithFile(envFile)
	cfg := LoadConfigFromViper(v)

	if cfg.Port != 20140 {
		t.Errorf("expected port 20140 from .env, got %d", cfg.Port)
	}
	expectedDb := filepath.Join(tempDataDir, "db", "data.sqlite")
	if cfg.DatabasePath != expectedDb {
		t.Errorf("expected db path %s, got %s", expectedDb, cfg.DatabasePath)
	}
	if cfg.JWTSecret != "dotenv-jwt-secret" {
		t.Errorf("expected jwt secret from .env, got %s", cfg.JWTSecret)
	}
	if cfg.InitialPassword != "dotenv-initial-password" {
		t.Errorf("expected initial password from .env, got %s", cfg.InitialPassword)
	}
	if cfg.RTKEnabled != false {
		t.Errorf("expected rtk false from .env, got %v", cfg.RTKEnabled)
	}
	if cfg.CavemanEnabled != true {
		t.Errorf("expected caveman true from .env, got %v", cfg.CavemanEnabled)
	}
	if cfg.PonytailEnabled != true {
		t.Errorf("expected ponytail true from .env, got %v", cfg.PonytailEnabled)
	}
	if cfg.ADHDEnabled != true {
		t.Errorf("expected adhd true from .env, got %v", cfg.ADHDEnabled)
	}
}

func TestEnvPrecedenceOverDotEnv(t *testing.T) {
	tempDir := t.TempDir()
	envContent := `PORT=20140
RTK_ENABLED=false
CAVEMAN_ENABLED=false
PONYTAIL_ENABLED=false
ADHD_ENABLED=false
`
	envFile := filepath.Join(tempDir, ".env")
	if err := os.WriteFile(envFile, []byte(envContent), 0600); err != nil {
		t.Fatalf("failed to write test .env file: %v", err)
	}

	// OS env must take precedence over .env file
	t.Setenv("PORT", "20188")
	t.Setenv("RTK_ENABLED", "true")
	t.Setenv("CAVEMAN_ENABLED", "true")
	t.Setenv("PONYTAIL_ENABLED", "true")
	t.Setenv("ADHD_ENABLED", "true")

	v := NewViperWithFile(envFile)
	cfg := LoadConfigFromViper(v)

	if cfg.Port != 20188 {
		t.Errorf("expected OS env PORT 20188 to override .env, got %d", cfg.Port)
	}
	if cfg.RTKEnabled != true {
		t.Errorf("expected OS env RTK_ENABLED true to override .env, got %v", cfg.RTKEnabled)
	}
	if cfg.CavemanEnabled != true {
		t.Errorf("expected OS env CAVEMAN_ENABLED true to override .env, got %v", cfg.CavemanEnabled)
	}
	if cfg.PonytailEnabled != true {
		t.Errorf("expected OS env PONYTAIL_ENABLED true to override .env, got %v", cfg.PonytailEnabled)
	}
	if cfg.ADHDEnabled != true {
		t.Errorf("expected OS env ADHD_ENABLED true to override .env, got %v", cfg.ADHDEnabled)
	}
}

func TestProvideViper(t *testing.T) {
	v := ProvideViper()
	if v == nil {
		t.Fatal("expected ProvideViper to return non-nil instance")
	}
	if v.GetInt("PORT") <= 0 {
		t.Errorf("expected positive default PORT, got %d", v.GetInt("PORT"))
	}
	// Audit B-05 removed the dead API_KEY_SECRET / MACHINE_ID_SALT settings
	// (nothing consumed them) along with their well-known literal fallbacks;
	// commit a2fb7bd dropped the consumers but left the viper defaults behind.
	// These negative assertions keep a secret-shaped setting with a hardcoded
	// default from sneaking back in.
	if v.GetString("API_KEY_SECRET") != "" {
		t.Error("API_KEY_SECRET must have no default — it was removed as dead config (B-05)")
	}
	if v.GetString("MACHINE_ID_SALT") != "" {
		t.Error("MACHINE_ID_SALT must have no default — it was removed as dead config (B-05)")
	}
}

func TestLoadConfig_HostAndBindAddr(t *testing.T) {
	t.Setenv("HOST", "127.0.0.1")
	cfg := LoadConfig()
	if cfg.Host != "127.0.0.1" {
		t.Errorf("expected host 127.0.0.1 from HOST, got %s", cfg.Host)
	}

	t.Setenv("HOST", "")
	t.Setenv("BIND_ADDR", "0.0.0.0")
	cfg2 := LoadConfig()
	if cfg2.Host != "0.0.0.0" {
		t.Errorf("expected host 0.0.0.0 from BIND_ADDR, got %s", cfg2.Host)
	}
}

// The daemon CLI (status/stop/logs) runs in its own short-lived process and
// resolves the data dir through this function, while the server resolves it
// through viper — which reads .env. When the two disagreed, a deployment
// configured only through .env reported "not running" against a live listener
// and refused to stop it. DATA_DIR from the OS environment must still win.
func TestResolveDataDir_PrefersOSEnvOverDotEnv(t *testing.T) {
	dir := t.TempDir()
	writeDotEnv(t, dir, "DATA_DIR="+filepath.Join(dir, "from-file")+"\n")
	t.Chdir(dir)
	t.Setenv("DATA_DIR", filepath.Join(dir, "from-env"))

	if got := ResolveDataDir(); got != filepath.Join(dir, "from-env") {
		t.Fatalf("DATA_DIR from the environment must win, got %q", got)
	}
}

// The regression itself: no DATA_DIR in the environment at all, which is the
// shape of every compose deployment that configures the gateway through .env.
func TestResolveDataDir_FallsBackToDotEnv(t *testing.T) {
	dir := t.TempDir()
	fromFile := filepath.Join(dir, "from-file")
	writeDotEnv(t, dir, "DATA_DIR="+fromFile+"\n")
	t.Chdir(dir)
	t.Setenv("DATA_DIR", "")

	if got := ResolveDataDir(); got != fromFile {
		t.Fatalf("ResolveDataDir() = %q, want the .env value %q", got, fromFile)
	}
}

// A .env without DATA_DIR must not be answered with an empty string: the
// platform default is still the correct answer.
func TestResolveDataDir_DotEnvWithoutDataDirUsesDefault(t *testing.T) {
	dir := t.TempDir()
	writeDotEnv(t, dir, "PORT=20140\n")
	t.Chdir(dir)
	t.Setenv("DATA_DIR", "")

	got := ResolveDataDir()
	if got == "" {
		t.Fatal("ResolveDataDir() returned empty; want the platform default")
	}
	if strings.Contains(got, ".env") {
		t.Errorf("ResolveDataDir() = %q, want the platform default rather than a config path", got)
	}
}

func writeDotEnv(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(content), 0600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
}

func TestProvideConfig(t *testing.T) {
	// Hermetic: an ambient PORT would override the built-in default this test
	// pins (env beats the default).
	t.Setenv("PORT", "")
	v := ProvideViper()
	cfg := ProvideConfig(v)
	if cfg == nil {
		t.Fatal("expected ProvideConfig to return non-nil Config")
	}
	if cfg.Port != 20128 {
		t.Errorf("expected default port 20128, got %d", cfg.Port)
	}
}

func TestLoadConfig_DBPathDirResolution(t *testing.T) {
	tempDir := t.TempDir()
	// Test case 1: DB_PATH directory with db/data.sqlite
	dbDir0 := filepath.Join(tempDir, "db0")
	_ = os.MkdirAll(filepath.Join(dbDir0, "db"), 0755)
	_ = os.WriteFile(filepath.Join(dbDir0, "db", "data.sqlite"), []byte(""), 0600)
	t.Setenv("DB_PATH", dbDir0)
	cfg0 := LoadConfig()
	if cfg0.DatabasePath != filepath.Join(dbDir0, "db", "data.sqlite") {
		t.Errorf("expected db/data.sqlite resolution, got %s", cfg0.DatabasePath)
	}

	// Test case 2: DB_PATH directory with data.sqlite
	dbDir1 := filepath.Join(tempDir, "db1")
	_ = os.MkdirAll(dbDir1, 0755)
	_ = os.WriteFile(filepath.Join(dbDir1, "data.sqlite"), []byte(""), 0600)
	t.Setenv("DB_PATH", dbDir1)
	cfg1 := LoadConfig()
	if cfg1.DatabasePath != filepath.Join(dbDir1, "data.sqlite") {
		t.Errorf("expected data.sqlite resolution, got %s", cfg1.DatabasePath)
	}

	// Test case 3: DB_PATH directory with 9router.db
	dbDir2 := filepath.Join(tempDir, "db2")
	_ = os.MkdirAll(dbDir2, 0755)
	_ = os.WriteFile(filepath.Join(dbDir2, "9router.db"), []byte(""), 0600)
	t.Setenv("DB_PATH", dbDir2)
	cfg2 := LoadConfig()
	if cfg2.DatabasePath != filepath.Join(dbDir2, "9router.db") {
		t.Errorf("expected 9router.db resolution, got %s", cfg2.DatabasePath)
	}

	// Test case 4: DB_PATH directory without known files falls back to db/data.sqlite
	dbDir3 := filepath.Join(tempDir, "db3")
	_ = os.MkdirAll(dbDir3, 0755)
	t.Setenv("DB_PATH", dbDir3)
	cfg3 := LoadConfig()
	if cfg3.DatabasePath != filepath.Join(dbDir3, "db", "data.sqlite") {
		t.Errorf("expected default db/data.sqlite fallback, got %s", cfg3.DatabasePath)
	}
}

func TestLoadJWTSecret_PersistAndRead(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("DATA_DIR", dataDir)
	t.Setenv("JWT_SECRET", "")

	// First call should generate and persist secret
	v := NewViper()
	cfg1 := LoadConfigFromViper(v)
	if cfg1.JWTSecret == "" {
		t.Fatal("expected generated JWT secret")
	}

	// Second call should read persisted secret
	cfg2 := LoadConfigFromViper(v)
	if cfg2.JWTSecret != cfg1.JWTSecret {
		t.Fatalf("expected persisted JWT secret %q, got %q", cfg1.JWTSecret, cfg2.JWTSecret)
	}
}

func TestValidateRejectsBadPort(t *testing.T) {
	cases := []struct {
		raw    string
		wantOK bool
	}{
		{"", true},
		{"25131", true},
		{"65535", true},
		{"notaport", false},
		{"99999", false},
		// 0 is treated as unset (LoadConfigFromViper falls back to DefaultPort),
		// so it must validate rather than be rejected.
		{"0", true},
		{"-1", true},
	}
	for _, tc := range cases {
		t.Run("PORT="+tc.raw, func(t *testing.T) {
			t.Setenv("PORT", tc.raw)
			t.Setenv("DATA_DIR", t.TempDir())
			cfg := LoadConfig()
			err := cfg.Validate()
			if tc.wantOK && err != nil {
				t.Fatalf("expected PORT=%q to validate, got %v", tc.raw, err)
			}
			if !tc.wantOK {
				if err == nil {
					t.Fatalf("expected PORT=%q to be rejected", tc.raw)
				}
				if !strings.Contains(err.Error(), "PORT") {
					t.Errorf("expected the error to name the PORT variable, got %q", err.Error())
				}
			}
		})
	}
}

func TestValidateRejectsFileAsDataDir(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "afile.txt")
	if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DATA_DIR", file)

	cfg := LoadConfig()
	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected a file path as DATA_DIR to be rejected")
	}
	if !strings.Contains(err.Error(), "DATA_DIR") {
		t.Errorf("expected the error to name the DATA_DIR variable, got %q", err.Error())
	}
}

func TestValidateAcceptsCreatableDataDir(t *testing.T) {
	t.Setenv("DATA_DIR", filepath.Join(t.TempDir(), "does-not-exist-yet"))
	cfg := LoadConfig()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected a missing-but-creatable DATA_DIR to validate, got %v", err)
	}
}

func TestValidateEnvFileRejectsUnparseable(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, ".env")
	if err := os.WriteFile(envFile, []byte("THIS IS NOT A VALID ENV FILE\n(((broken\nPORT=25132\n"), 0600); err != nil {
		t.Fatal(err)
	}
	err := ValidateEnvFile(envFile)
	if err == nil {
		t.Fatal("expected an unparseable .env to be rejected")
	}
	if !strings.Contains(err.Error(), ".env") {
		t.Errorf("expected the error to name the file, got %q", err.Error())
	}
	if !strings.Contains(err.Error(), "none of its settings apply") {
		t.Errorf("expected the error to say the settings are ignored, got %q", err.Error())
	}
}

func TestValidateEnvFileMissingIsFine(t *testing.T) {
	if err := ValidateEnvFile(filepath.Join(t.TempDir(), ".env")); err != nil {
		t.Fatalf("expected a missing .env to pass, got %v", err)
	}
}

func TestValidateEnvFileAcceptsValid(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, ".env")
	if err := os.WriteFile(envFile, []byte("PORT=25132\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ValidateEnvFile(envFile); err != nil {
		t.Fatalf("expected a valid .env to pass, got %v", err)
	}
}

// The values shipped in .env.example must never work as credentials: an
// operator who copies the sample unchanged would otherwise deploy with a
// published JWT signing key and admin password (F-e48df6ae07).
func TestLoadConfigRejectsSamplePlaceholders(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	t.Setenv("JWT_SECRET", "change-me-to-a-long-random-secret")
	t.Setenv("INITIAL_PASSWORD", "change-me")
	cfg := LoadConfig()
	if cfg.JWTSecret == "change-me-to-a-long-random-secret" {
		t.Error("sample JWT_SECRET must not be accepted verbatim")
	}
	if cfg.InitialPassword != "" {
		t.Errorf("sample INITIAL_PASSWORD must be treated as unset, got %q", cfg.InitialPassword)
	}
}
