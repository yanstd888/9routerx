// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package dashboard

import (
	json "encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/keikey"
	"github.com/yanstd888/9routerx/internal/log"
	"github.com/yanstd888/9routerx/internal/middleware"
	"github.com/yanstd888/9routerx/internal/models"
)

// HandleGetApiKeys handles GET /api/keys.
//
// Keys issued by this build store only an argon2id verifier, so their `key`
// field is empty and `revealable` is false; the row carries the mask instead.
// Rows written while issue #199 kept the plaintext are still revealed to a
// dashboard credential so an operator can migrate their clients, and a caller
// holding only an engine client key keeps getting the masked value — one
// leaked key cannot dump the whole key set.
func (h *DashboardHandler) HandleGetApiKeys(w http.ResponseWriter, r *http.Request) {
	protectKeyReveal(w)
	keys, err := h.Repo.GetApiKeys()
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	privileged := middleware.CallerIsDashboardPrivileged(h.Repo, r)
	// Access is a second table, so it is read in one query for the whole list
	// rather than once per key. A read failure must NOT read as "no
	// restriction": the gate fails closed on exactly that error (see
	// internal/handlers/chat/access.go), so reporting the keys as unrestricted
	// here would have the dashboard advertise an open key the request path is
	// in fact denying. Every key is reported restricted-with-nothing-allowed
	// instead, which is the safe direction and matches what the gate will do.
	allowlists, err := h.Repo.GetAllowedModelsForKeys(apiKeyIDs(keys))
	accessReadFailed := err != nil
	if accessReadFailed {
		log.Error("apikeys", "read model allowlists for the key list failed; reporting every key as restricted", "error", err)
		allowlists = map[string][]string{}
	}
	// The effective policy is the key's own rows unioned with its plan's, which
	// is what the gate enforces. The plan half is one joined query for the whole
	// page for the same reason the allowlist is.
	plans, planErr := h.Repo.GetPlansForKeys(apiKeyIDs(keys))
	if planErr != nil && !errors.Is(planErr, db.ErrNoPlansTable) {
		// The plan half of the union is unknown for every key on this page, so
		// the union is unknown — the same fail-closed answer as above rather
		// than reporting the own rows as if they were the whole policy.
		log.Error("apikeys", "read plans for the key list failed; reporting every key as restricted", "error", planErr)
		accessReadFailed = true
	}

	// The spend a tokenQuota is measured against is one statement for the
	// whole page: the ledger scan the sum runs over is the listing's heaviest
	// read, and paying it once per row was the N+1 that dominated the request
	// on a ledger past a hundred thousand rows.
	usage, usageErr := h.Repo.GetApiKeyTokenUsageForKeys(r.Context(), keys)
	if usageErr != nil {
		// A read failure reports 0 rather than failing the listing, because
		// the progress bar is informational; the limiter enforces the same
		// quota from the same repository read on the request path.
		log.Warn("apikeys", "usage read for the key list failed; reporting zero spend", "error", usageErr)
		usage = map[string]int{}
	}

	sanitized := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		if k == nil {
			continue
		}
		var access keyAccess
		if accessReadFailed {
			access = keyAccess{Restricted: true, Allow: []string{}}
		} else {
			// The key's rows alone understate the policy whenever a plan is
			// attached, and the direction is always widening (see
			// withPlanPatterns), so the union is what "what may this key call"
			// has to answer.
			access = accessFromPatterns(unionModelPatterns(allowlists[k.ID], plans[k.ID].AllowedModels))
		}
		secret := apiKeySecretFor(k, privileged)
		if secret != "" {
			logKeyReveal(r, "client_key", k.ID)
		}
		sanitized = append(sanitized, map[string]any{
			// The Node dashboard reads access{restricted,allow}; Go's own
			// clients read the columns above. `access` is the EFFECTIVE policy
			// — the key's rows unioned with its plan's — because that is what
			// the gate enforces and what an operator reading the list means by
			// "what may this key call".
			"access": access,
			"id":     k.ID, "key": secret, "keyDisplay": apiKeyDisplay(k), "name": k.Name,
			// A hash-only row has no plaintext left, so the dashboard must offer
			// no reveal control for it. Legacy rows keep their plaintext for the
			// transition period and stay revealable here.
			"revealable": !db.IsHashedKeyRow(k),
			"machineId":  k.MachineID, "isActive": k.IsActive, "createdAt": k.CreatedAt,
			// The governance columns belong in the list, not only behind a
			// per-key fetch: the dashboard has to tell a constrained key from
			// an unconstrained one at a glance, and omitting them here made
			// every row read as "unrestricted" no matter what was set.
			"rateLimitRpm":         intOrZero(k.RateLimitRPM),
			"rateLimitTpm":         intOrZero(k.RateLimitTPM),
			"rateLimitConcurrency": intOrZero(k.RateLimitConcurrency),
			"tokenQuota":           intOrZero(k.TokenQuota),
			"queueTimeoutMs":       intOrZero(k.QueueTimeoutMs),
			// F-2 per-period budget. They travel with the row for the same
			// reason the rate limits do: a key with a ceiling configured has to
			// be distinguishable from one without at a glance, and omitting
			// them made every row read as unbudgeted.
			"limitMicros":  k.LimitMicros,
			"limitTokens":  k.LimitTokens,
			"budgetPeriod": k.BudgetPeriod,
			"alertPct":     k.AlertPct,
			"hardCutoff":   k.HardCutoff,
			// F-3 plan assignment. The Edit key & policy modal seeds its Plan
			// dropdown from apiKey.planId ?? '' and sends the value back on
			// every Save, where an empty string is a deliberate detach (PUT
			// /api/keys/{id}). Omitting the column here made every save send
			// '' and silently drop the key's plan and its budget (#443).
			"planId":     stringOrEmpty(k.PlanID),
			"expiresAt":  stringOrEmpty(k.ExpiresAt),
			"lastUsedAt": stringOrEmpty(k.LastUsedAt),
			"usedCount":  intOrZero(k.UsedCount),
			"metadata":   stringOrEmpty(k.Metadata),
			// #365 The spend a tokenQuota is measured against. The dashboard
			// renders it against the quota as a progress bar and offers a
			// reset, so it has to travel with the row: without it every
			// exhausted key looked untouched and every untouched one looked
			// exhausted.
			"usedTokens": usage[k.ID],
			// serenhope per-key governance (port(serenhope)): the same
			// at-a-glance rule the rate limits follow — the policy modal seeds
			// its fields and the row badges read them straight off this
			// listing, so a column missing here read as "unset" no matter what
			// was stored.
			"dailyCostLimit":       k.DailyCostLimit,
			"costSpent":            k.CostSpent,
			"costDay":              k.CostDay,
			"ipWhitelist":          k.IPWhitelist,
			"systemPrompt":         k.SystemPrompt,
			"permissions":          k.Permissions,
			"requestLimit":         k.RequestLimit,
			"usedRequests":         k.UsedRequests,
			"requestResetInterval": k.RequestResetInterval,
			"requestResetAt":       k.RequestResetAt,
		})
	}
	handlerutil.WriteJSON(w, http.StatusOK, sanitized)
}

