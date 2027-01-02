// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/subtle"
	"database/sql"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/yanstd888/9routerx/internal/auth"
	"github.com/yanstd888/9routerx/internal/budget"
	"github.com/yanstd888/9routerx/internal/config"
	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/handlers/chat"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/keikey"
	"github.com/yanstd888/9routerx/internal/log"
	"github.com/yanstd888/9routerx/internal/middleware"
	"github.com/yanstd888/9routerx/internal/piivault"
	"github.com/yanstd888/9routerx/internal/proxy"
	"github.com/yanstd888/9routerx/internal/proxy/executor"
	"github.com/yanstd888/9routerx/internal/thinking"
	"github.com/yanstd888/9routerx/internal/updater"
)

// Dashboard client headers, matching the Next dashboard settings/database route.
const (
	cliTokenHeader  = "x-9r-cli-token"
	passwordHeader  = "x-9r-password"
	proxyDefaultURL = "https://google.com/"
	proxyMaxTimeout = 30 * time.Second
	proxyTimeout    = 8 * time.Second
	// defaultInitialPassword mirrors upstream DEFAULT_PASSWORD ("123456"):
	// accepted when no bcrypt hash is stored and INITIAL_PASSWORD is unset.
	defaultInitialPassword = "123456"
	// maxImportJSONBytes caps the database payload read out of an uploaded zip
	// (F-D1). The zip header's declared uncompressed size is checked against this
	// BEFORE opening the entry, so a ~10MB body cannot expand to 64MB in one
	// allocation.
	maxImportJSONBytes = int64(32) << 20
)

// protectedSettingKeys may never be written by the dashboard client — matches
// Next's PROTECTED_SETTING_KEYS (the hashed password lives in settings too).
var protectedSettingKeys = []string{"password", "mitmSudoEncrypted"}

// authSettingKeys change who can reach the dashboard, so a scoped access token
// may only write them with the admin scope: a write token that could flip
// requireLogin off, replace the TOTP enrollment or rewrite the OIDC settings
// would turn its limited grant into the whole install.
var authSettingKeys = []string{
	"requireLogin", "authMode", "ssoType", "totp",
	"oidcIssuerUrl", "oidcClientId", "oidcClientSecret",
	"samlEntryPoint", "samlCert",
	// AZ-02: the password-change path (newPassword/currentPassword) is the
	// other way to take over the dashboard from a write token; it is admin-only
	// exactly like the auth keys above.
	"newPassword", "currentPassword",
	// Session-revival and host-trust switches (M-01): reviving revoked
	// sessions, opening provider URLs to the LAN, and the tunnel credentials.
	"sessionRevokedBefore", "allowPrivateProviderURLs",
	"tunnelToken", "tunnelCfApiToken", "tailscaleAuthKey", "proxyUrl",
}

// scopedWriteSettingKeys is the allowlist of settings a non-admin dashboard
// access token (write scope) may change (M-01). Everything else — including
// keys added later — is admin-only by default, so a forgotten entry fails
// closed instead of granting a write token control of the host.
var scopedWriteSettingKeys = map[string]bool{
	"fallbackStrategy": true, "stickyRoundRobinLimit": true, "forceFallback": true,
	"comboStrategy": true, "comboStickyRoundRobinLimit": true, "comboStrategies": true,
	"comboCapabilityGrouping": true, "providerStrategies": true, "providerThinking": true,
	"providerOverrides": true, "capacityAdapter": true,
	"rtkEnabled": true, "rtkMode": true, "rtkIntensity": true, "rtkMaxLines": true,
	"rtkMaxChars": true, "rtkDeduplicate": true, "rtkCategories": true, "rtkFilters": true,
	"rtkRawRetention": true,
	"cavemanEnabled":  true, "cavemanMode": true, "cavemanLevel": true,
	"cavemanAutoClarity": true, "cavemanLanguage": true, "cavemanInputMode": true,
	"cavemanPreserveKeywords": true,
	"ponytailEnabled":         true, "ponytailLevel": true, "adhdEnabled": true, "adhdLevel": true,
	"antislopLevel":   true,
	"headroomEnabled": true, "headroomUrl": true, "headroomCodeAware": true,
	"headroomKompress": true, "headroomTimeoutMs": true,
	"semanticCacheEnabled": true, "semanticCacheTTL": true, "semanticCacheMaxEntries": true,
	"enableObservability": true, "observabilityMode": true, "disablePayloadTruncation": true, "retentionDays": true,
	"maxRequestRecords": true, "usageHistoryRetentionDays": true,
	"displayCurrency": true, "navVisibility": true, "hiddenModels": true,
	"watermarkEnabled": true, "watermarkText": true, "watermarkStripProviders": true,
	"systemPromptEnabled": true, "systemPromptPrefix": true, "systemPromptSuffix": true,
	"defaultRpm": true, "defaultTpm": true, "defaultConcurrency": true,
	"rateWindowSeconds":      true,
	"providerMaxConcurrency": true, "providerMaxQueue": true,
	"quotaWaitEnabled": true, "quotaWaitMaxSeconds": true,
	"contextWindowFallbackEnabled": true, "weightedCredentialScheduling": true,
	"reversibleCompaction": true, "seatAttemptBudgetMs": true, "statuslineEnabled": true,
	"uptimeKumaEnabled": true, "uptimeKumaPushUrl": true, "uptimeKumaInterval": true,
	"proxyHarvestEnabled": true, "proxyHarvestTarget": true, "proxyHarvestLoopMinutes": true,
	"freemilkEnabled": true, "webExecMaxReqPerMin": true,
}

// callerMayWriteAuthSettings reports whether the request may change
// authSettingKeys. A session, the CLI token or the open-install caller carries
// no access token; the admin scope is the session's equal.
func callerMayWriteAuthSettings(repo *db.Repo, r *http.Request) bool {
	scope, ok := middleware.AccessTokenScope(repo, r)
	return !ok || scope == db.DashboardTokenScopeAdmin
}

// validateAuthModeUpdate refuses switching to SSO auth modes at save time.
// This build has no OIDC/SAML login flow (settings, metadata and connection
// tests only), so authMode=sso/oidc/saml would disable the only working
// login and lock the operator out. Password mode (and an absent key) stays
// valid; a legacy stored sso value fails safe at login instead
// (ssoPasswordDisabled), and resubmitting that same stored value unchanged
// (the profile page round-trips it with every save) must not block
// unrelated settings.
func validateAuthModeUpdate(updates, current map[string]any) error {
	v, ok := updates["authMode"]
	if !ok {
		return nil
	}
	mode, _ := v.(string)
	normalized := strings.ToLower(strings.TrimSpace(mode))
	switch normalized {
	case "", "password":
		return nil
	case "sso", "oidc", "saml":
		if stored, _ := current["authMode"].(string); strings.ToLower(strings.TrimSpace(stored)) == normalized {
			return nil
		}
		return fmt.Errorf("authMode %q is not supported: SSO login is not implemented in this build and would lock out password login; keep authMode=password", mode)
	default:
		return fmt.Errorf("authMode %q is not a known auth mode", mode)
	}
}

// writePlainError answers with Next's flat { error: "message" } shape instead of
// the OpenAI-style envelope, because the dashboard UI reads data.error as text.
func writePlainError(w http.ResponseWriter, status int, message string) {
	handlerutil.WriteJSON(w, status, map[string]any{"error": message})
}

// secretSettingKeys are stripped from responses so credentials never leave the
// server (Next strips password + oidcClientSecret from GET /api/settings).
var secretSettingKeys = []string{"password", "oidcClientSecret", "jwtSecret"}

// exportSecretSettingKeys are stripped from the JSON export only (M-03): the
// TOTP enrollment (secret + backup-code hashes) is 2FA material, and the
// tunnel / Cloudflare / Tailscale credentials are host credentials a config
// export must not carry. GET /api/settings keeps its own sanitiser for them.
var exportSecretSettingKeys = []string{"totp", "tunnelToken", "tunnelCfApiToken", "tailscaleAuthKey"}

// importFormatVersion is the export payload format this build reads.
const importFormatVersion = 1

// importSectionKeys are the sections an export payload can carry. A payload
// with none of them is not a 9RouterX export and is refused before any wipe.
var importSectionKeys = []string{
	"settings", "providerConnections", "providerNodes", "proxyPools", "apiKeys",
	"combos", "modelAliases", "customModels", "mitmAlias", "pricing", "connectionSecrets",
}

// HandleGetSettings handles GET /api/settings.
// Reads raw settings data map minus secret keys, mirroring the Next dashboard.
func (h *DashboardHandler) HandleGetSettings(w http.ResponseWriter, r *http.Request) {
	raw, err := h.Repo.GetSettingsRaw()
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, sanitizeSettings(raw))
}

