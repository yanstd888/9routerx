// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"context"
	"fmt"
	"github.com/yanstd888/9routerx/internal/budget"
	"github.com/yanstd888/9routerx/internal/db"
	json "github.com/yanstd888/9routerx/internal/fastjson"
	"github.com/yanstd888/9routerx/internal/freeresilience"
	"github.com/yanstd888/9routerx/internal/handlers/shared"
	"github.com/yanstd888/9routerx/internal/middleware"
	"github.com/yanstd888/9routerx/internal/models"
	"github.com/yanstd888/9routerx/internal/piivault"
	"github.com/yanstd888/9routerx/internal/promptcache"
	"github.com/yanstd888/9routerx/internal/providers"
	"github.com/yanstd888/9routerx/internal/proxy"
	"github.com/yanstd888/9routerx/internal/proxy/executor"
	"github.com/yanstd888/9routerx/internal/proxy/oauth"
	"github.com/yanstd888/9routerx/internal/shutdown"
	"github.com/yanstd888/9routerx/internal/thinking"
	"net/http"
	"strings"
	"time"

	"github.com/yanstd888/9routerx/internal/semanticcache"
)

// NewChatHandler creates a ChatHandler with the given repository and a streaming-capable HTTP client.
// Pass a TokenSaverConfig to enable token saver features, or nil for all-off defaults.
func NewChatHandler(repo *db.Repo, ts ...*shared.TokenSaverConfig) *ChatHandler {
	executor.RegisterAll()
	oauth.RegisterAll()
	// Restore the operator-stored runtime switches so a restart keeps them:
	// the retry attempt caps and the opt-in claude-web toggle. Tests build
	// handlers with a nil repo; no store, nothing to restore.
	if repo != nil {
		if stored, err := repo.GetSettingsRaw(); err == nil && stored != nil {
			if capsRaw, ok := stored["retry"].(map[string]any); ok {
				if ac, ok := capsRaw["attempt_caps"].(map[string]any); ok {
					exact, provider, global := 0, 0, 0
					if v, ok := ac["exact"].(float64); ok {
						exact = int(v)
					}
					if v, ok := ac["provider"].(float64); ok {
						provider = int(v)
					}
					if v, ok := ac["global"].(float64); ok && v > 0 {
						global = int(v)
					}
					SetRetryAttemptCaps(exact, provider, global)
				}
			}
			if v, ok := stored["claudeWebEnabled"].(bool); ok {
				executor.SetClaudeWebEnabled(v)
			}
			// The musat-web dashboard toggle writes this key; without the
			// restore the gate reset to off on every restart.
			if v, ok := stored["webExecMusatEnabled"].(bool); ok {
				executor.SetMusatWebEnabled(v)
			}
			// The global Web Executors toggle writes this key. The startup
			// seed is env-gated, so this restore is what survives a restart.
			if v, ok := stored["webExecutorsEnabled"].(bool); ok {
				executor.SetWebExecutorsEnabled(v)
			}
			if raw, ok := stored["fallback"].(map[string]any); ok {
				if mode, ok := raw["context_guard"].(string); ok {
					SetContextGuardMode(mode)
				}
			}
			if raw, ok := stored["accounts"].(map[string]any); ok {
				if ttl, ok := raw["blacklist_ttl"].(float64); ok {
					SetAccountsBlacklistTTL(int(ttl))
				}
				if ttl, ok := raw["autoprune_ttl"].(float64); ok {
					SetKeysAutopruneTTL(int(ttl))
				}
			}
			if raw, ok := stored["budget"].(map[string]any); ok {
				if mode, ok := raw["breach_mode"].(string); ok {
					budget.SetBreachMode(mode)
				}
			}
			if raw, ok := stored["routing"].(map[string]any); ok {
				if mode, ok := raw["session_affinity"].(string); ok {
					SetSessionAffinityMode(mode)
				}
			}
			if raw, ok := stored["chat"].(map[string]any); ok {
				if mode, ok := raw["tool_loop_watch"].(string); ok {
					SetToolLoopWatch(mode)
				}
				if n, ok := raw["tool_loop_threshold"].(float64); ok {
					SetToolLoopThreshold(int(n))
				}
				if mode, ok := raw["pii_vault"].(string); ok {
					piivault.SetMode(mode)
				}
			}
		}
	}
	cfg := &shared.TokenSaverConfig{}
	if len(ts) > 0 && ts[0] != nil {
		cfg = ts[0]
	}
	// Timeout: 0 is required so long SSE streams are not cut short, but a
	// ResponseHeaderTimeout bounds how long we wait for the upstream to
	// start responding — closing the "accept then go silent" gap without
	// killing a stream that has already begun.
	var transport http.RoundTripper
	safeTransport := proxy.NewSafeTransport()
	transport = proxy.NewFallbackTransport(safeTransport)
	var sc *semanticcache.Cache
	if cfg != nil {
		ttl := time.Duration(cfg.SemanticCacheTTL()) * time.Minute
		maxEntries := cfg.SemanticCacheMaxEntries()
		var store semanticcache.Store
		if repo != nil && repo.RawDB() != nil {
			store = semanticcache.NewPersistentStore(repo.RawDB(), maxEntries, ttl)
		}
		sc = semanticcache.New(semanticcache.Config{
			Enabled:             cfg.SemanticCacheEnabled(),
			TTL:                 ttl,
			MaxEntries:          maxEntries,
			SimilarityThreshold: 0.95,
		}, store, cfg.SemanticCacheEnabled)
		// Streaming cache lane (A13) is opt-in OFF: arm it only when the operator
		// set the knob, so an unconfigured gateway still rejects streams outright.
		if StreamingSemanticCacheEnabled() {
			sc.SetStreamingEnabled(true)
		}
	}
	// Exact-prompt cache: keyed on an identical request body, bounded in BYTES
	// rather than entries so its footprint stays predictable on the small host
	// this gateway runs on. Only armed when the semantic cache is on — they are
	// two halves of one feature and a caller that turned caching off does not
	// want either half running.
	var pc *promptcache.Cache
	if cfg != nil && cfg.SemanticCacheEnabled() {
		pc = promptcache.NewWithConfig(promptcache.Config{
			Capacity:      cfg.SemanticCacheMaxEntries(),
			TTL:           time.Duration(cfg.SemanticCacheTTL()) * time.Minute,
			MaxBytes:      promptcache.DefaultMaxBytes,
			MaxEntryBytes: promptcache.DefaultMaxEntryBytes,
		})
	}
	// Provider-level admission control. Defaults only: the breaker is
	// per-provider and the semaphore per provider:account:proxy, so neither
	// needs per-connection configuration to be useful.
	//
	// The free-tier resilience suite shares the repo: the cooldown rows and
	// the health rings it persists live in the same SQLite file. A handler
	// without a repo (the version endpoint's) gets a tracker with no store —
	// state stays in memory and no background pass ever runs for it.
	var freeCfg freeresilience.FallbackConfig
	var freeTracker *freeresilience.Tracker
	if repo != nil {
		freeCfg = freeresilience.FallbackConfigFromEnv()
		freeTracker = freeresilience.NewTracker(freeCfg, repo, func(provider, model string) string {
			regime, _ := providers.FreeRegimeFor(provider, model)
			return regime
		})
	}
	h := &ChatHandler{
		Repo: repo,
		Client: &http.Client{
			Transport: transport,
			Timeout:   0, // no timeout for streaming support
		},
		TokenSaver:      cfg,
		SemanticCache:   sc,
		PromptCache:     pc,
		Resilience:      newAdmissionController(repo),
		FreeResilience:  freeTracker,
		stickyState:     make(map[string]*comboStickyState),
		SessionAffinity: NewSessionAffinityStore(10000, 2*time.Hour),
	}
	// The auto-prune sweep (F13) is a process-lifetime goroutine; it stops when
	// shutdown begins. The TTL gate inside each tick keeps it inert until the
	// operator configures a non-zero TTL.
	StartKeysAutopruneSweep(shutdown.Context(), h, time.Minute)
	return h
}

