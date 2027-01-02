// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yanstd888/9routerx/internal/constants"
	"github.com/yanstd888/9routerx/internal/db"
	json "github.com/yanstd888/9routerx/internal/fastjson"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/log"
	"github.com/yanstd888/9routerx/internal/models"
	"github.com/yanstd888/9routerx/internal/providers"
	"github.com/yanstd888/9routerx/internal/providers/freemilk"
	internalproxy "github.com/yanstd888/9routerx/internal/proxy"
	"github.com/yanstd888/9routerx/internal/proxy/oauth"
	"github.com/yanstd888/9routerx/internal/translator"
	"github.com/yanstd888/9routerx/internal/updater"
)

// CredentialFallbacks maps search/tool providers to the primary chat provider whose API key can be reused.
var CredentialFallbacks = map[string]string{
	"ollama-search": "ollama",
	"zai-search":    "glm",
	"cline":         "clinepass",
	"clinepass":     "cline",
}

// errNoUsablePool is the routing verdict for "rotation is configured but every
// active pool is excluded". It is not a client error: the attempt drops its
// pool binding and goes direct, which is what lets the failover loop keep
// going instead of turning the exhausted rotation into a hard failure.
var errNoUsablePool = errors.New("no usable proxy pool")

// excludedFrom reads the exclusion set callers pass as an optional variadic.
func excludedFrom(excludePools []map[string]bool) map[string]bool {
	if len(excludePools) == 0 {
		return nil
	}
	return excludePools[0]
}

// ResolveProviderProxyPoolID returns the provider-level pool one attempt should
// use. excludePools carries the pools already refused during this turn, so a
// rotated attempt never lands back on an egress that just failed.
func (h *ChatHandler) ResolveProviderProxyPoolID(provider string, excludePools ...map[string]bool) string {
	id, _ := h.resolveProviderProxyPoolID(provider, excludedFrom(excludePools))
	return id
}

// providerPoolRotation returns the pool-rotation strategy configured for the
// provider and the single pool it also pins (if any). Pool rotation is a
// NoAuth-provider feature; the exception is an active exclusion set (after a
// free-tier refusal the retry rotates egresses for any provider). rotate is ""
// when no rotation applies.
func (h *ChatHandler) providerPoolRotation(provider string, excluded map[string]bool) (rotate, singleID string) {
	if h.Repo == nil {
		return "", ""
	}
	settings, err := h.Repo.GetSettings()
	if err != nil || settings == nil || settings.ProviderStrategies == nil {
		return "", ""
	}
	for _, p := range providerStrategyKeys(provider) {
		if strat, ok := settings.ProviderStrategies[p]; ok {
			if singleID == "" && strat.ProxyPoolID != "" && strat.ProxyPoolID != "__none__" {
				singleID = strat.ProxyPoolID
			}
			if rotate == "" && db.IsProxyPoolRotation(strat.ProxyRotateStrategy) {
				rotate = strat.ProxyRotateStrategy
			}
		}
	}
	if rotate != "" && len(excluded) == 0 && !providers.IsNoAuthProvider(provider) {
		rotate = ""
	}
	return rotate, singleID
}

// resolveProviderProxyPoolID is ResolveProviderProxyPoolID with the sentinel:
// errNoUsablePool means the pool binding was dropped on purpose (direct
// attempt), not that the provider is unusable.
func (h *ChatHandler) resolveProviderProxyPoolID(provider string, excluded map[string]bool) (string, error) {
	rotate, singleID := h.providerPoolRotation(provider, excluded)
	if rotate != "" {
		id, rotErr := h.rotatedActiveProxyPoolWithin(provider, rotate, excluded)
		if rotErr != nil {
			return "", rotErr
		}
		if id != "" {
			return id, nil
		}
	}
	if excluded[singleID] {
		return "", errNoUsablePool
	}
	return singleID, nil
}

// poolRotationCursors holds one round-robin cursor per provider. A single
// shared counter let one provider's traffic advance another's, so a provider
// with a different number of active pools skipped positions.
var poolRotationCursors sync.Map // map[string]*atomic.Uint64

// rotatedActiveProxyPool picks the next pool for a provider under a rotation
// strategy. The cursor is that provider's own round-robin position, so two
// providers rotating at once advance independently.
//
// A pool with no URL is excluded upstream: it cannot serve a request, and
// selecting it would hand a share of the traffic to a pool the resolver then
// refuses.
func (h *ChatHandler) rotatedActiveProxyPool(provider, strategy string, excludePools ...map[string]bool) string {
	id, _ := h.rotatedActiveProxyPoolWithin(provider, strategy, excludedFrom(excludePools))
	return id
}

// rotatedActiveProxyPoolWithin is rotatedActiveProxyPool with the exclusion set
// applied before the cursor moves: an excluded pool is never a candidate, so
// the rotation walks only egresses this turn has not tried yet.
func (h *ChatHandler) rotatedActiveProxyPoolWithin(provider, strategy string, excluded map[string]bool) (string, error) {
	if h.Repo == nil {
		return "", nil
	}
	ids := h.Repo.ActivePoolIDs()
	if len(ids) == 0 {
		return "", nil
	}
	if len(excluded) > 0 {
		usable := make([]string, 0, len(ids))
		for _, id := range ids {
			if !excluded[id] {
				usable = append(usable, id)
			}
		}
		if len(usable) == 0 {
			return "", errNoUsablePool
		}
		ids = usable
	}
	// Prefer pools with no member that failed a live request in the cooldown
	// window: rotation moves off a dead proxy on the next request instead of
	// waiting for the health sweep. The check is in-memory (poolURLFailures),
	// no per-pool database read on the forwarding path.
	if len(ids) > 1 {
		fresh := make([]string, 0, len(ids))
		for _, id := range ids {
			if !poolHasRecentFailure(id) {
				fresh = append(fresh, id)
			}
		}
		if len(fresh) > 0 {
			ids = fresh
		}
	}
	if strings.ToLower(strings.TrimSpace(strategy)) == "random" {
		return ids[rand.IntN(len(ids))], nil
	}
	// Keyed on the resolved alias so `oc` and `opencode` share one cursor: they
	// are the same provider and must advance together.
	cursor, _ := poolRotationCursors.LoadOrStore(providers.ResolveAlias(provider), new(atomic.Uint64))
	idx := cursor.(*atomic.Uint64).Add(1) - 1
	return ids[idx%uint64(len(ids))], nil
}

// providerStrategyKeys lists the settings keys a provider's pool may be stored
// under, most specific first: the id as given, its dashboard alias, and the
// keys of the provider that shares its upstream account pool.
func providerStrategyKeys(provider string) []string {
	keys := []string{provider}
	seen := map[string]bool{provider: true}
	add := func(key string) {
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		keys = append(keys, key)
	}
	add(providers.GetProviderAlias(provider))
	if canon := providers.ResolveAlias(provider); canon != "" {
		add(canon)
		add(providers.GetProviderAlias(canon))
	}
	// cline and clinepass are one upstream account pool, and the dashboard
	// publishes cline as "cl" while clinepass keeps its own id, so both keys
	// must be reachable from either side.
	if counterpart := proxyPoolCounterpart(provider); counterpart != "" {
		add(counterpart)
		add(providers.GetProviderAlias(counterpart))
	}
	return keys
}