// HandleUpdateSettings handles PUT/PATCH /api/settings.
// Password changes are hashed here so the plaintext never reaches storage.
func (h *DashboardHandler) HandleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "failed to read body")
		return
	}
	defer func() { _ = r.Body.Close() }()

	var updates map[string]any
	if err := json.Unmarshal(body, &updates); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if updates == nil {
		updates = map[string]any{}
	}

	// Authentication-critical settings are the admin scope's to write; refuse
	// before anything (a password change included) is persisted.
	if !callerMayWriteAuthSettings(h.Repo, r) {
		for _, key := range authSettingKeys {
			if _, ok := updates[key]; ok {
				handlerutil.WriteJSONErrorCode(w, http.StatusForbidden, "forbidden", "Admin scope required to change "+key)
				return
			}
		}
	}

	// M-01: a scoped access token writes only allowlisted operator settings;
	// anything else is admin-only by default. Sessions, the CLI token and the
	// open-install caller carry no access token and are untouched.
	if scope, ok := middleware.AccessTokenScope(h.Repo, r); ok && scope != db.DashboardTokenScopeAdmin {
		for key := range updates {
			if !scopedWriteSettingKeys[key] {
				handlerutil.WriteJSONErrorCode(w, http.StatusForbidden, "forbidden", "Token scope does not allow changing setting "+key)
				return
			}
		}
	}

	// Password change carries current/new instead of a direct `password` write.
	if _, wantsPasswordChange := updates["newPassword"]; wantsPasswordChange {
		newPassword, _ := updates["newPassword"].(string)
		currentPassword, _ := updates["currentPassword"].(string)
		delete(updates, "currentPassword")
		delete(updates, "newPassword")
		if newPassword == "" {
			handlerutil.WriteJSONError(w, http.StatusBadRequest, "newPassword is required")
			return
		}
		if err := h.changeDashboardPassword(currentPassword, newPassword); err != nil {
			handlerutil.WriteJSONError(w, http.StatusUnauthorized, err.Error())
			return
		}
		// The rotation revoked every earlier session, this caller's included:
		// hand it a fresh cookie so the dashboard it is using stays usable.
		if token, err := auth.Sign(auth.Secret(), time.Now()); err == nil {
			auth.SetCookie(w, r, token)
		}
	} else {
		delete(updates, "currentPassword")
		delete(updates, "newPassword")
	}

	for _, key := range protectedSettingKeys {
		if _, ok := updates[key]; ok {
			handlerutil.WriteJSONError(w, http.StatusBadRequest, "setting "+key+" is read-only")
			return
		}
	}

	if err := validateAuthModeUpdate(updates, settingsOrEmpty(h)); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := validateProviderThinking(updates["providerThinking"]); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	normalizeProviderThinking(updates)

	if err := validateNumericSettings(updates); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Feature Visibility stores sidebar ids, so the payload is normalized here:
	// the sidebar must never receive an id it cannot address (navvisibility.go).
	applyNavVisibilityUpdate(updates)
	// Display currency stores a code plus a rate table, so the payload is
	// normalized here: a cost surface must never read a NaN rate (currency.go).
	applyDisplayCurrencyUpdate(updates)
	applyClaudeWebEnabledUpdate(updates)
	applyRetryAttemptCapsUpdate(updates)
	applyContextGuardUpdate(updates)
	applyBudgetBreachModeUpdate(updates)
	applySessionAffinityUpdate(updates)
	applyAccountsBlacklistTTLUpdate(updates)
	applyKeysAutopruneTTLUpdate(updates)
	applyToolLoopWatchUpdate(updates)

	// Auto-ping schedules are merged against the stored value rather than
	// written through: a client that sends only `connections` would otherwise
	// delete every schedule, and one that sends only `schedules` would wipe
	// every switch. Refused here, before the write, so a bad payload leaves
	// the settings row untouched.
	if err := h.mergeAutoPingSchedules(updates); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	// Write-ahead audit: the entry records WHICH settings keys the write
	// touches, before it happens — never their values, which can carry
	// credentials. The before side is read from the stored row so an auditor
	// can see which of them existed.
	current, _ := h.Repo.GetSettingsRaw()
	h.recordAudit(r, AuditActionUpdateSettings, "",
		map[string]any{"keys": auditSettingsKeys(current)},
		map[string]any{"keys": auditSettingsKeys(updates)})
	// Merge provider PATCHes and combo edits under the settings write lock.
	if err := h.Repo.UpdateDashboardSettings(updates, r.Method == http.MethodPatch); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	// FASE 10.3: a global hidden-models write rides this partial update. The
	// chat-side visibility filter caches merged lists for 30s, so the cached
	// value must go now — the operator just hid a model, and the next request
	// must already see it gone.
	if _, touched := updates["hiddenModels"]; touched {
		chat.InvalidateHiddenModelsCache()
	}

	// Watermark footer: drop the cached snapshot so a text/toggle change is
	// live on the next chat-completion response (the 5s TTL would otherwise
	// serve the old footer).
	if _, touched := updates["watermarkEnabled"]; touched {
		middleware.InvalidateWatermark()
	}
	if _, touched := updates["watermarkText"]; touched {
		middleware.InvalidateWatermark()
	}
	if _, touched := updates["watermarkStripProviders"]; touched {
		middleware.InvalidateWatermark()
	}

	// Provider admission gate: the live controller keeps the bounds it was
	// built with, so a concurrency/queue change is pushed to it here rather
	// than waiting for a restart.
	if _, touched := updates["providerMaxConcurrency"]; touched {
		h.applyAdmissionSettings()
	}
	if _, touched := updates["providerMaxQueue"]; touched {
		h.applyAdmissionSettings()
	}

	// "Check updates" is live, not next-boot: the engine's runtime flag flips
	// here (updater.SetCheckEnabled) so a ticker already sleeping on a 6h tick
	// honors the toggle without a restart. Boot reads the same flag from the
	// stored settings (internal/app/server.go).
	if v, touched := updates["updateCheckEnabled"]; touched {
		if b, ok := v.(bool); ok {
			updater.SetCheckEnabled(b)
		}
	}

	h.refreshTokenSaver()

	updated, err := h.Repo.GetSettingsRaw()
	if err != nil {
		handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok"})
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, sanitizeSettings(updated))
}

// refreshTokenSaver republishes the stored token-saver policy (RTK mode and
// intensity, Headroom settings) to the live config. Used after writes that
// bypass the settings handler's own update: a history rollback.
func (h *DashboardHandler) refreshTokenSaver() {
	if h.TokenSaver == nil {
		return
	}
	if s, err := h.Repo.GetSettings(); err == nil && s != nil {
		h.TokenSaver.UpdateFromSettings(s)
	}
}