// SetRateLimiter attaches the process-wide rate limiter so the metering path
// can reconcile a TPM reservation against the turn's real token count.
//
// It is a setter rather than a constructor argument because the limiter is
// built by the router (it needs the configured window), while the handler is
// constructed by several call sites that do not care about rate limiting.
func (h *ChatHandler) SetRateLimiter(rl *middleware.RateLimiter) {
	if h != nil {
		h.RateLimiter = rl
	}
}

// ResolveModel resolves a model string through aliases, combos, and provider/model parsing.
// Exported so other handlers (media, responses, etc.) can resolve model names.
func (h *ChatHandler) ResolveModel(modelStr string) (*ModelInfo, error) {
	return h.resolveModel(modelStr)
}

// resolveProviderAlias resolves a provider alias to its canonical ID.
func resolveProviderAlias(alias string) string {
	if canonical, ok := providers.ProviderAliasMap[alias]; ok {
		return canonical
	}
	return alias
}

// resolveModelEntry parses a single "provider/model" string into a ModelInfo
// without combo or alias resolution (used when iterating combo entries).
// If the entry has no "/" (i.e. it's a combo name), it resolves the combo
// and returns its first concrete model with the combined model list.
func (h *ChatHandler) resolveModelEntry(entry string) *ModelInfo {
	return h.resolveModelEntryGuarded(entry, nil, nil)
}