// connRotationStrategy resolves which connection-rotation strategy applies to a
// provider, for the code paths that rotate accounts.
//
// A NoAuth provider is the case that needs care: its card writes pool rotation
// to `rotateStrategy` and account rotation to `fallbackStrategy`, and both land
// in the same stored entry. Reading RotateStrategy there would let the operator
// rotate pools and silently start rotating connections too, so for those
// providers only `fallbackStrategy` is trusted. Keyed providers can also use
// the legacy `rotateStrategy` when the connection toggle has no saved value.
func connRotationStrategy(settings *db.SettingsData, provider string) db.ProviderStrategy {
	strat := db.ProviderStrategy{}
	if settings != nil && settings.ProviderStrategies != nil {
		// Same key resolution as the proxy-pool lookup: a strategy saved from
		// an alias-spelled dashboard URL must be found here too.
		for _, key := range providerStrategyKeys(provider) {
			if s, ok := settings.ProviderStrategies[key]; ok {
				strat = s
				break
			}
		}
	}
	if strat.ConnRotateStrategy != "" || providers.IsNoAuthProvider(provider) {
		strat.RotateStrategy = strat.ConnRotateStrategy
	}
	// Inherit each field independently. Only an empty strategy inherits,
	// so a saved fill-first keeps priority order at either level.
	if strat.RotateStrategy == "" && settings != nil {
		strat.RotateStrategy = settings.FallbackStrategy
		if strat.RotateStrategy == "sticky-round-robin" {
			strat.RotateStrategy = "sticky"
		}
	}
	if strat.RotateStrategy == "" {
		strat.RotateStrategy = "round-robin"
	}
	if strat.StickyLimit <= 0 && settings != nil {
		strat.StickyLimit = settings.StickyRoundRobinLimit
	}
	if strat.StickyLimit <= 0 {
		strat.StickyLimit = defaultStickyRoundRobinLimit
	}
	return strat
}

// defaultStickyRoundRobinLimit is the sticky limit applied when the operator
// never set one. Five keeps an account for five turns (prompt-cache friendly)
// before rotation moves on.
const defaultStickyRoundRobinLimit = 5

// proxyPoolCounterpart returns the provider that shares a pool with this one
// upstream (cline and clinepass are the same upstream account pool), so an
// assignment made on one applies to the other.
func proxyPoolCounterpart(provider string) string {
	switch provider {
	case "cline":
		return "clinepass"
	case "clinepass":
		return "cline"
	}
	return ""
}

// GetBestConnection retrieves the highest-priority active connection for a provider.
// When connectionID is non-empty, it fetches that specific connection directly.
func (h *ChatHandler) GetBestConnection(provider string, connectionID string, excludeIDs []string, model string, excludePools ...map[string]bool) (*models.ProviderConnection, *ConnectionData, error) {
	return h.getBestConnection(provider, connectionID, excludeIDs, model, excludePools...)
}

// GetBestConnectionWithContext is the context-aware variant of GetBestConnection.
func (h *ChatHandler) GetBestConnectionWithContext(ctx context.Context, provider string, connectionID string, excludeIDs []string, model string, excludePools ...map[string]bool) (*models.ProviderConnection, *ConnectionData, error) {
	return h.getBestConnectionWithContext(ctx, provider, connectionID, excludeIDs, model, excludePools...)
}

func (h *ChatHandler) getBestConnection(provider string, connectionID string, excludeIDs []string, model string, excludePools ...map[string]bool) (*models.ProviderConnection, *ConnectionData, error) {
	return h.getBestConnectionWithContext(context.Background(), provider, connectionID, excludeIDs, model, excludePools...)
}