// HandleExportDatabase handles GET /api/settings/database (backup download).
//
// A dashboard session authorizes this on its own, the same way every other
// dashboard read does. Demanding the re-typed password header as well meant the
// download only worked for a caller able to set a custom header, so a plain
// browser link — or any instance reached through a reverse proxy that strips
// it — was refused with 401 and the export looked permanently blocked (issue #47).
// The password header stays as the step-up path for a script that already has it.
//
// The payload is shipped as pretty-printed JSON with a download filename, the
// way upstream answers the profile page's export button, so a saved backup is
// readable without unzipping it (issue #160). Import still accepts both the JSON
// download and the older .zip archives.
func (h *DashboardHandler) HandleExportDatabase(w http.ResponseWriter, r *http.Request) {
	if !h.exportAuthorized(r) {
		writePlainError(w, http.StatusUnauthorized, "Invalid password")
		return
	}

	payload, err := h.exportDatabase(r.Context())
	if err != nil {
		writePlainError(w, http.StatusInternalServerError, "Failed to export database")
		return
	}

	nowStr := time.Now().Format("2006-01-02")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="9routerx-backup-%s.json"`, nowStr))
	// The body is the whole credential store, so no cache may keep it: without
	// an explicit directive a shared proxy could replay it to another caller.
	noStore(w)
	handlerutil.WriteJSONIndented(w, http.StatusOK, payload)
}

// HandleImportDatabase handles POST /api/settings/database (backup restore).
func (h *DashboardHandler) HandleImportDatabase(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "failed to read body")
		return
	}
	defer func() { _ = r.Body.Close() }()

	var payload map[string]any

	// Support zip archives (PK\x03\x04 header)
	if len(body) >= 4 && body[0] == 'P' && body[1] == 'K' && body[2] == 3 && body[3] == 4 {
		zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
		if err != nil {
			writePlainError(w, http.StatusBadRequest, "Invalid zip archive")
			return
		}
		var jsonBytes []byte
		for _, f := range zr.File {
			if strings.HasSuffix(strings.ToLower(f.Name), ".json") {
				// F-D1: reject the entry BEFORE allocating, using the size the zip
				// header already declares. A ~10MB body could otherwise expand to
				// 64MB in one allocation (a 6.4x memory spike per request).
				if uint64(f.UncompressedSize64) > uint64(maxImportJSONBytes) {
					writePlainError(w, http.StatusBadRequest, "Database payload inside zip is too large")
					return
				}
				rc, err := f.Open()
				if err != nil {
					continue
				}
				jsonBytes, _ = io.ReadAll(io.LimitReader(rc, maxImportJSONBytes+1))
				_ = rc.Close()
				break
			}
		}
		if len(jsonBytes) == 0 {
			writePlainError(w, http.StatusBadRequest, "No json file found inside zip archive")
			return
		}
		if err := json.Unmarshal(jsonBytes, &payload); err != nil || payload == nil {
			writePlainError(w, http.StatusBadRequest, "Invalid database payload inside zip")
			return
		}
	} else {
		if err := json.Unmarshal(body, &payload); err != nil || payload == nil {
			writePlainError(w, http.StatusBadRequest, "Invalid database payload")
			return
		}
	}

	password, _ := payload["password"].(string)
	delete(payload, "password")

	if !trustedRequest(r) &&
		!h.stepUpPasswordAccepted(r, password) &&
		!h.stepUpPasswordAccepted(r, r.Header.Get(passwordHeader)) {
		writePlainError(w, http.StatusUnauthorized, "Invalid password")
		return
	}

	if err := validateImportPayload(payload); err != nil {
		writePlainError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := validateImportRows(payload); err != nil {
		writePlainError(w, http.StatusBadRequest, err.Error())
		return
	}

	dryRun := isDryRun(r)
	// F-04: a real import takes a VACUUM INTO snapshot first and reports the
	// path, so a wrong file is recoverable even after the wipe commits.
	snapshot := ""
	if !dryRun {
		snap, snapErr := h.preImportSnapshot(r.Context())
		if snapErr != nil {
			writePlainError(w, http.StatusInternalServerError, "pre-import snapshot failed: "+snapErr.Error())
			return
		}
		snapshot = snap
	}
	report, err := h.importDatabase(r.Context(), payload, dryRun)
	if err != nil {
		writePlainError(w, http.StatusBadRequest, err.Error())
		return
	}
	if snapshot != "" {
		report["snapshot"] = snapshot
	}

	// upstream re-applies the outbound proxy env here; the Go runtime has no
	// equivalent yet (no outboundProxyUrl handling), so nothing to re-apply.

	if dryRun {
		report["success"] = true
		report["dryRun"] = true
		handlerutil.WriteJSON(w, http.StatusOK, report)
		return
	}
	report["success"] = true
	handlerutil.WriteJSON(w, http.StatusOK, report)
}

// HandleProxyTest handles POST /api/settings/proxy-test: HEAD a test URL
// through the candidate proxy and report reachability + latency.
func (h *DashboardHandler) HandleProxyTest(w http.ResponseWriter, r *http.Request) {
	reqBytes, err := io.ReadAll(r.Body)
	if err != nil {
		writePlainError(w, http.StatusBadRequest, "failed to read body")
		return
	}
	var body struct {
		ProxyURL  string `json:"proxyUrl"`
		TestURL   string `json:"testUrl"`
		TimeoutMS int    `json:"timeoutMs"`
	}
	if err := json.Unmarshal(reqBytes, &body); err != nil {
		writePlainError(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	proxyURL := strings.TrimSpace(body.ProxyURL)
	if proxyURL == "" {
		handlerutil.WriteJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "proxyUrl is required"})
		return
	}
	parsed, err := url.Parse(proxyURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		handlerutil.WriteJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Invalid proxy URL: " + proxyURL})
		return
	}

	testURL := strings.TrimSpace(body.TestURL)
	if testURL == "" {
		testURL = proxyDefaultURL
	}

	// D2-FA-1 SSRF guard: the proxy-test handler must refuse to dial
	// loopback, RFC1918, link-local, cloud-metadata, or other reserved
	// addresses via the testURL field. The netguard predicate (shared with
	// the main SSRF posture in internal/proxy/ssrf.go) checks the literal
	// URL before the handler constructs the HTTP client — without this an
	// authenticated dashboard user can use the gateway as an SSRF pivot to
	// reach cloud metadata (169.254.169.254), RFC1918 hosts, and loopback
	// services through the configured proxy.
	if err := proxy.AssertDispatchURLAllowed(testURL, false); err != nil {
		handlerutil.WriteJSON(w, http.StatusForbidden, map[string]any{
			"ok":    false,
			"error": "testURL is not allowed: " + err.Error(),
		})
		return
	}

	timeout := proxyTimeout
	if body.TimeoutMS > 0 {
		timeout = time.Duration(body.TimeoutMS) * time.Millisecond
		if timeout > proxyMaxTimeout {
			timeout = proxyMaxTimeout
		}
	}

	tr := proxy.NewSafeTransportForProxy(parsed.String())
	client := &http.Client{
		Transport: tr,
		Timeout:   timeout,
	}
	started := time.Now()
	req, err := http.NewRequestWithContext(r.Context(), http.MethodHead, testURL, nil)
	if err != nil {
		handlerutil.WriteJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	req.Header.Set("User-Agent", "9Router")

	resp, err := client.Do(req)
	if err != nil {
		handlerutil.WriteJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)

	elapsedMs := time.Since(started).Milliseconds()
	ok := resp.StatusCode >= 200 && resp.StatusCode < 300
	if !ok {
		// Next reports the upstream status back so the UI can show it.
		handlerutil.WriteJSON(w, resp.StatusCode, map[string]any{"ok": false, "error": "Proxy test failed"})
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"status":     resp.StatusCode,
		"statusText": strings.TrimPrefix(resp.Status, " "),
		"url":        testURL,
		"elapsedMs":  elapsedMs,
	})
}

// changeDashboardPassword verifies currentPassword against the stored hash (or
// accepts an empty value on first-time set, plus the well-known "123456" the
// way Next's PATCH /api/settings does) and stores a bcrypt hash of the new
// one.
func (h *DashboardHandler) changeDashboardPassword(currentPassword, newPassword string) error {
	raw, err := h.Repo.GetSettingsRaw()
	if err != nil {
		return fmt.Errorf("read settings: %w", err)
	}
	if raw == nil {
		raw = map[string]any{}
	}
	hash, _ := raw["password"].(string)
	if hash != "" {
		if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(currentPassword)); err != nil {
			return errors.New("invalid current password")
		}
	} else {
		initial := config.LoadConfig().InitialPassword
		if initial == "" {
			initial = defaultInitialPassword
		}
		if currentPassword != "" && currentPassword != initial && currentPassword != defaultInitialPassword {
			return errors.New("invalid current password")
		}
	}

	hashed, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	// A rotation invalidates every session issued before it, so a stolen
	// cookie dies with the credential it was minted from. Persisted like
	// logout's floor, or a restart would resurrect the revoked tokens.
	floor := auth.RevokeSessionsAt(time.Now())
	return h.Repo.UpdateSettingsRaw(map[string]any{"password": string(hashed), "sessionRevokedBefore": floor})
}

// verifyDashboardPassword mirrors Next's verifyDashboardPassword: a stored
// bcrypt hash wins, otherwise INITIAL_PASSWORD wins, otherwise the well-known
// "123456" default (upstream DEFAULT_PASSWORD) is accepted.
func (h *DashboardHandler) verifyDashboardPassword(password string) bool {
	ok, _ := h.verifyDashboardPasswordErr(password)
	return ok
}

// verifyDashboardPasswordErr is verifyDashboardPassword with the storage error
// kept separate from a wrong password: callers that reserve a login attempt
// must release it on an infrastructure failure instead of counting a 503 as a
// failed credential.
func (h *DashboardHandler) verifyDashboardPasswordErr(password string) (bool, error) {
	if password == "" {
		return false, nil
	}
	if raw, err := h.Repo.GetSettingsRaw(); err != nil {
		log.Error("auth", "password verify settings read failed", "error", err)
		return false, fmt.Errorf("password verify settings read: %w", err)
	} else if hash, _ := raw["password"].(string); hash != "" {
		return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil, nil
	}
	initial := config.LoadConfig().InitialPassword
	if initial == "" {
		initial = defaultInitialPassword
	}
	return subtle.ConstantTimeCompare([]byte(initial), []byte(password)) == 1, nil
}

// trustedRequest reports whether the caller is a local CLI client, which the
// Next dashboard trusts without re-prompting for the password. The header
// value is checked against the derived machine token — never trusted by
// presence — so remote callers cannot bypass with an arbitrary value.
func trustedRequest(r *http.Request) bool {
	return auth.ValidCLIToken(r.Header.Get(cliTokenHeader))
}

// exportAuthorized gates the backup download. A dashboard session, the local
// CLI token, or a re-typed password (step-up) are the only ways in. The old
// `|| !auth.RequireLogin` branch let anyone who could reach the port download
// the whole database on a login-off install just by sending a dummy password
// header (M-02); the export stays locked even when the dashboard itself is open.
func (h *DashboardHandler) exportAuthorized(r *http.Request) bool {
	if trustedRequest(r) {
		return true
	}
	if h.stepUpPasswordAccepted(r, r.Header.Get(passwordHeader)) {
		return true
	}
	return auth.SessionValid(r)
}

// stepUpPasswordAccepted verifies a re-typed dashboard password on a
// password-header/body step-up path and applies the login route's remote
// gates: the well-known default is refused from a non-local caller, and a
// tunnel whose dashboard access is disabled is refused outright. Without them
// the step-up accepted the default password from anywhere, the one credential
// the login route already refuses remotely.
func (h *DashboardHandler) stepUpPasswordAccepted(r *http.Request, password string) bool {
	if password == "" {
		return false
	}
	// The step-up checks the same secret as /api/auth/login, so it shares that
	// route's per-client lockout: otherwise the login route stops guessing
	// after five failures while this one verifies bcrypt without limit.
	ip := auth.LoginClientIP(r)
	locked, _, cancelAttempt := auth.ReserveLoginAttemptCancelable(ip)
	if locked {
		return false
	}
	ok, err := h.verifyDashboardPasswordErr(password)
	if err != nil {
		cancelAttempt()
		return false
	}
	if !ok {
		return false
	}
	auth.RecordLoginSuccess(ip)
	raw := settingsOrEmpty(h)
	return !auth.TunnelLoginBlocked(r, raw) && !mustChangeDefaultPassword(r, raw)
}

// sanitizeSettings copies settings and drops secrets, exposing `hasPassword`
// the way the Next dashboard does.
// validateProviderThinking rejects a per-provider reasoning override whose
// mode is outside the allowed vocabulary. The mode reaches reasoning_effort on
// the wire, and a provider answers an unknown effort with a 400 — so a mode
// that cannot be honoured is refused at the boundary instead.
func validateProviderThinking(v any) error {
	if v == nil {
		return nil
	}
	pt, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("providerThinking must be an object")
	}
	for provider, entry := range pt {
		vm, ok := entry.(map[string]any)
		if !ok {
			return fmt.Errorf("providerThinking[%s] must be an object", provider)
		}
		mode, _ := vm["mode"].(string)
		if _, valid := thinking.NormalizeProviderThinkingMode(mode); !valid {
			return fmt.Errorf("providerThinking[%s].mode must be one of %s", provider, strings.Join(thinking.ProviderThinkingModes, ", "))
		}
	}
	return nil
}

// numericSettingKeys are the settings the dashboard writes as numbers.
//
// A value of another type is refused at the boundary: the reader coerces
// anything that is not a positive number to zero, and zero is "no limit" on
// the rate limiter. A quota written as a string would therefore read back as
// unlimited while the rate limiter stays on.
var numericSettingKeys = []string{
	"defaultRpm", "defaultTpm", "defaultConcurrency", "rateWindowSeconds",
	"retentionDays", "maxRequestRecords", "usageHistoryRetentionDays",
	"rtkMaxLines", "rtkMaxChars", "headroomTimeoutMs",
	"semanticCacheTTL", "semanticCacheMaxEntries",
	"stickyRoundRobinLimit", "comboStickyRoundRobinLimit",
	"proxyHarvestTarget", "proxyHarvestLoopMinutes",
	// Operator-facing numeric settings that gained a Settings UI: the
	// admission bounds, the quota-wait ceiling, the per-attempt seat budget
	// and the Uptime Kuma heartbeat interval.
	"providerMaxConcurrency", "providerMaxQueue", "quotaWaitMaxSeconds",
	"seatAttemptBudgetMs", "uptimeKumaInterval",
}

func validateNumericSettings(updates map[string]any) error {
	for _, key := range numericSettingKeys {
		v, ok := updates[key]
		if !ok || v == nil {
			continue
		}
		switch n := v.(type) {
		case float64:
			if math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || n != math.Trunc(n) {
				return fmt.Errorf("setting %s must be a non-negative whole number", key)
			}
		case int:
			if n < 0 {
				return fmt.Errorf("setting %s must be a non-negative whole number", key)
			}
		case int64:
			if n < 0 {
				return fmt.Errorf("setting %s must be a non-negative whole number", key)
			}
		default:
			return fmt.Errorf("setting %s must be a number", key)
		}
	}
	return nil
}

// normalizeProviderThinking rewrites the stored modes into the vocabulary the
// enforcement uses, so the dashboard echoes back the mode that is enforced
// rather than the spelling the operator typed.
func normalizeProviderThinking(updates map[string]any) {
	pt, ok := updates["providerThinking"].(map[string]any)
	if !ok {
		return
	}
	for _, entry := range pt {
		vm, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		mode, _ := vm["mode"].(string)
		if normalized, valid := thinking.NormalizeProviderThinkingMode(mode); valid {
			vm["mode"] = normalized
		}
	}
}

// sanitizeSettings copies settings and drops secrets, exposing `hasPassword`
// the way the Next dashboard does.
func sanitizeSettings(raw map[string]any) map[string]any {
	if raw == nil {
		raw = map[string]any{}
	}
	out := make(map[string]any, len(raw)+1)
	for k, v := range raw {
		out[k] = v
	}
	hasPassword := false
	if hash, ok := raw["password"].(string); ok && hash != "" {
		hasPassword = true
	}
	for _, key := range secretSettingKeys {
		delete(out, key)
	}
	sanitizeTOTPSetting(out)
	sanitizeNavVisibility(out)
	sanitizeDisplayCurrency(out)
	out["hasPassword"] = hasPassword
	return out
}

// sanitizeTOTPSetting keeps the enrollment state (enabled/enrolledAt) the
// dashboard may show but drops the shared secret and the backup-code hashes:
// GET /api/settings is admitted for a read-scoped token, and that blob is the
// second factor itself.
func sanitizeTOTPSetting(out map[string]any) {
	blob, ok := out["totp"].(map[string]any)
	if !ok {
		return
	}
	kept := make(map[string]any, len(blob))
	for k, v := range blob {
		switch k {
		case "secret", "backupCodes", "lastUsedStep":
			continue
		}
		kept[k] = v
	}
	out["totp"] = kept
}

// stripSecretSettings copies settings and drops every secret key, reusing
// secretSettingKeys so the list stays single-sourced. Unlike sanitizeSettings
// it adds no derived `hasPassword` field: the backup payload is read back by
// importDatabase, so it must carry stored settings only.
func stripSecretSettings(raw map[string]any) map[string]any {
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		out[k] = v
	}
	for _, key := range secretSettingKeys {
		delete(out, key)
	}
	for _, key := range exportSecretSettingKeys {
		delete(out, key)
	}
	return out
}

// settingsSecretKeys is the full list of credential-bearing settings: the
// ones GET /api/settings strips plus the ones only the export strips. Restore
// reads the live values of all of them so a stripped key is not deleted.
func settingsSecretKeys() []string {
	out := make([]string, 0, len(secretSettingKeys)+len(exportSecretSettingKeys))
	out = append(out, secretSettingKeys...)
	out = append(out, exportSecretSettingKeys...)
	return out
}

// readSettingsSecrets returns the current value of every secret setting, read
// inside the caller's transaction before the settings row is wiped. Imports
// need it because a backup no longer carries these keys.
func readSettingsSecrets(tx *sql.Tx) (map[string]any, error) {
	var data string
	err := tx.QueryRowContext(context.Background(), `SELECT data FROM settings WHERE id = 1`).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	raw := map[string]any{}
	if err := json.Unmarshal([]byte(data), &raw); err != nil {
		return nil, err
	}
	secrets := make(map[string]any, len(settingsSecretKeys()))
	for _, key := range settingsSecretKeys() {
		if v, ok := raw[key]; ok && v != nil {
			secrets[key] = v
		}
	}
	return secrets, nil
}

// ConnectionSecretExport carries the three sealed column pairs for one
// provider connection. The values are opaque TEXT copied verbatim: the backup
// must never hold a decrypted credential, and a restore may run on a machine
// whose key differs from the source's.
type ConnectionSecretExport struct {
	ID                string `json:"id"`
	SecretWrappedDEK  string `json:"secretWrappedDEK"`
	SecretCiphertext  string `json:"secretCiphertext"`
	TokenWrappedDEK   string `json:"tokenWrappedDEK"`
	TokenCiphertext   string `json:"tokenCiphertext"`
	RefreshWrappedDEK string `json:"refreshWrappedDEK"`
	RefreshCiphertext string `json:"refreshCiphertext"`
}

// slots returns the non-empty sealed pairs in the fixed vault order.
func (c ConnectionSecretExport) slots() []struct{ name, wrapped, ciphertext string } {
	out := []struct{ name, wrapped, ciphertext string }{}
	for _, s := range []struct{ name, wrapped, ciphertext string }{
		{db.SlotSecret, c.SecretWrappedDEK, c.SecretCiphertext},
		{db.SlotToken, c.TokenWrappedDEK, c.TokenCiphertext},
		{db.SlotRefresh, c.RefreshWrappedDEK, c.RefreshCiphertext},
	} {
		if s.wrapped != "" || s.ciphertext != "" {
			out = append(out, s)
		}
	}
	return out
}

// parseConnectionSecrets reads the optional sealed-credential section. Older
// backups have none, and a malformed entry is skipped rather than failing the
// whole restore.
func parseConnectionSecrets(payload map[string]any) []ConnectionSecretExport {
	items, _ := payload["connectionSecrets"].([]any)
	out := make([]ConnectionSecretExport, 0, len(items))
	for _, item := range items {
		row, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id := stringValue(row["id"])
		if id == "" {
			continue
		}
		out = append(out, ConnectionSecretExport{
			ID:                id,
			SecretWrappedDEK:  stringValue(row["secretWrappedDEK"]),
			SecretCiphertext:  stringValue(row["secretCiphertext"]),
			TokenWrappedDEK:   stringValue(row["tokenWrappedDEK"]),
			TokenCiphertext:   stringValue(row["tokenCiphertext"]),
			RefreshWrappedDEK: stringValue(row["refreshWrappedDEK"]),
			RefreshCiphertext: stringValue(row["refreshCiphertext"]),
		})
	}
	return out
}

// restoreConnectionSecrets re-seals each backed-up slot under this install's
// key. A slot that cannot be opened is kept verbatim: losing it would be worse
// than leaving it encrypted with the source machine's key, because the source
// key can still be supplied on a later restore.
func (h *DashboardHandler) restoreConnectionSecrets(tx *sql.Tx, entries []ConnectionSecretExport, dryRun bool) (slots, reSealed, wouldReSeal, unreadable int) {
	v := h.Repo.Vault()
	enabled := v != nil && v.Enabled()
	for _, entry := range entries {
		entryUnreadable := 0
		for _, slot := range entry.slots() {
			slots++
			if dryRun {
				if enabled {
					if _, err := v.Open(slot.wrapped, slot.ciphertext); err == nil {
						wouldReSeal++
						continue
					}
				}
				entryUnreadable++
				unreadable++
				continue
			}

			if enabled {
				plain, err := v.Open(slot.wrapped, slot.ciphertext)
				if err == nil {
					wrapped, ciphertext, sealErr := v.Seal(plain)
					if sealErr == nil {
						if writeErr := h.Repo.SetConnectionSealedTx(tx, entry.ID, slot.name, wrapped, ciphertext); writeErr == nil {
							reSealed++
							continue
						}
					}
				}
			}

			entryUnreadable++
			unreadable++
			if err := h.Repo.SetConnectionSealedTx(tx, entry.ID, slot.name, slot.wrapped, slot.ciphertext); err != nil {
				log.Warn("vault", "restore could not keep an encrypted credential", "connection", entry.ID, "slot", slot.name, "error", err)
			}
		}
		if entryUnreadable > 0 {
			log.Warn("vault", "restored credential is still encrypted with another machine's key",
				"connection", entry.ID, "slots", entryUnreadable)
		}
	}
	return slots, reSealed, wouldReSeal, unreadable
}

// protectExportSlot keeps plaintext out of a backup. A sealed column normally
// holds a wrapped DEK plus ciphertext; a ciphertext-only slot is the vault's
// legacy plaintext passthrough. Re-seal it when this install has a key, and drop
// it otherwise (a no-vault backup keeps credentials in the data column).
func protectExportSlot(h *DashboardHandler, wrapped, ciphertext string) (string, string, error) {
	if wrapped != "" || ciphertext == "" {
		return wrapped, ciphertext, nil
	}
	v := h.Repo.Vault()
	if v == nil || !v.Enabled() {
		return "", "", nil
	}
	newWrapped, newCiphertext, err := v.Seal(ciphertext)
	if err != nil {
		return "", "", fmt.Errorf("seal exported credential: %w", err)
	}
	return newWrapped, newCiphertext, nil
}

// databaseExport is the backup payload shape shared with the Next dashboard so
// a backup taken on one runtime restores on the other.
type databaseExport struct {
	Format              string                   `json:"format"`
	Version             int                      `json:"version"`
	Kind                string                   `json:"kind"`
	Excluded            []string                 `json:"excluded"`
	Settings            map[string]any           `json:"settings,omitempty"`
	ProviderConnections []map[string]any         `json:"providerConnections"`
	ConnectionSecrets   []ConnectionSecretExport `json:"connectionSecrets,omitempty"`
	ProviderNodes       []map[string]any         `json:"providerNodes"`
	ProxyPools          []map[string]any         `json:"proxyPools"`
	APIKeys             []map[string]any         `json:"apiKeys"`
	Combos              []map[string]any         `json:"combos"`
	ModelAliases        map[string]any           `json:"modelAliases"`
	CustomModels        []any                    `json:"customModels"`
	MitmAlias           map[string]any           `json:"mitmAlias"`
	Pricing             map[string]any           `json:"pricing"`
}

// hashLegacyKeyForExport rewrites one exported apiKeys row from legacy
// plaintext to the hash-only shape. A sentinel/masked key passes through
// unchanged. A plaintext key is ALWAYS rewritten — including the mixed
// row that also carries a keyHash: the verifier's presence must not let
// the usable secret ride along in the export file. The plaintext is the
// authoritative secret, so verifier and lookup are recomputed from it.
func hashLegacyKeyForExport(row map[string]any) error {
	key, _ := row["key"].(string)
	if key == "" || strings.HasPrefix(key, "\x00argon2id:") || strings.HasPrefix(key, "sxb1-masked:") {
		return nil
	}
	verifier, err := keikey.Hash(key)
	if err != nil {
		return fmt.Errorf("export api key %v: %w", row["id"], err)
	}
	lookup := keikey.LookupHash(key)
	row["key"] = "\x00argon2id:" + lookup
	row["keyHash"] = verifier
	row["lookupHash"] = lookup
	if display, _ := row["keyDisplay"].(string); display == "" {
		row["keyDisplay"] = handlerutil.MaskAPIKey(key)
	}
	return nil
}

// queryer is the read surface shared by *sql.DB and *sql.Tx, so the export
// walk can run either directly or inside one snapshot transaction.
type queryer interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

// exportDatabase reads the dashboard tables into the shared backup payload.
//
// Every read happens inside one transaction. Reading table by table on a bare
// *sql.DB would let a write land between two queries, so a key deleted between
// the apiKeys query and the access query would export as a key with no
// allowlist — which restores as unrestricted. The transaction pins one
// snapshot for the whole walk, so the backup is a state the database was
// actually in.
func (h *DashboardHandler) exportDatabase(ctx context.Context) (*databaseExport, error) {
	rawDB := h.Repo.RawDB()
	tx, err := rawDB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck // read-only; nothing to salvage

	out := &databaseExport{
		// F-06 / M-03: the export is a configuration export, not a full
		// backup — it names itself, its version and what it deliberately
		// leaves out, so a restore operator knows what the file is.
		Format:  "9routerx-export",
		Version: importFormatVersion,
		Kind:    "config-export",
		Excluded: []string{
			"usage history", "dashboard tokens", "plans", "teams", "guardrails",
			"audit log", "security log", "request details", "sessions", "batches/files",
			"totp enrollment", "tunnel/cloudflare/tailscale credentials",
			"plaintext api keys (legacy rows are hashed on export)",
		},
		ProviderConnections: []map[string]any{},
		ProviderNodes:       []map[string]any{},
		ProxyPools:          []map[string]any{},
		APIKeys:             []map[string]any{},
		Combos:              []map[string]any{},
		ModelAliases:        map[string]any{},
		CustomModels:        []any{},
		MitmAlias:           map[string]any{},
		Pricing:             map[string]any{},
	}

	settings, err := getSettingsRawTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	if len(settings) > 0 {
		out.Settings = stripSecretSettings(settings)
	}

	if out.ProviderConnections, err = selectRows(tx,
		`SELECT id, provider, authType, name, email, priority, isActive, data, createdAt, updatedAt FROM providerConnections`); err != nil {
		return nil, err
	}
	for _, row := range out.ProviderConnections {
		mergeDataColumn(row, "id", "provider", "authType", "name", "email", "priority", "isActive", "createdAt", "updatedAt")
		normalizeBool(row, "isActive")
	}

	secrets, err := selectRows(tx,
		`SELECT id, secretWrappedDEK, secretCiphertext, tokenWrappedDEK, tokenCiphertext, refreshWrappedDEK, refreshCiphertext FROM providerConnections`)
	if err != nil {
		return nil, err
	}
	for _, row := range secrets {
		entry := ConnectionSecretExport{ID: stringValue(row["id"])}
		entry.SecretWrappedDEK = stringValue(row["secretWrappedDEK"])
		entry.SecretCiphertext = stringValue(row["secretCiphertext"])
		entry.TokenWrappedDEK = stringValue(row["tokenWrappedDEK"])
		entry.TokenCiphertext = stringValue(row["tokenCiphertext"])
		entry.RefreshWrappedDEK = stringValue(row["refreshWrappedDEK"])
		entry.RefreshCiphertext = stringValue(row["refreshCiphertext"])
		entry.SecretWrappedDEK, entry.SecretCiphertext, err = protectExportSlot(h, entry.SecretWrappedDEK, entry.SecretCiphertext)
		if err != nil {
			return nil, err
		}
		entry.TokenWrappedDEK, entry.TokenCiphertext, err = protectExportSlot(h, entry.TokenWrappedDEK, entry.TokenCiphertext)
		if err != nil {
			return nil, err
		}
		entry.RefreshWrappedDEK, entry.RefreshCiphertext, err = protectExportSlot(h, entry.RefreshWrappedDEK, entry.RefreshCiphertext)
		if err != nil {
			return nil, err
		}
		if len(entry.slots()) == 0 {
			continue
		}
		out.ConnectionSecrets = append(out.ConnectionSecrets, entry)
	}

	if out.ProviderNodes, err = selectRows(tx,
		`SELECT id, type, name, data, createdAt, updatedAt,
		        rpmLimit, tpmLimit, concurrencyLimit, tokenQuota, queueTimeoutMs, quotaResetId,
		        COALESCE(contractExpiresAt, '') AS contractExpiresAt
		   FROM providerNodes`); err != nil {
		return nil, err
	}
	for _, row := range out.ProviderNodes {
		// The limit columns are real columns, so mergeDataColumn needs them named
		// as well: it rebuilds each row from the data blob overlaid with the listed
		// columns, and a column named in neither place would drop out of the backup
		// while the restore still looked successful.
		mergeDataColumn(row, "id", "type", "name", "createdAt", "updatedAt",
			"rpmLimit", "tpmLimit", "concurrencyLimit", "tokenQuota", "queueTimeoutMs",
			"quotaResetId", "contractExpiresAt")
	}

	if out.ProxyPools, err = selectRows(tx,
		`SELECT id, isActive, testStatus, data, createdAt, updatedAt FROM proxyPools`); err != nil {
		return nil, err
	}
	for _, row := range out.ProxyPools {
		mergeDataColumn(row, "id", "isActive", "testStatus", "createdAt", "updatedAt")
		normalizeBool(row, "isActive")
	}

	// Every governance column travels: a restore that dropped the expiry,
	// plan, daily cost ceiling, IP whitelist, permissions, or request cap
	// would bring the key back unrestricted while reporting success.
	if out.APIKeys, err = selectRows(tx,
		`SELECT id, key, keyHash, lookupHash, keyDisplay, name, machineId, isActive, createdAt,
		        rateLimitRPM, rateLimitTPM, rateLimitConcurrency, tokenQuota, queueTimeoutMs,
		        limitMicros, limitTokens, budgetPeriod, alertPct, hardCutoff,
		        expiresAt, lastUsedAt, usedCount, metadata, quotaResetId, planId,
		        dailyCostLimit, costSpent, costDay, ipWhitelist, systemPrompt,
		        permissions, requestLimit, usedRequests, requestResetInterval,
		        requestResetAt, billingTeamId, hiddenModels
		   FROM apiKeys`); err != nil {
		return nil, err
	}
	// The per-key model allowlist is a separate table, so selecting apiKeys
	// alone drops it. A restored key would then silently allow every model
	// again — the one outcome a restriction exists to prevent.
	access, err := selectRows(tx,
		`SELECT api_key_id, model FROM api_key_model_access ORDER BY api_key_id, model`)
	if err != nil {
		return nil, err
	}
	allowlists := make(map[string][]string)
	for _, row := range access {
		keyID, _ := row["api_key_id"].(string)
		model, _ := row["model"].(string)
		if keyID != "" && model != "" {
			allowlists[keyID] = append(allowlists[keyID], model)
		}
	}
	for _, row := range out.APIKeys {
		// M6: a legacy plaintext row must not travel in the export file.
		// Hash it on the way out (argon2id verifier + lookup index +
		// sentinel, the same shape a hash-only row already exports), so a
		// restore still authenticates the same secret while the file
		// itself carries no usable credential.
		if err := hashLegacyKeyForExport(row); err != nil {
			return nil, err
		}
		normalizeBool(row, "isActive")
		models := []string{}
		if id, _ := row["id"].(string); id != "" && len(allowlists[id]) > 0 {
			models = allowlists[id]
		}
		// Both shapes are always emitted. `allowedModels` is what a Go instance
		// reads back; `access` is what the Node dashboard reads. Emitting only
		// one of them means a backup taken here restores unrestricted there.
		row["allowedModels"] = models
		row["access"] = accessShape(models)
	}

	if out.Combos, err = selectRows(tx,
		`SELECT id, name, kind, models, matchRules, createdAt, updatedAt,
		        budgetLimitMicros, budgetPeriod
		   FROM combos`); err != nil {
		return nil, err
	}
	for _, row := range out.Combos {
		row["models"] = parseJSONValue(row["models"], []any{})
	}

	if err := loadKVScopes(tx, out); err != nil {
		return nil, err
	}
	// Nothing was written, so the commit only releases the snapshot. It is
	// still required: the deferred Rollback would undo nothing but would end
	// the transaction all the same.
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

// getSettingsRawTx reads the settings blob inside an existing transaction, so
// the export's settings and its table walks come from the same snapshot.
func getSettingsRawTx(ctx context.Context, tx *sql.Tx) (map[string]any, error) {
	var rawData string
	err := tx.QueryRowContext(ctx, `SELECT data FROM settings WHERE id = 1`).Scan(&rawData)
	if errors.Is(err, sql.ErrNoRows) {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}
	if rawData == "" {
		return map[string]any{}, nil
	}
	raw := map[string]any{}
	if err := json.Unmarshal([]byte(rawData), &raw); err != nil || raw == nil {
		return map[string]any{}, nil
	}
	return raw, nil
}

// importDatabase wipes the dashboard tables and restores a backup payload,
// matching Next's importDb transaction.
//
// A dry run walks the identical transaction and rolls it back, so the report
// describes what a real import would do without writing anything. Rolling back
// is what makes that true: every statement runs, so a payload that would fail
// halfway fails here too instead of looking clean.
func (h *DashboardHandler) importDatabase(ctx context.Context, payload map[string]any, dryRun bool) (map[string]any, error) {
	rawDB := h.Repo.RawDB()
	tx, err := rawDB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	// Secrets are stripped from the backup, so a restore must not let their
	// absence delete the live credentials: wiping the settings row without
	// them would silently reset the dashboard to the default password and
	// disable OIDC. Read them inside the transaction before the wipe.
	liveSecrets, err := readSettingsSecrets(tx)
	if err != nil {
		return nil, err
	}

	wipes := []string{
		// F-04: the settings row is NOT wiped up front. When the payload has
		// no settings section the live row stays as-is; when it has one the
		// upsert below replaces it (merged with the live secrets).
		`DELETE FROM providerConnections`,
		`DELETE FROM providerNodes`,
		`DELETE FROM proxyPools`,
		`DELETE FROM apiKeys`,
		// Without this the access rows outlive their key and accumulate as
		// orphans after every import.
		`DELETE FROM api_key_model_access`,
		`DELETE FROM combos`,
		`DELETE FROM kv WHERE scope IN ('modelAliases', 'customModels', 'mitmAlias', 'pricing')`,
	}
	for _, stmt := range wipes {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return nil, err
		}
	}

	if settings, ok := payload["settings"].(map[string]any); ok && len(settings) > 0 {
		restored := make(map[string]any, len(settings)+len(liveSecrets))
		for k, v := range settings {
			restored[k] = v
		}
		// A backup that predates the export sanitiser — or one taken from a
		// different runtime — still wins; only a missing key falls back to
		// the live value. An empty value means "no password here", not
		// "reset this machine to the default", so it falls back too.
		for k, v := range liveSecrets {
			if s, provided := restored[k].(string); !provided || s == "" {
				restored[k] = v
			}
		}
		b, err := json.Marshal(restored)
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO settings(id, data) VALUES(1, ?) ON CONFLICT(id) DO UPDATE SET data = excluded.data`, string(b),
		); err != nil {
			return nil, err
		}
	}

	connections, _ := payload["providerConnections"].([]any)
	for _, item := range connections {
		c, ok := item.(map[string]any)
		if !ok {
			continue
		}
		data := restData(c, "id", "provider", "authType", "name", "email", "priority", "isActive", "createdAt", "updatedAt")
		if _, err := tx.ExecContext(ctx,
			`INSERT OR REPLACE INTO providerConnections(id, provider, authType, name, email, priority, isActive, data, createdAt, updatedAt)
			 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			c["id"], c["provider"], stringDefault(c["authType"], "oauth"), stringDefault(c["name"], nil),
			stringDefault(c["email"], nil), c["priority"], boolToInt(c["isActive"]), data,
			stringDefault(c["createdAt"], nowISO()), stringDefault(c["updatedAt"], nowISO()),
		); err != nil {
			return nil, err
		}
	}

	// The sealed pairs are restored in the same transaction as the rows they
	// belong to: SetConnectionSealedTx is a pure UPDATE, so it must see the
	// INSERT above and must roll back with it.
	connectionSecrets := parseConnectionSecrets(payload)
	secretSlots, reSealed, wouldReSeal, unreadableSecrets := h.restoreConnectionSecrets(tx, connectionSecrets, dryRun)

	nodes, _ := payload["providerNodes"].([]any)
	for _, item := range nodes {
		n, ok := item.(map[string]any)
		if !ok {
			continue
		}
		// A restored node must come back with the limits it had: a backup that
		// silently lifted a node's ceiling would turn disaster recovery into an
		// accidental opening of the throttle, the same reason apiKeys carries its
		// own limits below. quotaResetId travels too — it is the mark the lifetime
		// quota is measured from, and restoring the spend without the mark would
		// charge the node for tokens it had already been forgiven.
		data := restData(n, "id", "type", "name", "createdAt", "updatedAt",
			"rpmLimit", "tpmLimit", "concurrencyLimit", "tokenQuota", "queueTimeoutMs",
			"quotaResetId", "contractExpiresAt")
		if _, err := tx.ExecContext(ctx,
			`INSERT OR REPLACE INTO providerNodes(id, type, name, data, createdAt, updatedAt,
			        rpmLimit, tpmLimit, concurrencyLimit, tokenQuota, queueTimeoutMs, quotaResetId,
			        contractExpiresAt)
			 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			n["id"], stringDefault(n["type"], nil), stringDefault(n["name"], nil), data,
			stringDefault(n["createdAt"], nowISO()), stringDefault(n["updatedAt"], nowISO()),
			intDefault(n["rpmLimit"], 0), intDefault(n["tpmLimit"], 0),
			intDefault(n["concurrencyLimit"], 0), intDefault(n["tokenQuota"], 0),
			intDefault(n["queueTimeoutMs"], 0), intDefault(n["quotaResetId"], 0),
			stringDefault(n["contractExpiresAt"], ""),
		); err != nil {
			return nil, err
		}
	}

	pools, _ := payload["proxyPools"].([]any)
	for _, item := range pools {
		p, ok := item.(map[string]any)
		if !ok {
			continue
		}
		data := restData(p, "id", "isActive", "testStatus", "createdAt", "updatedAt")
		if _, err := tx.ExecContext(ctx,
			`INSERT OR REPLACE INTO proxyPools(id, isActive, testStatus, data, createdAt, updatedAt) VALUES(?, ?, ?, ?, ?, ?)`,
			p["id"], boolToInt(p["isActive"]), stringDefault(p["testStatus"], "unknown"), data,
			stringDefault(p["createdAt"], nowISO()), stringDefault(p["updatedAt"], nowISO()),
		); err != nil {
			return nil, err
		}
	}

	keys, _ := payload["apiKeys"].([]any)
	for _, item := range keys {
		k, ok := item.(map[string]any)
		if !ok {
			continue
		}
		keyID, _ := k["id"].(string)
		if keyID == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR REPLACE INTO apiKeys(id, key, keyHash, lookupHash, keyDisplay, name, machineId, isActive, createdAt,
			        rateLimitRPM, rateLimitTPM, rateLimitConcurrency, tokenQuota, queueTimeoutMs,
			        limitMicros, limitTokens, budgetPeriod, alertPct, hardCutoff,
			        expiresAt, lastUsedAt, usedCount, metadata, quotaResetId, planId,
			        dailyCostLimit, costSpent, costDay, ipWhitelist, systemPrompt,
			        permissions, requestLimit, usedRequests, requestResetInterval,
			        requestResetAt, billingTeamId, hiddenModels)
			 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			k["id"], k["key"],
			// The verifier and its index travel with the row: a restore that
			// kept only the sentinel `key` would bring back a key that can no
			// longer authenticate and can never be revealed. A payload written
			// before these columns existed carries none, which restores the row
			// exactly as such a database had it.
			stringDefault(k["keyHash"], ""), stringDefault(k["lookupHash"], ""),
			stringDefault(k["keyDisplay"], ""),
			stringDefault(k["name"], nil), stringDefault(k["machineId"], nil),
			boolToInt(k["isActive"]), stringDefault(k["createdAt"], nowISO()),
			// A restored key must come back with the limits it had: a backup
			// that silently lifted every rate limit and token quota would turn
			// disaster recovery into an accidental opening of the throttle.
			// Missing columns coerce to 0 (unlimited), which is the same
			// meaning an absent column has on the live row.
			intDefault(k["rateLimitRPM"], 0), intDefault(k["rateLimitTPM"], 0),
			intDefault(k["rateLimitConcurrency"], 0), intDefault(k["tokenQuota"], 0),
			intDefault(k["queueTimeoutMs"], 0),
			// The per-period budget travels for the same reason: a restore that
			// dropped it would leave the key spending against a ceiling the
			// dashboard still shows as set.
			intDefault(k["limitMicros"], 0), intDefault(k["limitTokens"], 0),
			stringDefault(k["budgetPeriod"], ""), intDefault(k["alertPct"], 0),
			boolToInt(k["hardCutoff"]),
			// The governance columns travel for the same reason. A payload
			// written before they existed carries none of them, which
			// restores the column defaults — the state such a database
			// actually had.
			stringDefault(k["expiresAt"], ""), stringDefault(k["lastUsedAt"], ""),
			intDefault(k["usedCount"], 0), stringDefault(k["metadata"], ""),
			intDefault(k["quotaResetId"], 0), stringDefault(k["planId"], ""),
			floatDefault(k["dailyCostLimit"], 0), floatDefault(k["costSpent"], 0),
			stringDefault(k["costDay"], ""), stringDefault(k["ipWhitelist"], ""),
			stringDefault(k["systemPrompt"], ""), stringDefault(k["permissions"], ""),
			intDefault(k["requestLimit"], 0), intDefault(k["usedRequests"], 0),
			intDefault(k["requestResetInterval"], 0),
			stringDefault(k["requestResetAt"], ""),
			stringDefault(k["billingTeamId"], ""), stringDefault(k["hiddenModels"], ""),
		); err != nil {
			return nil, err
		}
		for _, model := range importAllowlist(k) {
			if _, err := tx.ExecContext(ctx,
				`INSERT OR REPLACE INTO api_key_model_access(api_key_id, model, created_at) VALUES(?, ?, ?)`,
				keyID, model, stringDefault(k["createdAt"], nowISO()),
			); err != nil {
				return nil, err
			}
		}
	}

	combos, _ := payload["combos"].([]any)
	for _, item := range combos {
		c, ok := item.(map[string]any)
		if !ok {
			continue
		}
		models, err := json.Marshal(c["models"])
		if err != nil {
			models = []byte("[]")
		}
		rules, err := json.Marshal(c["matchRules"])
		if err != nil || string(rules) == "null" {
			rules = []byte("[]")
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR REPLACE INTO combos(id, name, kind, models, matchRules, createdAt, updatedAt,
			        budgetLimitMicros, budgetPeriod)
			 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			c["id"], c["name"], stringDefault(c["kind"], nil), string(models), string(rules),
			stringDefault(c["createdAt"], nowISO()), stringDefault(c["updatedAt"], nowISO()),
			// The combo spending ceiling travels too: dropping it would
			// restore the combo with no budget while the dashboard still
			// showed one set. Older payloads carry neither column and
			// restore the defaults.
			intDefault(c["budgetLimitMicros"], 0), stringDefault(c["budgetPeriod"], ""),
		); err != nil {
			return nil, err
		}
	}

	if err := writeKVPayload(tx, "modelAliases", payload["modelAliases"], true); err != nil {
		return nil, err
	}
	if err := writeKVPayload(tx, "customModels", payload["customModels"], false); err != nil {
		return nil, err
	}
	if err := writeKVPayload(tx, "mitmAlias", payload["mitmAlias"], true); err != nil {
		return nil, err
	}
	if err := writeKVPayload(tx, "pricing", payload["pricing"], true); err != nil {
		return nil, err
	}

	report := importReport(payload)
	report["warnings"] = headerLimitWarnings(payload)
	report["vaultRestore"] = map[string]any{
		"fromBackup":     len(connectionSecrets) > 0,
		"slots":          secretSlots,
		"reSealed":       reSealed,
		"wouldReSeal":    wouldReSeal,
		"unreadable":     unreadableSecrets,
		"needsSourceKey": unreadableSecrets > 0,
	}
	if dryRun {
		// Roll back rather than commit: the deferred Rollback above is what
		// undoes every statement, so the report describes real work that was
		// then discarded instead of a separate estimate that could disagree
		// with what the import would actually do.
		return report, nil
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if len(connectionSecrets) > 0 {
		if _, plaintext, err := h.Repo.VaultCounts(ctx); err == nil {
			report["vaultRestore"].(map[string]any)["plaintextCount"] = plaintext
		} else {
			log.Warn("vault", "restore could not read the vault status", "error", err)
		}
	}
	// The restore replaced apiKeys wholesale, so cached verifications may
	// belong to keys it deleted, disabled or rewrote. Drop them now: the
	// middleware re-arms an entry's TTL on every request, so a stale row would
	// never age out while the key stays in use.
	keikey.DefaultAuthCache().Clear()
	// A backup can predate a logout, and boot seeds the revocation floor from
	// settings. Stamp a fresh one so a session an operator already killed
	// cannot verify again after a restart. A persistence failure leaves the
	// in-memory floor active for this run, like logout's.
	floor := auth.RevokeSessionsAt(time.Now())
	if err := h.Repo.UpdateSettingsRaw(map[string]any{"sessionRevokedBefore": floor}); err != nil {
		log.Warn("auth", "restore could not persist the session revocation floor", "error", err)
	}
	return report, nil
}

