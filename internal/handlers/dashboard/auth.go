// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	json "encoding/json/v2"

	"github.com/yanstd888/9routerx/internal/auth"
	"github.com/yanstd888/9routerx/internal/config"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/log"
	"github.com/yanstd888/9routerx/internal/middleware"
	"github.com/yanstd888/9routerx/internal/securitylog"
)

// resetHint mirrors upstream RESET_HINT in src/app/api/auth/login/route.js.
const resetHint = "Forgot password? Reset to default via 9RouterX CLI → Settings → Reset Password to Default."

// HandleAuthLogin handles POST /api/auth/login: verify the dashboard password
// and, when TOTP enrollment is enabled, require a second factor before a
// session is issued. Mirrors upstream
// src/app/api/auth/login/route.js: progressive per-client lockout (429 +
// Retry-After), tunnel/tailscale gate, SSO-only gate, bcrypt hash first with
// INITIAL_PASSWORD / "123456" fallback, and no session cookie for a remote
// caller still on the well-known default password (CVE-2026-56679 class).
func (h *DashboardHandler) HandleAuthLogin(w http.ResponseWriter, r *http.Request) {
	h.handleLogin(w, r, false)
}

// HandleAuthLoginTOTP handles POST /api/auth/login/totp: the second step of a
// password + TOTP sign-in. The password is checked again here, so a caller who
// never passed the first factor cannot mint a session through this route.
func (h *DashboardHandler) HandleAuthLoginTOTP(w http.ResponseWriter, r *http.Request) {
	h.handleLogin(w, r, true)
}