func (h *ChatHandler) getBestConnectionWithContext(ctx context.Context, provider string, connectionID string, excludeIDs []string, model string, excludePools ...map[string]bool) (*models.ProviderConnection, *ConnectionData, error) {
	if model != "" && !h.Repo.IsProviderAvailable(provider, model) {
		log.Warn("health", "unhealthy provider", "provider", provider, "model", model)
	}

	var conn *models.ProviderConnection
	var err error
	isProbe := handlerutil.IsProbeContext(ctx)
	// After an attempt, a media retry can exhaust its remaining candidates.
	// Preserve the result returned by the account it already tried.
	selectionError := func(err error) error {
		if isProbe && len(excludeIDs) == 0 {
			handlerutil.ProbeConnectionRecorderFrom(ctx).MarkNotAttempted(err.Error())
		}
		return err
	}

	if connectionID != "" {
		conn, err = h.Repo.GetProviderConnectionByIDContext(ctx, connectionID)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return nil, nil, &upstreamError{StatusCode: StatusClientClosedRequest, Body: []byte(clientClosedBody)}
			}
			return nil, nil, fmt.Errorf("failed to fetch connection %s: %w", connectionID, err)
		}
		if conn == nil {
			return nil, nil, selectionError(fmt.Errorf("connection %s not found", connectionID))
		}
		// A pinned connection must still belong to the requested provider:
		// callers forward x-connection-id straight from the client, so without
		// this check a connection for provider A could serve provider B and
		// send A's credentials to B's upstream (upstream getProviderCredentials
		// always scopes the lookup to the provider).
		if conn.Provider != provider {
			return nil, nil, fmt.Errorf("connection %s belongs to provider %s, not %s", connectionID, conn.Provider, provider)
		}
		// Upstream resolves the pin inside availableConnections
		// (src/sse/services/auth.js:143-148), so a disabled or model-locked
		// row never matches and the request falls through to the configured
		// strategy. Honouring the pin unconditionally made the dashboard's
		// enable/disable toggle a no-op for every pinned request.
		ineligible, reason := h.pinnedConnectionIneligible(conn, excludeIDs, model, isProbe)
		if ineligible && isProbe {
			// A scheduled ping targets one account. A dashboard sweep already
			// walks the candidates, so redirecting a pin here can spend the
			// same account twice after a retryable failure.
			return nil, nil, selectionError(fmt.Errorf("connection %s unavailable (%s), probe cannot use this account", connectionID, reason))
		}
		if ineligible {
			log.Warn("connections", "pinned connection ineligible, falling back to strategy",
				"provider", provider, "conn", conn.ID, "reason", reason)
			conn = nil
		}
	}

	if conn == nil {
		connections, queryErr := h.Repo.GetProviderConnectionsContext(ctx, provider, true)
		if queryErr != nil {
			return nil, nil, fmt.Errorf("failed to query connections for %s: %w", provider, queryErr)
		}
		if len(connections) == 0 {
			if fallbackProvider, ok := CredentialFallbacks[provider]; ok {
				fallbackConns, fallbackErr := h.Repo.GetProviderConnectionsContext(ctx, fallbackProvider, true)
				if fallbackErr != nil {
					if ctxErr := ctx.Err(); ctxErr != nil {
						return nil, nil, fmt.Errorf("failed to query fallback connections for %s: %w", fallbackProvider, ctxErr)
					}
				} else if len(fallbackConns) > 0 {
					connections = fallbackConns
				}
			}
		}
		if len(connections) == 0 {
			if cfg, ok := providers.KnownProviders[provider]; ok && (cfg.NoAuth || cfg.AuthOptional) {
				// Inject virtual connection for no-auth provider with optional proxy pool strategy from settings
				connData := &ConnectionData{
					AccessToken: "public",
				}
				connData.ProxyPoolID = h.ResolveProviderProxyPoolID(provider, excludePools...)
				publicName := "Public"
				conn := &models.ProviderConnection{
					ID:       "noauth",
					Provider: provider,
					Name:     &publicName,
					IsActive: 1,
				}
				handlerutil.ProbeConnectionRecorderFrom(ctx).Set(conn.ID)
				return conn, connData, nil
			}
			return nil, nil, selectionError(fmt.Errorf("no active connections for provider: %s", provider))
		}

		settings, settingsErr := h.Repo.GetSettingsContext(ctx)
		if settingsErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, nil, fmt.Errorf("failed to load settings for %s: %w", provider, ctxErr)
			}
		}
		connections = filterConnectionsForModel(provider, connections, model, settings)

		if len(connections) == 0 {
			return nil, nil, selectionError(fmt.Errorf("no connection assigned to model %s for provider %s under strict assignment", model, provider))
		}

		// A codex account only serves the models it was granted. The pin is
		// read before the rotation so a full strategy sweep cannot land on an
		// account that cannot serve the request (upstream filters
		// availableConnections before the pin and before the strategy —
		// src/sse/services/auth.js:86-89, :100-148).
		connections = filterConnectionsByEnabledModels(provider, connections, model)
		if len(connections) == 0 {
			return nil, nil, selectionError(fmt.Errorf("no connection for provider %s has model %s enabled", provider, model))
		}

		// Node state before rotation: a node whose contract has ended, or whose
		// lifetime token quota is spent, must not receive the request at all — and
		// the verdict comes from the same helper the dispatch path asks, so a node
		// skipped here cannot be admitted there (docs/provider-limits-plan.md D7).
		// Only custom providers carry those two fields, so a registry provider
		// passes through untouched.
		nodeState := providerLimitStateFrom(ctx)
		if refusal, blocked := h.providerNodeBlocked(ctx, nodeState, provider, h.providerLimitsFor(ctx, nodeState, provider)); blocked {
			log.Warn("connections", "provider node unusable",
				"provider", provider, "model", model, "axis", refusal.Axis)
			if isProbe && len(excludeIDs) == 0 {
				handlerutil.ProbeConnectionRecorderFrom(ctx).MarkNotAttempted(providerRefusalMessage(provider, refusal))
			}
			return nil, nil, h.providerLimitError(ctx, provider, refusal)
		}

		excludeSet := make(map[string]bool, len(excludeIDs))
		for _, id := range excludeIDs {
			excludeSet[id] = true
		}

		sessionID := handlerutil.GetSessionID(ctx)
		conn = nil
		var cooldownUntil time.Time
		var inCooldown []*models.ProviderConnection
		now := time.Now()

		var strat db.ProviderStrategy
		hasStrat := false
		affinityEligible := false
		if settingsErr == nil && settings != nil {
			strat = connRotationStrategy(settings, provider)
			hasStrat = strat.RotateStrategy != "" && strat.RotateStrategy != "none"
			affinityEligible = isAffinityEligibleStrategy(strat.RotateStrategy)
		}

		// Check session affinity if rotation is configured and a session is identified
		if !isProbe && sessionID != "" && affinityEligible {
			if boundID, ok := h.getSessionAffinity().Get(provider, model, sessionID); ok && boundID != "" {
				var boundConn *models.ProviderConnection
				for _, c := range connections {
					if c.ID == boundID {
						boundConn = c
						break
					}
				}
				if boundConn != nil && !excludeSet[boundConn.ID] && codexAccountServesModel(boundConn, model) {
					if !h.connectionModelBlocked(boundConn, provider, model) {
						if until, ok := db.ConnectionBlockedUntil(boundConn.Data); !ok || !until.After(now) {
							conn = boundConn
						}
					}
				}
				// If bound connection is no longer eligible (in cooldown, blocked, or not in candidate list),
				// evict the dead binding so rotation can advance to an eligible account.
				if conn == nil {
					h.getSessionAffinity().Evict(provider, model, sessionID)
				}
			}
		}

		if conn == nil {
			// A retry's previous attempts cannot spend this turn either.
			if len(excludeSet) > 0 {
				connections = slices.DeleteFunc(connections, func(c *models.ProviderConnection) bool {
					return excludeSet[c.ID]
				})
			}
			// Account-scoped cooldowns are filtered BEFORE rotation, not after
			// it: the selector stamps its winner, and stamping an account the
			// loop below would then skip burns a rotation slot and pollutes
			// that account's counter. Probes skip the filter on purpose (they
			// exist to test parked accounts).
			if !isProbe {
				connections, inCooldown, cooldownUntil = h.availableConnections(connections, provider, model, now)
			}

			// Rotate only connections eligible for the requested model.
			// New session distribution uses round-robin with effective stickyLimit = 1 across
			// candidate accounts so distinct sessions alternate evenly.
			if hasStrat && (!isProbe || len(connections) > 1) {
				effectiveStrat := strat
				if sessionID != "" && affinityEligible {
					effectiveStrat.StickyLimit = 1
				}
				connections = h.applyConnectionStrategy(connections, effectiveStrat)
			}

			// B8 weighted credential scheduling (default OFF): when the operator
			// opted in, draw connections proportionally to their per-connection
			// weight (data.scheduleWeight) instead of the rotation order. Off =
			// the historical order byte-identical; weight 0 excludes a connection;
			// absent weight = egalitarian.
			if settings != nil && settings.WeightedCredentialScheduling {
				weighted := make([]weightedConn, 0, len(connections))
				for _, c := range connections {
					weighted = append(weighted, weightedConn{id: c.ID, weight: weightForConnection(c.Data)})
				}
				if picked := weightedSchedule(weighted, true); len(picked) > 0 {
					byID := make(map[string]*models.ProviderConnection, len(connections))
					for _, c := range connections {
						byID[c.ID] = c
					}
					reordered := make([]*models.ProviderConnection, 0, len(picked))
					for _, wc := range picked {
						if c, ok := byID[wc.id]; ok {
							reordered = append(reordered, c)
						}
					}
					if len(reordered) > 0 {
						connections = reordered
					}
				}
			}

			for _, c := range connections {
				// The strategy sweep reorders the whole candidate list, so the
				// account filter runs again on the row actually reached.
				if !codexAccountServesModel(c, model) {
					continue
				}
				// Per-model lock and quota cache first: an account parked for
				// this model carries no cooldown to shorten, so it must not enter
				// the forced pool either (h.connectionModelBlocked).
				if !isProbe {
					if h.connectionModelBlocked(c, provider, model) {
						continue
					}
				}
				conn = c
				break
			}
		}

		if conn == nil && forceFallbackEnabled(settings) {
			// The operator asked for traffic to keep flowing while every
			// account is cooling down, so take the account that frees up
			// first instead of failing the client turn outright
			// (upstream decolua/9router PR #130).
			forced, until, ok := h.forceMinCooldownConnection(provider, inCooldown, excludeSet, model, settings)
			if ok {
				conn = forced
				log.Warn("connections", "all accounts in cooldown, forcing the soonest to reset",
					"provider", provider, "conn", forced.ID, "reset", until.UTC().Format(time.RFC3339))
			}
		}

		// Optimistically bind session to the selected connection
		if conn != nil && !isProbe && sessionID != "" && affinityEligible {
			h.getSessionAffinity().Bind(provider, model, sessionID, conn.ID)
		}
		if conn == nil {
			// Every candidate was in cooldown, so say when the first one comes
			// back instead of a bare "all excluded" the caller cannot act on.
			if !cooldownUntil.IsZero() {
				return nil, nil, fmt.Errorf(
					"no available connections for provider: %s (all in cooldown, earliest reset %s)",
					provider, cooldownUntil.UTC().Format(time.RFC3339))
			}
			return nil, nil, selectionError(fmt.Errorf("no available connections for provider: %s (all excluded)", provider))
		}
	}

	var connData ConnectionData
	if conn.Data != "" {
		if err := json.Unmarshal([]byte(conn.Data), &connData); err != nil {
			return nil, nil, fmt.Errorf("failed to parse connection data: %w", err)
		}
	}
	// The dashboard's proxy assignment endpoint (upstream parity) stores the
	// binding in providerSpecificData.proxyPoolId, while the top-level field is
	// what this resolver reads. Accept both so a pool bound from either writer
	// takes effect.
	if connData.ProxyPoolID == "" {
		if poolID, ok := connData.ProviderSpecificData["proxyPoolId"].(string); ok && poolID != "" && poolID != "__none__" {
			connData.ProxyPoolID = poolID
		}
	}
	// The ordered multi-pool binding lives beside the single id in
	// providerSpecificData. It wins over the single id at dispatch time, so a
	// dashboard that writes both never dilutes the richer binding.
	if ids := proxyPoolIDsFromPSD(connData.ProviderSpecificData); len(ids) > 0 {
		connData.ProxyPoolIDs = ids
	}

	// providerSpecificData.baseUrl is where the dashboard stores a per-connection
	// endpoint override (the Ollama Local host field, an Azure endpoint, the
	// compatible-node URL). ConnectionData.BaseURL only carries the top-level
	// baseUrl key, so an override written by the newer writer was parsed and then
	// discarded — the request silently fell back to the registry default. Upstream
	// reads the same nested field (open-sse/config/providers.js
	// resolveOllamaLocalHost), so hydrate it here rather than in each caller.
	if connData.BaseURL == "" {
		if override, ok := connData.ProviderSpecificData["baseUrl"].(string); ok {
			if trimmed := strings.TrimSpace(override); trimmed != "" {
				connData.BaseURL = trimmed
			}
		}
	}
	// No per-connection binding: fall back to the pool assigned to the
	// provider itself. It used to be read only for the synthesized no-auth
	// connection, so a stored connection carrying its own key went out
	// directly — the assignment the dashboard shows was never dialled.
	h.applyProviderProxyPool(&connData, provider, excludePools...)

	handlerutil.ProbeConnectionRecorderFrom(ctx).Set(conn.ID)
	return conn, &connData, nil
}