// headerLimitWarnings reports provider overrides that break the G17 limits.
//
// The header is reported, never trimmed: an override that goes on the wire
// must go on the wire whole, and a silently truncated value would change what
// the upstream receives. The operator decides what to do with the warning.
func headerLimitWarnings(payload map[string]any) []any {
	settings, _ := payload["settings"].(map[string]any)
	overrides, _ := settings["providerOverrides"].(map[string]any)
	warnings := []any{}
	for connID, raw := range overrides {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		headers, _ := entry["headers"].(map[string]any)
		if len(headers) > db.MaxOverrideHeaders {
			warnings = append(warnings, map[string]any{
				"code":         "incompatible_header_limit",
				"connectionId": connID,
				"headerName":   "",
				"length":       len(headers),
				"limit":        db.MaxOverrideHeaders,
				"reason":       "too many headers",
			})
		}
		for name, rawValue := range headers {
			value, ok := rawValue.(string)
			if !ok || len(value) <= db.MaxOverrideHeaderValueSize {
				continue
			}
			warnings = append(warnings, map[string]any{
				"code":         "incompatible_header_limit",
				"connectionId": connID,
				"headerName":   name,
				"length":       len(value),
				"limit":        db.MaxOverrideHeaderValueSize,
				"reason":       "header value too long",
			})
		}
	}
	return warnings
}

