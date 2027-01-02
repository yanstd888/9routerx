// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/yanstd888/9routerx/internal/db"
	json "github.com/yanstd888/9routerx/internal/fastjson"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/headroom"
	"github.com/yanstd888/9routerx/internal/log"
	"github.com/yanstd888/9routerx/internal/middleware"
	"github.com/yanstd888/9routerx/internal/observ"
	"github.com/yanstd888/9routerx/internal/providers"
	"github.com/yanstd888/9routerx/internal/providers/freemilk"
	"github.com/yanstd888/9routerx/internal/proxy/executor"
	"github.com/yanstd888/9routerx/internal/resilience"
	"github.com/yanstd888/9routerx/internal/reversiblerecall"
	"github.com/yanstd888/9routerx/internal/securitylog"
	"github.com/yanstd888/9routerx/internal/thinking"
	"github.com/yanstd888/9routerx/internal/tokensaver"
	"github.com/yanstd888/9routerx/internal/tokensaver/antislop"
	"github.com/yanstd888/9routerx/internal/tracing"
	"github.com/yanstd888/9routerx/internal/translator"
	"github.com/yanstd888/9routerx/internal/usagetracker"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	internalproxy "github.com/yanstd888/9routerx/internal/proxy"
)

// StatusClientClosedRequest is the canonical HTTP status for client connection aborts (nginx 499).
const StatusClientClosedRequest = 499

// clientClosedBody is the JSON body that travels with StatusClientClosedRequest.
// Single-sourced so the combo and account-fallback paths cannot drift apart.
const clientClosedBody = `{"error":{"message":"client closed request","type":"client_closed_request","code":499}}`

// reversibleRecallStore returns the process-wide store that backs B10 reversible
// compaction. It is created on first use and shared across requests so a marker
// written on an earlier turn still resolves on a later one carrying the same
// context (the get_original_context(id) recall contract).
func reversibleRecallStore() *reversiblerecall.Store {
	return reversiblerecall.Shared()
}

// borrowZenKeyForGo returns the identity and key of an active opencode-zen
// connection for the paid go lane, which shares the same backend account.
// Only used when no go connection exists at all; resolution goes through the
// standard connection path so health, stickiness and token refresh apply.
func (h *ChatHandler) borrowZenKeyForGo(ctx context.Context, model string) (connID, connName, connEmail, apiKey string, err error) {
	zenConns, err := h.Repo.GetProviderConnections("opencode-zen", true)
	if err != nil {
		return "", "", "", "", err
	}
	for _, c := range zenConns {
		connObj, connData, err := h.getBestConnectionWithContext(ctx, "opencode-zen", c.ID, nil, model)
		if err != nil || connObj == nil || connData == nil {
			continue
		}
		if apiKey := extractAPIKey(connData); apiKey != "" {
			return connObj.ID, connObjName(connObj), connObjEmail(connObj), apiKey, nil
		}
	}
	return "", "", "", "", fmt.Errorf("no active opencode-zen connection with an API key")
}

// handleAccountFallback attempts to forward a request with automatic account fallback.
// clearLocksOnSuccess drops the locks a successful upstream call proved stale:
// the per-model lock, the account-scoped cooldown, and the backoff escalation.
// It records nothing, so it is safe to run for a dashboard probe as well as for
// real traffic — which is the whole point: a probe that proves a model alive
// has to free the operator traffic parked behind that same lock.
func (h *ChatHandler) clearLocksOnSuccess(provider, model, connectionID string) {
	if connectionID == "" {
		return
	}
	lockKey := canonicalLockModel(provider, model)
	if unlockErr := h.Repo.UnlockConnectionModel(connectionID, lockKey); unlockErr != nil {
		log.Warn("fallback", "unlock failed", "provider", provider, "model", lockKey, "error", unlockErr)
	}
	if lockKey != model {
		_ = h.Repo.UnlockConnectionModel(connectionID, model)
	}
	// A served request also clears the account-scoped cooldown, so an
	// account that recovered is not kept out of rotation until the
	// cooldown expires on its own.
	if clearErr := h.Repo.ClearConnectionRateLimit(connectionID); clearErr != nil {
		log.Warn("fallback", "rate limit clear failed", "conn", connectionID, "error", clearErr)
	}
}