// resolveModelEntryGuarded is resolveModelEntry with the set of combo names
// already being expanded on this path. A combo that lists itself (directly or
// through another combo) otherwise re-enters the branch below forever and
// takes the whole process down with a stack overflow — every single-name hop
// re-queries the database, so nothing else bounds it.
func (h *ChatHandler) resolveModelEntryGuarded(entry string, visiting map[string]bool, connMap map[string]*ModelInfo) *ModelInfo {
	if !strings.Contains(entry, "/") {
		if h.Repo == nil || visiting[entry] {
			return nil
		}
		if combo, err := h.Repo.GetComboByName(entry); err == nil && combo != nil && combo.Models != "" {
			var subModels []string
			if err := json.Unmarshal([]byte(combo.Models), &subModels); err == nil && len(subModels) > 0 {
				if visiting == nil {
					visiting = make(map[string]bool, 4)
				}
				visiting[entry] = true
				var first *ModelInfo
				for _, sub := range subModels {
					if info := h.resolveModelEntryGuarded(sub, visiting, connMap); info != nil {
						first = info
						break
					}
				}
				delete(visiting, entry)
				if first != nil {
					first.ComboModels = subModels
					strat, sticky, judge := h.resolveComboRouting(combo.Name, combo.Strategy)
					first.Strategy = strat
					first.StickyLimit = sticky
					first.JudgeModel = judge
					return first
				}
			}
		}
		return nil
	}
	parts := strings.SplitN(entry, "/", 2)
	prefix := parts[0]
	model := parts[1]

	if info := h.resolvePrefixProvider(prefix, model); info != nil {
		return info
	}

	if connMap != nil {
		if connInfo, ok := connMap[prefix]; ok && connInfo != nil {
			return &ModelInfo{Provider: connInfo.Provider, Model: model, ConnectionID: connInfo.ConnectionID}
		}
	}

	provider := resolveProviderAlias(prefix)
	if provider != prefix {
		if info := h.resolvePrefixProvider(provider, model); info != nil {
			return info
		}
		if h.Repo != nil {
			if node, _, err := h.Repo.GetProviderNodeByPrefix(prefix); err == nil && node != nil {
				conns, _ := h.Repo.GetProviderConnections(provider, true)
				if len(conns) == 0 {
					return &ModelInfo{Provider: node.ID, Model: model}
				}
			}
		}
	}

	return &ModelInfo{Provider: provider, Model: model}
}