// importReport summarizes what a payload carried, counting what was actually
// accepted rather than what was present: a malformed row is skipped by the
// import loops and must not inflate the count.
func importReport(payload map[string]any) map[string]any {
	report := map[string]any{}
	accesses := map[string]int{}
	sections := map[string]any{}
	for _, table := range []string{"providerConnections", "providerNodes", "proxyPools", "apiKeys", "combos"} {
		items, _ := payload[table].([]any)
		accepted, skipped, duplicates := 0, 0, 0
		seen := map[string]bool{}
		for _, item := range items {
			row, ok := item.(map[string]any)
			if !ok {
				skipped++
				continue
			}
			id, _ := row["id"].(string)
			if table == "apiKeys" && id == "" {
				skipped++
				continue
			}
			if id != "" {
				if seen[id] {
					duplicates++
				}
				seen[id] = true
			}
			if table == "apiKeys" {
				models := importAllowlist(row)
				switch {
				case len(models) == 0:
					accesses["unrestricted"]++
				case len(models) == 1 && models[0] == db.SentinelDenyAll:
					accesses["restrictedEmpty"]++
				default:
					accesses["restrictedList"]++
				}
			}
			accepted++
		}
		report[table] = accepted
		sections[table] = map[string]int{"accepted": accepted, "skipped": skipped, "duplicates": duplicates}
	}
	report["apiKeyAccess"] = accesses
	report["sections"] = sections
	return report
}

