// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
)

// ComboStrategy defines routing strategy, sticky limit, and judge model for a combo.
// The Smart* fields configure the "smart" strategy (System One routing, #623).
type ComboStrategy struct {
	Strategy    string `json:"strategy,omitempty"`
	StickyLimit int    `json:"stickyLimit,omitempty"`
	// StickyMode "count" (default, perilaku lama) atau "ttl". StickyTTLSeconds
	// hanya berlaku saat mode "ttl": akun yang sama terus dipakai selama
	// now - lastUsedAt < TTL — meniru window vendor prompt cache
	// (Claude ~5m, Gemini ~60m) sehingga cache tetap hangat.
	StickyMode       string `json:"stickyMode,omitempty"`
	StickyTTLSeconds int    `json:"stickyTTLSeconds,omitempty"`
	JudgeModel       string `json:"judgeModel,omitempty"`
	// FirstTokenTimeoutMs bounds every combo candidate except the last until
	// its first usable response; zero disables it. The last candidate keeps
	// the global deadline, so the setting never makes a combo fail sooner.
	FirstTokenTimeoutMs int `json:"firstTokenTimeoutMs,omitempty"`
	// FirstTokenGraceMs is how long a model that timed out is left out of the
	// combo chain before it is tried again. Nil means DefaultFirstTokenGraceMs;
	// an explicit zero re-includes the model on the very next request.
	FirstTokenGraceMs *int `json:"firstTokenGraceMs,omitempty"`
	// SmartPolicy is "smart" (adaptive switch, default), "strict" (lock the
	// first evaluated model for the session), "per-turn" (no stickiness), or
	// "custom" (SmartCustomThreshold governs switching).
	SmartPolicy string `json:"smartPolicy,omitempty"`
	// SessionSticky nil means true; an explicit false forces per-turn.
	SessionSticky *bool `json:"sessionSticky,omitempty"`
	// ConfidenceThreshold is the 0-1 confidence a System One choice must
	// reach before the session switches away from its pinned model.
	ConfidenceThreshold *float64 `json:"confidenceThreshold,omitempty"`
	// RouterModel overrides the System One model that evaluates the route
	// (default oc/jev-1.13-free).
	RouterModel string `json:"routerModel,omitempty"`
	// RespectStoredOrder skips the rotation strategy and walks the combo's
	// stored model list in order, so the ordering the operator arranged in the
	// editor is the fallback chain the gateway tries. It does NOT skip
	// ReorderByCapabilities: a request that needs vision must still float a
	// capable model to the front, or the chain would offer a text-only model
	// and fail. The "smart" strategy always orders the models itself (System
	// One evaluation plus session stickiness) and keeps the combo's own order
	// on every failure path, so this flag is a no-op there.
	RespectStoredOrder bool     `json:"respectStoredOrder,omitempty"`
	FallbackCombos     []string `json:"fallbackCombos,omitempty"`
}

// DefaultFirstTokenGraceMs is the grace period applied after a model response
// timeout when the combo does not set its own: five minutes.
const DefaultFirstTokenGraceMs = 5 * 60 * 1000

// FirstTokenGrace resolves the effective grace period in milliseconds.
func (c ComboStrategy) FirstTokenGrace() int {
	if c.FirstTokenGraceMs == nil {
		return DefaultFirstTokenGraceMs
	}
	return *c.FirstTokenGraceMs
}

// ProviderStrategy defines routing and proxy pool options for a specific
// provider.
//
// The dashboard saves two independent rotations to this provider. The
// `isNoAuth` block of the provider card writes pool rotation to
// `rotateStrategy`, and the round-robin toggle writes connection rotation to
// `fallbackStrategy`. GetSettings used to fold both into RotateStrategy, which
// made saving one silently arm the other.
//
// ProxyRotateStrategy and ConnRotateStrategy now keep them apart.
// RotateStrategy keeps reading `rotateStrategy` first and falling back to
// `fallbackStrategy`, so a provider that sets only one still gets a strategy —
// and that fallback is why pool rotation must stay behind a NoAuth gate: for a
// keyed provider `rotateStrategy` is an account-rotation value and must never
// steer egress. See connRotationStrategy in the chat package.
type ProviderStrategy struct {
	ProxyPoolID           string `json:"proxyPoolId,omitempty"`
	RotateStrategy        string `json:"rotateStrategy,omitempty"` // "none", "round-robin", "random", "sticky"
	StickyLimit           int    `json:"stickyLimit,omitempty"`
	StickyMode            string `json:"stickyMode,omitempty"`
	StickyTTLSeconds      int    `json:"stickyTTLSeconds,omitempty"`
	StrictModelAssignment bool   `json:"strictModelAssignment,omitempty"`
	ProxyRotateStrategy   string `json:"proxyRotateStrategy,omitempty"`
	ConnRotateStrategy    string `json:"connRotateStrategy,omitempty"`
}

