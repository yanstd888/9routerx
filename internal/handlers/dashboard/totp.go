// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	json "encoding/json/v2"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/yanstd888/9routerx/internal/auth"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/log"
)

// TOTP 2FA (E2): the settings endpoints manage the enrollment, and the login
// handler requires a code (or a backup code) when the enrollment is enabled.
// Backup codes are bcrypt-hashed; the plain list is shown once at enroll time
// and never stored.

// readTOTPConfig reads the stored enrollment state (an empty config when the
// operator never enrolled). The live push is the fallback so a settings write
// that has not been flushed still gates the login. Storage is read first: a
// malformed stored value must stay an error even when the live copy is
// enabled, or the login gate masks the broken value it will fall back to after
// a restart. A storage or decode error is returned, never read as "2FA
// disabled": that would silently drop the factor.
func (h *DashboardHandler) readTOTPConfig() (auth.TOTPConfig, error) {
	live := auth.TOTPConfigLive()
	raw, err := settingsOrFail(h)
	if err != nil {
		return auth.TOTPConfig{}, err
	}
	stored, ok := raw["totp"]
	if !ok || stored == nil {
		return live, nil
	}
	blob, ok := stored.(map[string]any)
	if !ok {
		return auth.TOTPConfig{}, fmt.Errorf("totp setting has type %T, want object", stored)
	}
	blobBytes, err := json.Marshal(blob)
	if err != nil {
		return auth.TOTPConfig{}, fmt.Errorf("encode totp setting: %w", err)
	}
	var cfg auth.TOTPConfig
	if err := json.Unmarshal(blobBytes, &cfg); err != nil {
		return auth.TOTPConfig{}, fmt.Errorf("decode totp setting: %w", err)
	}
	if live.Enabled {
		return live, nil
	}
	return cfg, nil
}

// writeTOTPConfig persists the enrollment state and applies it live to the
// login gate.
func (h *DashboardHandler) writeTOTPConfig(cfg auth.TOTPConfig) error {
	if err := h.Repo.UpdateSettingsRaw(map[string]any{"totp": cfg}); err != nil {
		return err
	}
	auth.SetTOTPConfig(cfg)
	return nil
}

// revokeSessionsAfterFactorChange invalidates every session issued before a
// second-factor change, so a session minted before TOTP existed cannot outlive
// the factor it bypassed. The caller gets a fresh cookie to keep using the
// dashboard it is on.
func (h *DashboardHandler) revokeSessionsAfterFactorChange(w http.ResponseWriter, r *http.Request) {
	floor := auth.RevokeSessionsAt(time.Now())
	if err := h.Repo.UpdateSettingsRaw(map[string]any{"sessionRevokedBefore": floor}); err != nil {
		log.Warn("auth", "could not persist the session revocation floor", "error", err)
	}
	if token, err := auth.Sign(auth.Secret(), time.Now()); err == nil {
		auth.SetCookie(w, r, token)
	}
}

// HandleTOTPStatus serves GET /api/auth/totp: the enrollment state without
// any secret material.
func (h *DashboardHandler) HandleTOTPStatus(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.readTOTPConfig()
	if err != nil {
		log.Error("auth", "totp status read failed", "error", err)
		handlerutil.WriteJSONError(w, http.StatusServiceUnavailable, "two-factor configuration unreadable; fix the stored TOTP settings")
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"enabled":     cfg.Enabled,
		"backupCount": len(cfg.BackupCodes),
		"enrolledAt":  cfg.EnrolledAt,
	})
}

// HandleTOTPEnrollStart serves POST /api/auth/totp/enroll-start: generates a
// secret + otpauth URI and stages it (not enabled yet) until the first code
// verifies.
func (h *DashboardHandler) HandleTOTPEnrollStart(w http.ResponseWriter, r *http.Request) {
	if _, err := h.readTOTPConfig(); err != nil {
		log.Error("auth", "totp enroll read failed", "error", err)
		handlerutil.WriteJSONError(w, http.StatusServiceUnavailable, "two-factor configuration unreadable; fix the stored TOTP settings")
		return
	}
	secret, uri, err := auth.GenerateTOTPSecret("dashboard-owner", "9RouterX")
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	staged := auth.TOTPConfig{Secret: secret, EnrolledAt: time.Now().UTC()}
	if err := h.writeTOTPConfig(staged); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"otpauthUri": uri,
		"secret":     secret,
	})
}