func (h *ChatHandler) handleAccountFallback(
	ctx context.Context,
	w http.ResponseWriter,
	provider string,
	model string,
	pinnedConnectionID string,
	body []byte,
	isStream bool,
	translateResponse bool,
	endpoint string,
) error {
	if providers.ResolveAlias(provider) == "freemilk" && !freemilk.Enabled() {
		return internalproxy.UpstreamFailure(http.StatusForbidden, freemilk.ErrDisabled.Error())
	}
	body = repairToolCallIDsInJSON(body)
	isProbe := handlerutil.IsProbeContext(ctx)
	// Budget breach downgrade: a refused decision marked by the middleware
	// reroutes this turn to the cheapest healthy model on the provider, or
	// answers the same generic 402 when nothing fits.
	if newBody, routedModel, handled := h.applyBudgetDowngrade(ctx, w, body, provider, model); handled {
		if w.Header().Get("X-Budget-Downgraded") == "" {
			return nil // the generic 402 was written; the contract holds
		}
		body = newBody
		model = routedModel
	}
	if !isProbe && FallbackAttemptRecorderFrom(ctx) == nil {
		// The configured attempt caps (exact > provider > global) minus what
		// this body already spent recently bound the ladder; exhausted means
		// the budget was burned moments ago and the ladder is skipped whole.
		budget, exhausted := fallbackAttemptBudget(body, provider)
		rec := NewFallbackAttemptRecorderWithCap(budget)
		defer RoutingExplainFromRecorder(rec)
		ctx = WithFallbackAttemptRecorder(ctx, rec)
		if exhausted {
			log.Warn("fallback", "attempt budget exhausted for this body; ladder skipped", "provider", provider)
			return fmt.Errorf("attempt budget exhausted for %s/%s (retry caps)", provider, model)
		}
	}
	if pinnedConnectionID != "" {
		connObj, connData, err := h.getBestConnectionWithContext(ctx, provider, pinnedConnectionID, nil, model)
		if err != nil {
			return fmt.Errorf("pinned connection %s: %w", pinnedConnectionID, err)
		}
		log.Debug("fallback", "pinned", "pinnedConn", pinnedConnectionID, "connObj", connObj.ID)
		return h.tryForwardWithConnection(forwardRequestParams{
			Ctx: ctx, W: w, Provider: provider, Model: model,
			ConnectionID: connObj.ID, ConnName: connObjName(connObj), ConnEmail: connObjEmail(connObj),
			AuthType: connObj.AuthType,
			ConnData: connData, Body: body, Attempts: 1,
			IsStream: isStream, TranslateResponse: translateResponse, Endpoint: endpoint,
		})
	}

	if !isProbe && !h.Repo.IsProviderAvailable(provider, model) {
		log.Warn("fallback", "skip unhealthy", "provider", provider, "model", model)
		return fmt.Errorf("provider %s/%s is unhealthy", provider, model)
	}

	observ.IncFallback(provider, model, observ.FallbackReasonUnhealthy)

	allConns, err := h.Repo.GetProviderConnections(provider, true)
	if err != nil || len(allConns) == 0 {
		// opencode-go shares its backend account with opencode-zen: with no
		// go connection configured, borrow the key from an active zen
		// connection (key only — provider, BaseURL and lanes stay go).
		// Operator-requested; the borrow is logged so it stays visible.
		if provider == "opencode-go" {
			if connID, connName, connEmail, apiKey, bErr := h.borrowZenKeyForGo(ctx, model); bErr == nil {
				log.Warn("fallback", "opencode-go has no connection, borrowing opencode-zen key", "conn", connID)
				return h.tryForwardWithConnection(forwardRequestParams{
					Ctx: ctx, W: w, Provider: provider, Model: model,
					ConnectionID: connID, ConnName: connName, ConnEmail: connEmail,
					ConnData: &ConnectionData{APIKey: apiKey, ProxyPoolID: h.ResolveProviderProxyPoolID(provider)}, Body: body, Attempts: 1,
					IsStream: isStream, TranslateResponse: translateResponse, Endpoint: endpoint,
				})
			} else {
				log.Debug("fallback", "no zen key to borrow for opencode-go", "error", bErr)
			}
		}
		if cfg, ok := providers.KnownProviders[provider]; ok && (cfg.NoAuth || cfg.AuthOptional || cfg.DefaultAPIKey != "") {
			apiKey := cfg.DefaultAPIKey
			if apiKey == "" {
				apiKey = "public"
			}
			proxyPoolID := h.ResolveProviderProxyPoolID(provider)
			attemptStart := time.Now()
			if err := h.tryForwardWithConnection(forwardRequestParams{
				Ctx: ctx, W: w, Provider: provider, Model: model,
				ConnectionID: "default", ConnData: &ConnectionData{APIKey: apiKey, ProxyPoolID: proxyPoolID}, Body: body, Attempts: 1,
				IsStream: isStream, TranslateResponse: translateResponse, Endpoint: endpoint,
			}); err != nil {
				if errors.Is(err, resilience.ErrSemaphoreCapacity) {
					return err
				}
				// Same contract as the multi-connection loop's return: a
				// free-tier refusal leaves this path as the classified
				// answer, not the upstream body verbatim.
				var ue *upstreamError
				if !isProbe && (!errors.As(err, &ue) || !isModelScopedError(ue.StatusCode, extractErrorText(ue.Body), model, ue.Body)) {
					h.recordFreeResilienceOutcome(provider, model, err, time.Since(attemptStart).Milliseconds())
				}
				return opencodeClosureError(provider, model, err)
			}
			if !isProbe {
				h.recordFreeResilienceOutcome(provider, model, nil, time.Since(attemptStart).Milliseconds())
			}
			return nil
		}
		observ.IncFallback(provider, model, observ.FallbackReasonNoConnection)
		handlerutil.ProbeConnectionRecorderFrom(ctx).MarkNotAttempted("no active connections for provider " + provider)
		return fmt.Errorf("no active connections for provider: %s", provider)
	}

	var strat db.ProviderStrategy
	affinityEligible := false
	settings, settingsErr := h.Repo.GetSettings()
	if settingsErr == nil && settings != nil {
		strat = connRotationStrategy(settings, provider)
		affinityEligible = isAffinityEligibleStrategy(strat.RotateStrategy)
	}

	// The selector stamps its winner. Apply the same eligibility checks as
	// the direct picker before rotation or session affinity can spend a turn.
	if strat.RotateStrategy != "" && strat.RotateStrategy != "none" && (!isProbe || len(allConns) > 1) {
		eligible := filterConnectionsForModel(provider, allConns, model, settings)
		eligible = filterConnectionsByEnabledModels(provider, eligible, model)
		if !isProbe {
			eligible, _, _ = h.availableConnections(eligible, provider, model, time.Now())
		}
		if len(eligible) > 0 {
			allConns = eligible
		} else {
			// Let the normal resolver report the earliest reset or apply
			// forced fallback when the entire pool is unavailable.
			allConns = allConns[:1]
		}
		sessionID := handlerutil.GetSessionID(ctx)
		hasAffinity := false
		if sessionID != "" && affinityEligible {
			if boundID, ok := h.getSessionAffinity().Get(provider, model, sessionID); ok && boundID != "" {
				for idx, c := range allConns {
					if c != nil && c.ID == boundID {
						if idx > 0 {
							bound := allConns[idx]
							copy(allConns[1:idx+1], allConns[0:idx])
							allConns[0] = bound
						}
						hasAffinity = true
						break
					}
				}
				if !hasAffinity {
					h.getSessionAffinity().Evict(provider, model, sessionID)
				}
			}
		}
		if !hasAffinity && len(eligible) > 0 {
			effectiveStrat := strat
			if sessionID != "" && affinityEligible {
				effectiveStrat.StickyLimit = 1
			}
			allConns = h.applyConnectionStrategy(allConns, effectiveStrat)
		}
	}

	var seatBudgetMs int
	if settingsErr == nil && settings != nil {
		seatBudgetMs = settings.SeatAttemptBudgetMs
		if ov, ok := settings.ProviderOverrides[provider]; ok && ov.SeatBudgetMs > 0 {
			seatBudgetMs = ov.SeatBudgetMs
		}
	}
	if seatBudgetMs > 0 {
		ctx = internalproxy.WithSeatBudget(ctx, seatBudgetMs)
	}

	// Context-aware rotation guard (fallback.context_guard): a provider whose
	// window cannot hold the estimated prompt is skipped whole — the combo
	// chain moves to the next provider instead of erroring mid-turn. "off"
	// keeps the old path untouched.
	if mode := currentContextGuardMode(); mode != "off" {
		if newBody, action, reason := contextGuardDecision(mode, provider, model, len(allConns), body); action == "skip" {
			log.Warn("fallback", "context guard skipped provider", "provider", provider, "model", model, "reason", reason)
			observ.IncFallback(provider, model, observ.FallbackReasonContextGuard)
			handlerutil.ProbeConnectionRecorderFrom(ctx).MarkNotAttempted(reason)
			return fmt.Errorf("context guard: %s", reason)
		} else if action == "truncate" {
			log.Warn("fallback", "context guard truncated the body for the only candidate", "provider", provider, "model", model, "reason", reason)
			body = newBody
		}
	}

	// Cross-provider session affinity (B1): the lease binds the session to the
	// connection that served it, ahead of the rotation strategy so the vendor
	// prompt cache keeps hitting. Off by default.
	if reordered := h.applySessionLeaseAffinity(ctx, allConns, provider); len(reordered) == len(allConns) {
		allConns = reordered
	}

	var excludeIDs []string
	// Pools already refused by an OpenCode free-tier gate in this turn. The
	// resolver filters them out, so the retry walks to the next egress instead
	// of burning a healthy account.
	excludedPools := map[string]bool{}
	var lastErr error
	var lastFailedID string
	for idx, c := range allConns {
		if slices.Contains(excludeIDs, c.ID) {
			continue
		}
		connObj, connData, err := h.getBestConnectionWithContext(ctx, provider, c.ID, nil, model, excludedPools)
		if err != nil || connObj == nil {
			if lastErr == nil && err != nil {
				lastErr = err
			}
			continue
		}
		// Burn-in is an account-health gate like a cooldown: a held account
		// (heal throttle, rescue) is skipped before a request is spent on it.
		if !isProbe && !resilience.BurninShouldDispatch(connObj.ID) {
			log.Debug("fallback", "burn-in hold; candidate skipped", "conn", connObj.ID)
			continue
		}
		if extractAPIKey(connData) == "" {
			providerCfg, pErr := h.getProviderConfig(provider, connData)
			if pErr != nil || providerCfg.DefaultAPIKey == "" {
				if lastErr == nil {
					lastErr = fmt.Errorf("connection %s has no API key", connObj.ID)
				}
				handlerutil.ProbeConnectionRecorderFrom(ctx).MarkNotAttempted("connection has no API key")
				continue
			}
		}
		// connObj, not the loop candidate: a candidate in cooldown can resolve
		// to a different account (force fallback), and the usage row, the logs
		// and the exclusion below must all name the account that was dialled.
		log.Debug("fallback", "connection", "conn", connObj.ID, "candidate", c.ID)
		// The configured provider cap cuts candidates whose provider already
		// spent its attempts for this body.
		if !isProbe {
			if caps := resolvedRetryAttemptCaps(); caps.provider > 0 &&
				internalproxy.BodyProviderAttemptsSpent(body, provider) >= caps.provider {
				log.Debug("fallback", "provider attempt cap reached; candidate skipped", "provider", provider, "candidate", c.ID)
				continue
			}
			internalproxy.RecordBodyAttempts(body, provider, 1)
		}
		attemptStart := time.Now()
		if err := h.tryForwardWithConnection(forwardRequestParams{
			Ctx: ctx, W: w, Provider: provider, Model: model,
			ConnectionID: connObj.ID, ConnName: connObjName(connObj), ConnEmail: connObjEmail(connObj),
			AuthType: connObj.AuthType,
			ConnData: connData, Body: body, Attempts: attemptCount(ctx),
			IsStream: isStream, TranslateResponse: translateResponse, Endpoint: endpoint,
		}); err == nil {
			// A retry uses a pin, bypassing rotation. If the original pick
			// was stamped, the replacement starts its own window here.
			if idx > 0 && allConns[0].RotationStamped && !connObj.RotationStamped && !isProbe {
				if _, stampErr := h.Repo.TouchConnectionRotation(connObj.ID, 1); stampErr != nil {
					log.Warn("fallback", "persist retry rotation failed", "conn", connObj.ID, "error", stampErr)
				}
			}
			RecordAttemptFromContext(ctx, connObj.ID, connObjName(connObj), provider, model, 200, nil, time.Since(attemptStart).Milliseconds())
			if !isProbe {
				// Model probes do not change production resilience or affinity
				// state. tryForwardWithConnection still clears cooldowns a
				// successful probe has proved stale.
				h.recordFreeResilienceOutcome(provider, model, nil, time.Since(attemptStart).Milliseconds())
				resilience.AutoPruneRecord(connObj.ID, 200, nil)
				resilience.BurninRecord(connObj.ID, 200)
				if sessionID := handlerutil.GetSessionID(ctx); sessionID != "" && sessionAffinityApplies(ctx) {
					h.bindSessionLease(ctx, provider, sessionID, connObj.ID)
				}
				if sessionID := handlerutil.GetSessionID(ctx); sessionID != "" && affinityEligible {
					h.getSessionAffinity().Bind(provider, model, sessionID, connObj.ID)
				}
			}
			return nil
		} else if errors.Is(err, resilience.ErrSemaphoreCapacity) {
			// A busy account is retryable even if a previous candidate had
			// no key. Preserve any actual upstream reply and its account.
			if lastErr == nil || (isProbe && lastFailedID == "") {
				lastErr = err
			}
			continue
		} else {
			// A later local refusal cannot replace a real upstream verdict.
			if isProbe && lastFailedID != "" {
				if _, refused := providerLimitRefusal(err); refused {
					continue
				}
			}
			lastErr = err
			lastFailedID = connObj.ID
			observ.IncFallback(provider, model, observ.FallbackReasonUpstreamError)
			RecordAttemptFromContext(ctx, connObj.ID, connObjName(connObj), provider, model, 0, err, time.Since(attemptStart).Milliseconds())
		}
		// A node-state refusal (contract ended, lifetime quota spent) answers 403, which
		// is a retryable status, so without this it would fall into the generic branch
		// below and park the connection for two minutes on the model *and* on the
		// account — for a fact about the node, not about the credential. The combo loops
		// already intercept it before their writers; the single-provider path arrives
		// here, through a pinned connection that skipped the selection-time check.
		if _, refused := providerLimitRefusal(lastErr); refused {
			log.Info("fallback", "provider node state, not locking the account",
				"provider", provider, "model", model, "conn", connObj.ID)
			excludeIDs = append(excludeIDs, connObj.ID)
			continue
		}

		if isClientCanceled(ctx, lastErr) {
			return &upstreamError{StatusCode: StatusClientClosedRequest, Body: []byte(clientClosedBody)}
		}

		var ue *upstreamError
		if !errors.As(lastErr, &ue) {
			if !isProbe {
				h.recordFreeResilienceOutcome(provider, model, lastErr, time.Since(attemptStart).Milliseconds())
			}
			return lastErr
		}
		if providers.IsModelDeprecation(ue.StatusCode, ue.Body) {
			// A retired model fails on every account of this provider, so the
			// remaining connections are skipped and the badge the operator
			// needs is recorded before the client sees the 410 (#179). The
			// lastErr still returns when every account is out, so a direct
			// request keeps reporting the upstream's own body.
			h.recordModelDeprecation(ctx, provider, model, connObj.ID, ue)
			excludeIDs = append(excludeIDs, connObj.ID)
			lastErr = ue
			continue
		}
		errorText := extractErrorText(ue.Body)
		modelScoped := isModelScopedError(ue.StatusCode, errorText, model, ue.Body)
		if !modelScoped && !isProbe {
			h.recordFreeResilienceOutcome(provider, model, lastErr, time.Since(attemptStart).Milliseconds())
			resilience.BurninRecord(connObj.ID, ue.StatusCode)
		}
		if providers.RetryableStatusCodes[ue.StatusCode] {
			if !isProbe && (ue.StatusCode == http.StatusTooManyRequests || ue.StatusCode == http.StatusUnauthorized || ue.StatusCode == http.StatusForbidden) {
				if sessionID := handlerutil.GetSessionID(ctx); sessionID != "" {
					h.getSessionAffinity().Evict(provider, model, sessionID)
				}
			}
			if isProbe {
				excludeIDs = append(excludeIDs, connObj.ID)
				continue
			}
			// A free-tier refusal says nothing about the account or the model:
			// the gate is not serving this EGRESS at the moment. Exclude the
			// pool that served the attempt and retry the same account through
			// the next one; with every pool excluded the resolver stops
			// binding a pool (errNoUsablePool) and the retry goes direct.
			// Cooling the account down would mark it unhealthy over an egress
			// verdict, so the cooldown stays untouched.
			if isOpencodeFreeTierRefusal(provider, ue) {
				if poolID := connData.ProxyPoolID; poolID != "" {
					log.Warn("fallback", "opencode free-tier refusal, rotating proxy pool",
						"conn", connObj.ID, "provider", provider, "model", model, "pool", poolID)
					excludedPools[poolID] = true
					continue
				}
				log.Warn("fallback", "opencode free-tier refusal, not locking the account",
					"conn", connObj.ID, "provider", provider, "model", model)
				excludeIDs = append(excludeIDs, connObj.ID)
				continue
			}
			// Get current backoff level from this connection. Read after the
			// attempt on purpose: a concurrent request may have raised the
			// level while this one was in flight, and the write below must
			// build on the latest value, not on the snapshot taken before.
			currentBackoffLevel := h.Repo.GetConnectionBackoffLevel(connObj.ID)
			// Classify error to get dynamic cooldown; provider-scoped rules
			// key off the canonical provider the request routed to.
			classification := providers.ClassifyErrorForProvider(ue.StatusCode, errorText, currentBackoffLevel, provider)
			cooldownSec := retryableCooldownSec(ue.StatusCode, time.Duration(classification.CooldownMs)*time.Millisecond, ue, provider)
			if errorText == "" {
				errorText = fmt.Sprintf("%d upstream error", ue.StatusCode)
			}
			lockKey := canonicalLockModel(provider, model)
			_ = h.Repo.LockConnectionModel(connObj.ID, lockKey, cooldownSec, classification.NewBackoffLevel)
			if lockKey != model {
				_ = h.Repo.LockConnectionModel(connObj.ID, model, cooldownSec, classification.NewBackoffLevel)
			}
			// Account-scoped cooldown alongside the per-model locks, so the
			// selector can skip this account before spending a request
			// (upstream applyErrorState). Only lock if error is account-scoped,
			// not model-scoped (e.g. 401 auth issues), so unrelated models stay available.
			//
			// The zcode plan gateway's silent empty success is an account-level
			// drain, but its verdict must stay model-scoped: an account cooldown
			// here would take unrelated models down with it, and a connection
			// replaced in place while a stream attempt is outstanding would
			// inherit the old credential's lock through the shared connection ID
			// (the replacement path clears model locks; a late account-scoped
			// write would recreate one for every model).
			zcodeEmptyEnvelope := provider == "zcode" && executor.IsZcodeEmptyEnvelopeError(ue)
			if modelScoped || zcodeEmptyEnvelope {
				if recErr := h.Repo.RecordConnectionScopedError(connObj.ID, model, "chat", ue.StatusCode, errorText, classification.NewBackoffLevel); recErr != nil {
					log.Warn("fallback", "record connection error failed", "conn", connObj.ID, "error", recErr)
				}
			} else {
				// A credential-failure blacklist (accounts.blacklist_ttl): a
				// dead key is out of the pool for the operator's stated TTL
				// instead of the classification cooldown, which a 401 can
				// satisfy in seconds. 0 keeps the computed cooldown.
				until := time.Now().UTC().Add(time.Duration(cooldownSec) * time.Second)
				if accountsBlacklistTTLActive() &&
					(ue.StatusCode == http.StatusUnauthorized || ue.StatusCode == http.StatusForbidden || ue.StatusCode == http.StatusPaymentRequired) {
					until = accountsBlacklistUntil(time.Now().UTC())
					log.Warn("fallback", "blacklisted for the configured TTL", "conn", connObj.ID,
						"status", ue.StatusCode, "until", until.Format(time.RFC3339))
				}
				if lockErr := h.Repo.LockConnectionRateLimit(connObj.ID, until, classification.NewBackoffLevel, ue.StatusCode, errorText); lockErr != nil {
					log.Warn("fallback", "rate limit lock failed", "conn", connObj.ID, "error", lockErr)
				}
				h.autoPruneConnection(connObj.ID, ue, errorText)
				h.getSessionAffinity().EvictConnection(connObj.ID)
			}
			log.Warn("fallback", "connection locked", append([]any{
				"conn", connObj.ID, "provider", provider, "model", model,
				"lockKey", lockKey, "status", ue.StatusCode, "cooldown_s", cooldownSec,
			}, connIdentityKV(connObj)...)...)
			excludeIDs = append(excludeIDs, connObj.ID)
			continue
		}
		return lastErr
	}
	if lastErr != nil {
		if isProbe && lastFailedID != "" {
			handlerutil.ProbeConnectionRecorderFrom(ctx).Set(lastFailedID)
		}
		if isClientCanceled(ctx, lastErr) {
			return &upstreamError{StatusCode: StatusClientClosedRequest, Body: []byte(clientClosedBody)}
		}
		return opencodeClosureError(provider, model, lastErr)
	}
	return fmt.Errorf("no available connections for provider: %s", provider)
}