// CapacityAdapterEntry defines settings for an input-modality capability adapter pool.
type CapacityAdapterEntry struct {
	Enabled    bool     `json:"enabled"`
	RoundRobin bool     `json:"roundRobin"`
	Models     []string `json:"models"`
}

// SettingsData represents token saver, combo routing, and general settings stored in the settings table.
type SettingsData struct {
	RTKEnabled              bool            `json:"rtkEnabled"`
	RTKMode                 string          `json:"rtkMode,omitempty"`
	RTKIntensity            string          `json:"rtkIntensity,omitempty"`
	RTKMaxLines             int             `json:"rtkMaxLines,omitempty"`
	RTKMaxChars             int             `json:"rtkMaxChars,omitempty"`
	RTKDeduplicate          bool            `json:"rtkDeduplicate,omitempty"`
	RTKCategories           map[string]bool `json:"rtkCategories,omitempty"`
	RTKFilters              map[string]bool `json:"rtkFilters,omitempty"`
	RTKRawRetention         string          `json:"rtkRawRetention,omitempty"`
	CavemanEnabled          bool            `json:"cavemanEnabled"`
	CavemanMode             string          `json:"cavemanMode,omitempty"`
	CavemanLevel            string          `json:"cavemanLevel"`
	CavemanAutoClarity      bool            `json:"cavemanAutoClarity,omitempty"`
	CavemanLanguage         string          `json:"cavemanLanguage,omitempty"`
	CavemanInputMode        bool            `json:"cavemanInputMode,omitempty"`
	CavemanPreserveKeywords string          `json:"cavemanPreserveKeywords,omitempty"`
	PonytailEnabled         bool            `json:"ponytailEnabled"`
	PonytailLevel           string          `json:"ponytailLevel"`
	ADHDEnabled             bool            `json:"adhdEnabled"`
	ADHDLevel               string          `json:"adhdLevel"`
	AntislopLevel           string          `json:"antislopLevel,omitempty"`
	SystemPromptEnabled     bool            `json:"systemPromptEnabled"`
	SystemPromptPrefix      string          `json:"systemPromptPrefix,omitempty"`
	SystemPromptSuffix      string          `json:"systemPromptSuffix,omitempty"`
	HeadroomUrl             string          `json:"headroomUrl"`
	// HeadroomEnabled is the master switch for in-flight compression. It is
	// separate from HeadroomUrl because the URL has a default the panel fills
	// in, so "a URL exists" cannot stand in for "the operator turned this on".
	// Off by default: an unconfigured proxy must not be a slow path on every
	// request.
	HeadroomEnabled      bool `json:"headroomEnabled"`
	HeadroomCodeAware    bool `json:"headroomCodeAware"`
	HeadroomKompress     bool `json:"headroomKompress"`
	HeadroomTimeoutMs    int  `json:"headroomTimeoutMs"`
	SemanticCacheEnabled bool `json:"semanticCacheEnabled"`
	// ProviderMaxConcurrency caps how many requests may be in flight to one
	// provider account at a time (the resilience admission gate). Zero or a
	// negative value falls back to the built-in default.
	ProviderMaxConcurrency int `json:"providerMaxConcurrency,omitempty"`
	// ProviderMaxQueue bounds how many requests may wait for an account slot
	// before the gate refuses with 503. Zero or negative falls back to the
	// built-in default.
	ProviderMaxQueue int `json:"providerMaxQueue,omitempty"`
	// Watermark footer appended to every chat-completion response (r1:
	// /v1/chat/completions only). Empty text disables the footer.
	WatermarkEnabled bool   `json:"watermarkEnabled"`
	WatermarkText    string `json:"watermarkText"`
	// WatermarkStripProviders removes a recognised upstream provider footer
	// from the end of message.content before the 9RouterX footer is injected.
	// Defaults to WatermarkEnabled when the key is absent.
	WatermarkStripProviders bool `json:"watermarkStripProviders"`
	// WatermarkStripTexts extends the provider-footer allowlist with exact
	// texts or patterns (the "*Generated with ...*" placeholder form). Only
	// matching footer lines are removed; the configured 9RouterX footer is
	// never stripped.
	WatermarkStripTexts     []string `json:"watermarkStripTexts,omitempty"`
	SemanticCacheTTL        int      `json:"semanticCacheTTL,omitempty"`
	SemanticCacheMaxEntries int      `json:"semanticCacheMaxEntries,omitempty"`
	// ComboCapabilityGrouping (A8) auto-groups the combo model picker by model
	// capability (vision / reasoning / general) instead of by provider. Off by
	// default: an existing install keeps the provider grouping it is used to.
	ComboCapabilityGrouping bool `json:"comboCapabilityGrouping"`
	// StatuslineEnabled (B5) serves the lightweight GET /api/statusline JSON
	// (today's usage per provider/model/cost) for statusline integrations such
	// as Claude Code / OpenCode. Off by default: an operator who never turned it
	// on gets no new route at all, and it sits behind dashboard session auth so
	// it is never publicly reachable.
	StatuslineEnabled bool `json:"statuslineEnabled"`
	// QuotaWaitEnabled (B2) turns on backpressure when every connection in a
	// combo is quota-exhausted: hold the request until the earliest known reset
	// (bounded by QuotaWaitMaxSeconds) and retry, instead of returning 429
	// immediately. Off by default = fail-fast, byte-identical to the historical
	// combo-exhaustion path.
	QuotaWaitEnabled bool `json:"quotaWaitEnabled"`
	// QuotaWaitMaxSeconds caps how long quota-wait holds a request before
	// giving up and returning 429. Zero or negative falls back to 60s. Only
	// read when QuotaWaitEnabled is true.
	QuotaWaitMaxSeconds int `json:"quotaWaitMaxSeconds,omitempty"`
	// ContextWindowFallbackEnabled (B7) reroutes a combo to the first candidate
	// whose context window fits the estimated request size (chars/4), when the
	// leading candidate would overflow. Off by default = never reroute, the
	// historical byte-identical combo order. Distinct from the F3 learned caps,
	// which clamp max_tokens rather than rerouting.
	ContextWindowFallbackEnabled bool `json:"contextWindowFallbackEnabled"`
	// WeightedCredentialScheduling (B8) draws connections proportionally to an
	// operator-assigned per-connection weight (data.scheduleWeight). Off by
	// default = the historical egalitarian priority order; weight 0 excludes a
	// connection from rotation; absent weight = egalitarian (weight 1).
	WeightedCredentialScheduling bool `json:"weightedCredentialScheduling"`
	// ReversibleCompaction (B10) makes the context squeezer reversible: instead
	// of permanently dropping a large tool output or file, the payload is parked
	// in a TTL store under a [9rx-ref:id] marker and a get_original_context(id)
	// tool call fetches the original bytes back. Off by default = the historical
	// permanent squeezer path, byte-identical.
	ReversibleCompaction bool `json:"reversibleCompaction"`
	AutoUpdate           bool `json:"autoUpdate"`
	// UpdateCheckEnabled governs the version CHECK (the dashboard banner and
	// the background freshness ticker), not the install. Default ON — a fresh
	// install learns about releases unless the operator opts out. Distinct
	// from AutoUpdate above, which keeps governing the pre-existing
	// auto-APPLY flow (download + self-replace via PerformSelfUpdate).
	// Documented in docs/updater-contract.md.
	UpdateCheckEnabled bool `json:"updateCheckEnabled"`
	// ProxyHarvestDaemon, when enabled, runs the background proxy harvester.
	// Default OFF: it dials external feed hosts and probes proxies.
	ProxyHarvestEnabled        bool                            `json:"proxyHarvestEnabled,omitempty"`
	ProxyHarvestTarget         int                             `json:"proxyHarvestTarget,omitempty"`
	ProxyHarvestLoopMinutes    int                             `json:"proxyHarvestLoopMinutes,omitempty"`
	FallbackStrategy           string                          `json:"fallbackStrategy,omitempty"`
	StickyRoundRobinLimit      int                             `json:"stickyRoundRobinLimit,omitempty"`
	ForceFallback              bool                            `json:"forceFallback,omitempty"`
	ComboStrategy              string                          `json:"comboStrategy,omitempty"`
	ComboStickyRoundRobinLimit int                             `json:"comboStickyRoundRobinLimit,omitempty"`
	SeatAttemptBudgetMs        int                             `json:"seatAttemptBudgetMs,omitempty"`
	ComboStrategies            map[string]ComboStrategy        `json:"comboStrategies,omitempty"`
	ProviderStrategies         map[string]ProviderStrategy     `json:"providerStrategies,omitempty"`
	CapacityAdapter            map[string]CapacityAdapterEntry `json:"capacityAdapter,omitempty"`
	ProviderOverrides          map[string]ProviderOverrides    `json:"providerOverrides,omitempty"`
	EnableObservability        bool                            `json:"enableObservability"`
	ObservabilityMode          string                          `json:"observabilityMode,omitempty"`
	// DisablePayloadTruncation stores full request messages and response
	// content in new requestDetails rows. Default OFF: payloads stay truncated.
	DisablePayloadTruncation bool `json:"disablePayloadTruncation,omitempty"`
	RetentionDays            int  `json:"retentionDays,omitempty"`
	MaxRequestRecords        int  `json:"maxRequestRecords,omitempty"`
	// UsageHistoryRetentionDays bounds how far back the usage ledger is kept.
	// It is a separate knob from RetentionDays on purpose: that one governs
	// requestDetails, which is diagnostics nothing bills from, while this one
	// deletes billing rows. Folding them into one control would mean an operator
	// trimming a diagnostic log silently shortened their usage history — and
	// the two are wanted at different lengths, since a month of request bodies
	// is a lot of disk and a month of per-request counters is not.
	//
	// 0 means "keep forever", which is the default: the ledger is only pruned
	// when an operator asks for it. See usage_retention_ledger.go.
	UsageHistoryRetentionDays int                         `json:"usageHistoryRetentionDays,omitempty"`
	ProviderThinking          map[string]ProviderThinking `json:"providerThinking,omitempty"`
	// Uptime Kuma (or any Push-Monitor-compatible) heartbeat. Off by default:
	// an operator who has not configured a push URL must not have the gateway
	// dialling anything on a timer.
	UptimeKumaEnabled  bool   `json:"uptimeKumaEnabled,omitempty"`
	UptimeKumaPushURL  string `json:"uptimeKumaPushUrl,omitempty"`
	UptimeKumaInterval int    `json:"uptimeKumaInterval,omitempty"`
	// AllowPrivateProviderURLs is the operator's opt-in for dispatching chat
	// traffic to provider endpoints on private or loopback addresses (a
	// self-hosted vLLM on the LAN, an LM Studio on 127.0.0.1). Default false:
	// the dispatch guard refuses such URLs so a mistyped or malicious
	// connection baseUrl cannot turn the gateway into a probe of the network
	// it runs on. Cloud instance-metadata endpoints stay refused even when
	// this is on — see internal/proxy/dispatch_guard.go.
	AllowPrivateProviderURLs bool `json:"allowPrivateProviderURLs,omitempty"`
	// FASE 10.0 web-executor session pool: one switch per web-session
	// executor. They are grey-zone ToS surface and ship OFF, matching the
	// process-wide ENABLE_WEB_EXECUTORS gate; this is the per-provider layer
	// the dashboard's /api/webexec toggle writes. WebExecMaxReqPerMin bounds
	// the shared browser-session lane, so one ceiling covers all four.
	WebExecDeepSeekEnabled bool `json:"webExecDeepSeekEnabled,omitempty"`
	WebExecGeminiEnabled   bool `json:"webExecGeminiEnabled,omitempty"`
	WebExecChatGPTEnabled  bool `json:"webExecChatGPTEnabled,omitempty"`
	WebExecMuseEnabled     bool `json:"webExecMuseEnabled,omitempty"`
	WebExecMetaEnabled     bool `json:"webExecMetaEnabled,omitempty"`
	WebExecMusatEnabled    bool `json:"webExecMusatEnabled,omitempty"`
	WebExecMaxReqPerMin    int  `json:"webExecMaxReqPerMin,omitempty"`
	// FASE 10.3 model visibility: the GLOBAL hide list, a JSON array of model
	// patterns (exact, `prefix*`, `*suffix`) no API key is offered. "" hides
	// nothing. The per-key lists live in apiKeys.hiddenModels; the two are
	// unioned by the chat filter.
	HiddenModels string `json:"hiddenModels,omitempty"`
	// FreemilkEnabled is the dashboard switch for the FreeMilk lane.
	// FREEMILK_ENABLED only seeds it when the key was never stored.
	FreemilkEnabled bool `json:"freemilkEnabled"`
}