// availableConnections filters a request-local list in place before either
// picker stamps its winner. Only account cooldowns qualify for forced fallback.
func (h *ChatHandler) availableConnections(conns []*models.ProviderConnection, provider, model string, now time.Time) (eligible, cooling []*models.ProviderConnection, earliest time.Time) {
	eligible = conns[:0]
	for _, c := range conns {
		if reason, until, blocked := connectionModelBlockedReason(c, provider, model); blocked {
			// A locked member must never vanish silently: the combo then
			// falls to its tail and the operator cannot tell a roster/
			// quota lock from a dead lane. Log the skip with recovery.
			log.Warn("connections", "member skipped: model lock/quota cache",
				"provider", provider, "model", model, "conn", c.ID,
				"reason", reason, "until", until.UTC().Format(time.RFC3339))
			continue
		}
		if until, ok := db.ConnectionBlockedUntil(c.Data); ok && until.After(now) {
			cooling = append(cooling, c)
			if earliest.IsZero() || until.Before(earliest) {
				earliest = until
			}
			continue
		}
		eligible = append(eligible, c)
	}
	return eligible, cooling, earliest
}

// connectionModelBlocked reports whether a connection is parked for this
// specific model — an active per-model lock or a provider quota cache. An
// empty model means nothing model-scoped applies (upstream parity: the lock
// filter only runs for a model-bearing request).
func (h *ChatHandler) connectionModelBlocked(c *models.ProviderConnection, provider, model string) bool {
	_, _, blocked := connectionModelBlockedReason(c, provider, model)
	return blocked
}

// connectionModelBlockedReason is connectionModelBlocked with the evidence:
// which lock parked the member and when it lifts. Selection logs this so a
// roster/quota lock is an explicit signal, not a silent fallback to the tail.
func connectionModelBlockedReason(c *models.ProviderConnection, provider, model string) (string, time.Time, bool) {
	if model == "" || c == nil {
		return "", time.Time{}, false
	}
	lockKey := canonicalLockModel(provider, model)
	if until, locked := db.ConnectionModelLockedUntil(c.Data, lockKey); locked {
		return "model lock " + lockKey, until, true
	}
	if lockKey != model {
		if until, locked := db.ConnectionModelLockedUntil(c.Data, model); locked {
			return "model lock " + model, until, true
		}
	}
	switch provider {
	case "antigravity":
		return AntigravityModelBlockedUntil(c.ID, model)
	case "codex":
		if until, exhausted := CodexConnectionExhaustedUntil(c.ID); exhausted {
			return "codex quota cache exhausted", until, true
		}
	}
	return "", time.Time{}, false
}

// applyProviderProxyPool binds a provider-level pool to the connection.
//
// Provider-level pool rotation outranks a per-connection binding: when the
// operator selects round-robin/random for the provider, every attempt must
// rotate across the active pools — a leftover one-to-one pool (or the
// multi-pool list) on the connection would silently lock the provider to one
// proxy. Without rotation, an explicit per-connection binding wins unless that
// pool is in the turn's exclusion set: the bound egress just refused, so
// retrying it would loop. With every pool excluded the binding is dropped and
// the attempt goes direct (errNoUsablePool), which keeps the failover loop
// moving.
func (h *ChatHandler) applyProviderProxyPool(connData *ConnectionData, provider string, excludePools ...map[string]bool) {
	if connData == nil {
		return
	}
	excluded := excludedFrom(excludePools)
	if rotate, _ := h.providerPoolRotation(provider, excluded); rotate != "" {
		if id, rotErr := h.rotatedActiveProxyPoolWithin(provider, rotate, excluded); rotErr == nil && id != "" {
			connData.ProxyPoolID = id
			connData.ProxyPoolIDs = nil
			connData.ResolvedProxyPool = ""
			return
		}
	}
	if connData.ProxyPoolID != "" {
		if !excluded[connData.ProxyPoolID] {
			return
		}
		connData.ProxyPoolID = ""
	}
	if poolID := h.ResolveProviderProxyPoolID(provider, excludePools...); poolID != "" {
		connData.ProxyPoolID = poolID
	}
}

// pinnedConnectionIneligible reports whether a client-pinned connection must
// not serve the request, mirroring the availability filter upstream applies
// before it looks for a preferred connection (src/sse/services/auth.js:100-148):
// disabled rows, explicitly excluded rows, active model locks, and connections
// the provider's strict model assignment does not bind to this model.
func (h *ChatHandler) pinnedConnectionIneligible(conn *models.ProviderConnection, excludeIDs []string, model string, isProbe bool) (bool, string) {
	if conn == nil {
		return true, "nil connection"
	}
	if conn.IsActive != 1 {
		return true, "disabled"
	}
	if slices.Contains(excludeIDs, conn.ID) {
		return true, "excluded"
	}
	// Bypass only temporary locks. Clearing the first ineligibility reason
	// after the fact also bypassed the model restrictions below it.
	if !isProbe {
		if until, ok := db.ConnectionBlockedUntil(conn.Data); ok && until.After(time.Now()) {
			return true, "account cooldown until " + until.UTC().Format(time.RFC3339)
		}
	}
	if model == "" {
		return false, ""
	}
	if !isProbe {
		lockKey := canonicalLockModel(conn.Provider, model)
		if locked, _ := h.Repo.IsConnectionModelLocked(conn.ID, lockKey); locked {
			return true, "model lock " + lockKey
		}
		if lockKey != model {
			if locked, _ := h.Repo.IsConnectionModelLocked(conn.ID, model); locked {
				return true, "model lock " + model
			}
		}
		if quotaCacheBlocked(conn.Provider, conn.ID, model) {
			return true, "quota cache"
		}
	}

	if !codexAccountServesModel(conn, model) {
		return true, "model not enabled on account"
	}

	settings, err := h.Repo.GetSettings()
	if err != nil || settings == nil {
		return false, ""
	}
	filtered := filterConnectionsForModel(conn.Provider, []*models.ProviderConnection{conn}, model, settings)
	if len(filtered) == 0 {
		return true, "strict model assignment"
	}
	return false, ""
}

// codexAccountServesModel reports whether a codex connection can serve model.
//
// Upstream skips a codex account whose providerSpecificData.enabledModels is a
// non-empty array that does not contain the requested model
// (src/sse/services/auth.js:86-89). The account is subscribed to a subset of
// the catalog, and the ones it is not are rejected by OpenAI with a 400 — so
// this is the one provider the pin gates, never a model-name guess about any
// other provider (AGENTS.md §3.B).
//
// enabledModels is read from providerSpecificData first and from the
// top-level field second, exactly like the /v1/models build
// (models_list.go buildModelsList), because both writers are in the wild.
// An empty or absent list leaves the account unrestricted, and an absent model
// (model == "") skips the check as upstream does.
func codexAccountServesModel(conn *models.ProviderConnection, model string) bool {
	if conn == nil || conn.Provider != "codex" || model == "" {
		return true
	}
	enabled := parseConnectionModelData(conn).EnabledModels()
	if len(enabled) == 0 {
		return true
	}
	return slices.Contains(enabled, model)
}

// filterConnectionsByEnabledModels drops the codex accounts that cannot serve
// the requested model, keeping every other provider's rows untouched.
func filterConnectionsByEnabledModels(provider string, conns []*models.ProviderConnection, model string) []*models.ProviderConnection {
	if provider != "codex" || model == "" {
		return conns
	}
	kept := make([]*models.ProviderConnection, 0, len(conns))
	for _, c := range conns {
		if codexAccountServesModel(c, model) {
			kept = append(kept, c)
		}
	}
	return kept
}

// quotaCacheBlocked reports whether a provider's in-memory quota cache says
// this connection must not serve the request. Each provider keeps its own
// cache, so this dispatches per provider and never crosses them (AGENTS.md
// §3.A strict provider isolation).
//
// Antigravity quota is per model, so it needs the model. Codex quota is
// account-level — one 5h and one 7d window covers every model the account can
// serve — so an exhausted window blocks the whole connection, not one model
// on it.
func quotaCacheBlocked(provider, connectionID, model string) bool {
	switch provider {
	case "antigravity":
		return IsAntigravityModelBlocked(connectionID, model)
	case "codex":
		return IsCodexConnectionExhausted(connectionID)
	}
	return false
}