// MarkConnectionDisabledReason also deactivates the connection. Only an
// enabled auto-prune policy that reached its threshold can do that.
func (h *ChatHandler) autoPruneConnection(connID string, ue *upstreamError, errorText string) {
	if !resilience.AutoPruneRecord(connID, ue.StatusCode, ue.Body) {
		return
	}
	reason := fmt.Sprintf("upstream %d: %s", ue.StatusCode, strings.TrimSpace(errorText))
	if err := h.Repo.MarkConnectionDisabledReason(connID, reason, time.Now()); err != nil {
		log.Warn("autoprune", "evict connection failed", "conn", connID, "error", err)
		return
	}
	securitylog.Record(securitylog.Entry{
		Type:     "autoprune_evict",
		Severity: "warn",
		Actor:    "autoprune",
		Detail:   fmt.Sprintf("connection %s deactivated after consecutive permanent failures (HTTP %d)", connID, ue.StatusCode),
	})
}

// opencodeClosureError turns a free-tier refusal that survived the executor's
// retries into a response the caller can act on, instead of forwarding the
// upstream body verbatim.
//
// The gate refuses in two shapes (see isOpencodeFreeTierRefusal): a 403
// FreeTierError when it is not serving free traffic from this egress at that
// moment, and a 429 FreeUsageLimitError once the free budget is spent. That is
// a temporary unavailability of a shared free tier, not a verdict on the
// caller's credentials — but a 403 is read as "you are not allowed" by every
// client, including this gateway's own callers, so an agent loop stops
// mid-tool-call and the user is left with a wall of text about downloading
// OpenCode.
//
// The classified answer keeps the caller's back-off honest: 429/503 plus a
// Retry-After, so a client waits and retries rather than giving up or assuming
// its key is wrong. The upstream's own wording is preserved in the message so
// the cause is still diagnosable, and the type names the condition so a client
// can branch on it without string matching.
type opencodeRefusalDetail struct {
	StatusCode int
	ErrorType  string
	Message    string
	RetryAfter int
}

func classifyOpencodeFreeTierRefusal(provider string, body []byte) opencodeRefusalDetail {
	msg := extractErrorText(body)
	lower := strings.ToLower(msg)
	// The type token is the stable half of the payload. extractErrorText keeps
	// only the message, and the usage-limit message ("Free usage limit reached.
	// Subscribe to OpenCode Go to keep going") names neither a rate limit nor a
	// quota — so the token has to be read for the shape to be classified.
	token := strings.ToLower(string(body))

	switch {
	case strings.Contains(lower, "not available in your country") ||
		strings.Contains(lower, "country_blocked") ||
		strings.Contains(lower, "country not allowed") ||
		strings.Contains(lower, "region"):
		return opencodeRefusalDetail{
			StatusCode: http.StatusForbidden,
			ErrorType:  "free_tier_region_blocked",
			Message:    fmt.Sprintf("OpenCode's free tier is not available in your region (%s). Route through a proxy pool in a supported country.", provider),
		}

	case isOpencodeQuotaRefusal(lower, token):
		return opencodeRefusalDetail{
			StatusCode: http.StatusTooManyRequests,
			ErrorType:  "free_tier_quota_exhausted",
			Message:    fmt.Sprintf("OpenCode free tier rate limit or quota exceeded for this egress. Retry in about 60s, rotate proxy pool, or use a paid %s key.", provider),
			RetryAfter: 60,
		}

	case strings.Contains(lower, "upgrade required") ||
		strings.Contains(lower, "upgrade_required") ||
		strings.Contains(lower, "client version") ||
		strings.Contains(lower, "version deprecated"):
		return opencodeRefusalDetail{
			StatusCode: http.StatusUpgradeRequired,
			ErrorType:  "free_tier_upgrade_required",
			Message:    "OpenCode client version is deprecated or requires upgrade.",
		}

	case strings.Contains(lower, "detect abuse traffic") ||
		strings.Contains(lower, "abuse"):
		return opencodeRefusalDetail{
			StatusCode: http.StatusServiceUnavailable,
			ErrorType:  "free_tier_abuse_detected",
			Message:    "OpenCode free tier gateway flagged abuse traffic on this egress. Route through a clean residential/ISP proxy pool, or retry in about 30s.",
			RetryAfter: 30,
		}

	default:
		const retryAfterSeconds = 30
		return opencodeRefusalDetail{
			StatusCode: http.StatusServiceUnavailable,
			ErrorType:  "free_tier_unavailable",
			Message: fmt.Sprintf(
				"OpenCode's free tier is not serving requests right now. This is an upstream condition rather than a problem with your request or credentials. Retry in about %ds, or use a paid %s key or another provider.",
				retryAfterSeconds, provider,
			),
			RetryAfter: retryAfterSeconds,
		}
	}
}

// isOpencodeQuotaRefusal reports whether the gate's answer is its usage-limit
// shape: the FreeUsageLimitError type token, or prose naming a rate limit or a
// quota (the 403 lane reports the same condition in words).
func isOpencodeQuotaRefusal(msg, token string) bool {
	return strings.Contains(token, "freeusagelimiterror") ||
		strings.Contains(msg, "rate limit") ||
		strings.Contains(msg, "too many requests") ||
		strings.Contains(msg, "quota") ||
		strings.Contains(msg, "usage limit")
}

func opencodeClosureError(provider, model string, err error) error {
	var ue *upstreamError
	if !errors.As(err, &ue) || !isOpencodeFreeTierRefusal(provider, ue) {
		return err
	}
	detail := classifyOpencodeFreeTierRefusal(provider, ue.Body)
	body, _ := json.Marshal(map[string]any{
		"error": map[string]any{
			"message": detail.Message,
			"type":    detail.ErrorType,
			"code":    detail.StatusCode,
		},
	})
	log.Warn("fallback", "opencode free tier refused after retries; reporting classified failure",
		"provider", provider, "model", model, "type", detail.ErrorType, "status", detail.StatusCode)
	header := http.Header{
		"Content-Type": []string{"application/json"},
	}
	if detail.RetryAfter > 0 {
		header.Set("Retry-After", fmt.Sprint(detail.RetryAfter))
	}
	return &upstreamError{
		StatusCode: detail.StatusCode,
		Body:       body,
		Header:     header,
	}
}

// tryForwardWithConnection attempts a single upstream request using the given connection data.
// isAnthropicUpstream reports whether the request is headed to Anthropic's
// native Messages API (as opposed to an anthropic-compatible custom node).
func isAnthropicUpstream(provider string, cfg *providers.ProviderConfig) bool {
	if cfg == nil {
		return false
	}
	if cfg.UpstreamIsAnthropic {
		return true
	}
	if provider != "claude" && provider != "anthropic" {
		return false
	}
	if cfg == nil {
		return false
	}
	targetURL := cfg.BaseURL
	// Backward compatibility: if an unmigrated test or caller still supplies
	// the old header set, resolve the destination from it.
	if cfg.StaticHeaders != nil {
		if relayTarget, ok := cfg.StaticHeaders["x-relay-target"]; ok && relayTarget != "" {
			targetURL = relayTarget + cfg.StaticHeaders["x-relay-path"]
		}
	}
	return targetURL == "https://api.anthropic.com/v1/messages" ||
		strings.HasPrefix(targetURL, "https://api.anthropic.com/v1/messages?")
}

// servesClaudeMessages reports whether the provider's own endpoint speaks
// Anthropic Messages, so the body reaches it in Claude format and the reply
// comes back Claude-shaped.
//
// That is a different question from isAnthropicUpstream: Anthropic's own API
// additionally needs the beta query, the OAuth cloaking and the beta-flag
// merge below, none of which a third-party Messages endpoint wants. A provider
// declares the wire format on its registry entry (Format: "claude"), which is
// the same field the /v1/models metadata publishes.
func servesClaudeMessages(provider string, cfg *providers.ProviderConfig) bool {
	return cfg != nil && cfg.Format == providers.FormatClaude
}

func appendBetaQuery(u string) string {
	if strings.Contains(u, "beta=true") {
		return u
	}
	if strings.Contains(u, "?") {
		return u + "&beta=true"
	}
	return u + "?beta=true"
}

// forwardRequestParams bundles tryForwardWithConnection inputs. Ten positional
// params (including two adjacent bools) made call sites unreadable and
// extension error-prone; named fields fix the call sites while the function
// body intentionally keeps short local aliases.
type forwardRequestParams struct {
	Ctx               context.Context
	W                 http.ResponseWriter
	Provider          string
	Model             string
	RequestedModel    string
	ComboName         string
	Attempts          int
	Protocol          string
	StartedAt         time.Time
	ConnectionID      string
	ConnName          string // human-readable account name, for logs
	ConnEmail         string
	ConnData          *ConnectionData
	AuthType          string // connection auth mode; empty when unknown
	Body              []byte
	IsStream          bool
	TranslateResponse bool
	Endpoint          string
}

// chatTraceStatus picks the status recorded on the request trace for a failed
// forward. errors.As (not a type assertion) is load-bearing: fwdErr may wrap an
// *upstreamError, and a bare assertion would miss the wrapped case and record
// the generic "error" instead of the provider's HTTP status.
func chatTraceStatus(ctx context.Context, fwdErr error, completed bool) string {
	if completed {
		return strconv.Itoa(http.StatusOK)
	}
	if isClientCanceled(ctx, fwdErr) {
		return strconv.Itoa(StatusClientClosedRequest)
	}
	var zc *internalproxy.ZeroContentError
	if errors.As(fwdErr, &zc) {
		return strconv.Itoa(http.StatusOK)
	}
	var ue *upstreamError
	if errors.As(fwdErr, &ue) && ue.StatusCode > 0 {
		return strconv.Itoa(ue.StatusCode)
	}
	return "error"
}

