// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/viper"

	"github.com/yanstd888/9routerx/internal/constants"
	"github.com/yanstd888/9routerx/internal/log"
)

// DefaultPort is the port the gateway binds when PORT is unset. It lives here
// so the validation error can name the fallback instead of a magic number.
// It is 20128 to match the 9Router / 9router-go ecosystem default, making
// 9routerX drop-in compatible: a client pointed at 9Router works against
// 9routerX with zero config changes. Set PORT=888 to keep the old behavior.
const DefaultPort = 20128

// Config holds the proxy gateway configuration.
type Config struct {
	Host                string
	Port                int
	DatabasePath        string
	JWTSecret           string
	InitialPassword     string
	RTKEnabled          bool
	CavemanEnabled      bool
	PonytailEnabled     bool
	ADHDEnabled         bool
	EnableWebExecutors  bool
	FreeMilkEnabled     bool
	EnableA2A           bool
	EnableTLSStealth    bool
	SeatAttemptBudgetMs int

	// Proxy health sweeper (default OFF): periodic dual-target probes of every
	// URL in every active proxy pool.
	ProxyHealthSweeper   bool
	ProxyHealthInterval  time.Duration
	ProxyHealthThreshold int

	// portRaw and dataDir keep the operator-supplied values behind the resolved
	// ones, so Validate can reject what the silent fallbacks below would
	// otherwise paper over. Unexported: they are audit input for Validate, not
	// settings anything else may act on.
	portRaw string
	dataDir string
}

// NewViper creates and configures a new Viper instance reading from .env with standard defaults.
func NewViper() *viper.Viper {
	return NewViperWithFile(".env")
}

// NewViperWithFile creates and configures a new Viper instance with the specified env file path.
func NewViperWithFile(configFile string) *viper.Viper {
	v := viper.New()
	if configFile != "" {
		v.SetConfigFile(configFile)
		v.SetConfigType("env")
	}

	v.AutomaticEnv()

	v.SetDefault("PORT", DefaultPort)
	v.SetDefault("RTK_ENABLED", true)
	v.SetDefault("CAVEMAN_ENABLED", false)
	v.SetDefault("PONYTAIL_ENABLED", false)
	v.SetDefault("ADHD_ENABLED", false)
	v.SetDefault("ENABLE_WEB_EXECUTORS", false)
	v.SetDefault("FREEMILK_ENABLED", false)
	v.SetDefault("SEAT_ATTEMPT_BUDGET_MS", 0)
	v.SetDefault("PROXY_HEALTH_SWEEPER", false)
	v.SetDefault("PROXY_HEALTH_INTERVAL", "30m")
	v.SetDefault("PROXY_HEALTH_THRESHOLD", 3)

	if configFile != "" {
		if err := v.ReadInConfig(); err != nil {
			var configFileNotFoundError viper.ConfigFileNotFoundError
			if !errors.Is(err, os.ErrNotExist) && !os.IsNotExist(err) && !errors.As(err, &configFileNotFoundError) {
				log.Warn("config", "read config file failed", "file", configFile, "error", err)
			}
		}
	}

	return v
}

// ProvideViper returns a configured Viper instance for dependency injection.
func ProvideViper() *viper.Viper {
	return NewViper()
}

// ProvideConfig provides *Config for dependency injection using the provided Viper instance.
func ProvideConfig(v *viper.Viper) *Config {
	return LoadConfigFromViper(v)
}