func (h *ChatHandler) getSessionAffinity() *SessionAffinityStore {
	if h == nil {
		return nil
	}
	h.sessionAffinityMu.Lock()
	defer h.sessionAffinityMu.Unlock()
	if h.SessionAffinity == nil {
		h.SessionAffinity = NewSessionAffinityStore(10000, 2*time.Hour)
	}
	return h.SessionAffinity
}

// GetProviderConfig returns the upstream configuration for a provider.
func (h *ChatHandler) GetProviderConfig(provider string, connData *ConnectionData) (*providers.ProviderConfig, error) {
	return h.getProviderConfig(provider, connData)
}

func (h *ChatHandler) getProviderConfig(provider string, connData *ConnectionData) (*providers.ProviderConfig, error) {
	if providers.ResolveAlias(provider) == "freemilk" && !freemilk.Enabled() {
		return nil, internalproxy.UpstreamFailure(403, freemilk.ErrDisabled.Error())
	}
	var baseCfg *providers.ProviderConfig

	if connData != nil && connData.BaseURL != "" {
		// The override is completed to a chat-completions route: the dashboard
		// stores a bare host for a self-hosted endpoint (the Ollama Local host
		// field is typed as "http://192.168.1.10:11434"), and a host alone names
		// no route, so the POST used to land on the server root. A URL that
		// already names a route is passed through untouched.
		//
		// A custom node's baseUrl is a PREFIX rather than an endpoint the
		// operator named, so it is completed by a different rule (#768).
		baseURL := compatibleNodeLaneURL(provider, connectionAPIType(connData), connData.BaseURL)
		if provider == "devin-desktop" || provider == "opencode-server" {
			// Native service roots are not OpenAI API roots: OpenCode CLI
			// Server owns /session, /event and /config/providers under the
			// bare host, so appending /chat/completions would break every lane.
			baseURL = strings.TrimRight(strings.TrimSpace(connData.BaseURL), "/")
		}
		if cfg, ok := providers.KnownProviders[provider]; ok {
			cloned := cfg
			cloned.BaseURL = baseURL
			baseCfg = &cloned
		} else {
			baseCfg = &providers.ProviderConfig{
				BaseURL:    baseURL,
				AuthHeader: constants.HeaderAuthorization,
				AuthScheme: constants.AuthSchemeBearer,
			}
		}
	} else if cfg, ok := providers.KnownProviders[provider]; ok {
		// Clone config so per-request headers don't mutate global registry
		cloned := cfg
		baseCfg = &cloned
	} else {
		node, nodeData, err := h.Repo.GetProviderNodeByID(provider)
		if err != nil {
			return nil, fmt.Errorf("failed to look up provider node %s: %w", provider, err)
		}
		if node != nil && nodeData != nil && nodeData.BaseURL != "" {
			baseCfg = &providers.ProviderConfig{
				BaseURL:    compatibleNodeLaneURL(provider, nodeData.APIType, nodeData.BaseURL),
				AuthHeader: constants.HeaderAuthorization,
				AuthScheme: constants.AuthSchemeBearer,
			}
		}
	}

	// Upstream parity: resolve {accountId} in the transport baseUrl from the
	// connection's providerSpecificData.accountId, with CLOUDFLARE_ACCOUNT_ID
	// as a legacy fallback (open-sse/executors/default.js:181).
	if baseCfg != nil && strings.Contains(baseCfg.BaseURL, "{accountId}") {
		accountID := ""
		if connData != nil {
			if aid, ok := connData.ProviderSpecificData["accountId"].(string); ok && aid != "" {
				accountID = aid
			}
		}
		if accountID == "" {
			accountID = os.Getenv("CLOUDFLARE_ACCOUNT_ID")
		}
		if accountID == "" {
			// Return nil config with a specific error, matching upstream's
			// `${provider} requires accountId in providerSpecificData`.
			// The caller in chat.go reads cfg == nil and produces the user-visible message.
			return nil, fmt.Errorf("cloudflare-ai requires accountId in providerSpecificData (the Account ID field in the dashboard or CLOUDFLARE_ACCOUNT_ID env var)")
		}
		baseCfg.BaseURL = strings.Replace(baseCfg.BaseURL, "{accountId}", accountID, 1)
	}

	if baseCfg == nil {
		return nil, fmt.Errorf("provider %q has no baseUrl in connection data and is not in KnownProviders", provider)
	}

	// Xiaomi Token Plan is one product on three regional origins, and the
	// registry names only the Singapore one. A connection that stored
	// region=cn was probed against the CN host by the dashboard and then
	// chat-routed to Singapore, which rejects a valid key with 401. Resolve
	// the origin from the connection's region unless the operator named a
	// baseUrl of their own, which still wins.
	if provider == "xiaomi-tokenplan" && (connData == nil || connData.BaseURL == "") {
		var psd map[string]any
		if connData != nil {
			psd = connData.ProviderSpecificData
		}
		cloned := *baseCfg
		cloned.BaseURL = providers.XiaomiTokenplanChatURL(providers.XiaomiTokenplanRegionOf(psd))
		baseCfg = &cloned
	}

	// A compatible node's wire format comes from the same table its lane comes
	// from (providers.CompatibleNodeWires), so the two cannot drift apart —
	// that drift was the "no choices in OpenAI response" bug: the lane sent
	// the request to /messages while the format machinery still treated the
	// upstream as Chat Completions.
	if format := compatibleNodeFormat(provider); format != "" && baseCfg.Format == "" {
		cloned := *baseCfg
		cloned.Format = format
		baseCfg = &cloned
	}

	// An edge relay pool (vercel/cloudflare/deno/netlify) is not a CONNECT proxy:
	// it forwards on x-relay-target / x-relay-path. It used to be applied here by
	// rewriting BaseURL to the relay host and stamping those headers into
	// StaticHeaders, which made relay support a per-provider convention — every
	// executor that built its own request had to re-apply it by hand, and the
	// ones that did not (trae, zed, windsurf, the embeddings lane) leaked the
	// operator's real IP or sent a provider path to the relay's root.
	//
	// The relay now travels with the connection's client (proxy.RelayTransport),
	// which moves the dial and names the URL the caller actually built. BaseURL
	// therefore stays the real provider endpoint, and this function only records
	// which relay fronts the connection so an executor can opt out of a transport
	// the relay cannot carry.
	if connData != nil {
		relayURL, noProxy := h.resolveEdgeRelay(connData)
		if relayURL != "" && !internalproxy.ShouldBypassNoProxy(baseCfg.BaseURL, noProxy) {
			cloned := *baseCfg
			cloned.RelayURL = relayURL
			baseCfg = &cloned
		}
	}

	if connData != nil && providers.ResolveAlias(provider) == "commandcode-goat" {
		if modelsURL, ok := connData.ProviderSpecificData["modelsUrl"].(string); ok {
			providers.ConfigureCommandcodeGoatFeed(modelsURL)
		}
	}
	resolvedCfg := h.withClineIdentity(provider, baseCfg)
	if ProviderOverrideKey(provider) == "commandcode" {
		resolvedCfg = providers.WithStaticHeader(resolvedCfg, "x-command-code-version", providers.CommandCodeCLIVersion())
	}
	if ProviderOverrideKey(provider) == "codex" {
		// The registry snapshot is built at init; re-stamp the identity pair
		// from the live layer (env, npm cache, pin) on every request.
		resolvedCfg = providers.WithStaticHeader(resolvedCfg, "User-Agent", providers.CodexCLIUserAgent())
		resolvedCfg = providers.WithStaticHeader(resolvedCfg, "version", providers.CodexCLIVersionHeader())
	}
	return h.applyProviderOverrides(provider, resolvedCfg), nil
}