// flattenComboModels recursively expands combo-name entries into concrete
// "provider/model" leaves, keeping order and deduping consecutive identical
// leaves so a nested combo can't create pointless rotation slots. Guards
// against cyclic combo references by skipping recursive cycles. Inner-combo
// strategies are not applied here; the top-level combo's strategy governs
// the flattened list.
func (h *ChatHandler) flattenComboModels(models []string) ([]string, error) {
	seen := make(map[string]bool)
	// Batch-load combos and aliases once for this expansion so nested levels
	// and repeated names do not each cost a per-name SELECT. Skip the load
	// when every entry is already a concrete "provider/model" leaf: there is
	// nothing to expand, and the model list flattens each combo per row, so
	// an unconditional load would be pure per-row work.
	combos, aliases, loaded := h.loadExpansionLookups(models, seen, 0)
	expanded := h.expandComboModelsWith(models, seen, 0, combos, aliases, loaded)
	if len(expanded) == 0 {
		return nil, fmt.Errorf("combo has no valid leaf models")
	}
	return expanded, nil
}

// hasExpandableEntry reports whether any entry still needs a combo or alias
// lookup. A concrete "provider/model" string passes straight through the
// expansion loop, so an input made only of those needs no second query.
func hasExpandableEntry(entries []string) bool {
	for _, e := range entries {
		if !strings.Contains(e, "/") {
			return true
		}
	}
	return false
}

// loadExpansionLookups loads every combo and model alias from the database
// once per expansion. The last result reports whether both tables were read:
// when true a lookup miss is authoritative (the name simply does not exist),
// so the expansion never falls back to a per-name SELECT. When false the maps
// stay empty and the expansion reads per name as before.
func (h *ChatHandler) loadExpansionLookups(entries []string, seen map[string]bool, depth int) (map[string]*models.Combo, map[string]string, bool) {
	combos := make(map[string]*models.Combo)
	aliases := make(map[string]string)
	if h == nil || h.Repo == nil || depth > 5 {
		return combos, aliases, false
	}
	if !hasExpandableEntry(entries) {
		// Nothing to expand: every entry is a concrete leaf. No query needed
		// and no fallback either, since the expansion loop passes them through.
		return combos, aliases, true
	}
	allCombos, err := h.Repo.GetCombos()
	if err != nil {
		return combos, aliases, false
	}
	for _, c := range allCombos {
		if c != nil {
			combos[c.Name] = c
		}
	}
	allAliases, err := h.Repo.GetModelAliases()
	if err != nil {
		return map[string]*models.Combo{}, map[string]string{}, false
	}
	for k, v := range allAliases {
		aliases[k] = v
	}
	for k := range seen {
		delete(seen, k)
	}
	return combos, aliases, true
}

// expandComboModelsWith is expandComboModels with optional pre-loaded combo and
// alias maps. loaded reports whether those maps are complete: when true a miss
// is authoritative and no per-name DB read happens at all; when false (nil maps
// or a failed load) each name falls back to the old per-name read.
func (h *ChatHandler) expandComboModelsWith(models []string, visiting map[string]bool, depth int, combos map[string]*models.Combo, aliases map[string]string, loaded bool) []string {
	if depth > 5 {
		return nil
	}
	var out []string
	for _, m := range models {
		if !strings.Contains(m, "/") {
			if h.Repo == nil || visiting[m] {
				continue
			}
			combo, comboOK := combos[m]
			if !loaded && !comboOK {
				var err error
				combo, err = h.Repo.GetComboByName(m)
				if err != nil {
					combo = nil
				}
				comboOK = combo != nil
			}
			if comboOK && combo != nil && combo.Models != "" {
				var subModels []string
				if err := json.Unmarshal([]byte(combo.Models), &subModels); err == nil && len(subModels) > 0 {
					if visiting == nil {
						visiting = make(map[string]bool, 4)
					}
					visiting[m] = true
					expanded := h.expandComboModelsWith(subModels, visiting, depth+1, combos, aliases, loaded)
					delete(visiting, m)
					out = append(out, expanded...)
					continue
				}
			}
			aliasTarget, aliasOK := aliases[m]
			if !aliasOK {
				if !loaded {
					if t, err := h.Repo.GetModelAlias(m); err == nil && t != "" && strings.Contains(t, "/") {
						aliasTarget, aliasOK = t, true
					}
				}
				if !aliasOK {
					continue
				}
			}
			if aliasTarget == "" || !strings.Contains(aliasTarget, "/") {
				continue
			}
			m = aliasTarget
		}
		if len(out) == 0 || out[len(out)-1] != m {
			out = append(out, m)
		}
	}
	return out
}