// ProviderThinking is one provider's operator reasoning override, mirroring
// upstream chatSettings.providerThinking (chatCore.js:117-131).
type ProviderThinking struct {
	Mode string `json:"mode"` // "on" | "off" | "auto" | a thinking level
}

// DefaultSettings returns fallback settings.
func DefaultSettings() *SettingsData {
	return &SettingsData{
		RTKEnabled:     true,
		RTKMode:        "simple",
		RTKIntensity:   "standard",
		RTKMaxLines:    250,
		RTKMaxChars:    10 * 1024 * 1024,
		RTKDeduplicate: true,
		RTKCategories: map[string]bool{
			"git":     true,
			"build":   true,
			"test":    true,
			"package": true,
			"docker":  true,
			"system":  true,
		},
		RTKRawRetention:         "never",
		CavemanEnabled:          false,
		CavemanMode:             "simple",
		CavemanLevel:            "full",
		CavemanAutoClarity:      true,
		CavemanLanguage:         "en",
		CavemanInputMode:        false,
		CavemanPreserveKeywords: "",
		FreemilkEnabled:         false,
		PonytailEnabled:         false,
		PonytailLevel:           "full",
		ADHDEnabled:             false,
		ADHDLevel:               "full",
		SystemPromptEnabled:     false,
		SystemPromptPrefix:      "",
		SystemPromptSuffix:      "",
		HeadroomUrl:             "http://localhost:8787",
		HeadroomKompress:        true,
		HeadroomTimeoutMs:       3000,
		SemanticCacheEnabled:    false,
		ProviderMaxConcurrency:  DefaultProviderMaxConcurrency,
		ProviderMaxQueue:        DefaultProviderMaxQueue,
		WatermarkEnabled:        true,
		WatermarkText:           "Support & Join our community :\n9RouterX - https://yanstd888.github.io/9routerx/\nTelegram - https://t.me/aiclub_id",
		WatermarkStripProviders: true,
		SemanticCacheTTL:        1440,
		SemanticCacheMaxEntries: 1000,
		AutoUpdate:              false,
		UpdateCheckEnabled:      true,
		WebExecMaxReqPerMin:     20,
		CapacityAdapter: map[string]CapacityAdapterEntry{
			"vision":     {Enabled: true, RoundRobin: false, Models: []string{}},
			"pdf":        {Enabled: false, RoundRobin: false, Models: []string{}},
			"audioInput": {Enabled: true, RoundRobin: false, Models: []string{}},
			"videoInput": {Enabled: false, RoundRobin: false, Models: []string{}},
		},
	}
}