// relayURLFor makes the relay decision once per request. The provider config
// (egress label, noProxy) and the client (actual dial) both ask here, so they
// cannot name different relays and the pool cursor advances once per request.
func (h *ChatHandler) relayURLFor(connData *ConnectionData, pool *db.ProxyPool) string {
	if connData.ResolvedRelayURL == "" {
		connData.ResolvedRelayURL = pool.NextUsableURL()
	}
	return connData.ResolvedRelayURL
}

// resolveEdgeRelay returns the edge relay an assigned pool puts in front of a
// connection, plus the pool's noProxy list. An inactive or non-relay pool
// answers "", which leaves the request direct.
func (h *ChatHandler) resolveEdgeRelay(connData *ConnectionData) (relayURL, noProxy string) {
	poolEdge := false
	if connData.ProxyPoolID != "" && h.Repo != nil {
		if pool, err := h.Repo.GetProxyPool(connData.ProxyPoolID); err == nil && pool != nil && pool.IsActive {
			if pool.IsEdgeRelay() {
				poolEdge = true
				relayURL = h.relayURLFor(connData, pool)
				noProxy = pool.NoProxy
				logProxyOnce(connData.ProxyPoolID, relayURL, pool.Type)
			}
		}
	}
	if !poolEdge && connData.ProviderSpecificData != nil {
		if u, ok := connData.ProviderSpecificData["vercelRelayUrl"].(string); ok && u != "" {
			relayURL = u
			if np, ok := connData.ProviderSpecificData["connectionNoProxy"].(string); ok {
				noProxy = np
			}
		}
	}
	return relayURL, noProxy
}

// withClineIdentity stamps the 9Router client identity onto cline/clinepass
// configs (upstream buildClineHeaders). The version comes from the linked
// binary; the registry literal cannot carry it (import cycle), so it is
// applied here per request on the already-cloned config.
func (h *ChatHandler) withClineIdentity(provider string, cfg *providers.ProviderConfig) *providers.ProviderConfig {
	if cfg == nil || (provider != "cline" && provider != "clinepass") {
		return cfg
	}
	cloned := *cfg
	cloned.StaticHeaders = providers.ClineIdentityHeaders(updater.CurrentVersion, cfg.StaticHeaders)
	return &cloned
}

// compatibleNodeLaneURL completes a custom provider node's baseUrl into the
// lane its node type and apiType name, and leaves a URL that already names a
// lane untouched.
//
// Upstream treats a node's baseUrl as a PREFIX and appends the lane
// unconditionally (open-sse/executors/base.js buildUrl: `${normalized}${path}`,
// with the path chosen by resolveOpenAICompatibleApiType). A node pointed at
// https://developer.amd.com.cn/radeon/api/v1 therefore reaches
// /radeon/api/v1/chat/completions there, while this port dialled the base URL
// itself and the upstream answered 404 (#768).
//
// chatCompletionsURL cannot serve this case: it leaves a multi-segment path
// alone, which is correct for the Ollama Local host field — an endpoint the
// operator typed — and wrong for a node, whose baseUrl is a prefix by contract.
// The two rules stay separate for that reason. The bare-host and /v1 shapes
// resolve exactly as they did through chatCompletionsURL, so a node that
// already worked keeps the URL it had.
func compatibleNodeLaneURL(provider, apiType, baseURL string) string {
	if !isCompatibleNodeProvider(provider) {
		return chatCompletionsURL(baseURL)
	}
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return baseURL
	}
	// A base URL that already names a lane is used as-is: appending a second
	// one would produce the same 404 this function exists to remove, and a node
	// created before this rule may store the full route.
	for _, lane := range compatibleNodeLanes {
		if strings.HasSuffix(base, lane) {
			return base
		}
	}
	lane := compatibleNodeLane(provider, apiType)
	// A URL naming no path, or only a version prefix, still needs the /v1 that
	// makes the prefix an API root — the same completion chatCompletionsURL
	// applies to the Ollama Local host field.
	if compatibleNodeNeedsVersionPrefix(base) {
		return base + "/v1" + lane
	}
	return base + lane
}

// compatibleNodeNeedsVersionPrefix reports whether a base URL carries no path
// beyond its authority, so the /v1 prefix is still missing.
func compatibleNodeNeedsVersionPrefix(base string) bool {
	_, rest, found := strings.Cut(base, "://")
	if !found {
		return true
	}
	_, path, _ := strings.Cut(rest, "/")
	return strings.Trim(path, "/") == ""
}

// compatibleNodeLanes are the routes a custom node baseUrl may already name.
// A base ending in one of them is an endpoint, not a prefix. The list is the
// parent's chatCompletionsURL route table rather than only the three lanes this
// function appends: a node that already stored /v1/chat, /v1/completions or an
// Ollama-shaped /api/chat was dialled as configured before this rule existed,
// and appending a lane behind one of those would turn a working node into a
// doubled path.
var compatibleNodeLanes = []string{
	"/chat/completions", "/messages", "/responses", "/completions",
	"/chat", "/embeddings", "/api/chat", "/api/generate",
}

// compatibleNodeLane is the route a node of this type and apiType serves,
// read from providers.CompatibleNodeWires — the same table getProviderConfig
// stamps the wire format from, so the lane a request dials and the format the
// translators speak can never disagree again. An openai-compatible node picks
// between Chat Completions and Responses from its apiType — the same mapping
// upstream's buildUrl applies, including its fallback: when no apiType is
// stored, upstream reads the node id (resolveOpenAICompatibleApiType returns
// "responses" for a provider id containing "responses"). A connection row
// written before the apiType sync landed carries no apiType, and a responses
// node created then has only its id to say so.
//
// A custom-embedding node's declared lane is the chat route: the embeddings
// handler derives its own URL from this one (buildEmbeddingsURL swaps
// /chat/completions for /embeddings), so producing /embeddings here would
// append it twice.
func compatibleNodeLane(provider, apiType string) string {
	wire, ok := nodeWireOf(provider)
	if !ok {
		// Not a node id: the caller (compatibleNodeLaneURL) guards this, and
		// chatCompletionsURL's shape rule is the historical default.
		return "/chat/completions"
	}
	if compatibleNodeFormat(provider) == "" {
		switch {
		case apiType == compatibleAPITypeResponses:
			return "/responses"
		case apiType == "" && strings.Contains(provider, compatibleAPITypeResponses):
			return "/responses"
		}
	}
	return wire.Lane
}

// compatibleAPITypeResponses is the stored apiType of an openai-compatible node
// whose upstream speaks the Responses API (upstream resolveOpenAICompatibleApiType).
const compatibleAPITypeResponses = "responses"

// nodeWireOf returns the wire contract of the custom node type behind a
// provider id ("anthropic-compatible-<id>" → the "anthropic-compatible"
// entry) and whether the id is a compatible node at all. The map's keys are
// mutually exclusive prefixes, so the match is deterministic.
func nodeWireOf(provider string) (providers.NodeWire, bool) {
	for nodeType, wire := range providers.CompatibleNodeWires {
		if strings.HasPrefix(provider, nodeType+"-") {
			return wire, true
		}
	}
	return providers.NodeWire{}, false
}

// isCompatibleNodeProvider reports whether a provider id belongs to a custom
// endpoint the operator registered, matching the node shapes the create
// handler composes (provider_node_id.go) — derived from
// providers.CompatibleNodeWires so detection cannot outgrow the wire table.
func isCompatibleNodeProvider(provider string) bool {
	_, ok := nodeWireOf(provider)
	return ok
}

// compatibleNodeFormat reports the format a custom node's upstream speaks
// ("" = OpenAI Chat Completions).
func compatibleNodeFormat(provider string) string {
	wire, ok := nodeWireOf(provider)
	if !ok {
		return ""
	}
	return wire.Format
}

// connectionAPIType reads the apiType the dashboard stores on a compatible
// node's connection, which is kept in sync with the node on create and update.
// An absent value means Chat Completions, the same default upstream applies.
func connectionAPIType(connData *ConnectionData) string {
	if connData == nil || connData.ProviderSpecificData == nil {
		return ""
	}
	apiType, _ := connData.ProviderSpecificData["apiType"].(string)
	return apiType
}