// stripModelContextMarker strips trailing [1m] marker that Claude Code appends for 1M context beta.
// Port of decolua/9router PR #3691 (open-sse/utils/modelMarkers.js).
// Claude Code sends model: "claude-opus-5[1m]" — the marker is client-side annotation, not a real model.
// It must be stripped before combo/alias/provider lookup, while anthropic-beta header still carries the capability.
func stripModelContextMarker(modelStr string) string {
	trimmed := strings.TrimSpace(modelStr)
	if len(trimmed) < 4 {
		return modelStr
	}
	// Case-insensitive check for trailing "[1m]"
	suffix := trimmed[len(trimmed)-4:]
	if strings.EqualFold(suffix, "[1m]") {
		// Only strip if it's a trailing marker, not bracket inside name
		return strings.TrimSpace(trimmed[:len(trimmed)-4])
	}
	return modelStr
}

// resolveModel resolves a model string through aliases, combos, and provider/model parsing.
// Returns the first concrete ModelInfo found, or an error.
func (h *ChatHandler) resolveModel(modelStr string) (*ModelInfo, error) {
	if modelStr == "" {
		return nil, fmt.Errorf("missing model")
	}
	// Strip [1m] context marker before resolution (PR #3691)
	modelStr = stripModelContextMarker(modelStr)
	// A "(level)" thinking suffix is a request override, not part of the model
	// id, so it comes off before the name is resolved against the aliases and
	// the combos — otherwise "mycombo(high)" resolves to neither.
	modelStr, _ = thinking.ParseSuffix(modelStr)

	// 1. Standard format: "provider/model"
	if strings.Contains(modelStr, "/") {
		parts := strings.SplitN(modelStr, "/", 2)
		prefix := parts[0]
		model := parts[1]

		// Check custom prefix provider node first (before built-in alias resolution shadows it, e.g. "oa" or "cc")
		if info := h.resolvePrefixProvider(prefix, model); info != nil {
			return info, nil
		}

		provider := resolveProviderAlias(prefix)
		if provider != prefix {
			if info := h.resolvePrefixProvider(provider, model); info != nil {
				return info, nil
			}
			// If the alias-resolved provider has no active connections, check if the prefix
			// matches a providerNode so errors point to the intended custom node ID.
			if h.Repo != nil {
				if node, _, err := h.Repo.GetProviderNodeByPrefix(prefix); err == nil && node != nil {
					conns, _ := h.Repo.GetProviderConnections(provider, true)
					if len(conns) == 0 {
						return &ModelInfo{Provider: node.ID, Model: model}, nil
					}
				}
			}
		}
		return &ModelInfo{Provider: provider, Model: model}, nil
	}

	// 2. Check if it's a model alias (e.g., "gpt-4o" -> "openai/gpt-4o")
	if h.Repo != nil {
		aliasTarget, err := h.Repo.GetModelAlias(modelStr)
		if err == nil && aliasTarget != "" {
			if strings.Contains(aliasTarget, "/") {
				parts := strings.SplitN(aliasTarget, "/", 2)
				prefix := parts[0]
				model := parts[1]

				if info := h.resolvePrefixProvider(prefix, model); info != nil {
					return info, nil
				}

				provider := resolveProviderAlias(prefix)
				if provider != prefix {
					if info := h.resolvePrefixProvider(provider, model); info != nil {
						return info, nil
					}
					if h.Repo != nil {
						if node, _, err := h.Repo.GetProviderNodeByPrefix(prefix); err == nil && node != nil {
							conns, _ := h.Repo.GetProviderConnections(provider, true)
							if len(conns) == 0 {
								return &ModelInfo{Provider: node.ID, Model: model}, nil
							}
						}
					}
				}
				return &ModelInfo{
					Provider: provider,
					Model:    model,
				}, nil
			}
		}
	}

	// 3. Check if it's a combo name
	if h.Repo != nil {
		combo, err := h.Repo.GetComboByName(modelStr)
		if err == nil && combo != nil && combo.Models != "" {
			var modelStrings []string
			if err := json.Unmarshal([]byte(combo.Models), &modelStrings); err == nil && len(modelStrings) > 0 {
				// Flatten nested combos into concrete leaves so rotation covers
				// every reachable model (a nested combo entry used to collapse to
				// its first leaf, so combo-wombo -> free-tier never rotated).
				flattened, flatErr := h.flattenComboModels(modelStrings)
				if flatErr != nil {
					return nil, flatErr
				}
				if len(flattened) > 0 {
					firstInfo := h.resolveModelEntry(flattened[0])
					if firstInfo == nil {
						firstInfo, _ = h.resolveModel(flattened[0])
					}
					if firstInfo != nil {
						firstInfo.ComboModels = flattened
						strat, sticky, judge := h.resolveComboRouting(combo.Name, combo.Strategy)
						firstInfo.Strategy = strat
						firstInfo.StickyLimit = sticky
						firstInfo.JudgeModel = judge
						return firstInfo, nil
					}
				}
			}
		}
	}

	// Codex-only GPT model slugs (open-sse/services/model.js MODEL_PREFIX_
	// PROVIDERS): these exist on backend-api/codex/models but not on the OpenAI
	// API, so a bare id from the Codex CLI's own picker used to fall through to
	// openai and 404 for anyone holding only a Codex OAuth account (#4405).
	// The rules sit ahead of the generic gpt-* fallback; plain gpt-4* / gpt-3.5*
	// / gpt-4o* stay on openai.
	//
	// After step 3 deliberately: a stored combo owns the bare id it is named
	// after, exactly as upstream orders it (src/sse/services/model.js resolves
	// the combo before the prefix inference). The cursor presets seed combos
	// named `gpt-5.2-codex` / `gpt-5.3-codex`, and running this rule first made
	// them served-yet-unrouteable.
	//
	// Outside the Repo guard so it resolves with nil Repo / an empty DB.
	if codexOnlyModelSlug(modelStr) {
		return &ModelInfo{Provider: "codex", Model: modelStr}, nil
	}

	// 3.5 Check if it's a bare provider alias (e.g., "ag" -> "antigravity")
	// Check custom prefix provider nodes first for bare alias
	if info := h.resolvePrefixProvider(modelStr, ""); info != nil {
		return info, nil
	}
	if h.Repo != nil {
		if canonical := resolveProviderAlias(modelStr); canonical != modelStr {
			if _, ok := providers.KnownProviders[canonical]; ok {
				if conns, err := h.Repo.GetProviderConnections(canonical, true); err == nil && len(conns) > 0 {
					return &ModelInfo{Provider: canonical, Model: ""}, nil
				}
			}
		}
		if _, ok := providers.KnownProviders[modelStr]; ok {
			if conns, err := h.Repo.GetProviderConnections(modelStr, true); err == nil && len(conns) > 0 {
				return &ModelInfo{Provider: modelStr, Model: ""}, nil
			}
		}

		// 4. Check common providers as a fallback
		for _, provider := range []string{"openai", "anthropic", "deepseek"} {
			conns, err := h.Repo.GetProviderConnections(provider, true)
			if err == nil && len(conns) > 0 {
				return &ModelInfo{Provider: provider, Model: modelStr}, nil
			}
		}
	}
	return nil, fmt.Errorf("could not resolve model: %s", modelStr)
}

