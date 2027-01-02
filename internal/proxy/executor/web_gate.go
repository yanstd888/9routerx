// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync/atomic"

	"github.com/yanstd888/9routerx/internal/handlerutil"
)

var webExecutorsGloballyEnabled atomic.Bool

// SetWebExecutorsEnabled controls the runtime master switch for web executors.
func SetWebExecutorsEnabled(v bool) {
	webExecutorsGloballyEnabled.Store(v)
}

// WebExecutorsEnabled reports whether grey-zone web session executors are permitted to run.
// Default is false (OFF). Three sources, env wins two ways: ENABLE_WEB_EXECUTORS=true
// forces it on, =false is the operator kill-switch, and with no env the stored
// setting (seeded from config only when the env is explicit) decides.
func WebExecutorsEnabled() bool {
	env := strings.ToLower(strings.TrimSpace(os.Getenv("ENABLE_WEB_EXECUTORS")))
	switch env {
	case "true", "1":
		return true
	case "false", "0":
		return false
	}
	return webExecutorsGloballyEnabled.Load()
}

// webExecutorsEnvExplicit reports whether ENABLE_WEB_EXECUTORS carries a real value.
func webExecutorsEnvExplicit() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("ENABLE_WEB_EXECUTORS"))) {
	case "true", "1", "false", "0":
		return true
	}
	return false
}

// SeedWebExecutorsFromEnv applies the config value to the runtime gate only
// when the env is explicit. Startup order matters: the stored setting is
// restored first (NewChatHandler), so an unconditional seed here would
// overwrite the dashboard toggle on every restart.
func SeedWebExecutorsFromEnv(configured bool) {
	if !webExecutorsEnvExplicit() {
		return
	}
	SetWebExecutorsEnabled(configured)
}

// CheckWebExecutorAllowed checks if web executors are permitted, writing an HTTP 403 error if blocked.
func CheckWebExecutorAllowed(w http.ResponseWriter, provider string) bool {
	if !WebExecutorsEnabled() {
		handlerutil.WriteJSONErrorCode(w, http.StatusForbidden, "web_executors_disabled",
			fmt.Sprintf("%s web session executor is disabled by policy (enable Web Executors globally in the dashboard, or set ENABLE_WEB_EXECUTORS=true)", provider))
		return false
	}
	return true
}

var claudeWebEnabled atomic.Bool

// SetClaudeWebEnabled controls the claude-web master switch from the stored
// settings and the config. The env var below overrides both directions.
func SetClaudeWebEnabled(v bool) {
	claudeWebEnabled.Store(v)
}

// ClaudeWebEnabled reports whether the unofficial claude.ai lane may run.
// Default is false (OFF): it violates Anthropic's terms of service and the
// endpoints are unverified. CLAUDE_WEB_ENABLED=true forces it on regardless
// of the stored setting, CLAUDE_WEB_ENABLED=false is the operator kill-switch
// that wins over the toggle.
func ClaudeWebEnabled() bool {
	env := strings.ToLower(strings.TrimSpace(os.Getenv("CLAUDE_WEB_ENABLED")))
	switch env {
	case "true", "1":
		return true
	case "false", "0":
		return false
	}
	return claudeWebEnabled.Load()
}

// ClaudeWebAllowed reports whether the claude-web lane is permitted. It does
// not write: the caller returns an UpstreamError the fallback ladder may retry
// on the same ResponseWriter, so a body written here would be appended to.
func ClaudeWebAllowed() bool {
	return ClaudeWebEnabled()
}

var musatWebEnabled atomic.Bool

// SetMusatWebEnabled controls the musat-web master switch from the stored
// settings. MUSE_WEB_ENABLED overrides both directions.
func SetMusatWebEnabled(v bool) {
	musatWebEnabled.Store(v)
}

// MusatWebEnabled reports whether the unofficial muse.ai lane may run. Default
// false (OFF): it automates a consumer web app and violates its terms.
// MUSE_WEB_ENABLED=true forces it on, =false is the operator kill-switch.
func MusatWebEnabled() bool {
	env := strings.ToLower(strings.TrimSpace(os.Getenv("MUSE_WEB_ENABLED")))
	switch env {
	case "true", "1":
		return true
	case "false", "0":
		return false
	}
	return musatWebEnabled.Load()
}

// CheckMusatWebAllowed checks if the musat-web lane is permitted, writing an
// HTTP 403 error if blocked.
func CheckMusatWebAllowed(w http.ResponseWriter, provider string) bool {
	if !MusatWebEnabled() {
		handlerutil.WriteJSONErrorCode(w, http.StatusForbidden, "muse_web_disabled",
			fmt.Sprintf("%s is disabled by policy (unofficial provider; set MUSE_WEB_ENABLED=true to enable)", provider))
		return false
	}
	return true
}