func (h *ChatHandler) tryForwardWithConnection(f forwardRequestParams) error {
	ctx, w := f.Ctx, f.W
	provider, model := f.Provider, f.Model
	connectionID, connData := f.ConnectionID, f.ConnData
	body, isStream := f.Body, f.IsStream
	translateResponse, endpoint := f.TranslateResponse, f.Endpoint
	authType := f.AuthType
	if provider == "moonshot" {
		body = restoreMoonshotOriginal(ctx, body)
	}
	// Unified thinking normalisation, inbound half: capture the client's
	// reasoning intent before any converter rewrites the body. model stays
	// the requested id for logs/usage; wireModel is suffix-free.
	body, wireModel, thinkingIntent := h.prepareInboundThinking(ctx, provider, model, body, f.Endpoint == "/v1/v1/messages" || f.Endpoint == "/v1/messages")
	ctx = translator.WithUsageCapture(ctx)

	var gheToken string
	if provider == "ghe-copilot" {
		var prepareErr error
		connData, gheToken, prepareErr = h.prepareGHE(ctx, connectionID, connData, false, "")
		if prepareErr != nil {
			return fmt.Errorf("GHE credential preparation: %w", prepareErr)
		}
	}

	providerCfg, err := h.getProviderConfig(provider, connData)
	if err != nil {
		return fmt.Errorf("get config for %s/%s: %w", provider, model, err)
	}
	// anthropic-compatible nodes fronting a Claude model need Anthropic-Beta flags (parity #3797)
	if (provider == "claude" || strings.HasPrefix(provider, "anthropic-compatible-") || strings.HasPrefix(provider, "anthropic")) && strings.HasPrefix(model, "claude-") {
		if providerCfg.StaticHeaders == nil {
			providerCfg.StaticHeaders = make(map[string]string)
		}
		if _, ok := providerCfg.StaticHeaders["Anthropic-Beta"]; !ok {
			providerCfg.StaticHeaders["Anthropic-Beta"] = "prompt-caching-scope-2026-01-05, context-management-2025-06-27"
		}
	}

	// OAuth connections (e.g. Claude subscription logins) must authenticate
	// with "Authorization: Bearer" against the beta endpoint, matching the
	// Next.js dashboard (open-sse/executors/default.js + registry/claude.js).
	// Sending the OAuth access token via x-api-key makes api.anthropic.com
	// return 401 "API key is invalid" even after a successful token refresh.
	// A connection is OAuth when it only carries an accessToken (no apiKey).
	isAnthropic := isAnthropicUpstream(provider, providerCfg)
	// OAuth = connection carries only an accessToken, OR the token itself is
	// an Anthropic OAuth token (some connections store sk-ant-oat in APIKey).
	isOAuth := isAnthropic && connData != nil &&
		((connData.APIKey == "" && connData.AccessToken != "") ||
			strings.Contains(connData.APIKey, "sk-ant-oat"))
	if isOAuth {
		providerCfg.AuthHeader = "Authorization"
		providerCfg.AuthScheme = "bearer"
		if providerCfg.StaticHeaders != nil && providerCfg.StaticHeaders["x-relay-path"] != "" {
			providerCfg.StaticHeaders["x-relay-path"] = appendBetaQuery(providerCfg.StaticHeaders["x-relay-path"])
		} else {
			providerCfg.BaseURL = appendBetaQuery(providerCfg.BaseURL)
		}
	}

	apiKey := resolveProviderAuthToken(provider, connData, extractAPIKey(connData))
	if provider == "ghe-copilot" {
		apiKey = gheToken
	}
	if apiKey == "" {
		if providerCfg.DefaultAPIKey != "" {
			apiKey = providerCfg.DefaultAPIKey
		} else if providerCfg.AuthOptional {
			apiKey = "public"
		} else {
			handlerutil.ProbeConnectionRecorderFrom(ctx).MarkNotAttempted("connection has no API key")
			return &upstreamError{StatusCode: http.StatusUnauthorized, Body: []byte(`{"error":{"message":"no API key found","type":"auth_error","code":401}}`)}
		}
	}

	if connectionID != "" && provider != "ghe-copilot" && provider != "freemilk" {
		rekey, _, err := h.refreshOAuthTokenIfExpired(connectionID, apiKey)
		if err != nil {
			log.Warn("fallback", "OAuth token refresh error", "conn", connectionID, "error", err)
		}
		// A failed persist still returns the rotated token: use it for this
		// request instead of sending the expired one.
		if rekey != "" {
			apiKey = rekey
		}
	}
	apiKey = NormalizeProviderToken(provider, apiKey)

	// Token savers + provider-format normalization:
	// - /v1/messages (claudeNative): body stays Claude format; savers inject
	//   into top-level "system".
	// - /v1/chat/completions to an Anthropic upstream: the body is OpenAI
	//   format and would otherwise be forwarded raw; convert it to a
	//   spec-compliant Claude Messages payload (top-level system, tools,
	//   merged roles) — same conversion the dashboard applies server-side.
	// claudeNative indicates the CLIENT body is in Claude Messages format.
	// Requires an Anthropic upstream too: chat.go converts /v1/messages
	// requests for non-Anthropic providers (DeepSeek, OpenAI-compatible) to
	// OpenAI format before the fallback, and passing endpoint "/v1/v1/messages"
	// alone would wrongly inject a top-level "system" the upstream ignores.
	//
	// A /v1/messages client is only converted away from Claude format when the
	// upstream cannot answer in it. That is true of two kinds of provider: one
	// routing some of its models to a Messages endpoint (opencode-zen's Claude
	// and Qwen lanes), and one whose own endpoint speaks Messages outright
	// (minimax-code on MiniMax's mavis gateway). Both keep the client's own
	// wire format end to end — upstream resolveTransport picks the
	// sourceFormat-matched transport and skips translation.
	messagesClient := endpoint == "/v1/v1/messages" || endpoint == "/v1/messages"
	// A Messages-speaking provider answers a Messages client in its own wire
	// format, whichever of the two ways it earns that: a model routed to a
	// Messages endpoint (opencode-zen's Claude and Qwen lanes), or an endpoint
	// that speaks Messages outright (minimax-code on the mavis gateway).
	// Anthropic's own two provider ids are the third way, and they follow the
	// same rule chat.go applies when it decides whether to convert at all: it
	// keeps the body in Claude format for provider "claude"/"anthropic"
	// whatever base URL the connection carries. Mirrored here, because this
	// flag is also what says "the body arriving is Claude-shaped" — without
	// the name check a relay or proxy override made isAnthropic false, the
	// outbound thinking pass ran with target "openai", and
	// FilterToOpenAIFormatJSON rewrote a Claude body's tools into
	// {type:"function",function:{…}} on its way to a Messages API.
	claudeNative := messagesClient && (isAnthropic ||
		provider == "claude" || provider == "anthropic" ||
		executor.ServesMessagesEndpoint(provider, model) ||
		(provider == "ghe-copilot" && providers.GHECopilotTargetFormat(model, connData.ProviderSpecificData) == providers.FormatClaude) ||
		servesClaudeMessages(provider, providerCfg))

	// upstreamClaude is what the executor needs to translate the Claude reply
	// back for a Chat Completions client. Anthropic's own API and a third-party
	// Messages endpoint both answer in Claude, but only Anthropic's wants the
	// beta query, the OAuth cloaking and the beta-flag merge below.
	upstreamClaude := isAnthropic || servesClaudeMessages(provider, providerCfg)
	compressStart := time.Now()
	pipedBody, origTokens, savedTokens, savedPct := h.applyTokenSavers(ctx, body, claudeNative)
	compressDurMs := int(time.Since(compressStart).Milliseconds())
	if compressDurMs <= 0 {
		compressDurMs = 1
	}

	// Context squeezer concern (port(serenhope) TASK-2.2):
	// When enabled on the connection (contextSqueezer == true), trim
	// conversation history to fit the target model's declared context window.
	if connData != nil && connData.ProviderSpecificData != nil {
		if sq, ok := connData.ProviderSpecificData["contextSqueezer"].(bool); ok && sq {
			cw, _ := h.declaredTokenLimitsFor(provider, model)
			if cw > 0 {
				opts := translator.SqueezeOptions{ContextWindow: cw}
				// B10 reversible compaction (default OFF): when the operator
				// opted in, oversized turns are parked in a TTL store under a
				// [9rx-ref:id] marker and a get_original_context(id) tool call
				// fetches the original bytes back, instead of losing them for
				// good. Off = the historical permanent squeezer, byte-identical.
				if settings, sErr := h.Repo.GetSettings(); sErr == nil && settings != nil && settings.ReversibleCompaction {
					opts.Reversible = true
					opts.Store = reversibleRecallStore()
				}
				if squeezed, changed, _ := translator.SqueezeContextRequestBody(pipedBody, opts); changed {
					pipedBody = squeezed
				}
			}
		}
	}

	var claudeToolMap map[string]string
	if upstreamClaude {
		if !claudeNative {
			// Raw OpenAI-format body would be invalid at the Messages API:
			// convert to a spec-compliant Claude payload (top-level system,
			// tools, merged roles) — what the dashboard does server-side.
			pipedBody = executor.EnsureClaudeMessagesFor(pipedBody, provider, model)
		}
		// The OpenAI→Claude conversion merges turns, so a client body whose
		// last message was a tool result can still land on an assistant turn.
		// A prefill is the client's own choice, so it is detected on the
		// pre-conversion body (upstream ensureTrailingUserTurn, claude.js:345-349).
		prefill := translator.ClaudeIntentionalPrefill(body)
		pipedBody = translator.EnsureTrailingUserTurnBody(pipedBody, prefill)

		// OAuth connections (or sk-ant-oat tokens) require Claude-Code-shaped requests:
		// billing-header system block + metadata.user_id + cloaked tools,
		// or the API 429s (anti-abuse fingerprinting).
		if isOAuth || strings.Contains(apiKey, "sk-ant-oat") {
			pipedBody = applyClaudeCloaking(pipedBody, apiKey, handlerutil.GetSessionID(ctx))
			var reqMap map[string]any
			if err := json.Unmarshal(pipedBody, &reqMap); err == nil {
				claudeToolMap = cloakClaudeTools(reqMap)
				if out, err := json.Marshal(reqMap); err == nil {
					pipedBody = out
				}
			}
		}
	}

	if upstreamClaude {
		pipedBody = executor.SanitizeClaudeThinkingBody(pipedBody)
	}

	// A body that asked for thinking summaries must not also carry the
	// redact-thinking beta: it asks Anthropic for signature-only thinking blocks
	// and would blank exactly what the client requested. The header map is
	// shared with the registry, so this edits a request-local copy.
	if isAnthropic && thinking.BodyMentionsThinking(pipedBody) && executor.WantsThinkingSummaries(pipedBody) {
		providerCfg.StaticHeaders = providers.WithoutBetaFlag(
			providerCfg.StaticHeaders, providers.AnthropicBetaRedactThinking,
		)
	}

	if isAnthropic {
		// The caller's own beta flags are merged into the upstream request
		// instead of being dropped: a client asking for a beta the gateway does
		// not list would be refused without ever being told why. The registry
		// header map is shared, so this edits a request-local copy.
		if clientBeta := handlerutil.GetClientAnthropicBeta(ctx); clientBeta != "" {
			merged := providers.MergeAnthropicBeta(providerCfg.StaticHeaders["Anthropic-Beta"], clientBeta)
			if merged != "" {
				providerCfg.StaticHeaders = providers.WithHeader(providerCfg.StaticHeaders, "Anthropic-Beta", merged)
			}
		}

		// Claude OAuth wants x-claude-code-session-id to agree with the
		// metadata.user_id the cloak generates, otherwise the API sees two
		// different sessions for one request.
		if isOAuth || strings.Contains(apiKey, "sk-ant-oat") {
			if sid := claudeSessionIDFromBody(pipedBody); sid != "" {
				if providerCfg.StaticHeaders["x-claude-code-session-id"] == "" {
					providerCfg.StaticHeaders = providers.WithHeader(
						providerCfg.StaticHeaders, "x-claude-code-session-id", sid,
					)
				}
			}
		}
	}

	// Sanitize tool schemas for all OpenAI-compatible providers (opencode, gemini-openai, etc.)
	// Fixes misplaced `required` inside `properties` and missing `items` for arrays.
	if sanitized, err := sanitizeProviderTools(pipedBody, provider); err == nil && sanitized != nil && string(sanitized) != string(pipedBody) {
		log.Debug("fallback", "sanitized tools", "provider", provider, "model", model, "conn", connectionID[:min(8, len(connectionID))], "beforeBytes", len(pipedBody), "afterBytes", len(sanitized))
		pipedBody = sanitized
	} else if err != nil {
		log.Warn("fallback", "sanitize failed", "provider", provider, "model", model, "error", err)
	}
	// DeepSeek answers 400 "Tool names must be unique" for a request that
	// declares the same tool twice, so same-name definitions are collapsed at
	// the last point before dispatch — after every conversion (OpenAI →
	// Claude for an Anthropic upstream included), like upstream
	// dedupeTools in open-sse/handlers/chatCore.js. Scoped by model id, so no
	// other provider's tool array is touched.
	if deduped := translator.DedupeToolsDeepSeek(pipedBody, model); len(deduped) != len(pipedBody) {
		log.Debug("fallback", "deduped duplicate tool names", "provider", provider, "model", model)
		pipedBody = deduped
	}
	// DeepSeek (and Kimi) thinking mode requires every assistant message echoed
	// back with a reasoning_content field whenever the request declares tools;
	// OpenAI-shaped clients drop it when replaying history, and the API answers
	// 400 ("The reasoning_content in the thinking mode must be passed back to
	// the API") without it. A placeholder satisfies the validator; reasoning the
	// client really sent is preserved. Port of upstream
	// utils/reasoningContentInjector.js, run at the same last-point-before-
	// dispatch stage as the tool collapse above. Internal provider/model rules
	// decide applicability (any provider serving a deepseek/kimi model id), so
	// the call itself is unconditional on non-Claude lanes.
	if !upstreamClaude && provider != "moonshot" {
		pipedBody = executor.InjectReasoningContent(pipedBody, provider)
		if provider == "deepseek" {
			// DeepSeek V4 models think by default and reject required/named
			// tool_choice while thinking is on ("Thinking mode does not
			// support this tool_choice"); downgrade the pin to auto so the
			// turn is served instead of failing with 400.
			pipedBody = executor.NormalizeDeepSeekThinkingToolChoice(pipedBody)
		}
	}

	// Fit tool names exceeding MaxToolNameLength (64 chars) to prevent upstream HTTP 400.
	fittedBody, fittedToolMap := translator.FitToolNames(pipedBody)
	if len(fittedToolMap) > 0 {
		log.Debug("fallback", "fitted long tool names", "provider", provider, "model", model, "count", len(fittedToolMap))
		pipedBody = fittedBody
		w = executor.NewToolNameRestoringWriter(w, fittedToolMap)
		ctx = translator.WithToolNameMap(ctx, fittedToolMap)
		if claudeToolMap == nil {
			claudeToolMap = make(map[string]string, len(fittedToolMap))
		}
		for k, v := range fittedToolMap {
			claudeToolMap[k] = v
		}
	}

	// G11: a target whose wire format cannot fetch a remote image would receive
	// the URL as a dead string. Done here rather than inside a translator
	// because this is the one place that knows both the target provider and the
	// client's own body shape. Fail-open: any refusal leaves the body as-is.
	pipedBody = prefetchImagesForTarget(ctx, provider, model, providerCfg, pipedBody)

	// Codex Fast intent: the account's stored preference is the fallback, and a
	// body that carries its own intent wins. Applied after every body rewrite
	// above so a saver or a prefetch cannot reorder or drop the service tier.
	var accountFastOpt *bool
	if connData != nil && connData.ProviderSpecificData != nil {
		if v, ok := connData.ProviderSpecificData["codexFastMode"].(bool); ok {
			accountFastOpt = &v
		}
	}
	if fastBody, modified := ApplyCodexFastMode(ctx, pipedBody, provider, accountFastOpt); modified {
		pipedBody = fastBody
	}

	// Unified thinking normalisation, outbound half (port of open-sse
	// applyThinking and filterToOpenAIFormat). Runs last on the wire body so
	// no converter can resurrect a dialect the target rejects. Claude-native
	// clients author their own Claude thinking and keep their existing
	// handling.
	//
	// The target format is the wire the upstream speaks, not the shape the
	// client sent: a Responses-native upstream (opencode, muse, a custom
	// node on a /responses endpoint) reads reasoning:{effort,summary} and
	// rejects a top-level reasoning_effort, so the pass runs there too —
	// upstream applies the thinking pass for every target format
	// (open-sse/translator/index.js:137). The mandatory-reasoning clamp is
	// part of the writer, so the Responses lane gets it as well.
	if !claudeNative {
		target := "openai"
		switch {
		case executor.UpstreamSpeaksResponses(provider, wireModel, providerCfg):
			target = "openai-responses"
		case isAnthropic || upstreamClaude:
			// A provider whose own endpoint speaks the Messages format
			// (minimax-code on the mavis gateway) gets the Claude wire: its
			// body was converted above, and the OpenAI filter would strip the
			// tool_use blocks and rewrite its tools into a shape the Messages
			// API rejects.
			target = "claude"
		}
		if provider != "moonshot" {
			pipedBody = thinking.ApplyJSON(pipedBody, target, provider, wireModel, thinkingIntent)
		}
		if target == "openai" && !providerCfg.IsGeminiNative() {
			filtered, filterErr := translator.FilterToOpenAIFormatJSON(pipedBody, translator.FilterOptions{
				PreserveCacheControl:     providers.PreservesCacheControl(provider),
				PreserveVideoURL:         provider == "moonshot",
				PreservePartialAssistant: provider == "moonshot",
			})
			if filterErr != nil {
				// The request lost every message. The upstream answers an
				// empty messages array with a 400, so the gateway says so
				// itself instead of spending the call.
				return &upstreamError{
					StatusCode: http.StatusBadRequest,
					Body:       []byte(`{"error":{"type":"invalid_request_error","message":"the request carries no messages"}}`),
				}
			}
			pipedBody = filtered
		}
	}

	// A custom openai-compatible node answers 400 "max_tokens and
	// max_completion_tokens cannot both be set" on a streaming request that
	// carries both (repro: bansos/gpt-6-luna on api.sakoo.biz.id — whose
	// backend is GitHub models). A client may spell either field; when both
	// are present the explicit max_completion_tokens value wins and
	// max_tokens is dropped, and when the client sent neither the upstream's
	// own default is honoured.
	//
	// The condition is the wire the body is in, not the client endpoint that
	// reached here: a /v1/responses client is converted to Chat Completions
	// before this point when the target speaks Chat (a custom
	// openai-compatible node), and that conversion keeps both fields as sent.
	// Gating on the endpoint alone left the pair on the wire for exactly the
	// lane this fix came from. A Claude body and a Responses body carry
	// neither field, so the normalizer is a no-op there.
	if !claudeNative && !upstreamClaude && !executor.UpstreamSpeaksResponses(provider, wireModel, providerCfg) {
		pipedBody = normalizeChatTokenFields(pipedBody)
	}

	// Strict pattern validation: strip regex lookarounds and malformed patterns
	// that OpenAI, DeepSeek, and strict JSON Schema validators reject with HTTP 400.
	if !claudeNative && !upstreamClaude {
		pipedBody = sanitizeOutboundToolSchemas(pipedBody, provider)
	}

	// Tool call fallback (port(serenhope) TASK-2.3):
	// Repair malformed tool arguments, close truncated JSON, drop orphaned results.
	if repaired, did := translator.RepairToolPayloadBytes(pipedBody); did {
		pipedBody = repaired
	}

	start := time.Now()
	metrics := &streamMetrics{}
	var fwdErr error

	// The names behind this in-flight request. The forwarder carries both: for
	// a combo request RequestedModel is the combo the client asked for and
	// ComboName marks that a combo served it, while model/provider name the
	// member that is doing the work. The dashboard animates exactly that hop.
	requestedName := f.RequestedModel
	if requestedName == "" {
		requestedName = translator.RequestedModelFromContext(ctx)
	}
	comboName := f.ComboName
	usagetracker.GetTracker().TrackPendingRequested(requestedName, comboName, model, provider, connectionID, true, false)
	defer func() {
		hasErr := fwdErr != nil
		usagetracker.GetTracker().TrackPendingRequested(requestedName, comboName, model, provider, connectionID, false, hasErr)
	}()

	// A connection bound to a pool that cannot serve traffic must fail before
	// anything is sent: the first request is the one that would otherwise
	// escape from the real IP while the error only shows on the next attempt.
	httpClient, clientErr := h.getClientForConnectionContext(ctx, connData)
	if clientErr != nil {
		if errors.Is(clientErr, context.Canceled) {
			fwdErr = &upstreamError{StatusCode: StatusClientClosedRequest, Body: []byte(clientClosedBody)}
		} else {
			// Marshalled, not concatenated: the pool name is user-supplied and a
			// quote in it produced a body that no longer parsed as JSON, so both
			// the client and the diagnostics reader saw "request failed" instead
			// of why the egress refused the request.
			errBody, mErr := json.Marshal(map[string]any{
				"error": map[string]string{"type": "proxy_error", "message": clientErr.Error()},
			})
			if mErr != nil {
				errBody = []byte(`{"error":{"type":"proxy_error","message":"proxy pool unavailable"}}`)
			}
			fwdErr = &upstreamError{StatusCode: http.StatusBadGateway, Body: errBody}
		}
		// Failing closed on an unusable pool is a failed upstream attempt, and
		// upstream records it: the same condition throws out of proxyFetch.js
		// ("Proxy required but failed"), inside executor.execute, so chatCore.js
		// catches it and writes both the requestDetails error row and the
		// isError TrackPending. Assigning fwdErr before returning is also what
		// makes the deferred TrackPending above report isError=true, which is
		// how the topology card learns this provider failed.
		connName, connEmail := identityNames(h.connIdentityKVOr(f, connectionID))
		h.LogFailure(
			ctx,
			&UsageLogInfo{
				Provider:              provider,
				Model:                 model,
				ConnectionID:          connectionID,
				ConnName:              connName,
				ConnEmail:             connEmail,
				Endpoint:              endpoint,
				Egress:                resolveEgress(connData, providerCfg).LogValue(),
				OriginalInputTokens:   origTokens,
				SavedTokens:           savedTokens,
				SavedPercent:          savedPct,
				CompressionDurationMs: compressDurMs,
			},
			nil,
			fwdErr,
			time.Since(start).Milliseconds(),
			body,
			metrics,
		)
		log.Warn("fallback", "upstream blocked by proxy egress", "provider", provider, "model", model, "error", clientErr)
		return fwdErr
	}
	// The client carries the strict-proxy marker itself, but the executors'
	// DoRequest path sees only ctx, so the decision travels on both. A
	// connection with nothing proxied at all is left unmarked: strict there
	// means "never replay this request directly", not "a proxy must exist".
	if connData != nil && (connData.ProxyPoolID != "" || connData.ConnectionProxyEnabled || connData.StrictProxy) {
		ctx = internalproxy.WithStrictProxy(ctx, true)
	}
	if providers.IsLocalByDesign(provider) {
		ctx = internalproxy.WithAllowLoopback(ctx)
	}
	sessionID := handlerutil.GetSessionID(ctx)

	// The outbound guardrail tap goes here, not inside a response handler:
	// this is the one point every dispatch path shares, so a provider with a
	// registered executor is covered by exactly the same policy as one
	// without. Placing it per handler left every executor-backed provider —
	// which is most of the catalog — completely unfiltered, while the unit
	// tests, which exercise a provider with no executor, still passed.
	//
	// The resolved policy goes on the context so the executors pick it up
	// where they write, and a stream is tapped at the writer itself, because a
	// buffered body could still be judged whole but a stream cannot be taken
	// back once its first byte is out.
	ctx = h.withOutboundPolicy(ctx)
	gtapWriter, gtap := guardrailTap(ctx, w, endpoint, isStream)
	if gtap != nil {
		// Closed on the way out so the held window is discharged on the error
		// paths below as well as the success one.
		w = gtapWriter
		defer gtap.Close()
	}

	// Provider-scope capacity limits (docs/provider-limits-plan.md, PR 2). A custom
	// provider is one upstream endpoint shared by every connection under it, so its
	// RPM/TPM/concurrency are enforced here — once per attempt, against the body
	// about to be sent — rather than in a middleware: the provider is only known
	// after model resolution, and a refusal must fail over to the next candidate
	// instead of ending the request.
	//
	// The slot is released when this attempt ends, on every path including
	// failover. Holding it for the rest of the request would let one pass lock the
	// node out of the concurrency it was granted (D6).
	providerSlot, providerRefusal := h.acquireProviderAttempt(ctx, provider, model, connectionID, pipedBody)
	if providerRefusal != nil {
		return providerRefusal
	}
	if providerSlot != nil {
		defer providerSlot.Release()
	}

	// Hand the usage meter a way to reconcile the limiter's TPM reservations —
	// the caller's own and this provider's — against what the turn actually cost.
	//
	// Both are read back off the context rather than recomputed: the limiter
	// estimated from the body it had already read, and estimating twice from a
	// body that may have been rewritten since would settle the charge against a
	// number that was never charged.
	reserved, keyReserved := middleware.ReservedTokensFromContext(ctx)
	if (keyReserved || providerSlot != nil) && h.RateLimiter != nil {
		clientKey := requestKeyFromContext(ctx)
		ctx = middleware.WithTokenSettler(ctx, func(actual int) {
			if keyReserved && clientKey != nil {
				if limit := h.RateLimiter.EffectiveTPM(h.rateLimitDefaults(), clientKey); limit > 0 {
					h.RateLimiter.SettleTokenUsage(clientKey.ID, limit, reserved, actual)
				}
			}
			// The provider's TPM is charged prompt-side and settled with the
			// turn's prompt+completion total, which is the accounting the plan
			// chose (D7, decision 3).
			providerSlot.Settle(actual)
		})
	}

	// Inject served route response headers (x-9router-provider, x-9router-model, etc.)
	// before any executor or forwarding function writes headers to w.
	injectRouteHeaders(w, provider, model, f.ComboName, f.Attempts)

	if exec := executor.Get(provider); exec != nil {
		execReq := &executor.Request{
			Ctx:            ctx,
			Client:         httpClient,
			Config:         providerCfg,
			Provider:       provider,
			APIKey:         apiKey,
			Body:           pipedBody,
			IsStream:       isStream,
			ClaudeClient:   endpoint == "/v1/v1/messages" || endpoint == "/v1/messages",
			TranslateResp:  translateResponse,
			ConnectionID:   connectionID,
			AuthType:       authType,
			Connections:    h.Repo,
			SessionID:      sessionID,
			ToolNameMap:    claudeToolMap,
			UpstreamClaude: upstreamClaude && !claudeNative,
			ResponseBuf:    &metrics.ResponseBuf,
			StartTime:      start,
			TTFT:           &metrics.TTFT,
		}
		// client_id cloaking: hand the connection's providerSpecificData
		// (fingerprintId) to executors that mimic an official client.
		if connData != nil && len(connData.ProviderSpecificData) > 0 {
			execReq.ConnData = connData.ProviderSpecificData
		}
		// Cross-process session coordination (e.g. Freebuff leases): nil
		// when no repo (tests), so executors fall back to memory only.
		if h.Repo != nil {
			execReq.Leases = h.Repo
		}
		fwdErr = exec(w, execReq)
		execReq.Release()
	} else if provider == "freemilk" {
		// The switch may have closed after configuration was resolved.
		return internalproxy.UpstreamFailure(http.StatusForbidden, freemilk.ErrDisabled.Error())
	} else if providerCfg.IsGeminiNative() {
		fwdErr = h.forwardGeminiNativeRequest(ctx, w, provider, providerCfg, apiKey, connectionID, pipedBody, isStream, translateResponse, metrics, httpClient)
	} else {
		fwdErr = h.forwardRequest(ctx, w, providerCfg, apiKey, pipedBody, isStream, translateResponse, metrics, httpClient, provider, upstreamClaude, claudeNative)
	}

	// A tap that cut the stream must win over whatever the dispatch returned:
	// the dispatch succeeded as far as it knew, so a blocked stream would
	// otherwise be logged, billed, and cooled down as a served turn.
	fwdErr = guardrailStreamOutcome(gtap, fwdErr)

	var ue *upstreamError
	if errors.As(fwdErr, &ue) && ue.StatusCode == http.StatusUnauthorized && connectionID != "" && provider != "freemilk" {
		var refreshedKey string
		var rErr error
		retryWithRefreshedToken := false
		if provider == "ghe-copilot" {
			connData, refreshedKey, rErr = h.prepareGHE(ctx, connectionID, connData, true, apiKey)
			if rErr == nil {
				providerCfg, rErr = h.getProviderConfig(provider, connData)
			}
			retryWithRefreshedToken = rErr == nil
		} else {
			refreshedKey, _, rErr = h.forceRefreshOAuthToken(connectionID)
			if rErr != nil {
				log.Warn("fallback", "reactive OAuth token refresh error", "conn", connectionID, "error", rErr)
			}
			// The rotated token is usable for this request even when its
			// write-back failed, so do not discard it on that error.
			retryWithRefreshedToken = refreshedKey != ""
		}
		if retryWithRefreshedToken && refreshedKey != "" && refreshedKey != apiKey {
			// forceRefreshOAuthToken persisted the refreshed provider fields;
			// re-read them so the retry does not replay the pre-refresh
			// ConnData (JetBrains authenticates with the rotated Grazie JWT).
			if connData != nil && h.Repo != nil {
				if fresh, fErr := h.Repo.GetProviderConnectionByID(connectionID); fErr == nil && fresh != nil && fresh.Data != "" {
					var freshData ConnectionData
					if json.Unmarshal([]byte(fresh.Data), &freshData) == nil {
						connData.ProviderSpecificData = freshData.ProviderSpecificData
					}
				}
			}
			log.Info("fallback", "reactive 401 token refresh success, retrying request", "conn", connectionID)
			apiKey = NormalizeProviderToken(provider, refreshedKey)
			if exec := executor.Get(provider); exec != nil {
				retryReq := &executor.Request{
					Ctx:            ctx,
					Client:         httpClient,
					Config:         providerCfg,
					Provider:       provider,
					APIKey:         apiKey,
					Body:           pipedBody,
					IsStream:       isStream,
					ClaudeClient:   endpoint == "/v1/v1/messages" || endpoint == "/v1/messages",
					TranslateResp:  translateResponse,
					ConnectionID:   connectionID,
					AuthType:       authType,
					SessionID:      sessionID,
					ToolNameMap:    claudeToolMap,
					UpstreamClaude: upstreamClaude && !claudeNative,
					ResponseBuf:    &metrics.ResponseBuf,
					StartTime:      start,
					TTFT:           &metrics.TTFT,
				}
				// Same client_id cloaking as the first attempt: a refreshed
				// retry without ConnData would fall back to a random id and
				// re-brand the request mid-conversation.
				if connData != nil && len(connData.ProviderSpecificData) > 0 {
					retryReq.ConnData = connData.ProviderSpecificData
				}
				if h.Repo != nil {
					retryReq.Leases = h.Repo
				}
				fwdErr = exec(w, retryReq)
				retryReq.Release()
			} else if providerCfg.IsGeminiNative() {
				fwdErr = h.forwardGeminiNativeRequest(ctx, w, provider, providerCfg, apiKey, connectionID, pipedBody, isStream, translateResponse, metrics, httpClient)
			} else {
				fwdErr = h.forwardRequest(ctx, w, providerCfg, apiKey, pipedBody, isStream, translateResponse, metrics, httpClient, provider, upstreamClaude, claudeNative)
			}
		}
	}

	// Tool call fallback (port(serenhope) TASK-2.3):
	// When upstream rejects the tool schema/payload with a 400/404/422/500,
	// escalate through degradation levels (1: drop tool_choice/strict, 2: strip fragile keywords,
	// 3: remove tools and inline history into prose) so the conversation succeeds.
	var ueTool *upstreamError
	if errors.As(fwdErr, &ueTool) && translator.IsToolCallRejection(ueTool.StatusCode, string(ueTool.Body)) {
		for lvl := 1; lvl <= translator.ToolFallbackMaxLevel; lvl++ {
			degraded, did := translator.DegradeToolPayloadBytes(pipedBody, lvl)
			if !did {
				break
			}
			log.Info("fallback", "tool rejection detected; retrying with degraded tool schema", "provider", provider, "level", lvl)
			var retryErr error
			if exec := executor.Get(provider); exec != nil {
				retryReq := &executor.Request{
					Ctx:            ctx,
					Client:         httpClient,
					Config:         providerCfg,
					Provider:       provider,
					APIKey:         apiKey,
					Body:           degraded,
					IsStream:       isStream,
					ClaudeClient:   endpoint == "/v1/v1/messages" || endpoint == "/v1/messages",
					UpstreamClaude: upstreamClaude,
					AuthType:       authType,
				}
				if connData != nil && len(connData.ProviderSpecificData) > 0 {
					retryReq.ConnData = connData.ProviderSpecificData
				}
				if h.Repo != nil {
					retryReq.Leases = h.Repo
				}
				retryErr = exec(w, retryReq)
				retryReq.Release()
			} else if providerCfg.IsGeminiNative() {
				retryErr = h.forwardGeminiNativeRequest(ctx, w, provider, providerCfg, apiKey, connectionID, degraded, isStream, translateResponse, metrics, httpClient)
			} else {
				retryErr = h.forwardRequest(ctx, w, providerCfg, apiKey, degraded, isStream, translateResponse, metrics, httpClient, provider, upstreamClaude, claudeNative)
			}
			if retryErr == nil {
				fwdErr = nil
				break
			}
			var nextUE *upstreamError
			if !errors.As(retryErr, &nextUE) || !translator.IsToolCallRejection(nextUE.StatusCode, string(nextUE.Body)) {
				fwdErr = retryErr
				break
			}
			fwdErr = retryErr
		}
	}

	// Codex answers an exhausted 5h/7d window with a 429 carrying
	// usage_limit_reached and the exact reset. Caching it lets the next
	// picker pass skip this account instead of spending a request to
	// rediscover the same 429 (mirrors the Antigravity quota cache).
	//
	// When the body carries no reset, read live quota instead — throttled to
	// one wham call per 30s per connection. That only blocks the account if
	// the reading is actually exhausted, so a per-request or burst 429 on an
	// otherwise healthy account caches a healthy reading and blocks nothing.
	if provider == "codex" && connectionID != "" && errors.As(fwdErr, &ue) && ue.StatusCode == http.StatusTooManyRequests &&
		!isModelScopedError(ue.StatusCode, extractErrorText(ue.Body), model, ue.Body) {
		if resetAt := NoteCodexQuotaError(connectionID, ue.StatusCode, ue.Body); resetAt != nil {
			log.Info("fallback", "codex quota exhausted, cached until reset", "conn", shortConnID(connectionID), "resetAt", resetAt.Format(time.RFC3339))
		} else if _, qErr := RefreshCodexQuota(ctx, httpClient, connectionID, apiKey); qErr != nil {
			log.Debug("fallback", "codex quota refresh failed", "conn", shortConnID(connectionID), "error", qErr)
		}
	}

	// A retry after the first guardrail check can still stream into the same
	// tap. Re-read its verdict here, after every retry path, so a stream cut on
	// the retry is logged as a policy failure instead of a served turn.
	fwdErr = guardrailStreamOutcome(gtap, fwdErr)

	latencyMs := time.Since(start).Milliseconds()

	// Lightweight request trace for /debug/traces (provider/model latency).
	completed := fwdErr == nil
	if !completed && isClientCanceled(ctx, fwdErr) && metrics != nil && metrics.ResponseBuf.Len() > 0 {
		completed = true
	}
	if !completed && (metrics == nil || metrics.ResponseBuf.Len() == 0) {
		clearRouteHeaders(w)
	}
	if errors.Is(fwdErr, resilience.ErrSemaphoreCapacity) {
		// Release the pending request without flagging the provider as failed.
		fwdErr = nil
		return resilience.ErrSemaphoreCapacity
	}

	var zc *internalproxy.ZeroContentError
	status := chatTraceStatus(ctx, fwdErr, completed)
	tracing.Record(tracing.Span{
		Provider:   provider,
		Model:      model,
		Status:     status,
		DurationMs: latencyMs,
		TTFTMs:     metrics.TTFT,
	})

	usage := translator.GetAndClearUsage(ctx)
	if completed {
		// A dashboard "Test" probe (POST /api/models/test) is dispatched into
		// this very handler, and it reaches the provider for real — but it is
		// not operator traffic. Recording it wrote a usageHistory row and a
		// byProvider bucket, so the probed provider appeared on the Usage
		// Overview topology map having "served" a request nobody sent, and
		// the daily totals counted a token bill that was never metered
		// (#280). Every other probe side effect here is already gated on the
		// context; this is the one that was not.
		// A passing probe reached the provider for real, so it must clear the
		// locks it just proved stale — BEFORE the early return below. The probe
		// used to return first, so a green "Test model" badge cleared nothing
		// and user traffic stayed parked behind a lock the dashboard no longer
		// reported (L-1). clearLocksOnSuccess is side-effect free of usage
		// recording: probe writes stay gated further down.
		h.clearLocksOnSuccess(provider, model, connectionID)
		if handlerutil.IsProbeContext(ctx) {
			fwdErr = nil
			return nil
		}
		// A served request proves the account is usable again, so drop any
		// cached quota block rather than leaving it to expire on its own.
		if provider == "codex" {
			ClearCodexQuotaBlock(connectionID)
		}
		// A served request proves the model is alive, so a badge recorded by
		// an earlier 410 must not outlive it (#179).
		h.clearModelDeprecation(provider, model)
		if usage == nil {
			usage = &translator.OpenAIUsage{}
		}
		reqModel := f.RequestedModel
		if reqModel == "" {
			reqModel = translator.RequestedModelFromContext(ctx)
		}
		if reqModel == "" {
			reqModel = model
		}
		protocol := f.Protocol
		if protocol == "" {
			protocol = resolveProtocol(endpoint)
		}
		startedAt := f.StartedAt
		if startedAt.IsZero() {
			startedAt = time.Now().Add(-time.Duration(latencyMs) * time.Millisecond)
		}

		logInfo := &UsageLogInfo{
			Provider:              provider,
			Model:                 model,
			RequestedModel:        reqModel,
			ComboName:             f.ComboName,
			Protocol:              protocol,
			CacheSource:           resolveCacheSource(usage),
			StartedAt:             startedAt,
			ConnectionID:          connectionID,
			APIKey:                apiKey,
			Endpoint:              endpoint,
			Egress:                resolveEgress(connData, providerCfg).LogValue(),
			OriginalInputTokens:   origTokens,
			SavedTokens:           savedTokens,
			SavedPercent:          savedPct,
			CompressionDurationMs: compressDurMs,
		}
		logInfo.ConnName, logInfo.ConnEmail = identityNames(h.connIdentityKVOr(f, connectionID))
		h.logUsage(ctx, logInfo, usage, latencyMs, body, metrics)
		metrics.ResponseBuf.Reset()
		fwdErr = nil
		return nil
	}

	// Consume any terminal usage even when streaming aborts, then persist one
	// failure row. A later fallback attempt gets its own usage holder because
	// the outer handler installs capture once and tryForward never replaces it.
	statusCode := 0
	if errors.As(fwdErr, &ue) {
		statusCode = ue.StatusCode
		// This body is relayed to the /v1 client (chat.go), so the
		// credential this attempt presented must not ride along if the
		// upstream echoes it in its error.
		ue.Body = RedactUpstreamErrorBody(ue.Body, apiKey)
	} else if errors.As(fwdErr, &zc) {
		statusCode = http.StatusOK
	}
	identity := h.connIdentityKVOr(f, connectionID)
	// Every failure line below carries the egress: a 401/429 from a provider
	// that rate-limits by IP is only diagnosable if the log says whether the
	// request actually left through the pool.
	identity = append(identity, "egress", resolveEgress(connData, providerCfg).LogValue())
	connName, connEmail := identityNames(identity)
	reqModel := f.RequestedModel
	if reqModel == "" {
		reqModel = translator.RequestedModelFromContext(ctx)
	}
	if reqModel == "" {
		reqModel = model
	}
	protocol := f.Protocol
	if protocol == "" {
		protocol = resolveProtocol(endpoint)
	}
	startedAt := f.StartedAt
	if startedAt.IsZero() {
		startedAt = time.Now().Add(-time.Duration(latencyMs) * time.Millisecond)
	}

	h.LogFailure(
		ctx,
		&UsageLogInfo{
			Provider:              provider,
			Model:                 model,
			RequestedModel:        reqModel,
			ComboName:             f.ComboName,
			Protocol:              protocol,
			StartedAt:             startedAt,
			ConnectionID:          connectionID,
			ConnName:              connName,
			ConnEmail:             connEmail,
			APIKey:                apiKey,
			Endpoint:              endpoint,
			Egress:                resolveEgress(connData, providerCfg).LogValue(),
			OriginalInputTokens:   origTokens,
			SavedTokens:           savedTokens,
			SavedPercent:          savedPct,
			CompressionDurationMs: compressDurMs,
		},
		usage,
		fwdErr,
		latencyMs,
		body,
		metrics,
	)
	metrics.ResponseBuf.Reset()
	if isClientCanceled(ctx, fwdErr) {
		log.Info("fallback", "client canceled request", append([]any{
			"provider", provider, "model", model,
		}, identity...)...)
	} else if projectProbeCached(connectionID) {
		log.Debug("fallback", "upstream skipped (cached no-project)", append([]any{
			"provider", provider, "model", model, "error", fwdErr,
		}, identity...)...)
	} else if errors.As(fwdErr, &zc) {
		log.Warn("fallback", "upstream returned zero usable content", append([]any{
			"provider", provider, "model", model,
			"status", statusCode,
		}, identity...)...)
	} else {
		log.Warn("fallback", "upstream failed", append([]any{
			"provider", provider, "model", model,
			"status", statusCode, "error", fwdErr,
		}, identity...)...)
	}

	if !errors.As(fwdErr, &zc) {
		observ.IncUpstreamError(provider, model, statusCode)
	}
	// A client that hung up is not an upstream failure. Returning the raw error
	// here made every abort surface as a bare 502 at the write sites in chat.go:
	// the caller saw "upstream error: context canceled" and the request log
	// recorded a 5xx for a disconnect the gateway did not cause. The combo path
	// already reports this as 499, so the two agree.
	if isClientCanceled(ctx, fwdErr) {
		return &upstreamError{StatusCode: StatusClientClosedRequest, Body: []byte(clientClosedBody)}
	}
	return fwdErr
}