// codexOnlyModelSlug reports whether a bare model id is served only by the
// Codex backend (open-sse/services/model.js MODEL_PREFIX_PROVIDERS). These
// slugs exist on backend-api/codex/models but not on the OpenAI API, so a bare
// id from the Codex CLI's picker used to fall through to the generic gpt-*
// rule and 404 for anyone holding only a Codex OAuth account (#4405).
//
// The rules are checked in upstream's order and ahead of the generic fallback;
// plain gpt-4*, gpt-3.5* and gpt-4o* deliberately do not match.
func codexOnlyModelSlug(model string) bool {
	lower := strings.ToLower(strings.TrimSpace(model))
	if lower == "" {
		return false
	}
	// codex-auto-review is the Codex CLI's virtual model. It carries no gpt
	// prefix, but it belongs to codex for the same reason (#4135).
	if lower == providers.CodexAutoReviewModel {
		return true
	}
	// gpt-5.<x> and gpt-6.<x>. The prefix is 6 bytes, so require at least one
	// character after it: single-digit variants like gpt-5.2 are 7 chars.
	if len(lower) > len("gpt-5.") && (strings.HasPrefix(lower, "gpt-5.") || strings.HasPrefix(lower, "gpt-6.")) {
		return true
	}
	// gpt-6-<variant>.
	if strings.HasPrefix(lower, "gpt-6-") {
		return true
	}
	return strings.HasPrefix(lower, "gpt-daybreak-") || strings.HasPrefix(lower, "gpt-reserve")
}