func (h *DashboardHandler) handleLogin(w http.ResponseWriter, r *http.Request, secondFactorStep bool) {
	ip := auth.LoginClientIP(r)

	body, err := io.ReadAll(r.Body)
	if err != nil {
		writePlainError(w, http.StatusBadRequest, "failed to read body")
		return
	}
	defer func() { _ = r.Body.Close() }()

	var payload struct {
		Password    string `json:"password"`
		NewPassword string `json:"newPassword"`
		Code        string `json:"code"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		writePlainError(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	raw, err := settingsOrFail(h)
	if err != nil {
		log.Error("auth", "login settings read failed", "error", err)
		writePlainError(w, http.StatusServiceUnavailable, "settings unavailable, try again")
		return
	}

	// H-04: a request whose Host is not a loopback/IP/config host or a
	// configured tunnel hostname is a DNS-rebinding attempt; refuse before any
	// credential is checked and before any cookie could be issued for that
	// origin. The /v1/api alias reaches this same handler with the same Host.
	if !auth.TrustedDashboardHost(r, raw) {
		writePlainError(w, http.StatusForbidden, "Host not allowed")
		return
	}

	if auth.TunnelLoginBlocked(r, raw) {
		writePlainError(w, http.StatusForbidden, "Dashboard access via tunnel is disabled")
		return
	}
	if msg, disabled := ssoPasswordDisabled(raw); disabled {
		writePlainError(w, http.StatusForbidden, msg)
		return
	}

	// Reserve the attempt before the password check: the check-then-record pair
	// around bcrypt let a parallel burst all pass the lockout check before the
	// first failure was recorded.
	locked, retryAfter, cancelAttempt := auth.ReserveLoginAttemptCancelable(ip)
	if locked {
		writeLoginLocked(w, retryAfter)
		return
	}

	passwordOK, verifyErr := h.verifyDashboardPasswordErr(payload.Password)
	if verifyErr != nil {
		cancelAttempt()
		log.Error("auth", "login password verification failed", "error", verifyErr)
		writePlainError(w, http.StatusServiceUnavailable, "settings unavailable, try again")
		return
	}
	if passwordOK {
		if secondFactorStep {
			cfg, err := h.readTOTPConfig()
			if err != nil {
				cancelAttempt()
				log.Error("auth", "totp config read failed", "error", err)
				writePlainError(w, http.StatusServiceUnavailable, "two-factor configuration unreadable; fix the stored TOTP settings")
				return
			}
			if !cfg.Enabled {
				cancelAttempt()
				noStore(w)
				handlerutil.WriteJSON(w, http.StatusBadRequest, map[string]any{
					"success": false,
					"error":   "Two-factor authentication is not enabled.",
				})
				return
			}
		}
		secondFactorRequired, proceed, gateErr := h.totpLoginGate(w, r, payload, ip)
		if gateErr != nil {
			cancelAttempt()
			log.Error("auth", "totp gate failed", "error", gateErr)
			writePlainError(w, http.StatusServiceUnavailable, "two-factor configuration unreadable; fix the stored TOTP settings")
			return
		}
		if secondFactorRequired {
			// Password was right; the caller still needs to supply a code. No
			// session and no success audit record, but the reservation made
			// before the password check must not count as a failure: clear the
			// bucket so a prompt costs nothing. (Cancelling only this
			// reservation would leave a lock installed by it, and the bucket's
			// earlier failures, in place.)
			auth.RecordLoginSuccess(ip)
			noStore(w)
			handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
				"success":      false,
				"totpRequired": true,
			})
			return
		}
		if !proceed {
			// A wrong TOTP or backup code counts like a bad credential: the
			// per-client lockout also bounds online code guessing. The
			// reservation made before the password check already counted this
			// attempt, so it must not be recorded a second time.
			if locked, retryAfter := auth.LoginLocked(ip); locked {
				securitylog.Record(securitylog.Entry{
					Type:      "login_locked",
					Severity:  "warn",
					IP:        ip,
					Actor:     "dashboard",
					Method:    "POST",
					Path:      r.URL.Path,
					Status:    http.StatusTooManyRequests,
					Detail:    "Login locked after failed second factor",
					UserAgent: r.UserAgent(),
				})
				writeLoginLocked(w, retryAfter)
				return
			}
			securitylog.Record(securitylog.Entry{
				Type:      "login_totp_failed",
				Severity:  "warn",
				IP:        ip,
				Actor:     "dashboard",
				Method:    "POST",
				Path:      r.URL.Path,
				Status:    http.StatusUnauthorized,
				Detail:    "Invalid second factor",
				UserAgent: r.UserAgent(),
			})
			h.recordAudit(r, AuditActionLoginFailed, ip, nil, map[string]any{"result": "totp_failure"})
			noStore(w)
			handlerutil.WriteJSON(w, http.StatusUnauthorized, map[string]any{
				"success":      false,
				"totpRequired": true,
				"error":        "Authentication failed.",
			})
			return
		}
		auth.RecordLoginSuccess(ip)
		// The remote default-password refusal gates every way out of this
		// branch, including a caller that supplies newPassword: otherwise a
		// remote attacker who knows the default password rotates it and walks
		// away with a session (CVE-2026-56679 class).
		if mustChangeDefaultPassword(r, raw) {
			securitylog.Record(securitylog.Entry{
				Type:      "login_default_password",
				Severity:  "critical",
				IP:        ip,
				Actor:     "dashboard",
				Method:    "POST",
				Path:      r.URL.Path,
				Status:    http.StatusForbidden,
				Detail:    "Default password must be changed before remote access",
				UserAgent: r.UserAgent(),
			})
			noStore(w)
			handlerutil.WriteJSON(w, http.StatusForbidden, map[string]any{
				"success": false,
				"error": "Default password must be changed before remote access. " +
					"Change it from the local machine (or set INITIAL_PASSWORD).",
				"mustChangePassword": true,
			})
			return
		}
		if payload.NewPassword != "" {
			if err := h.changeDashboardPassword(payload.Password, payload.NewPassword); err != nil {
				noStore(w)
				handlerutil.WriteJSON(w, http.StatusBadRequest, map[string]any{
					"success": false,
					"error":   err.Error(),
				})
				return
			}
		}
		securitylog.Record(securitylog.Entry{
			Type:      "login_success",
			Severity:  "info",
			IP:        ip,
			Actor:     "dashboard",
			Method:    "POST",
			Path:      r.URL.Path,
			Status:    http.StatusOK,
			Detail:    "Password sign-in",
			UserAgent: r.UserAgent(),
		})
		// Compliance trail (FASE 10.6): the sign-in sits beside the security
		// log entry, which owns the request-level detail.
		h.recordAudit(r, AuditActionLogin, ip, nil, map[string]any{"result": "success"})
		token, err := auth.Sign(auth.Secret(), time.Now())
		if err != nil {
			writePlainError(w, http.StatusInternalServerError, "Failed to create session")
			return
		}
		auth.SetCookie(w, r, token)
		noStore(w)
		handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
			"success":            true,
			"mustChangePassword": false,
		})
		return
	}

	// The reservation before the check already counted this failure.
	remaining := auth.LoginAttemptsLeft(ip)
	if locked, retryAfter := auth.LoginLocked(ip); locked {
		securitylog.Record(securitylog.Entry{
			Type:      "login_locked",
			Severity:  "warn",
			IP:        ip,
			Actor:     "dashboard",
			Method:    "POST",
			Path:      r.URL.Path,
			Status:    http.StatusTooManyRequests,
			Detail:    "Login locked after failed attempts",
			UserAgent: r.UserAgent(),
		})
		writeLoginLocked(w, retryAfter)
		return
	}
	securitylog.Record(securitylog.Entry{
		Type:      "login_failed",
		Severity:  "warn",
		IP:        ip,
		Actor:     "dashboard",
		Method:    "POST",
		Path:      r.URL.Path,
		Status:    http.StatusUnauthorized,
		Detail:    "Invalid password",
		UserAgent: r.UserAgent(),
	})
	h.recordAudit(r, AuditActionLoginFailed, ip, nil, map[string]any{"result": "failure"})
	noStore(w)
	handlerutil.WriteJSON(w, http.StatusUnauthorized, map[string]any{
		"error":               "Invalid password. " + strconv.Itoa(remaining) + " attempt(s) left before lockout.",
		"remainingBeforeLock": remaining,
	})
}

// HandleAuthLogout handles POST /api/auth/logout: clear the session cookie
// and, when the caller actually holds a valid session, revoke every session
// issued so far. The dashboard session is a stateless JWT, so without the
// revocation stamp a token that leaked kept verifying for its full 24h TTL no
// matter how many times its holder logged out (audit B-06). The stamp is the
// stateless equivalent of a server-side session table and is global by design:
// a localhost gateway has one operator, and the other-browser re-login is the
// price the leaked token pays for. A caller with no session changes nothing —
// logout without a cookie stays the harmless no-op it was, so a cross-site
// form POST cannot kick every logged-in browser.
func (h *DashboardHandler) HandleAuthLogout(w http.ResponseWriter, r *http.Request) {
	// The route is registered outside RequireDashboardAuth, so it runs the
	// same origin check itself: a cross-site POST must not clear the victim's
	// cookie or, when the cookie is sent, revoke every session.
	if !middleware.IsSafeCSRFOrigin(r) {
		http.Error(w, "CSRF: invalid origin", http.StatusForbidden)
		return
	}
	if auth.SessionValid(r) {
		floor := auth.RevokeSessionsAt(time.Now())
		// Persist so a restart does not resurrect the revoked tokens: the
		// floor is restored at boot from this settings value. A persistence
		// failure leaves the in-memory floor active for this run; the next
		// logout rewrites it.
		if err := h.Repo.UpdateSettingsRaw(map[string]any{"sessionRevokedBefore": floor}); err != nil {
			log.Warn("auth", "logout could not persist the session revocation floor", "error", err)
		}
	}
	auth.ClearCookie(w, r)
	noStore(w)
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"success": true})
}

// HandleAuthStatus handles GET /api/auth/status (upstream parity).
func (h *DashboardHandler) HandleAuthStatus(w http.ResponseWriter, r *http.Request) {
	raw := settingsOrEmpty(h)
	claims := auth.SessionClaimSet(r)
	displayName, loginMethod := "Password user", "Password"
	var oidcName, oidcEmail, samlName, samlEmail *string
	var oidcLogin, samlLogin bool
	if claims != nil {
		switch {
		case claims.Saml:
			samlLogin = true
			loginMethod = "SAML"
			samlName, samlEmail = strPtr(claims.SamlName), strPtr(claims.SamlEmail)
			displayName = firstNonEmptyStr(claims.SamlName, claims.SamlEmail, "SAML user")
		case claims.Oidc:
			oidcLogin = true
			loginMethod = "OIDC"
			oidcName, oidcEmail = strPtr(claims.OidcName), strPtr(claims.OidcEmail)
			displayName = firstNonEmptyStr(claims.OidcName, claims.OidcEmail, "OIDC user")
		}
	}
	noStore(w)
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"requireLogin": auth.RequireLogin(h.Repo),
		// Effective mode, not the stored one: a legacy stored SSO mode has
		// no login flow in this build and password login stays available
		// (ssoPasswordDisabled), so reporting "sso" here would make the
		// login page hide the only working form.
		"authMode":       effectiveAuthMode(raw),
		"ssoType":        stringOr(raw, "ssoType", "oidc"),
		"oidcConfigured": oidcConfigured(raw),
		"oidcLoginLabel": loginLabel(raw, "oidcLoginLabel", "Sign in with OIDC"),
		"samlConfigured": samlConfigured(raw),
		"samlLoginLabel": loginLabel(raw, "samlLoginLabel", "Sign in with SAML SSO"),
		"hasPassword":    hasStoredPassword(raw),
		"displayName":    displayName,
		"loginMethod":    loginMethod,
		"authenticated":  claims != nil,
		"oidcName":       oidcName,
		"oidcEmail":      oidcEmail,
		"oidcLogin":      oidcLogin,
		"samlName":       samlName,
		"samlEmail":      samlEmail,
		"samlLogin":      samlLogin,
	})
}

// HandleRequireLogin handles GET /api/settings/require-login. Unlike upstream
// it also returns `authenticated` so the SPA can trust the server about the
// session instead of a client-side flag.
func (h *DashboardHandler) HandleRequireLogin(w http.ResponseWriter, r *http.Request) {
	raw := settingsOrEmpty(h)
	tunnelAccess := true
	if v, ok := raw["tunnelDashboardAccess"].(bool); ok {
		tunnelAccess = v
	}
	noStore(w)
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"requireLogin":          auth.RequireLogin(h.Repo),
		"tunnelDashboardAccess": tunnelAccess,
		"tunnelUrl":             stringOr(raw, "tunnelUrl", ""),
		"tailscaleUrl":          stringOr(raw, "tailscaleUrl", ""),
		"authenticated":         auth.SessionValid(r),
	})
}

// settingsOrFail is settingsOrEmpty for gates that must fail closed: a
// storage error is returned instead of being read as "nothing configured".
// A nil map is still a fresh install, not an error.
func settingsOrFail(h *DashboardHandler) (map[string]any, error) {
	if h == nil || h.Repo == nil {
		return nil, errors.New("settings store unavailable")
	}
	raw, err := h.Repo.GetSettingsRaw()
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return map[string]any{}, nil
	}
	return raw, nil
}

// settingsOrEmpty loads the raw settings map, falling back to an empty map so a
// DB error degrades to "login required, no password" instead of panicking.
func settingsOrEmpty(h *DashboardHandler) map[string]any {
	raw, err := h.Repo.GetSettingsRaw()
	if err != nil || raw == nil {
		return map[string]any{}
	}
	return raw
}

func hasStoredPassword(raw map[string]any) bool {
	hash, _ := raw["password"].(string)
	return hash != ""
}

func stringOr(m map[string]any, key, fallback string) string {
	if v, ok := m[key].(string); ok && v != "" {
		return v
	}
	return fallback
}

// noStore marks auth responses uncacheable (upstream NO_STORE_HEADERS).
func noStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
}

// writeLoginLocked answers 429 with the upstream lockout shape and header.
func writeLoginLocked(w http.ResponseWriter, retryAfter int) {
	w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
	noStore(w)
	handlerutil.WriteJSON(w, http.StatusTooManyRequests, map[string]any{
		"error":      "Too many failed attempts. Try again in " + strconv.Itoa(retryAfter) + "s. " + resetHint,
		"retryAfter": retryAfter,
		"resetHint":  resetHint,
	})
}

// ssoPasswordDisabled never disables password login. The previous
// SSO-only gate assumed an OIDC/SAML login flow behind it; this build ships
// only the settings, metadata and connection-test endpoints, no IdP login.
// Honouring authMode=sso here would lock the operator out with no replacement
// path, so a stored sso value (legacy DB, imported bundle) fails safe to
// password login. Settings save refuses new sso values outright
// (validateAuthModeUpdate in settings.go).
func ssoPasswordDisabled(raw map[string]any) (string, bool) {
	return "", false
}

// effectiveAuthMode is the mode the login page can actually act on. Stored
// SSO modes (legacy DB, imported bundle) collapse to password, matching
// ssoPasswordDisabled; anything else passes through.
func effectiveAuthMode(raw map[string]any) string {
	switch strings.ToLower(strings.TrimSpace(stringOr(raw, "authMode", "password"))) {
	case "sso", "oidc", "saml", "both":
		return "password"
	default:
		return stringOr(raw, "authMode", "password")
	}
}

// ssoTypeOf resolves the active SSO flavor, defaulting to oidc unless the
// legacy saml authMode (without an explicit ssoType) says otherwise.
func ssoTypeOf(raw map[string]any, authMode string) string {
	if v := strings.ToLower(strings.TrimSpace(stringOr(raw, "ssoType", ""))); v != "" {
		return v
	}
	if authMode == "saml" {
		return "saml"
	}
	return "oidc"
}

// oidcConfigured mirrors upstream isOidcConfigured: issuer + client ID +
// client secret must all be present.
func oidcConfigured(raw map[string]any) bool {
	return trimTrailingSlashes(stringOr(raw, "oidcIssuerUrl", "")) != "" &&
		strings.TrimSpace(stringOr(raw, "oidcClientId", "")) != "" &&
		strings.TrimSpace(stringOr(raw, "oidcClientSecret", "")) != ""
}

// samlConfigured mirrors upstream isSamlConfigured: entry point + IdP cert.
func samlConfigured(raw map[string]any) bool {
	return strings.TrimSpace(stringOr(raw, "samlEntryPoint", "")) != "" &&
		strings.TrimSpace(stringOr(raw, "samlCert", "")) != ""
}

func trimTrailingSlashes(v string) string {
	return strings.TrimRight(strings.TrimSpace(v), "/")
}

func loginLabel(raw map[string]any, key, fallback string) string {
	if v := strings.TrimSpace(stringOr(raw, key, "")); v != "" {
		return v
	}
	return fallback
}

// mustChangeDefaultPassword mirrors upstream's remote fresh-install guard: the
// well-known default password on a non-local connection forces a rotation
// before any session cookie is issued.
func loginRequestIsLocal(r *http.Request) bool {
	if forwardedClientIsRemote(r) {
		return false
	}
	client, err := netip.ParseAddr(auth.LoginClientIP(r))
	return err == nil && client.Unmap().IsLoopback()
}

// forwardedClientIsRemote reports whether a forwarding header names a client
// that is not loopback. The socket peer alone cannot answer "local": a tunnel
// or reverse proxy in front of the dashboard also connects from 127.0.0.1, so a
// request carrying a remote forwarded address is remote regardless of the peer.
func forwardedClientIsRemote(r *http.Request) bool {
	for _, header := range []string{"X-Forwarded-For", "X-Real-IP", "CF-Connecting-IP", "True-Client-IP", "Forwarded"} {
		for _, value := range r.Header.Values(header) {
			for _, part := range strings.Split(value, ",") {
				part = strings.TrimSpace(part)
				if part == "" {
					continue
				}
				// Forwarded carries "for=1.2.3.4;proto=https" pairs.
				if i := strings.Index(strings.ToLower(part), "for="); i >= 0 {
					part = part[i+4:]
				}
				part = strings.Trim(part, `"`)
				if host, _, err := net.SplitHostPort(part); err == nil {
					part = host
				}
				addr, err := netip.ParseAddr(strings.Trim(part, "[]"))
				if err != nil || !addr.Unmap().IsLoopback() {
					return true
				}
			}
		}
	}
	return false
}

func mustChangeDefaultPassword(r *http.Request, raw map[string]any) bool {
	return !hasStoredPassword(raw) &&
		config.LoadConfig().InitialPassword == "" &&
		(auth.TunnelHost(r, raw) || !loginRequestIsLocal(r))
}

// strPtr maps an empty identity claim to JSON null (upstream status shape).
func strPtr(v string) *string {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	return &v
}