// HandleTOTPEnrollVerify serves POST /api/auth/totp/enroll-verify: the first
// code verifies the staged secret, generates the backup codes, and flips the
// enrollment enabled. The plain backup codes are returned exactly once.
func (h *DashboardHandler) HandleTOTPEnrollVerify(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code string `json:"code"`
	}
	if err := json.UnmarshalRead(r.Body, &body); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	cfg, err := h.readTOTPConfig()
	if err != nil {
		log.Error("auth", "totp verify read failed", "error", err)
		handlerutil.WriteJSONError(w, http.StatusServiceUnavailable, "two-factor configuration unreadable; fix the stored TOTP settings")
		return
	}
	if cfg.Secret == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "no enrollment staged — start one first")
		return
	}
	step, ok := auth.VerifyTOTPCodeStep(cfg.Secret, body.Code, time.Now())
	if !ok {
		handlerutil.WriteJSONError(w, http.StatusUnauthorized, "code does not match — try the next code or re-scan")
		return
	}
	plain, hashed, err := auth.GenerateBackupCodes()
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	cfg.Enabled = true
	cfg.BackupCodes = hashed
	cfg.LastUsedStep = step
	if err := h.writeTOTPConfig(cfg); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	h.revokeSessionsAfterFactorChange(w, r)
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"enabled":     true,
		"backupCodes": plain,
	})
}

// HandleTOTPDisable serves POST /api/auth/totp/disable: clears the enrollment
// (the operator's dashboard session already passed the step-up auth gate).
func (h *DashboardHandler) HandleTOTPDisable(w http.ResponseWriter, r *http.Request) {
	if err := h.writeTOTPConfig(auth.TOTPConfig{}); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	h.revokeSessionsAfterFactorChange(w, r)
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"disabled": true})
}

// backupCodeMu serializes the match-and-burn of the backup-code list. Without
// it two concurrent logins match the same snapshot and both mint a session,
// losing the one-time property. One gateway process is covered; a deployment
// sharing the data directory across processes would still need a conditional
// update in the database.
var backupCodeMu sync.Mutex

// totpUseMu serializes the check-and-record of the last accepted TOTP step,
// the same way backupCodeMu protects the backup codes.
var totpUseMu sync.Mutex

// totpLoginGate is the login handler's second factor: when the enrollment is
// enabled, a correct password alone is not enough. The code may be a TOTP
// code or one of the one-time backup codes (which burns on use).
//
// The gate is deliberately pure: it never writes a response. The login handler
// owns the wire shape — a missing code is a 200 "totpRequired" prompt, a wrong
// code is a generic 401 — so both the first and second login step share one
// decision without double-writing the response.
func (h *DashboardHandler) totpLoginGate(w http.ResponseWriter, r *http.Request, payload struct {
	Password    string `json:"password"`
	NewPassword string `json:"newPassword"`
	Code        string `json:"code"`
}, ip string) (secondFactorRequired bool, proceed bool, err error) {
	cfg, err := h.readTOTPConfig()
	if err != nil {
		return false, false, err
	}
	if !cfg.Enabled {
		return false, true, nil
	}
	code := strings.TrimSpace(payload.Code)
	if code == "" {
		return true, false, nil
	}
	totpUseMu.Lock()
	// Re-read under the lock: a concurrent login may already have used this code.
	cfg, err = h.readTOTPConfig()
	if err != nil {
		totpUseMu.Unlock()
		return false, false, err
	}
	step, ok := auth.VerifyTOTPCodeStep(cfg.Secret, code, time.Now())
	if ok && step > cfg.LastUsedStep {
		cfg.LastUsedStep = step
		if err := h.writeTOTPConfig(cfg); err != nil {
			log.Warn("auth", "totp used step could not be recorded", "error", err)
			ok = false
		}
	} else {
		ok = false
	}
	totpUseMu.Unlock()
	if ok {
		return false, true, nil
	}
	backupCodeMu.Lock()
	// Re-read under the lock: a concurrent login may already have burned it.
	cfg, err = h.readTOTPConfig()
	if err != nil {
		backupCodeMu.Unlock()
		return false, false, err
	}
	idx, matched := auth.MatchBackupCode(cfg.BackupCodes, code)
	var burnErr error
	if matched {
		cfg.BackupCodes = auth.BurnBackupCode(cfg.BackupCodes, idx)
		burnErr = h.writeTOTPConfig(cfg)
	}
	backupCodeMu.Unlock()
	if matched {
		if burnErr != nil {
			log.Warn("auth", "totp backup code could not be burned", "error", burnErr)
			return false, false, nil
		}
		return false, true, nil
	}
	return false, false, nil
}