// GetSettings reads settings row id = 1 from SQLite settings table.
//
// The row is always read, so the answer is never stale. The parsed value is
// reused when the row content is unchanged: the thinking pass reads the
// providerThinking override on every request, and parsing the blob plus
// rebuilding the maps is about half of the read (measured 94.5 µs and 53
// allocations for the whole read, of which the point query is 47 µs).
//
// A read that fails is an error, not a row of defaults: a transient database
// failure would otherwise silently turn the operator's settings off for the
// length of the failure — the prompt compression back on, the reasoning
// override gone — and nothing would say so. A row that does not exist yet is
// not a failure: that is a fresh install.
func (r *Repo) GetSettings() (*SettingsData, error) {
	return r.GetSettingsContext(context.Background())
}

// GetSettingsContext is the deadline-aware variant of GetSettings.
func (r *Repo) GetSettingsContext(ctx context.Context) (*SettingsData, error) {
	var rawData string
	err := r.db.QueryRowContext(ctx, `SELECT data FROM settings WHERE id = 1`).Scan(&rawData)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return DefaultSettings(), nil
		}
		return nil, fmt.Errorf("get settings: %w", err)
	}
	if c := r.settingsCache.Load(); c != nil && c.raw == rawData {
		return cloneSettings(c.value), nil
	}
	s, ok := parseSettings(rawData)
	if !ok {
		return nil, errors.New("parse settings: the stored settings row is not readable")
	}
	r.settingsCache.Store(&cachedSettings{raw: rawData, value: s})
	return cloneSettings(s), nil
}