// apiKeySecretFor returns the stored secret to a dashboard credential and the
// masked value to everyone else. A hash-only row has no plaintext left — its
// secret exists only as a verifier — so it returns an empty string and the UI
// falls back to the mask with no reveal control.
func apiKeySecretFor(k *models.APIKey, privileged bool) string {
	if !privileged || db.IsHashedKeyRow(k) {
		return ""
	}
	return k.Key
}

// apiKeyDisplay returns the masked value for a key. The stored keyDisplay
// is never returned verbatim: a pre-#888 row stores the 8+4 "***" mask,
// which discloses a 9–12 rune key whole. db.DisplayMask reduces every
// stored spelling to the one bullet format the dashboard renders.
func apiKeyDisplay(k *models.APIKey) string {
	return db.DisplayMask(k)
}

// maskClientKey shows the first/last few chars of a client key (dashboard
// display only).
//
// The mask keeps the key's exact length. Collapsing the middle to a single
// ellipsis told the reader two things it had no business knowing: that the key
// was longer than twelve characters, and roughly how much longer. A mask whose
// length tracks the thing it hides is not a mask — it is a length oracle.
//
// Keeping the count also means a revealed key and its mask occupy the same
// width, so the row does not reflow when the operator presses reveal and the
// buttons beside the value stay where they were.
func maskClientKey(key string) string {
	return keikey.Mask(key)
}

// apiKeyIDs collects the non-empty ids of a key listing, for the single
// batched allowlist read behind the list's `access` field.
func apiKeyIDs(keys []*models.APIKey) []string {
	ids := make([]string, 0, len(keys))
	for _, k := range keys {
		if k != nil && k.ID != "" {
			ids = append(ids, k.ID)
		}
	}
	return ids
}

// intOrZero unwraps an optional int column, treating NULL and 0 alike: both
// mean "no limit configured".
func intOrZero(v *int) int {
	if v == nil {
		return 0
	}
	return *v
}