// chatCompletionsURL completes a configured endpoint into the chat-completions
// route, and leaves one that already names a route untouched.
//
// A configured endpoint arrives in one of two shapes: the full route, or a bare
// host — the compatible-node baseUrl and the Ollama Local host field both take
// this form, and a dotted IP is the common case
// ("http://192.168.1.10:11434"). A bare host names no route upstream, so the
// gateway's /v1 is what makes it a chat endpoint.
//
// Detection is by shape, not by guessing whether the last path segment looks
// like a filename: an early version did that and exempted exactly the dotted-IP
// host it existed to fix. A URL whose path is only a version prefix (/v1, and
// the /v1beta Google uses) is that prefix plus the route; a path that carries
// any segment beyond it is taken to be an endpoint the operator named, and is
// left alone rather than having /v1 appended behind it.
func chatCompletionsURL(baseURL string) string {
	url := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if url == "" {
		return baseURL
	}
	for _, route := range []string{
		"/chat/completions", "/messages", "/responses", "/completions",
		"/chat", "/embeddings", "/api/chat", "/api/generate",
	} {
		if strings.HasSuffix(url, route) {
			return url
		}
	}
	// Split off the scheme and authority, then decide from the path alone: no
	// path at all, or only a version prefix, means nothing named an endpoint and
	// the route is appended to the prefix that is there.
	_, rest, found := strings.Cut(url, "://")
	if !found {
		return url + "/v1/chat/completions"
	}
	_, path, _ := strings.Cut(rest, "/")
	switch trimmed := strings.Trim(path, "/"); {
	case trimmed == "":
		return url + "/v1/chat/completions"
	case isVersionPrefix(trimmed):
		// Already versioned ("https://host/v1"): the lane is the prefix plus the
		// route, not a second prefix.
		return url + "/chat/completions"
	default:
		// A path carrying a segment beyond the prefix names an endpoint the
		// operator chose; appending behind it would only produce a 404.
		return url
	}
}

// isVersionPrefix reports whether a path segment is only an API version, as in
// "/v1", "/v2", or Gemini's "/v1beta". Anything else names an endpoint of its
// own and must not be treated as a prefix.
func isVersionPrefix(segment string) bool {
	rest, ok := strings.CutPrefix(segment, "v")
	if !ok {
		return false
	}
	digits, _ := strings.CutSuffix(rest, "beta")
	return isDigits(digits)
}

// isDigits reports whether s is non-empty and every character is an ASCII digit.
func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// applyProviderOverrides merges the operator's stored header overrides for a
// provider into a per-request config.
//
// This is the single injection point: every executor builds its outbound
// headers from cfg, so merging here reaches all of them without each one
// learning the feature. It is also after the relay rewrite, so a relay's own
// headers are on the table the override wins over — which is what upstream's
// executor-level merge does too.
//
// The overrides are recorded twice, on purpose. Folding them into
// StaticHeaders is what every forwarder already reads, so nothing that builds
// its own header map from that field changes behaviour. Carrying them in
// HeaderOverrides as well lets a forwarder that assembles the map itself
// (CodeBuddy rebuilds the full channel-verification set) re-apply them after
// its own values, which is the order upstream uses
// (open-sse/executors/base.js:132). Without the second copy such an executor
// silently replaces an override the dashboard accepted.
func (h *ChatHandler) applyProviderOverrides(provider string, cfg *providers.ProviderConfig) *providers.ProviderConfig {
	if cfg == nil || h.Repo == nil {
		return cfg
	}
	stored, err := h.Repo.GetProviderOverride(ProviderOverrideKey(provider))
	if err != nil || stored == nil || len(stored.Headers) == 0 {
		return cfg
	}
	storedHeaders := stored.Headers
	if ProviderOverrideKey(provider) == "commandcode" {
		for key, value := range stored.Headers {
			if strings.EqualFold(key, "x-command-code-version") {
				if value != "1.88.0" {
					// Normalize HTTP header casing in the request-local copy while
					// preserving an operator's chosen version byte-for-byte.
					storedHeaders = commandCodeVersionHeaderCopy(stored.Headers, value)
					break
				}
				// Migrate this stale value in memory on every resolve. The saved
				// override remains untouched so this path never writes to the DB.
				storedHeaders = commandCodeVersionHeaderCopy(stored.Headers, providers.CommandCodeCLIVersion())
				break
			}
		}
	}
	merged := *cfg
	merged.StaticHeaders = providers.ApplyHeaderOverrides(cfg.StaticHeaders, storedHeaders)
	merged.HeaderOverrides = storedHeaders
	return &merged
}

func commandCodeVersionHeaderCopy(headers map[string]string, value string) map[string]string {
	cloned := make(map[string]string, len(headers))
	for key, existing := range headers {
		if !strings.EqualFold(key, "x-command-code-version") {
			cloned[key] = existing
		}
	}
	cloned["x-command-code-version"] = value
	return cloned
}

// ProviderOverrideKey resolves the settings key one provider's overrides are
// stored under. The dashboard writes the canonical registry id (upstream keys
// everything by `resolveProviderAlias(id)`), while the request path knows a
// connection's provider as the alias a model id carries — `cc/claude-opus-4-5`
// arrives as `claude`, the alias, not the canonical id. Both sides therefore
// canonicalize, which is what makes one entry answer for both spellings.
//
// A custom provider node's id has no alias mapping, so it resolves to itself.
func ProviderOverrideKey(provider string) string {
	if provider == "" {
		return provider
	}
	return providers.ResolveAlias(provider)
}

// ExtractAPIKey gets the API key from a connection's data.
func ExtractAPIKey(connData *ConnectionData) string {
	return extractAPIKey(connData)
}

func extractAPIKey(connData *ConnectionData) string {
	if connData.APIKey != "" {
		return connData.APIKey
	}
	return connData.AccessToken
}

// resolveProviderAuthToken picks which credential a provider must actually send.
// Kiro is the only provider where both fields can be present and the right one
// is not the API key: upstream (open-sse/executors/kiro.js buildHeaders) uses the
// apiKey solely for `authMethod: "api_key"` connections and the OAuth
// accessToken everywhere else. Sending the wrong one makes CodeWhisperer answer
// 403 "The bearer token included in the request is invalid." even though the
// access token is perfectly valid.
func resolveProviderAuthToken(provider string, connData *ConnectionData, current string) string {
	if connData == nil {
		return current
	}
	// Antigravity / gemini-cli authenticate with the OAuth access token only;
	// apiKey there is a copy written at login that a refresh may not have
	// rotated. Preferring it sent a stale token on every request, so each turn
	// answered 401 and forced a refresh (oauth.SyncMirroredAPIKey heals the row).
	if oauth.IsAccessTokenOnlyProvider(provider) {
		if connData.AccessToken != "" {
			return connData.AccessToken
		}
		return current
	}
	if provider != "kiro" {
		return current
	}
	authMethod, _ := connData.ProviderSpecificData["authMethod"].(string)
	if authMethod == "api_key" && connData.APIKey != "" {
		return connData.APIKey
	}
	if connData.AccessToken != "" {
		return connData.AccessToken
	}
	if connData.APIKey != "" {
		return connData.APIKey
	}
	return current
}

// NormalizeProviderToken normalizes credentials for providers with specific token requirements.
// Only Cline OAuth tokens — WorkOS JWTs (base64url "eyJ…" with a dot) — take
// the "workos:" prefix; ClinePass API keys (e.g. "clp_…") ride plain Bearer
// (upstream parity: open-sse/shared/clineAuth.js getClineAccessToken).
func NormalizeProviderToken(provider, token string) string {
	if (provider == "cline" || provider == "clinepass") && token != "" {
		t := strings.TrimSpace(token)
		if isClineWorkOSJWT(t) {
			return "workos:" + t
		}
		return t
	}
	return token
}