// resolvePrefixProvider resolves a node prefix, pinning only a sole account.
func (h *ChatHandler) resolvePrefixProvider(prefix string, model string) *ModelInfo {
	if h.Repo == nil {
		return nil
	}
	node, _, err := h.Repo.GetProviderNodeByPrefix(prefix)
	if err != nil || node == nil {
		return nil
	}

	// Access checks and combo expansion resolve prefixes too. Leave the
	// rotation counter to dispatch, even when a second account is disabled.
	conns, err := h.Repo.GetProviderConnections(node.ID, false)
	if err != nil {
		return nil
	}
	for _, conn := range conns {
		if conn.IsActive != 1 {
			continue
		}
		info := &ModelInfo{Provider: node.ID, Model: model}
		if len(conns) > 1 {
			return info
		}
		// Keep the node ID on a refusal so dispatch can report the cause.
		ctx := context.Background()
		if _, blocked := h.providerNodeBlocked(ctx, nil, node.ID, h.providerLimitsFor(ctx, nil, node.ID)); blocked {
			return info
		}
		if ineligible, _ := h.pinnedConnectionIneligible(conn, nil, model, false); !ineligible {
			info.ConnectionID = conn.ID
		}
		return info
	}
	return nil
}

// wireModelForNode rewrites a client-facing model id onto the id the node's
// upstream gateway serves. A provider node publishes its models as
// "<prefix>/<id>", and the prefix only routes the request to the node — the
// gateway beyond it has never heard of it, so forwarding the prefixed id
// verbatim answers 400 "no model endpoints" (kiro and zed strip their own
// prefixes for the same reason). Only an exact "<prefix>/" match is removed;
// a node with no prefix, a model requested unprefixed, and a registry
// provider all pass through unchanged.
func (h *ChatHandler) wireModelForNode(provider, model string) string {
	if !isCompatibleProviderID(provider) {
		return model
	}
	prefix := h.providerNodePrefixMap()[provider]
	if prefix == "" {
		return model
	}
	if rest, ok := strings.CutPrefix(model, prefix+"/"); ok {
		return rest
	}
	return model
}

// resolveComboRouting retrieves the routing strategy, sticky limit, and judge model
// for a combo, prioritizing per-combo settings, then global combo settings, then combo.Strategy.
func (h *ChatHandler) resolveComboRouting(comboName string, fallbackStrategy string) (strategy string, stickyLimit int, judgeModel string) {
	strategy = fallbackStrategy
	if strategy == "" {
		strategy = "fallback"
	}
	stickyLimit = 1

	if h.Repo == nil {
		return strategy, stickyLimit, ""
	}

	settings, err := h.Repo.GetSettings()
	if err != nil || settings == nil {
		return strategy, stickyLimit, ""
	}

	cs, hasEntry := settings.ComboStrategies[comboName]
	if hasEntry {
		if cs.Strategy != "" {
			strategy = cs.Strategy
		}
		if cs.StickyLimit > 0 {
			stickyLimit = cs.StickyLimit
		}
		judgeModel = cs.JudgeModel
	}
	// A per-combo entry that sets only some fields must not shadow the global
	// values for the rest: absent fields fall through, field by field.
	if (!hasEntry || cs.Strategy == "") && settings.ComboStrategy != "" {
		strategy = settings.ComboStrategy
	}
	if (!hasEntry || cs.StickyLimit <= 0) && settings.ComboStickyRoundRobinLimit > 0 {
		stickyLimit = settings.ComboStickyRoundRobinLimit
	}

	return strategy, stickyLimit, judgeModel
}