// validateImportPayload refuses a payload that is not a 9RouterX export before
// any wipe runs (F-04): `{}` and any JSON that carries none of the known
// sections is rejected, and a present format/version marker must match what
// this build reads. Legacy payloads without a marker are accepted when they
// carry at least one known section.
func validateImportPayload(payload map[string]any) error {
	if len(payload) == 0 {
		return fmt.Errorf("import payload is empty: refusing to wipe the database")
	}
	if rawFormat, present := payload["format"]; present {
		format, _ := rawFormat.(string)
		if format != "9routerx-export" {
			return fmt.Errorf("unsupported export format %q", format)
		}
		if rawVersion, ok := payload["version"]; ok {
			n, err := strictImportInt(rawVersion, "version")
			if err != nil || n > importFormatVersion {
				return fmt.Errorf("unsupported export version %v (this build reads up to %d)", rawVersion, importFormatVersion)
			}
		}
	}
	for _, key := range importSectionKeys {
		if _, ok := payload[key]; ok {
			return nil
		}
	}
	return fmt.Errorf("payload carries no recognised 9RouterX export section")
}

// importLimitIntFields lists the limit/quota columns whose value must be a
// non-negative integer: a malformed value used to coerce to 0, which means
// unlimited on every limit column (F-07). They are validated before the wipe
// and rejected as an error instead.
var importLimitIntFields = map[string][]string{
	"providerNodes": {"rpmLimit", "tpmLimit", "concurrencyLimit", "tokenQuota", "queueTimeoutMs", "quotaResetId"},
	"apiKeys": {"rateLimitRPM", "rateLimitTPM", "rateLimitConcurrency", "tokenQuota", "queueTimeoutMs",
		"limitMicros", "limitTokens", "alertPct", "usedCount", "quotaResetId",
		"requestLimit", "usedRequests", "requestResetInterval"},
	"combos": {"budgetLimitMicros"},
}