// isClientCanceled reports whether the client that asked for this response
// went away. A deadline the gateway set for itself is not that: the dashboard
// model probe wraps its own call in a 45s timeout, and treating that expiry as
// a hangup reported "HTTP 499: client closed request" for a model that was
// merely still queued upstream. Only an explicit cancel counts, plus the 499
// this package already produced.
func isClientCanceled(ctx context.Context, err error) bool {
	if ctx != nil && errors.Is(ctx.Err(), context.Canceled) {
		return true
	}
	var ue *upstreamError
	if errors.As(err, &ue) && ue.StatusCode == StatusClientClosedRequest {
		return true
	}
	return false
}

// applyTokenSavers runs RTK compression and prompt injection on the request body.
// claudeNative indicates the body is in Claude Messages format (endpoint
// /v1/messages): system prompts must go to the top-level "system" field —
// a role:"system" message is rejected by the Anthropic API.
// false from compress/inject means nothing changed (or unparseable) — keep original, not a failure.
func (h *ChatHandler) applyTokenSavers(ctx context.Context, body []byte, claudeNative bool) ([]byte, int, int, int) {
	if h.TokenSaver == nil {
		return body, 0, 0, 0
	}
	// Prompt-injection guard: tag (never block) flagged user content. Early
	// detection here means operators can see abuse before it reaches upstream.
	// Toggle via settings.injectionGuardEnabled (off bypasses the scan).
	if h.TokenSaver.InjectionGuardEnabled() {
		if inj := tokensaver.DetectInjection(body); inj.Flagged {
			log.Warn("guard", "prompt injection flagged", "reasons", inj.Reasons, "messageId", inj.MessageID)
		}
	}
	out := body
	var origTokens, savedTokens, savedPct int
	if h.TokenSaver.RTKEnabled() {
		rtkCfg := h.TokenSaver.RTKConfig()
		if next, did := tokensaver.CompressMessagesWithConfig(out, rtkCfg); did {
			origTokens = len(out) / 4
			compressedTokens := len(next) / 4
			savedTokens = origTokens - compressedTokens
			savedPct = 0
			if origTokens > 0 {
				savedPct = (savedTokens * 100) / origTokens
			}
			log.Info(
				"token_saver", "RTK compressed tool output",
				"orig_est", origTokens,
				"compressed_est", compressedTokens,
				"saved_est", savedTokens,
				"saved_pct", fmt.Sprintf("%d%%", savedPct),
			)
			out = next
		}
	}
	if h.TokenSaver.CavemanInputMode() {
		if next, did := tokensaver.CompressInputMessages(out, h.TokenSaver.CavemanPreserveKeywords()); did {
			out = next
		}
	}
	inject := tokensaver.InjectSystemPrompt
	if claudeNative {
		inject = tokensaver.InjectSystemPromptClaude
	}
	if h.TokenSaver.CavemanEnabled() {
		bypass := false
		if h.TokenSaver.CavemanAutoClarity() && tokensaver.ShouldBypassCaveman(out) {
			bypass = true
		}
		if !bypass {
			prompt := tokensaver.GetCavemanPromptWithLang(h.TokenSaver.CavemanLevel(), h.TokenSaver.CavemanLanguage())
			if next, did := inject(out, prompt); did {
				out = next
			}
		}
	}
	if h.TokenSaver.PonytailEnabled() {
		prompt := tokensaver.GetPonytailPrompt(h.TokenSaver.PonytailLevel())
		if next, did := inject(out, prompt); did {
			out = next
		}
	}
	if h.TokenSaver.ADHDEnabled() {
		prompt := tokensaver.GetADHDPrompt(h.TokenSaver.ADHDLevel())
		if next, did := inject(out, prompt); did {
			out = next
		}
	}
	if lvl := h.TokenSaver.AntislopLevel(); lvl != "" && lvl != "off" {
		if prompt := antislop.GetPrompt(lvl); prompt != "" {
			if next, did := inject(out, prompt); did {
				out = next
			}
		}
	}
	// Headroom runs after the in-process savers and before the GLOBAL prompt.
	// It therefore DOES receive the style prompts injected above (caveman,
	// ponytail, adhd, antislop) as part of the messages it forwards, and it
	// also sees RTK-compressed tool output — the double-compress path is
	// deliberate: every guard still runs, so the only cost is compounding
	// lossiness. What it never sees is the global prefix/suffix prompt added
	// below, which is appended after headroom returns.
	//
	// The client is built per call rather than cached on the handler: the proxy
	// URL is an operator setting that can change while requests are in flight,
	// and a shared client would need a lock around every field read to stay
	// correct. Compress itself fails open on every refusal, so the only cost of
	// not caching is one struct allocation.
	if enabled, url, timeoutMs, intensity := h.TokenSaver.HeadroomDispatch(); enabled && url != "" {
		client := headroom.NewClient(url, "", nil)
		if next, did, err := client.Compress(ctx, out, "", timeoutMs, intensity); err == nil && did {
			out = next
		}
	}
	// Global system prompt, last in the chain so the prefix stays the first
	// thing the model reads and the suffix its last word — after every style
	// prompt has been appended in between.
	if h.TokenSaver.SystemPromptEnabled() {
		if prefix := h.TokenSaver.SystemPromptPrefix(); prefix != "" {
			if next, did := tokensaver.InjectPrefixSystemPrompt(out, prefix, claudeNative); did {
				out = next
			}
		}
		if suffix := h.TokenSaver.SystemPromptSuffix(); suffix != "" {
			if next, did := tokensaver.InjectSuffixSystemPrompt(out, suffix, claudeNative); did {
				out = next
			}
		}
	}
	// serenhope per-key system prompt (port(serenhope) TASK-1.5): the key's
	// own prompt appends after the global prefix/suffix, so the operator's
	// global words stay first and last — global first, per-key second, the
	// precedence the port task fixes. Injection is fail-open twice over: an
	// unparseable body or a marshal error returns the body untouched, and a
	// missing key just skips the block; an enrichment must never fail a
	// request.
	if apiKey := middleware.AuthenticatedApiKeyFromContext(ctx); apiKey != nil && apiKey.SystemPrompt != "" {
		if next, did := tokensaver.InjectKeySystemPrompt(out, claudeNative, apiKey.SystemPrompt); did {
			out = next
		}
	}
	return out, origTokens, savedTokens, savedPct
}