// stringOrEmpty unwraps an optional text column, normalizing NULL to "".
func stringOrEmpty(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

// apiKeyQuotaResetAt was the reset stamp reader. The mark is a usageHistory row
// id now (#365), and the list does not carry it: the dashboard's progress bar
// needs the spend, and the reset action reads the mark from its own response.

// HandleCreateApiKey handles POST /api/keys.
// Creates new apiKey (generates uuid if empty, or key if empty sk-...).
//
// The secret is returned exactly once, in this response, and stored only as an
// argon2id verifier plus a mask: a later listing cannot reveal it. That is the
// trade-off issue #199 reversed and this policy reinstates deliberately — an
// operator who loses the value rotates the key, they do not read it back.
func (h *DashboardHandler) HandleCreateApiKey(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "failed to read body")
		return
	}
	defer func() { _ = r.Body.Close() }()

	var req struct {
		ID        string `json:"id"`
		Key       string `json:"key"`
		Name      string `json:"name"`
		MachineID string `json:"machineId"`
	}
	if len(body) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
	}
	// The name is trimmed and capped here for the same reason PUT caps it: it
	// rides along on every /api/keys listing and is rendered in the dashboard
	// list, so a pasted megabyte would be echoed on every call. Trimming also
	// stores a whitespace-only name as empty rather than as a row the table
	// renders blank, which is what the operator typed by accident.
	req.Name = strings.TrimSpace(req.Name)
	if len(req.Name) > maxAPIKeyNameLen {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "name is too long")
		return
	}
	if req.ID == "" {
		req.ID = uuid.New().String()
	}
	if req.Key == "" {
		req.Key = "sk-" + strings.ReplaceAll(uuid.New().String(), "-", "")
	}
	if strings.Contains(req.Key, "*") {
		// A caller-supplied key containing "*" could impersonate a mask
		// spelling (shape-based mask recognition would pass it through
		// unmasked, or re-mask a stored display into "***"). Reject it
		// at creation; minted keys never contain one.
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "key must not contain '*'")
		return
	}

	verifier, err := keikey.Hash(req.Key)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	display := keikey.Mask(req.Key)

	// Write-ahead audit: the create is trailed before it happens, so a failed
	// create still leaves a trace. The secret never enters the log — the id
	// and the operator-facing fields are what an auditor needs.
	h.recordAudit(r, AuditActionCreateKey, req.ID, nil, map[string]any{
		"id": req.ID, "name": req.Name, "machineId": req.MachineID,
	})
	if err := h.Repo.CreateHashedApiKey(req.ID, verifier, keikey.LookupHash(req.Key), display, req.Name, req.MachineID); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"id":         req.ID,
		"key":        req.Key,
		"revealable": false,
	})
}

// HandleRotateApiKey handles POST /api/keys/{id}/rotate.
//
// Rotation mints a replacement secret in place: the row keeps its id, policy,
// usage history and allowlist, so a leaked key can be replaced without
// deleting the record.
func (h *DashboardHandler) HandleRotateApiKey(w http.ResponseWriter, r *http.Request) {
	id := getURLParam(r, "id")
	if id == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing apiKey id")
		return
	}
	existing, err := h.Repo.GetApiKeyByID(id)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if existing == nil {
		handlerutil.WriteJSONError(w, http.StatusNotFound, "api key not found")
		return
	}

	plaintext := "sk-" + strings.ReplaceAll(uuid.New().String(), "-", "")
	verifier, err := keikey.Hash(plaintext)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Write-ahead audit, like create/update/toggle/delete: the new secret is
	// never logged, only that this key's credential was replaced.
	h.recordAudit(r, AuditActionRotateKey, id, apiKeyAuditState(existing), map[string]any{"id": id, "rotated": true})
	if err := h.Repo.RotateApiKeySecret(id, verifier, keikey.LookupHash(plaintext), keikey.Mask(plaintext)); err != nil {
		log.Error("apikeys", "rotate: store secret failed", "error", err)
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// The old key is live in the auth cache for its TTL; without this the
	// leaked secret keeps working after the operator rotated it away.
	keikey.DefaultAuthCache().InvalidateByID(id)

	// The replacement is handed back once, like a create: the row keeps only a
	// verifier, so this is the only moment the operator can copy it.
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"id":         id,
		"key":        plaintext,
		"revealable": false,
	})
}