// importBoolFields lists boolean columns where a malformed value would be
// coerced to false. hardCutoff=false turns the quota cutoff off, so a string
// or a number other than 0/1 is rejected instead of silently disabling it.
var importBoolFields = map[string][]string{
	"apiKeys": {"hardCutoff"},
}

func validateImportRows(payload map[string]any) error {
	for table, fields := range importLimitIntFields {
		items, _ := payload[table].([]any)
		for i, item := range items {
			row, ok := item.(map[string]any)
			if !ok {
				continue
			}
			for _, field := range fields {
				if _, err := strictImportInt(row[field], field); err != nil {
					id, _ := row["id"].(string)
					return fmt.Errorf("%s[%d] (id %q): %w", table, i, id, err)
				}
			}
		}
	}
	for table, fields := range importBoolFields {
		items, _ := payload[table].([]any)
		for i, item := range items {
			row, ok := item.(map[string]any)
			if !ok {
				continue
			}
			for _, field := range fields {
				if err := strictImportBool(row[field], field); err != nil {
					id, _ := row["id"].(string)
					return fmt.Errorf("%s[%d] (id %q): %w", table, i, id, err)
				}
			}
		}
	}
	return nil
}

// strictImportInt parses a non-negative integer field for the import; a
// negative, fractional, string or otherwise malformed value is an error, not
// a silent 0.
func strictImportInt(v any, field string) (int, error) {
	switch t := v.(type) {
	case nil:
		return 0, nil
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) || t < 0 || t != math.Trunc(t) {
			return 0, fmt.Errorf("%s must be a non-negative integer, got %v", field, v)
		}
		return int(t), nil
	case int:
		if t < 0 {
			return 0, fmt.Errorf("%s must be a non-negative integer, got %d", field, t)
		}
		return t, nil
	case int64:
		if t < 0 {
			return 0, fmt.Errorf("%s must be a non-negative integer, got %d", field, t)
		}
		return int(t), nil
	case string:
		return 0, fmt.Errorf("%s must be a number, got %q", field, t)
	default:
		return 0, fmt.Errorf("%s must be a number, got %T", field, v)
	}
}

// strictImportBool validates a boolean import column. Only a real bool or the
// integers 0/1 are accepted; a missing field keeps the zero value.
func strictImportBool(v any, field string) error {
	switch t := v.(type) {
	case nil, bool:
		return nil
	case float64:
		if t == 0 || t == 1 {
			return nil
		}
	case int:
		if t == 0 || t == 1 {
			return nil
		}
	case int64:
		if t == 0 || t == 1 {
			return nil
		}
	}
	return fmt.Errorf("%s must be a boolean, got %v (%T)", field, v, v)
}

// preImportSnapshot writes a VACUUM INTO copy of the live database next to the
// backups and returns its path (F-04).
func (h *DashboardHandler) preImportSnapshot(ctx context.Context) (string, error) {
	dir := filepath.Join(config.ResolveDataDir(), "backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, fmt.Sprintf("pre-import-%s-%d.sqlite", time.Now().UTC().Format("20060102-150405"), time.Now().UTC().Nanosecond()))
	if err := h.Repo.VacuumInto(ctx, path); err != nil {
		return "", err
	}
	return path, nil
}

// writeKVPayload restores kv rows for one scope. keyed scopes store a map of
// key → value; customModels stores a list keyed by providerAlias|id|type.
func writeKVPayload(tx *sql.Tx, scope string, value any, keyed bool) error {
	if keyed {
		m, ok := value.(map[string]any)
		if !ok {
			return nil
		}
		for k, v := range m {
			b, err := json.Marshal(v)
			if err != nil {
				continue
			}
			if _, err := tx.ExecContext(context.Background(),
				`INSERT OR REPLACE INTO kv(scope, key, value) VALUES(?, ?, ?)`, scope, k, string(b),
			); err != nil {
				return err
			}
		}
		return nil
	}

	list, ok := value.([]any)
	if !ok {
		return nil
	}
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		key := handlerutil.GetString(m, "providerAlias") + "|" + handlerutil.GetString(m, "id") + "|" +
			stringDefault(m["type"], "llm").(string)
		b, err := json.Marshal(m)
		if err != nil {
			continue
		}
		if _, err := tx.ExecContext(context.Background(),
			`INSERT OR REPLACE INTO kv(scope, key, value) VALUES(?, ?, ?)`, scope, key, string(b),
		); err != nil {
			return err
		}
	}
	return nil
}

// loadKVScopes fills the kv-derived export sections.
func loadKVScopes(db queryer, out *databaseExport) error {
	rows, err := db.Query(`SELECT scope, key, value FROM kv`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var scope, key, value string
		if err := rows.Scan(&scope, &key, &value); err != nil {
			return err
		}
		switch scope {
		case "modelAliases":
			out.ModelAliases[key] = parseJSONValue(value, value)
		case "mitmAlias":
			out.MitmAlias[key] = parseJSONValue(value, map[string]any{})
		case "pricing":
			out.Pricing[key] = parseJSONValue(value, map[string]any{})
		case "customModels":
			out.CustomModels = append(out.CustomModels, parseJSONValue(value, value))
		}
	}
	return rows.Err()
}