// ResolveDataDir returns the base data directory: DATA_DIR env, else the
// value from .env, else the platform default (~/.9router, or
// %APPDATA%/9router on Windows).
//
// The .env read is load-bearing, not a convenience. The server resolves its
// data dir through viper (LoadConfigFromViper), which does read .env, while
// `9routerx status|stop|logs` runs in a separate short-lived process that
// never boots the server. Reading only os.Getenv here meant a deployment
// configured purely through .env — every Docker/compose setup — had the CLI
// look at a different directory than the running daemon: status reported "not
// running" against a live listener, stop refused to kill it, and logs claimed
// no log existed. Both sides now answer the same question the same way.
func ResolveDataDir() string {
	if dataDir := strings.TrimSpace(os.Getenv("DATA_DIR")); dataDir != "" {
		return dataDir
	}
	if dataDir := dataDirFromEnvFile(); dataDir != "" {
		return dataDir
	}
	if homeDir, err := os.UserHomeDir(); err == nil {
		if runtime.GOOS == "windows" {
			appData := os.Getenv("APPDATA")
			if appData == "" {
				appData = filepath.Join(homeDir, "AppData", "Roaming")
			}
			return filepath.Join(appData, "9router")
		}
		return filepath.Join(homeDir, ".9router")
	}
	return ".9router"
}

// dataDirFromEnvFile reads DATA_DIR out of the .env next to the binary or in
// the working directory. Viper owns the file format, so this reuses it rather
// than hand-parsing KEY=VALUE and drifting from what the server accepted.
func dataDirFromEnvFile() string {
	for _, path := range envFileCandidates() {
		if _, err := os.Stat(path); err != nil {
			continue
		}
		v := viper.New()
		v.SetConfigFile(path)
		v.SetConfigType("env")
		if err := v.ReadInConfig(); err != nil {
			continue
		}
		if dir := strings.TrimSpace(v.GetString("DATA_DIR")); dir != "" {
			return dir
		}
	}
	return ""
}

// envFileCandidates lists the .env locations the server itself reads: the one
// in the working directory, then the one beside the executable so a daemon
// started from another directory still finds the same config its CLI reports on.
func envFileCandidates() []string {
	candidates := []string{".env"}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), ".env"))
	}
	return candidates
}

// DefaultMemoryLimitMiB is the built-in soft GOMEMLIMIT. It is deliberately
// below the memory ceiling of the small boxes this gateway is built for (a
// router, a Raspberry Pi, the cheapest VPS), and it is only a ceiling: Go's
// soft limit may be exceeded when the box briefly needs more heap.
const DefaultMemoryLimitMiB = 1800

// hostMemoryCapFraction keeps the built-in cap well inside physical RAM. A
// soft limit set at or above total memory buys nothing: the OOM killer, not
// the runtime, would still decide who survives.
const hostMemoryCapFraction = 0.80

// DefaultMemoryLimitBytes returns the built-in cap for a host with hostBytes
// bytes of RAM: 80% of physical memory, never above DefaultMemoryLimitMiB.
// A non-positive value means "host memory unknown" — the conservative fixed
// ceiling applies then. The result is rounded down to a whole MiB so the
// string the runtime receives stays readable.
func DefaultMemoryLimitBytes(hostBytes int64) int64 {
	ceiling := int64(DefaultMemoryLimitMiB) << 20
	if hostBytes <= 0 {
		return ceiling
	}
	capped := int64(float64(hostBytes) * hostMemoryCapFraction)
	if capped <= 0 || capped >= ceiling {
		return ceiling
	}
	const mib = int64(1) << 20
	return capped &^ (mib - 1)
}

// EffectiveMemoryLimitRequestWithHost returns the operator's explicit value
// when one was supplied, otherwise the host-bounded built-in default. The
// host is a parameter so this rule is testable on any machine.
func EffectiveMemoryLimitRequestWithHost(raw string, hostBytes int64) string {
	if s := strings.TrimSpace(raw); s != "" {
		return s
	}
	return strconv.FormatInt(DefaultMemoryLimitBytes(hostBytes)>>20, 10) + "MiB"
}

// EffectiveMemoryLimitRequest is the production entry point: it fills in the
// default when the operator did not set 9ROUTERX_GOMEMLIMIT.
func EffectiveMemoryLimitRequest(raw string) string {
	return EffectiveMemoryLimitRequestWithHost(raw, hostMemoryBytes())
}