// HandleResetApiKeyQuota handles POST /api/keys/{id}/reset-quota (#365).
//
// It gives an exhausted key a fresh token budget without deleting the usage
// history behind it: the spend a quota is measured against is summed from the
// reset stamp forward, so analytics keep every row while the limiter starts the
// key at zero on its next request. The response carries the spend the key now
// has, which is what the dashboard renders as an empty progress bar.
func (h *DashboardHandler) HandleResetApiKeyQuota(w http.ResponseWriter, r *http.Request) {
	id := getURLParam(r, "id")
	if id == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing apiKey id")
		return
	}
	existing, err := h.Repo.GetApiKeyByID(id)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if existing == nil {
		handlerutil.WriteJSONError(w, http.StatusNotFound, "api key not found")
		return
	}

	// A reset reopens an exhausted key, so it must not look like ordinary
	// spend in the audit chain.
	h.recordAudit(r, AuditActionResetKeyQuota, id,
		map[string]any{"tokenQuota": intOrZero(existing.TokenQuota)}, map[string]any{"id": id, "quotaReset": true})
	mark, err := h.Repo.ResetApiKeyQuota(r.Context(), id)
	if err != nil {
		log.Error("apikeys", "quota reset failed", "error", err, "apiKeyId", id)
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// F-R1: the limiter holds an in-process reservation taken against the OLD
	// spend. A reset rewinds the cached spend to 0 — the same figure the
	// reservation was admitted against — so the limiter's own reconciliation
	// cannot tell a reset from a still-open admission and would keep refusing.
	// Drop the reservation explicitly so the key is genuinely reopened.
	middleware.ClearQuotaReservation(id)

	used, err := h.Repo.GetApiKeyTokenUsageByID(r.Context(), id)
	if err != nil {
		// The reset itself succeeded; a failed read-back is reported as 0
		// rather than turned into a failed reset the operator would retry.
		log.Warn("apikeys", "quota reset: usage read failed", "error", err, "apiKeyId", id)
		used = 0
	}

	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"id":         id,
		"usedTokens": used,
		"tokenQuota": intOrZero(existing.TokenQuota),
		// The mark is a usageHistory row id, so it is reported as one: a
		// timestamp here would invite callers to compare it with the
		// second-precision stamp in the history and get the boundary wrong.
		"quotaResetId": mark,
	})
}

// HandleDeleteApiKey handles DELETE /api/keys/{id}.
// Deletes client apiKey by ID.
func (h *DashboardHandler) HandleDeleteApiKey(w http.ResponseWriter, r *http.Request) {
	id := getURLParam(r, "id")
	if id == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing apiKey id")
		return
	}

	// Best-effort read for the audit trail: what the key was called is the one
	// thing a deleted row can never say for itself. A failed read does not
	// block the delete — the audit entry then just carries less.
	existing, _ := h.Repo.GetApiKeyByID(id)
	h.recordAudit(r, AuditActionDeleteKey, id, apiKeyAuditState(existing), nil)

	if existing == nil {
		handlerutil.WriteJSONError(w, http.StatusNotFound, "apiKey not found")
		return
	}

	if err := h.Repo.DeleteApiKey(id); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	// The auth cache holds the verified row for its TTL, so without this a key
	// deleted here keeps authenticating until the entry expires.
	keikey.DefaultAuthCache().InvalidateByID(id)

	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "id": id})
}

// HandleToggleApiKey handles PUT /api/keys/{id}/toggle.
// Toggles isActive flag of client apiKey or sets it to specified boolean if provided.
func (h *DashboardHandler) HandleToggleApiKey(w http.ResponseWriter, r *http.Request) {
	id := getURLParam(r, "id")
	if id == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing apiKey id")
		return
	}

	var req struct {
		IsActive *bool `json:"isActive"`
	}
	if r.Body != nil {
		body, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()
		if len(body) > 0 {
			_ = json.Unmarshal(body, &req)
		}
	}

	var newStatus bool
	var oldStatus *bool
	if req.IsActive != nil {
		newStatus = *req.IsActive
	} else {
		keys, err := h.Repo.GetApiKeys()
		if err != nil {
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		found := false
		for _, k := range keys {
			if k.ID == id {
				was := k.IsActive == 1
				oldStatus = &was
				newStatus = !was
				found = true
				break
			}
		}
		if !found {
			handlerutil.WriteJSONError(w, http.StatusNotFound, "api key not found")
			return
		}
	}

	// Write-ahead audit: the toggle is trailed with the state it came from
	// when that state was read, and the state it is headed to.
	h.recordAudit(r, AuditActionToggleKey, id, mapIsActive(oldStatus), map[string]any{"isActive": newStatus})
	if err := h.Repo.SetApiKeyStatus(id, newStatus); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	// Same reason as the delete path: the cached row would otherwise keep the
	// key authenticating after it was deactivated, and deactivating is exactly
	// what an operator does when they believe a key has leaked.
	keikey.DefaultAuthCache().InvalidateByID(id)

	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"id":       id,
		"isActive": newStatus,
	})
}