func resolveProtocol(endpoint string) string {
	if endpoint == "/v1/messages" {
		return "Claude-Messages"
	}
	if strings.Contains(endpoint, "gemini") {
		return "Gemini"
	}
	return "OpenAI-Chat"
}

func resolveCacheSource(u *translator.OpenAIUsage) string {
	if u != nil && (u.CachedTokens > 0 || (u.PromptTokensDetails != nil && u.PromptTokensDetails.CachedTokens > 0)) {
		return "Upstream (Provider)"
	}
	return "None"
}

// extractErrorText attempts to extract a human-readable error message from an upstream error JSON body.
// Returns "" when the body isn't parseable or has no message field.
func extractErrorText(body []byte) string {
	var parsed struct {
		Error struct {
			Message string `json:"message"`
			Status  string `json:"status"`
			Details []struct {
				Reason string `json:"reason"`
			} `json:"details"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &parsed); err == nil {
		var parts []string
		if parsed.Error.Message != "" {
			parts = append(parts, parsed.Error.Message)
		} else if parsed.Message != "" {
			parts = append(parts, parsed.Message)
		}
		if parsed.Error.Status != "" {
			parts = append(parts, parsed.Error.Status)
		}
		for _, d := range parsed.Error.Details {
			if d.Reason != "" {
				parts = append(parts, d.Reason)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, " ")
		}
	}
	trimmed := bytes.TrimSpace(body)
	if bytes.HasPrefix(trimmed, []byte("<!DOCTYPE html")) || bytes.HasPrefix(trimmed, []byte("<html")) {
		lower := strings.ToLower(string(trimmed))
		if strings.Contains(lower, "cloudflare") || strings.Contains(lower, "attention required") {
			return "Cloudflare WAF challenge (Attention Required!): check User-Agent or network proxy"
		}
		if titleStart := strings.Index(lower, "<title>"); titleStart != -1 {
			titleEnd := strings.Index(lower[titleStart:], "</title>")
			if titleEnd != -1 {
				return "upstream returned HTML: " + strings.TrimSpace(string(trimmed[titleStart+7:titleStart+titleEnd]))
			}
		}
		return "upstream returned HTML error page"
	}
	return ""
}

var (
	resetsInRegex           = regexp.MustCompile(`(?i)resets?\s+in\s+([0-9hms\.]+)`)
	codebuddyResetDateRegex = regexp.MustCompile(`(?i)(\d{4}-\d{2}-\d{2})\s+(\d{2}:\d{2}:\d{2})(?:\s*UTC\+?([0-9:]+))?`)
)

const (
	minResetCooldown = 5 * time.Second
	// maxResetCooldown caps a provider-named reset wait. It was 2h, which
	// re-picked accounts whose named window is longer than that: GLM's
	// 5-hour and weekly Coding Plan windows, Synthetic's 5-hour window and
	// Antigravity's weekly quota all reset past 2h, so the account absorbed
	// another doomed request every 2h until the real reset. 7d covers the
	// weekly windows; a monthly reset (GLM 1310) is re-probed weekly and
	// re-locked by the next 429. Beyond 7d a value is treated as nonsense
	// rather than a schedule, so a bogus header cannot park an account
	// indefinitely.
	maxResetCooldown = 7 * 24 * time.Hour
)

// extractResetDuration attempts to extract a structured reset duration from an error payload.
// It parses:
// 1. Google RPC ErrorInfo metadata: quotaResetDelay ("1h12m28.109534319s")
// 2. Text message patterns: "Resets in 1h12m28s."
// 3. Clamps duration between minResetCooldown and maxResetCooldown to prevent deadlock / indefinite lockout.
func extractResetDuration(body []byte) (time.Duration, bool) {
	if len(body) == 0 {
		return 0, false
	}

	// 1. Google RPC error details
	var rpcErr struct {
		Error struct {
			Message string `json:"message"`
			Details []struct {
				Metadata map[string]string `json:"metadata"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &rpcErr); err == nil {
		for _, d := range rpcErr.Error.Details {
			if delayStr, ok := d.Metadata["quotaResetDelay"]; ok && delayStr != "" {
				delayStr = strings.TrimRight(delayStr, ".")
				if dur, err := time.ParseDuration(delayStr); err == nil && dur > 0 {
					return clampResetDuration(dur), true
				}
			}
		}
		if rpcErr.Error.Message != "" {
			if matches := resetsInRegex.FindStringSubmatch(rpcErr.Error.Message); len(matches) > 1 {
				raw := strings.TrimRight(matches[1], ".")
				if dur, err := time.ParseDuration(raw); err == nil && dur > 0 {
					return clampResetDuration(dur), true
				}
			}
		}
	}

	// 2. Fallback regex on raw body string
	if matches := resetsInRegex.FindSubmatch(body); len(matches) > 1 {
		raw := strings.TrimRight(string(matches[1]), ".")
		if dur, err := time.ParseDuration(raw); err == nil && dur > 0 {
			return clampResetDuration(dur), true
		}
	}

	// 3. CodeBuddy date-time pattern (e.g. 2026-09-28 14:30:00 or with UTC offset)
	if matches := codebuddyResetDateRegex.FindSubmatch(body); len(matches) > 2 {
		dateStr := string(matches[1])
		timeStr := string(matches[2])
		tzOffset := "+08:00"
		if len(matches) > 3 && len(matches[3]) > 0 {
			tz := string(matches[3])
			if !strings.Contains(tz, ":") {
				if num, err := strconv.Atoi(tz); err == nil {
					tzOffset = fmt.Sprintf("+%02d:00", num)
				}
			} else if !strings.HasPrefix(tz, "+") && !strings.HasPrefix(tz, "-") {
				tzOffset = "+" + tz
			} else {
				tzOffset = tz
			}
		}
		if tm, err := time.Parse(time.RFC3339, fmt.Sprintf("%sT%s%s", dateStr, timeStr, tzOffset)); err == nil {
			dur := time.Until(tm)
			if dur > 0 {
				return clampResetDuration(dur), true
			}
		}
	}

	return 0, false
}

func clampResetDuration(dur time.Duration) time.Duration {
	if dur < minResetCooldown {
		return minResetCooldown
	}
	if dur > maxResetCooldown {
		return maxResetCooldown
	}
	return dur
}

// extractRetryAfter extracts a retryAfter ISO timestamp from an upstream error JSON body.
// Checks quotaResetDelay, "Resets in X", or common field names: retryAfter, retry_after, resetsAt, resets_at.
// Returns "" when not found or not parseable.
func extractRetryAfter(body []byte) string {
	if dur, ok := extractResetDuration(body); ok {
		return time.Now().UTC().Add(dur).Format(time.RFC3339)
	}
	var parsed struct {
		RetryAfter string `json:"retryAfter"`
		RetryAlt   string `json:"retry_after"`
		ResetsAt   string `json:"resetsAt"`
		ResetsAlt  string `json:"resets_at"`
		Error      struct {
			RetryAfter string `json:"retryAfter"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return ""
	}
	if parsed.RetryAfter != "" {
		return parsed.RetryAfter
	}
	if parsed.RetryAlt != "" {
		return parsed.RetryAlt
	}
	if parsed.ResetsAt != "" {
		return parsed.ResetsAt
	}
	if parsed.ResetsAlt != "" {
		return parsed.ResetsAlt
	}
	if parsed.Error.RetryAfter != "" {
		return parsed.Error.RetryAfter
	}
	return ""
}

// formatRetryAfter formats an ISO timestamp into a human-readable "reset after Xm Ys" string.
// Returns "" when the timestamp is empty, unparseable, or in the past.
func formatRetryAfter(isoTimestamp string) string {
	if isoTimestamp == "" {
		return ""
	}
	parsed, err := time.Parse(time.RFC3339, isoTimestamp)
	if err != nil {
		return ""
	}
	// time.Until is a Duration in nanoseconds. Dividing by 1000 yielded
	// milliseconds, so a 150s cooldown read as "reset after 41399h" and
	// contradicted the Retry-After header sent alongside it.
	remaining := time.Until(parsed)
	if remaining <= 0 {
		return "reset after 0s"
	}
	totalSec := int((remaining + time.Second - 1) / time.Second) // ceil
	h := totalSec / 3600
	m := (totalSec % 3600) / 60
	s := totalSec % 60
	var parts []string
	if h > 0 {
		parts = append(parts, fmt.Sprintf("%dh", h))
	}
	if m > 0 {
		parts = append(parts, fmt.Sprintf("%dm", m))
	}
	if s > 0 || len(parts) == 0 {
		parts = append(parts, fmt.Sprintf("%ds", s))
	}
	return "reset after " + strings.Join(parts, " ")
}

// claudeSessionIDFromBody reads the session id the cloak wrote into
// metadata.user_id, so it can be echoed in x-claude-code-session-id.
func claudeSessionIDFromBody(body []byte) string {
	var req map[string]any
	if err := json.Unmarshal(body, &req); err != nil {
		return ""
	}
	meta, _ := req["metadata"].(map[string]any)
	if meta == nil {
		return ""
	}
	userID, _ := meta["user_id"].(string)
	return extractClaudeSessionIdFromUserId(userID)
}

func isAccountAuthFailure(lower string) bool {
	return strings.Contains(lower, "no credentials") ||
		strings.Contains(lower, "invalid_grant") ||
		strings.Contains(lower, "invalid token") ||
		strings.Contains(lower, "token type is not supported") ||
		strings.Contains(lower, "authentication expired") ||
		strings.Contains(lower, "token expired") ||
		strings.Contains(lower, "account suspended") ||
		strings.Contains(lower, "account disabled") ||
		strings.Contains(lower, "incorrect api key") ||
		strings.Contains(lower, "invalid api key") ||
		strings.Contains(lower, "organization is not supported") ||
		strings.Contains(lower, "insufficient funds for organization")
}

// isModelQuotaText reports a refusal that names one model's quota rather than
// the account's standing. These lock the model, not the connection: a Qoder
// account whose paid models are out of credits still serves its free ones, and
// parking the whole connection answered `dfmodel` with "all in cooldown" after
// a single `dmodel` refusal.
func isModelQuotaText(errorText string) bool {
	upper := strings.ToUpper(errorText)
	return strings.Contains(upper, "QUOTA_EXHAUSTED") ||
		strings.Contains(upper, "INDIVIDUAL QUOTA REACHED") ||
		strings.Contains(upper, "MODEL_CAPACITY_EXHAUSTED") ||
		// Qoder's billing envelope: code 110/112 or a pricingUrl field
		// (qoderIsBillingBlock). The refusal is per model — the account's
		// free models keep working while a paid one is out of credits.
		strings.Contains(upper, "PRICINGURL") ||
		strings.Contains(upper, "PRICING_URL") ||
		// Qoder's queue window (qoderQueuedTimeout): the model is briefly out
		// of capacity, which throttles that model alone. Locking the account
		// here parked every other model on it behind one busy queue.
		strings.Contains(upper, "STILL QUEUED")
}

func mentionsGate(lower string) bool {
	return strings.Contains(lower, "not supported") ||
		strings.Contains(lower, "is disabled") ||
		strings.Contains(lower, "do not have access to") ||
		strings.Contains(lower, "model access is disabled") ||
		strings.Contains(lower, "endpoint is unavailable")
}

// isOpencodeFreeTierRefusal reports whether an upstream failure is the OpenCode
// free-tier gate refusing to serve this traffic, rather than a problem with the
// account, key or request.
//
// The gate answers in two shapes, and both mean the same thing — it is not
// serving this egress at that moment:
//
//   - 403 with a body whose type is FreeTierError, when the request does not
//     look like the official client.
//   - 429 with a body whose type is FreeUsageLimitError ("Free usage limit
//     reached. Subscribe to OpenCode Go to keep going"), when the free budget
//     accounted to this egress is spent.
//
// Neither says anything about the caller's credentials, and both are read as a
// verdict on the request by every client — so neither may be forwarded verbatim;
// see opencodeClosureError. The 429 in particular must not cool the account
// down: the account is healthy, the egress is not.
//
// The provider check keeps every other provider's 403/429 handling untouched,
// and the body check keeps a genuine OpenCode auth or billing error on the
// normal path.
func isOpencodeFreeTierRefusal(provider string, ue *upstreamError) bool {
	switch provider {
	case "opencode", "opencode-zen", "opencode-go":
	default:
		return false
	}
	if ue == nil {
		return false
	}
	// Match the error type, not the prose: the gate's message text has already
	// been reworded once.
	switch ue.StatusCode {
	case http.StatusForbidden:
		return bytes.Contains(ue.Body, []byte("FreeTierError"))
	case http.StatusTooManyRequests:
		return bytes.Contains(ue.Body, []byte("FreeUsageLimitError"))
	}
	return false
}

// isModelScopedError determines whether the error can affect other models
// on this connection. Keep account and egress refusals out of model locks.
func isModelScopedError(statusCode int, errorText, model string, bodies ...[]byte) bool {
	if model == "" {
		return false
	}
	var body []byte
	if len(bodies) > 0 {
		body = bodies[0]
	}
	if statusCode == http.StatusForbidden && bytes.Contains(body, []byte("FreeTierError")) {
		return false
	}
	lower := strings.ToLower(errorText)
	if lower == "" {
		lower = strings.ToLower(string(body))
	}
	if isAccountAuthFailure(lower) || accountLimit.MatchString(lower) {
		return false
	}
	if scope := upstreamErrorScope(body, model, statusCode); scope != "" {
		return scope == providers.ScopeModel
	}
	return modelErrorText(statusCode, lower, model)
}

func sanitizeOutboundToolSchemas(body []byte, provider string) []byte {
	var bodyMap map[string]any
	if err := json.Unmarshal(body, &bodyMap); err != nil {
		return body
	}
	tools, ok := bodyMap["tools"].([]any)
	if !ok || len(tools) == 0 {
		return body
	}
	normalized, removed := translator.NormalizeToolSchemasForProvider(provider, tools)
	if removed == 0 {
		return body
	}
	bodyMap["tools"] = normalized
	log.Debug("tool_schema", "stripped invalid patterns", "provider", provider, "removed", removed)
	if newBody, err := json.Marshal(bodyMap); err == nil {
		return newBody
	}
	return body
}