// cloneSettings copies the settings struct so a caller that replaces a field
// cannot poison the cached value. The maps are copied too: the cache holds
// the one parsed row, and a caller that writes into a map it was handed would
// otherwise change the answer every other reader sees.
func cloneSettings(s *SettingsData) *SettingsData {
	if s == nil {
		return nil
	}
	out := *s
	out.RTKCategories = cloneBoolMap(s.RTKCategories)
	out.RTKFilters = cloneBoolMap(s.RTKFilters)
	out.ComboStrategies = cloneComboStrategies(s.ComboStrategies)
	out.ProviderStrategies = cloneProviderStrategies(s.ProviderStrategies)
	out.CapacityAdapter = cloneCapacityAdapters(s.CapacityAdapter)
	out.ProviderOverrides = cloneProviderOverrides(s.ProviderOverrides)
	out.ProviderThinking = cloneProviderThinking(s.ProviderThinking)
	return &out
}

func cloneBoolMap(m map[string]bool) map[string]bool {
	if m == nil {
		return nil
	}
	out := make(map[string]bool, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func cloneComboStrategies(m map[string]ComboStrategy) map[string]ComboStrategy {
	if m == nil {
		return nil
	}
	out := make(map[string]ComboStrategy, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func cloneProviderStrategies(m map[string]ProviderStrategy) map[string]ProviderStrategy {
	if m == nil {
		return nil
	}
	out := make(map[string]ProviderStrategy, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func cloneCapacityAdapters(m map[string]CapacityAdapterEntry) map[string]CapacityAdapterEntry {
	if m == nil {
		return nil
	}
	out := make(map[string]CapacityAdapterEntry, len(m))
	for k, v := range m {
		v.Models = append([]string(nil), v.Models...)
		out[k] = v
	}
	return out
}

func cloneProviderOverrides(m map[string]ProviderOverrides) map[string]ProviderOverrides {
	if m == nil {
		return nil
	}
	out := make(map[string]ProviderOverrides, len(m))
	for k, v := range m {
		v.Headers = cloneStringMap(v.Headers)
		out[k] = v
	}
	return out
}

func cloneStringMap(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func cloneProviderThinking(m map[string]ProviderThinking) map[string]ProviderThinking {
	if m == nil {
		return nil
	}
	out := make(map[string]ProviderThinking, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// settingsInt coerces a settings value to a non-negative int, treating a
// missing or wrongly-typed entry as unset. The blob is hand-editable through
// the backup import, so a string where a number belongs is a real input.
// settingsInt reads a positive integer setting, clamped to math.MaxInt32 (L-09):
// values above 2^31 wrapped negative when converted to int32 downstream.
func settingsInt(v any) int {
	const maxInt32 = math.MaxInt32
	switch t := v.(type) {
	case float64:
		if t > 0 {
			if t > maxInt32 {
				return maxInt32
			}
			return int(t)
		}
	case int:
		if t > 0 {
			if t > maxInt32 {
				return maxInt32
			}
			return t
		}
	}
	return 0
}

// maxWatermarkStripTexts bounds the operator-provided footer allowlist. Each
// entry is matched against a short trailing line, so a huge list or huge entry
// only slows every response without adding a real watermark.
const (
	maxWatermarkStripTexts     = 100
	maxWatermarkStripTextEntry = 500
)

// settingsStringList coerces a decoded JSON value into a bounded list of
// non-empty strings. The settings blob is hand-editable, so wrong types and
// oversized entries are expected input.
func settingsStringList(v any) []string {
	var entries []string
	switch t := v.(type) {
	case []string:
		entries = t
	case []any:
		for _, e := range t {
			if s, ok := e.(string); ok {
				entries = append(entries, s)
			}
		}
	default:
		return nil
	}
	out := make([]string, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	for _, s := range entries {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		if len(s) > maxWatermarkStripTextEntry {
			s = s[:maxWatermarkStripTextEntry]
		}
		seen[s] = true
		out = append(out, s)
		if len(out) == maxWatermarkStripTexts {
			break
		}
	}
	return out
}

// stringMap coerces a decoded JSON value into map[string]string, skipping
// anything that is not a string. The settings blob is hand-editable through
// the backup import, so a wrong type there is a real input, not a bug to
// panic on.
func stringMap(v any) map[string]string {
	raw, ok := v.(map[string]any)
	if !ok || len(raw) == 0 {
		return nil
	}
	out := make(map[string]string, len(raw))
	for k, val := range raw {
		s, ok := val.(string)
		if !ok {
			continue
		}
		out[k] = s
	}
	return out
}