// hostMemoryBytes reads the tightest memory ceiling visible on this host.
// Containers are handled first: a cgroup limit is stricter than the machine's
// physical RAM, and the gateway must fit inside the container. Everything is
// best-effort — an unknown size falls back to the fixed 1800 MiB ceiling.
func hostMemoryBytes() int64 {
	var host int64
	if data, err := os.ReadFile("/proc/meminfo"); err == nil {
		host = memInfoTotalBytes(data)
	}
	for _, path := range []string{
		"/sys/fs/cgroup/memory.max",
		"/sys/fs/cgroup/memory/memory.limit_in_bytes",
	} {
		data, err := os.ReadFile(path) //#nosec G304 -- path is one of the fixed /proc and /sys memory files
		if err != nil {
			continue
		}
		if limit := cgroupMemoryBytes(data); limit > 0 && (host <= 0 || limit < host) {
			host = limit
		}
	}
	return host
}

// memInfoTotalBytes parses the MemTotal line of /proc/meminfo (kB).
func memInfoTotalBytes(data []byte) int64 {
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "MemTotal:" {
			continue
		}
		kb, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || kb <= 0 {
			return 0
		}
		return kb << 10
	}
	return 0
}

// cgroupMemoryBytes parses a cgroup memory limit file. "max" (cgroup v2) and
// the very large sentinel used by cgroup v1 both mean "no limit".
func cgroupMemoryBytes(data []byte) int64 {
	s := strings.TrimSpace(string(data))
	if s == "" || s == "max" {
		return 0
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	// cgroup v1 writes a near-64-bit sentinel for an unlimited group.
	if n > (int64(1) << 62) {
		return 0
	}
	return n
}

// MemoryLimitFromEnvOrFile returns 9ROUTERX_GOMEMLIMIT from the process
// environment, else from the .env next to the executable or the working
// directory. It deliberately returns the raw request (empty when unset);
// EffectiveMemoryLimitRequest applies the built-in default.
func MemoryLimitFromEnvOrFile() string {
	if raw := strings.TrimSpace(os.Getenv("9ROUTERX_GOMEMLIMIT")); raw != "" {
		return raw
	}
	for _, path := range envFileCandidates() {
		if _, err := os.Stat(path); err != nil {
			continue
		}
		v := viper.New()
		v.SetConfigFile(path)
		v.SetConfigType("env")
		if err := v.ReadInConfig(); err != nil {
			continue
		}
		if raw := strings.TrimSpace(v.GetString("9ROUTERX_GOMEMLIMIT")); raw != "" {
			return raw
		}
	}
	return ""
}

// LoadConfig loads the configuration from environment variables, .env file, and platform defaults using Viper.
func LoadConfig() *Config {
	return LoadConfigFromViper(NewViper())
}

// LoadConfigFromViper builds *Config using the given Viper instance.
func LoadConfigFromViper(v *viper.Viper) *Config {
	if v == nil {
		v = NewViper()
	}
	host := strings.TrimSpace(v.GetString("HOST"))
	if host == "" {
		host = strings.TrimSpace(v.GetString("BIND_ADDR"))
	}

	port := v.GetInt("PORT")
	if port <= 0 {
		port = DefaultPort // Default port (unified port)
	}

	dataDir := v.GetString("DATA_DIR")
	if dataDir == "" {
		dataDir = ResolveDataDir()
	}

	// Ensure the base data directory exists
	if err := os.MkdirAll(dataDir, constants.FilePermDir); err != nil {
		log.Warn("config", "create data dir failed", "dir", dataDir, "error", err)
	}

	// Database file: DB_PATH overrides default DATA_DIR/db/data.sqlite
	dbPath := v.GetString("DB_PATH")
	if dbPath == "" {
		dbPath = filepath.Join(dataDir, "db", "data.sqlite")
	} else if fi, err := os.Stat(dbPath); err == nil && fi.IsDir() {
		if _, err := os.Stat(filepath.Join(dbPath, "db", "data.sqlite")); err == nil {
			dbPath = filepath.Join(dbPath, "db", "data.sqlite")
		} else if _, err := os.Stat(filepath.Join(dbPath, "data.sqlite")); err == nil {
			dbPath = filepath.Join(dbPath, "data.sqlite")
		} else if _, err := os.Stat(filepath.Join(dbPath, "9router.db")); err == nil {
			dbPath = filepath.Join(dbPath, "9router.db")
		} else {
			dbPath = filepath.Join(dbPath, "db", "data.sqlite")
		}
	}

	// INITIAL_PASSWORD has no hardcoded default — an empty value forces the
	// operator to set one explicitly rather than shipping a known password.
	initialPassword := v.GetString("INITIAL_PASSWORD")
	if initialPassword == sampleInitialPassword {
		log.Warn("config", "INITIAL_PASSWORD is the placeholder from .env.example; treating it as unset")
		initialPassword = ""
	}

	rtkEnabled := v.GetBool("RTK_ENABLED")
	cavemanEnabled := v.GetBool("CAVEMAN_ENABLED")
	ponytailEnabled := v.GetBool("PONYTAIL_ENABLED")
	adhdEnabled := v.GetBool("ADHD_ENABLED")
	enableWebExecutors := v.GetBool("ENABLE_WEB_EXECUTORS")
	enableA2A := v.GetBool("ROUTERX_ENABLE_A2A")
	enableTLSStealth := v.GetBool("ROUTERX_TLS_STEALTH")
	seatAttemptBudgetMs := v.GetInt("SEAT_ATTEMPT_BUDGET_MS")
	proxyHealthSweeper := v.GetBool("PROXY_HEALTH_SWEEPER")
	proxyHealthInterval := 30 * time.Minute
	if d, err := time.ParseDuration(v.GetString("PROXY_HEALTH_INTERVAL")); err == nil && d > 0 {
		proxyHealthInterval = d
	}
	proxyHealthThreshold := v.GetInt("PROXY_HEALTH_THRESHOLD")
	if proxyHealthThreshold < 1 {
		proxyHealthThreshold = 3
	}

	return &Config{
		Host:                 host,
		Port:                 port,
		DatabasePath:         dbPath,
		JWTSecret:            loadJWTSecret(v, dataDir),
		InitialPassword:      initialPassword,
		RTKEnabled:           rtkEnabled,
		CavemanEnabled:       cavemanEnabled,
		PonytailEnabled:      ponytailEnabled,
		ADHDEnabled:          adhdEnabled,
		EnableWebExecutors:   enableWebExecutors,
		FreeMilkEnabled:      v.GetBool("FREEMILK_ENABLED"),
		EnableA2A:            enableA2A,
		EnableTLSStealth:     enableTLSStealth,
		SeatAttemptBudgetMs:  seatAttemptBudgetMs,
		ProxyHealthSweeper:   proxyHealthSweeper,
		ProxyHealthInterval:  proxyHealthInterval,
		ProxyHealthThreshold: proxyHealthThreshold,
		portRaw:              strings.TrimSpace(v.GetString("PORT")),
		dataDir:              dataDir,
	}
}

// Validate rejects operator-supplied settings the server cannot honor without
// quietly becoming a different deployment than the one the operator described.
// LoadConfig's silent fallbacks exist for the short-lived CLI helpers (menu,
// tray, status) that only want a port number; the server itself must instead
// stop and say which variable is wrong, so a typo'd PORT cannot quietly boot
// the gateway on the default port or a db directory cannot silently fail to exist.
//
// Each error names the variable and the fix, and is meant to be printed as a
// single line — no stack, no dependency-graph dump.
func (c *Config) Validate() error {
	if raw := c.portRaw; raw != "" {
		port, err := strconv.Atoi(raw)
		if err != nil {
			return fmt.Errorf("invalid PORT %q: must be a number between 1 and 65535 — unset PORT (or remove it from .env) to use the default %d", raw, DefaultPort)
		}
		// Treat any value <= 0 as unset: LoadConfigFromViper already falls
		// back to DefaultPort for port <= 0, so rejecting it here would
		// contradict the loader and break operators whose environment carries
		// PORT=0 (a common default in container images).
		if port > 0 && (port < 1 || port > 65535) {
			return fmt.Errorf("invalid PORT %d: must be between 1 and 65535 — unset PORT (or remove it from .env) to use the default %d", port, DefaultPort)
		}
	}

	if fi, err := os.Stat(c.dataDir); err == nil && !fi.IsDir() {
		return fmt.Errorf("invalid DATA_DIR %q: the path exists as a file — set DATA_DIR to a directory path", c.dataDir)
	}
	if err := os.MkdirAll(c.dataDir, constants.FilePermDir); err != nil {
		return fmt.Errorf("invalid DATA_DIR %q: cannot create the directory (%w) — set DATA_DIR to a writable directory path", c.dataDir, err)
	}
	return nil
}

// ValidateEnvFile reports whether the .env the server is about to load can
// actually be parsed. NewViperWithFile only warns on a parse failure and then
// proceeds with every setting in the file silently discarded — an operator
// whose .env has one broken line boots on the default port with no
// INITIAL_PASSWORD and no data dir they chose. The server calls this before
// boot so the file is either honored or refused, never half-read.
//
// A missing file is fine: env vars and defaults carry the configuration then.
func ValidateEnvFile(path string) error {
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	v := viper.New()
	v.SetConfigFile(path)
	v.SetConfigType("env")
	if err := v.ReadInConfig(); err != nil {
		return fmt.Errorf("invalid config file %s: %w — fix or remove the file; while it cannot be parsed, none of its settings apply", path, err)
	}
	return nil
}

// minJWTSecretBytes is the minimum length for an operator-set JWT_SECRET. A
// value shorter than 128 bits is rejected and a strong random secret generated
// instead (F-J1). 128 bits keeps trivially weak values ("secret", "123456") out
// while not breaking an operator who deliberately set a longer secret.
const minJWTSecretBytes = 16

// The placeholder values once shipped in .env.example. An operator who copied
// the sample unchanged would deploy a published signing key and password, so
// they are treated as unset (F-e48df6ae07).
const (
	sampleJWTSecret       = "change-me-to-a-long-random-secret"
	sampleInitialPassword = "change-me"
)

func loadJWTSecret(v *viper.Viper, dataDir string) string {
	var secret string
	if v != nil {
		secret = v.GetString("JWT_SECRET")
	}
	if secret == "" {
		secret = os.Getenv("JWT_SECRET")
	}
	// F-J1: an operator-set secret below the 128-bit floor is rejected, so a weak
	// value like "secret" or "123456" cannot be used verbatim for token signing.
	if secret != "" {
		switch {
		case secret == sampleJWTSecret:
			log.Warn("config", "JWT_SECRET is the placeholder from .env.example; ignoring it and generating a strong random secret")
			// Fall through to generate a strong random secret (and persist it).
		case len(secret) < minJWTSecretBytes:
			log.Warn("config", "JWT_SECRET is shorter than the 128-bit minimum; ignoring it and generating a strong random secret", "length", len(secret))
			// Fall through to generate a strong random secret (and persist it).
		default:
			return secret
		}
	}

	secretFile := filepath.Join(dataDir, "jwt-secret")
	data, err := os.ReadFile(secretFile)
	if err == nil {
		return string(data)
	}

	// Generate 32 cryptographically secure random bytes
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		log.Error("config", "crypto/rand failed to generate JWT secret; refusing to fall back to a static secret", "error", err)
		return ""
	}

	generated := hex.EncodeToString(bytes)
	if err := os.WriteFile(secretFile, []byte(generated), constants.FilePermKey); err != nil {
		log.Warn("config", "write JWT secret failed", "file", secretFile, "error", err)
	}
	return generated
}