// selectRows runs a query and returns every row as a column → value map, with
// SQLite BLOB values surfaced as strings (they hold JSON columns).
func selectRows(db queryer, query string) ([]map[string]any, error) {
	rows, err := db.Query(query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}

	out := []map[string]any{}
	for rows.Next() {
		values := make([]any, len(columns))
		ptrs := make([]any, len(columns))
		for i := range values {
			ptrs[i] = &values[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := make(map[string]any, len(columns))
		for i, col := range columns {
			v := values[i]
			if b, ok := v.([]byte); ok {
				v = string(b)
			}
			row[col] = v
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// mergeDataColumn spreads the JSON `data` blob into the row, keeping the
// explicit columns on top — the same shape Next exports per table.
func mergeDataColumn(row map[string]any, keepColumns ...string) {
	merged := map[string]any{}
	if raw, ok := row["data"].(string); ok && raw != "" {
		if parsed, ok := parseJSONValue(raw, nil).(map[string]any); ok {
			merged = parsed
		}
	}
	for _, col := range keepColumns {
		if v, ok := row[col]; ok {
			merged[col] = v
		}
	}
	for k := range row {
		delete(row, k)
	}
	for k, v := range merged {
		row[k] = v
	}
}

// restData serializes the entry minus the named columns back into the `data`
// JSON blob, mirroring Next's importDb.
func restData(m map[string]any, omit ...string) string {
	skip := make(map[string]bool, len(omit))
	for _, col := range omit {
		skip[col] = true
	}
	rest := make(map[string]any, len(m))
	for k, v := range m {
		if skip[k] {
			continue
		}
		rest[k] = v
	}
	b, err := json.Marshal(rest)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// parseJSONValue decodes a JSON string, returning fallback on failure.
func parseJSONValue(value any, fallback any) any {
	s, ok := value.(string)
	if !ok {
		return value
	}
	var out any
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return fallback
	}
	return out
}

// normalizeBool converts SQLite 0/1 integers to JSON booleans on export.
func normalizeBool(row map[string]any, key string) {
	switch v := row[key].(type) {
	case int64:
		row[key] = v == 1
	case int:
		row[key] = v == 1
	case float64:
		row[key] = v == 1
	}
}

// boolToInt converts a JSON boolean backup value back to SQLite 0/1.
// Unknown shapes default to disabled (0) and are logged, never enabled.
func boolToInt(v any) int {
	switch b := v.(type) {
	case bool:
		if b {
			return 1
		}
		return 0
	case float64:
		if b == 1 {
			return 1
		}
		if b != 0 {
			log.Warn("settings", "boolean column has non-0/1 number, defaulting to disabled", "value", b)
		}
		return 0
	case int:
		if b == 1 {
			return 1
		}
		if b != 0 {
			log.Warn("settings", "boolean column has non-0/1 number, defaulting to disabled", "value", b)
		}
		return 0
	case int64:
		if b == 1 {
			return 1
		}
		if b != 0 {
			log.Warn("settings", "boolean column has non-0/1 number, defaulting to disabled", "value", b)
		}
		return 0
	default:
		log.Warn("settings", "boolean column has unexpected type, defaulting to disabled", "type", fmt.Sprintf("%T", v))
		return 0
	}
}

// stringDefault returns v when it is a non-empty string, otherwise fallback
// (nil stays nil so nullable columns round-trip).
func stringDefault(v any, fallback any) any {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return fallback
}

// stringValue narrows a decoded JSON value to a string, empty when absent.
func stringValue(v any) string {
	s, _ := v.(string)
	return s
}

// nowISO returns a UTC RFC3339 timestamp for rows missing one.
func nowISO() string {
	return time.Now().UTC().Format(time.RFC3339)
}

// accessShape maps a Go allowlist to the Node access object.
//
// An empty list is unrestricted and gets one deny-all sentinel row, so a
// restricted key that allows nothing cannot be mistaken for a key with no
// restriction at all.
func accessShape(models []string) map[string]any {
	if len(models) == 0 {
		return map[string]any{"restricted": false, "allow": []any{}}
	}
	if len(models) == 1 && models[0] == db.SentinelDenyAll {
		return map[string]any{"restricted": true, "allow": []any{}}
	}
	allow := make([]any, 0, len(models))
	for _, m := range models {
		allow = append(allow, m)
	}
	return map[string]any{"restricted": true, "allow": allow}
}

// importAllowlist resolves one backed-up api key to the model patterns to
// restore, following the G05 mapping rules.
//
// A Node backup carries access{restricted,allow} and a Go backup carries
// allowedModels. `access` wins when present: a restricted-empty key has an
// empty allow list, which is indistinguishable from "no restriction" if only
// the empty list is looked at — so the restricted flag has to be read, and it
// has to be read before the empty list is treated as unrestricted.
func importAllowlist(k map[string]any) []string {
	if access, ok := k["access"].(map[string]any); ok {
		restricted, _ := access["restricted"].(bool)
		allow := stringList(access["allow"])
		if !restricted {
			return nil
		}
		if len(allow) == 0 {
			return []string{db.SentinelDenyAll}
		}
		return allow
	}
	models := stringList(k["allowedModels"])
	if len(models) == 0 {
		return nil
	}
	return models
}

// stringList coerces a JSON array to a string slice, dropping empty entries.
func stringList(v any) []string {
	items, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// intDefault coerces a backup value to a whole non-negative count, returning
// fallback for anything else. JSON has one number type (float64), so a
// hand-edited or older backup can arrive as a float, a string, or nothing at
// all; an unparseable limit restores as its fallback (0 = unlimited) rather
// than failing the whole restore over one column.
func intDefault(v any, fallback int) int {
	switch t := v.(type) {
	case float64:
		if t >= 0 {
			return int(t)
		}
	case int:
		if t >= 0 {
			return t
		}
	case int64:
		if t >= 0 {
			return int(t)
		}
	}
	return fallback
}

// floatDefault is intDefault for the REAL governance columns (the daily
// cost ceiling and its accumulator): a non-negative number passes through,
// anything else restores as the fallback.
func floatDefault(v any, fallback float64) float64 {
	switch t := v.(type) {
	case float64:
		if t >= 0 {
			return t
		}
	case int:
		if t >= 0 {
			return float64(t)
		}
	case int64:
		if t >= 0 {
			return float64(t)
		}
	}
	return fallback
}

// ExportDatabaseJSON marshals the complete database export payload into JSON bytes.
func (h *DashboardHandler) ExportDatabaseJSON(ctx context.Context) ([]byte, error) {
	exp, err := h.exportDatabase(ctx)
	if err != nil {
		return nil, err
	}
	return json.Marshal(exp, json.Deterministic(true))
}

// ImportDatabaseJSON restores database state from JSON bytes.
func (h *DashboardHandler) ImportDatabaseJSON(ctx context.Context, data []byte) error {
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("invalid json payload: %w", err)
	}
	delete(payload, "password")
	_, err := h.importDatabase(ctx, payload, false)
	return err
}

// applyClaudeWebEnabledUpdate coerces the opt-in claude-web toggle to a
// boolean and applies it live: the executor's gate reads the runtime value,
// so the toggle takes effect without a restart. Absent means untouched.
func applyClaudeWebEnabledUpdate(updates map[string]any) {
	raw, present := updates["claudeWebEnabled"]
	if !present {
		return
	}
	if v, ok := raw.(bool); ok {
		executor.SetClaudeWebEnabled(v)
		return
	}
	delete(updates, "claudeWebEnabled")
}

// The section normalizers below keep their section in the payload after
// applying it live: the boot-time restores in NewChatHandler read these same
// sections from the stored blob, so a normalizer that stripped its section
// would lose the setting on every restart. Only a payload that is not the
// expected shape is stripped, and only so garbage never reaches the store.
// (The delete-first shape these used to have was a silent restart-loss trap:
// the toggle took effect immediately, then vanished on the next boot because
// the restore read a section the PUT path had just refused to persist.)

// applyRetryAttemptCapsUpdate normalizes the retry.attempt_caps payload
// (exact/provider/global attempt caps) and applies it live. Absent or
// malformed keys are dropped so a hand edit cannot poison the ladder.
func applyRetryAttemptCapsUpdate(updates map[string]any) {
	raw, present := updates["retry"]
	if !present {
		return
	}
	capsMap, ok := raw.(map[string]any)
	if !ok {
		delete(updates, "retry")
		return
	}
	ac, ok := capsMap["attempt_caps"].(map[string]any)
	if !ok {
		return
	}
	exact := nonNegInt(ac["exact"])
	provider := nonNegInt(ac["provider"])
	global := nonNegInt(ac["global"])
	chat.SetRetryAttemptCaps(exact, provider, global)
}

func nonNegInt(v any) int {
	if f, ok := v.(float64); ok && f > 0 {
		return int(f)
	}
	return 0
}

// applyContextGuardUpdate normalizes the fallback.context_guard setting
// (skip | truncate | off) and applies it live.
func applyContextGuardUpdate(updates map[string]any) {
	raw, present := updates["fallback"]
	if !present {
		return
	}
	fb, ok := raw.(map[string]any)
	if !ok {
		delete(updates, "fallback")
		return
	}
	mode, ok := fb["context_guard"].(string)
	if !ok {
		return
	}
	chat.SetContextGuardMode(mode)
}

// applyBudgetBreachModeUpdate normalizes budget.breach_mode (reject |
// downgrade) and applies it live to the middleware's gate.
func applyBudgetBreachModeUpdate(updates map[string]any) {
	raw, present := updates["budget"]
	if !present {
		return
	}
	b, ok := raw.(map[string]any)
	if !ok {
		delete(updates, "budget")
		return
	}
	mode, ok := b["breach_mode"].(string)
	if !ok {
		return
	}
	budget.SetBreachMode(mode)
}

// applyAccountsBlacklistTTLUpdate normalizes accounts.blacklist_ttl (minutes;
// 0 = the classification cooldown alone) and applies it live.
func applyAccountsBlacklistTTLUpdate(updates map[string]any) {
	raw, present := updates["accounts"]
	if !present {
		return
	}
	a, ok := raw.(map[string]any)
	if !ok {
		delete(updates, "accounts")
		return
	}
	if ttl, ok := a["blacklist_ttl"].(float64); ok {
		chat.SetAccountsBlacklistTTL(int(ttl))
	}
}

// applyKeysAutopruneTTLUpdate normalizes keys.autoprune_ttl (minutes; 0
// disables the sweep) and applies it live.
func applyKeysAutopruneTTLUpdate(updates map[string]any) {
	raw, present := updates["accounts"]
	if !present {
		return
	}
	a, ok := raw.(map[string]any)
	if !ok {
		delete(updates, "accounts")
		return
	}
	if ttl, ok := a["autoprune_ttl"].(float64); ok {
		chat.SetKeysAutopruneTTL(int(ttl))
	}
}

// applySessionAffinityUpdate normalizes routing.session_affinity (off |
// combo | global) and applies it live.
func applySessionAffinityUpdate(updates map[string]any) {
	raw, present := updates["routing"]
	if !present {
		return
	}
	rt, ok := raw.(map[string]any)
	if !ok {
		delete(updates, "routing")
		return
	}
	if mode, ok := rt["session_affinity"].(string); ok {
		chat.SetSessionAffinityMode(mode)
	}
}

// applyToolLoopWatchUpdate normalizes chat.tool_loop_watch (off | log |
// break) and chat.tool_loop_threshold (consecutive repeats before the
// watchdog intervenes) and applies them live. The chat section stays in the
// payload so the boot-time restore finds it, like every section normalizer
// above.
func applyToolLoopWatchUpdate(updates map[string]any) {
	raw, present := updates["chat"]
	if !present {
		return
	}
	c, ok := raw.(map[string]any)
	if !ok {
		delete(updates, "chat")
		return
	}
	if mode, ok := c["tool_loop_watch"].(string); ok {
		chat.SetToolLoopWatch(mode)
	}
	if n, ok := c["tool_loop_threshold"].(float64); ok {
		chat.SetToolLoopThreshold(int(n))
	}
	if mode, ok := c["pii_vault"].(string); ok {
		piivault.SetMode(mode)
	}
}

// applyAdmissionSettings pushes the stored per-account admission bounds onto
// the live resilience controller. Nil-safe: handlers built outside a boot (and
// tests) have no controller.
func (h *DashboardHandler) applyAdmissionSettings() {
	if h == nil || h.Resilience == nil {
		return
	}
	h.Resilience.SetSemaphoreOptions(chat.AdmissionOptions(h.Repo))
}