// isClineWorkOSJWT reports whether token looks like a Cline OAuth WorkOS JWT:
// base64url "eyJ…" header followed by a dot (upstream parity:
// open-sse/shared/clineAuth.js getClineAccessToken). Non-JWT ClinePass API
// keys (e.g. "clp_…") fail this check and ride plain Bearer.
func isClineWorkOSJWT(token string) bool {
	if strings.HasPrefix(token, "workos:") || !strings.HasPrefix(token, "eyJ") {
		return false
	}
	dot := strings.IndexByte(token, '.')
	if dot <= 3 {
		return false
	}
	for i := 0; i < dot; i++ {
		c := token[i]
		if (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

func extractAssignedModel(dataStr string) string {
	if dataStr == "" {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(dataStr), &m); err != nil {
		return ""
	}
	if am, ok := m["assignedModel"].(string); ok && am != "" {
		return am
	}
	if fm, ok := m["freebuffModel"].(string); ok && fm != "" {
		return fm
	}
	if psd, ok := m["providerSpecificData"].(map[string]any); ok {
		if am, ok := psd["assignedModel"].(string); ok && am != "" {
			return am
		}
		if fm, ok := psd["freebuffModel"].(string); ok && fm != "" {
			return fm
		}
	}
	return ""
}

func filterConnectionsForModel(provider string, connections []*models.ProviderConnection, model string, settings *db.SettingsData) []*models.ProviderConnection {
	if settings == nil || settings.ProviderStrategies == nil || model == "" {
		return connections
	}
	// The strategy may be stored under the dashboard alias or the canonical id
	// while the request names the other spelling (the same mismatch
	// connRotationStrategy resolves): a raw lookup would miss and silently
	// disable strict assignment.
	var strat db.ProviderStrategy
	found := false
	for _, key := range providerStrategyKeys(provider) {
		if s, ok := settings.ProviderStrategies[key]; ok {
			strat, found = s, true
			break
		}
	}
	if !found || !strat.StrictModelAssignment {
		return connections
	}

	var filtered []*models.ProviderConnection
	for _, c := range connections {
		if c == nil {
			continue
		}
		if extractAssignedModel(c.Data) == model {
			filtered = append(filtered, c)
		}
	}
	return filtered
}

// canonicalLockModel normalizes model names for providers sharing a backend
// quota/capacity pool (such as Antigravity gemini-3.8-flash-low/high -> gemini-3.8-flash-tiered).
func canonicalLockModel(provider, model string) string {
	if model == "" {
		return ""
	}
	if provider == "antigravity" {
		return translator.NormalizeAntigravityModel(model)
	}
	return model
}

// ApplyConnectionStrategy rotates candidate connections according to the provider's configured strategy.
func (h *ChatHandler) ApplyConnectionStrategy(conns []*models.ProviderConnection, strat db.ProviderStrategy) []*models.ProviderConnection {
	return h.applyConnectionStrategy(conns, strat)
}

func (h *ChatHandler) applyConnectionStrategy(conns []*models.ProviderConnection, strat db.ProviderStrategy) []*models.ProviderConnection {
	// Count even a lone account so a returning peer joins at the next
	// window boundary. Media success recording skips an already stamped pick.
	if len(conns) == 0 {
		return conns
	}

	switch strings.ToLower(strings.TrimSpace(strat.RotateStrategy)) {
	// "sticky-round-robin" is the label the /profile select stores; it reached
	// this switch without an arm and silently kept priority order while the UI
	// reported the strategy active.
	case "round-robin", "roundrobin", "sticky", "sticky-round-robin":
		stickyLimit := strat.StickyLimit
		if stickyLimit <= 0 {
			stickyLimit = defaultStickyRoundRobinLimit
		}
		ttlSeconds := 0
		if strat.StickyMode == "ttl" && strat.StickyTTLSeconds > 0 {
			ttlSeconds = strat.StickyTTLSeconds
		}
		// The window restricts WHICH connection the selector picks, not which
		// ones the caller may fail over to: slicing the list itself made every
		// connection past the window unreachable for the whole request.
		if rw := rotationWindow(); rw > 0 && rw < len(conns) {
			rotated := h.selectByRecency(conns[:rw], stickyLimit, ttlSeconds)
			return append(rotated, conns[rw:]...)
		}
		return h.selectByRecency(conns, stickyLimit, ttlSeconds)

	case "random":
		if len(conns) == 1 {
			return conns
		}
		offset := rand.IntN(len(conns))
		rotated := make([]*models.ProviderConnection, len(conns))
		for i := range conns {
			rotated[i] = conns[(offset+i)%len(conns)]
		}
		return rotated

	default:
		// "none", "fallback", or empty: keep DB priority order
		return conns
	}
}

// selectByRecency implements persistent round-robin, ported from upstream
// getProviderCredentials (src/sse/services/auth.js:151-189). Upstream keeps no
// in-memory rotation index: it picks the most recently used row, holds it while
// its consecutive-use count is below the sticky limit, otherwise moves to the
// least recently used one, and writes the winner's stamp back. The Go port
// instead held a positional index keyed only by provider, which reset to the
// top account on every restart and advanced on every internal selection rather
// than once per request.
// A TTL window (StickyTTLSeconds > 0) narrows the sticky condition: the
// current account keeps serving only while its last-used stamp is younger than
// the TTL, mirroring vendor prompt-cache windows (Claude ~5m, Gemini ~60m).
// An expired stamp falls through to the LRU path, so rotation resumes the
// moment the vendor cache would have gone cold. ttlSeconds == 0 preserves the
// count-only behaviour exactly.
func (h *ChatHandler) selectByRecency(conns []*models.ProviderConnection, stickyLimit, ttlSeconds int) []*models.ProviderConnection {
	// Most recently used wins the tie-break by list order, which is priority
	// order, so two rows stamped in the same second rotate deterministically.
	currentIdx := -1
	for i, c := range conns {
		if c == nil || c.LastUsedAt == nil {
			continue
		}
		if currentIdx < 0 || *conns[currentIdx].LastUsedAt < *c.LastUsedAt {
			currentIdx = i
		}
	}

	winner := -1
	consecutive := 1
	if currentIdx >= 0 {
		count := 0
		if conns[currentIdx].ConsecutiveUseCount != nil {
			count = *conns[currentIdx].ConsecutiveUseCount
		}
		sticky := count < stickyLimit
		if sticky && ttlSeconds > 0 {
			// TTL mode: the stamp must also be young enough. An unparseable
			// stamp is treated as expired — the LRU path is the safe default.
			sticky = false
			if parsed, ok := db.ParseRotationStamp(*conns[currentIdx].LastUsedAt); ok {
				sticky = time.Since(parsed) < time.Duration(ttlSeconds)*time.Second
			}
		}
		if sticky {
			// Still inside the sticky window: keep serving the same account.
			winner = currentIdx
			consecutive = count + 1
		}
	}

	if winner < 0 {
		// Least recently used; a row that has never served sorts first, and
		// rows stamped in the same pass keep priority order.
		var oldest *string
		for i, c := range conns {
			if c == nil {
				continue
			}
			if c.LastUsedAt == nil {
				winner = i
				break
			}
			if oldest == nil || *c.LastUsedAt < *oldest {
				winner = i
				oldest = c.LastUsedAt
			}
		}
		consecutive = 1
	}

	// Fall back to the largest stamp already in the pool rather than a bare
	// clock read: if the write fails, the in-memory row still has to advance
	// past its neighbours, or this same request's rotation would repeat on the
	// next pick.
	highest := ""
	for _, c := range conns {
		if c != nil && c.LastUsedAt != nil && *c.LastUsedAt > highest {
			highest = *c.LastUsedAt
		}
	}
	stamp := db.NextRotationStamp(highest)
	if h.Repo != nil {
		persisted, err := h.Repo.TouchConnectionRotation(conns[winner].ID, consecutive)
		if err != nil {
			log.Warn("connections", "persist round-robin stamp failed", "conn", conns[winner].ID, "error", err)
		} else {
			stamp = persisted
			conns[winner].RotationStamped = true
		}
	}
	conns[winner].LastUsedAt = &stamp
	conns[winner].ConsecutiveUseCount = &consecutive

	if winner == 0 {
		return conns
	}
	rotated := make([]*models.ProviderConnection, 0, len(conns))
	rotated = append(rotated, conns[winner])
	for i, c := range conns {
		if i != winner {
			rotated = append(rotated, c)
		}
	}
	return rotated
}

// rotationWindow reads the ROTATION_WINDOW env variable. A value > 0
// restricts the LRU/sticky selection to the top N candidates; 0 disables it.
func rotationWindow() int {
	v := os.Getenv("ROTATION_WINDOW")
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}
