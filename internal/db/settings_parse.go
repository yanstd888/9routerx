// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package db

import (
	json "encoding/json/v2"
	"github.com/yanstd888/9routerx/internal/handlerutil"
)

// parseSettings parses the settings row. The bool is false when the blob is
// not readable.
//
// The row is one JSON blob with one section per feature, so the work is split
// into one function per section: a single function with sixty conditionals
// hides the field a section forgot to read.
func parseSettings(rawData string) (*SettingsData, bool) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(rawData), &raw); err != nil {
		return nil, false
	}

	s := DefaultSettings()
	applyRTKSettings(s, raw)
	applyPromptSettings(s, raw)
	applyHeadroomSettings(s, raw)
	applyCacheSettings(s, raw)
	applyObservabilitySettings(s, raw)
	applyFallbackSettings(s, raw)
	applyComboStrategies(s, raw)
	applyProviderStrategies(s, raw)
	applyProviderThinking(s, raw)
	applyCapacityAdapters(s, raw)
	applyProviderOverrides(s, raw)
	applySeatAttemptBudget(s, raw)
	applyDispatchGuardSettings(s, raw)
	applyWebExecSettings(s, raw)
	applyProxyHarvestSettings(s, raw)
	applyUptimeKumaSettings(s, raw)
	applyHiddenModelsSettings(s, raw)
	return s, true
}

// applyUptimeKumaSettings reads the push-heartbeat switches. The heartbeat
// loop reads these fields back off SettingsData, so a key that is not parsed
// here could never switch the heartbeat on however it was stored; absent or
// wrongly typed keeps the shipped OFF default and the 60 s loop interval.
func applyUptimeKumaSettings(s *SettingsData, raw map[string]any) {
	if v, ok := raw["uptimeKumaEnabled"].(bool); ok {
		s.UptimeKumaEnabled = v
	}
	if v, ok := raw["uptimeKumaPushUrl"].(string); ok {
		s.UptimeKumaPushURL = v
	}
	if v, ok := raw["uptimeKumaInterval"].(float64); ok && v > 0 {
		s.UptimeKumaInterval = int(v)
	}
}

// applyHiddenModelsSettings reads the FASE 10.3 global model hide list. The
// value is carried verbatim (the chat filter parses the JSON array itself, so
// one malformed write hides nothing rather than failing the read); absent or
// wrongly typed means "" — hide nothing.
func applyHiddenModelsSettings(s *SettingsData, raw map[string]any) {
	if v, ok := raw["hiddenModels"].(string); ok {
		s.HiddenModels = v
	}
}

// applyWebExecSettings reads the FASE 10.0 web-executor session-pool switches.
// Absent or wrongly typed means the default: the executors are grey-zone ToS
// surface and ship OFF, so a hand-edited settings blob must never widen them
// by accident. The rate ceiling only takes a positive value; the default (20)
// covers everything else.
func applyWebExecSettings(s *SettingsData, raw map[string]any) {
	if v, ok := raw["webExecDeepSeekEnabled"].(bool); ok {
		s.WebExecDeepSeekEnabled = v
	}
	if v, ok := raw["webExecGeminiEnabled"].(bool); ok {
		s.WebExecGeminiEnabled = v
	}
	if v, ok := raw["webExecChatGPTEnabled"].(bool); ok {
		s.WebExecChatGPTEnabled = v
	}
	if v, ok := raw["webExecMuseEnabled"].(bool); ok {
		s.WebExecMuseEnabled = v
	}
	if v, ok := raw["webExecMetaEnabled"].(bool); ok {
		s.WebExecMetaEnabled = v
	}
	if v, ok := raw["webExecMusatEnabled"].(bool); ok {
		s.WebExecMusatEnabled = v
	}
	if v, ok := raw["webExecMaxReqPerMin"].(float64); ok && v > 0 {
		s.WebExecMaxReqPerMin = int(v)
	}
}

// applyProxyHarvestSettings reads the proxy-harvester daemon switches. Absent
// or wrongly typed means the default: the daemon dials external feeds, so it
// ships OFF. Zero is not an instruction either — a target of 0 is inert and a
// loop interval of 0 would make time.NewTicker panic at boot.
func applyProxyHarvestSettings(s *SettingsData, raw map[string]any) {
	if v, ok := raw["proxyHarvestEnabled"].(bool); ok {
		s.ProxyHarvestEnabled = v
	}
	if v, ok := raw["proxyHarvestTarget"].(float64); ok && v > 0 {
		s.ProxyHarvestTarget = int(v)
	}
	if v, ok := raw["proxyHarvestLoopMinutes"].(float64); ok && v >= 1 {
		s.ProxyHarvestLoopMinutes = int(v)
	}
}

// applyDispatchGuardSettings reads the SSRF dispatch-guard opt-in. Absent or
// wrongly typed means the default (false): a hand-edited settings blob must
// never widen the dispatch guard by accident.
func applyDispatchGuardSettings(s *SettingsData, raw map[string]any) {
	if v, ok := raw["allowPrivateProviderURLs"].(bool); ok {
		s.AllowPrivateProviderURLs = v
	}
}

func applySeatAttemptBudget(s *SettingsData, raw map[string]any) {
	if sab, ok := raw["seatAttemptBudgetMs"].(float64); ok && sab >= 0 {
		s.SeatAttemptBudgetMs = int(sab)
	}
}

func applyRTKSettings(s *SettingsData, raw map[string]any) {
	if v, ok := raw["rtkEnabled"].(bool); ok {
		s.RTKEnabled = v
	}
	if v := handlerutil.GetString(raw, "rtkMode"); v != "" {
		s.RTKMode = v
	}
	if v := handlerutil.GetString(raw, "rtkIntensity"); v != "" {
		s.RTKIntensity = v
	}
	if v, ok := raw["rtkMaxLines"].(float64); ok && v > 0 {
		s.RTKMaxLines = int(v)
	}
	if v, ok := raw["rtkMaxChars"].(float64); ok && v > 0 {
		s.RTKMaxChars = int(v)
	}
	if v, ok := raw["rtkDeduplicate"].(bool); ok {
		s.RTKDeduplicate = v
	}
	if cats, ok := raw["rtkCategories"].(map[string]any); ok {
		s.RTKCategories = make(map[string]bool, len(cats))
		for k, cv := range cats {
			if b, ok := cv.(bool); ok {
				s.RTKCategories[k] = b
			}
		}
	}
	if filts, ok := raw["rtkFilters"].(map[string]any); ok {
		s.RTKFilters = make(map[string]bool, len(filts))
		for k, fv := range filts {
			if b, ok := fv.(bool); ok {
				s.RTKFilters[k] = b
			}
		}
	}
	if v := handlerutil.GetString(raw, "rtkRawRetention"); v != "" {
		s.RTKRawRetention = v
	}
}

func applyPromptSettings(s *SettingsData, raw map[string]any) {
	if v, ok := raw["cavemanEnabled"].(bool); ok {
		s.CavemanEnabled = v
	}
	if v := handlerutil.GetString(raw, "cavemanMode"); v != "" {
		s.CavemanMode = v
	}
	if lvl := handlerutil.GetString(raw, "cavemanLevel"); lvl != "" {
		s.CavemanLevel = lvl
	}
	if v, ok := raw["cavemanAutoClarity"].(bool); ok {
		s.CavemanAutoClarity = v
	}
	if v := handlerutil.GetString(raw, "cavemanLanguage"); v != "" {
		s.CavemanLanguage = v
	}
	if v, ok := raw["cavemanInputMode"].(bool); ok {
		s.CavemanInputMode = v
	}
	if v := handlerutil.GetString(raw, "cavemanPreserveKeywords"); v != "" {
		s.CavemanPreserveKeywords = v
	}
	if v, ok := raw["freemilkEnabled"].(bool); ok {
		s.FreemilkEnabled = v
	}
	if v, ok := raw["ponytailEnabled"].(bool); ok {
		s.PonytailEnabled = v
	}
	if lvl := handlerutil.GetString(raw, "ponytailLevel"); lvl != "" {
		s.PonytailLevel = lvl
	}
	if v, ok := raw["adhdEnabled"].(bool); ok {
		s.ADHDEnabled = v
	}
	if lvl := handlerutil.GetString(raw, "adhdLevel"); lvl != "" {
		s.ADHDLevel = lvl
	}
	if lvl := handlerutil.GetString(raw, "antislopLevel"); lvl != "" {
		s.AntislopLevel = lvl
	}
	if v, ok := raw["systemPromptEnabled"].(bool); ok {
		s.SystemPromptEnabled = v
	}
	if v := handlerutil.GetString(raw, "systemPromptPrefix"); v != "" {
		s.SystemPromptPrefix = v
	}
	if v := handlerutil.GetString(raw, "systemPromptSuffix"); v != "" {
		s.SystemPromptSuffix = v
	}
}

func applyHeadroomSettings(s *SettingsData, raw map[string]any) {
	if v := handlerutil.GetString(raw, "headroomUrl"); v != "" {
		s.HeadroomUrl = v
	}
	if v, ok := raw["headroomEnabled"].(bool); ok {
		s.HeadroomEnabled = v
	}
	if v, ok := raw["headroomCodeAware"].(bool); ok {
		s.HeadroomCodeAware = v
	}
	if v, ok := raw["headroomKompress"].(bool); ok {
		s.HeadroomKompress = v
	}
	if v, ok := raw["headroomTimeoutMs"].(float64); ok && v > 0 {
		s.HeadroomTimeoutMs = int(v)
	}
}

func applyCacheSettings(s *SettingsData, raw map[string]any) {
	if v, ok := raw["semanticCacheEnabled"].(bool); ok {
		s.SemanticCacheEnabled = v
	}
	// Provider admission gate bounds: a positive value wins, anything else
	// (absent, zero, wrong type) leaves the shipped default in place.
	if v := settingsInt(raw["providerMaxConcurrency"]); v > 0 {
		s.ProviderMaxConcurrency = v
	}
	if v := settingsInt(raw["providerMaxQueue"]); v > 0 {
		s.ProviderMaxQueue = v
	}
	if v, ok := raw["watermarkEnabled"].(bool); ok {
		s.WatermarkEnabled = v
	}
	if v, ok := raw["watermarkText"].(string); ok {
		s.WatermarkText = v
	}
	// watermarkStripProviders follows watermarkEnabled unless the operator set
	// the key explicitly: an install that never touched it strips provider
	// footers whenever the watermark runs.
	s.WatermarkStripProviders = s.WatermarkEnabled
	if v, ok := raw["watermarkStripProviders"].(bool); ok {
		s.WatermarkStripProviders = v
	}
	s.WatermarkStripTexts = settingsStringList(raw["watermarkStripTexts"])
	if v, ok := raw["semanticCacheTTL"].(float64); ok && v > 0 {
		s.SemanticCacheTTL = int(v)
	}
	if v, ok := raw["semanticCacheMaxEntries"].(float64); ok && v > 0 {
		s.SemanticCacheMaxEntries = int(v)
	}
	if v, ok := raw["comboCapabilityGrouping"].(bool); ok {
		s.ComboCapabilityGrouping = v
	}
	if v, ok := raw["quotaWaitEnabled"].(bool); ok {
		s.QuotaWaitEnabled = v
	}
	if v, ok := raw["quotaWaitMaxSeconds"].(float64); ok && v > 0 {
		s.QuotaWaitMaxSeconds = int(v)
	}
	if v, ok := raw["reversibleCompaction"].(bool); ok {
		s.ReversibleCompaction = v
	}
	if v, ok := raw["statuslineEnabled"].(bool); ok {
		s.StatuslineEnabled = v
	}
	if v, ok := raw["weightedCredentialScheduling"].(bool); ok {
		s.WeightedCredentialScheduling = v
	}
	if v, ok := raw["contextWindowFallbackEnabled"].(bool); ok {
		s.ContextWindowFallbackEnabled = v
	}
	if v, ok := raw["autoUpdate"].(bool); ok {
		s.AutoUpdate = v
	}
	// Absent means the default (ON): an install that has never written the key
	// still checks for releases. Only an explicit false turns the check off.
	if v, ok := raw["updateCheckEnabled"].(bool); ok {
		s.UpdateCheckEnabled = v
	}
}

func applyObservabilitySettings(s *SettingsData, raw map[string]any) {
	if v, ok := raw["enableObservability"].(bool); ok {
		s.EnableObservability = v
	}
	if v := handlerutil.GetString(raw, "observabilityMode"); v != "" {
		s.ObservabilityMode = v
	}
	if v, ok := raw["disablePayloadTruncation"].(bool); ok {
		s.DisablePayloadTruncation = v
	}
	if v := settingsInt(raw["retentionDays"]); v >= 0 && raw["retentionDays"] != nil {
		s.RetentionDays = v
	}
	if v := settingsInt(raw["maxRequestRecords"]); v > 0 {
		s.MaxRequestRecords = v
	}
	// The ledger window. Explicit 0 means "keep forever" and is the default, so
	// the value is only taken when the key is actually present — a missing key
	// must not read as an instruction to prune at zero days.
	if _, present := raw["usageHistoryRetentionDays"]; present {
		s.UsageHistoryRetentionDays = settingsInt(raw["usageHistoryRetentionDays"])
	}
}

func applyFallbackSettings(s *SettingsData, raw map[string]any) {
	if fs := handlerutil.GetString(raw, "fallbackStrategy"); fs != "" {
		s.FallbackStrategy = fs
	}
	if v, ok := raw["stickyRoundRobinLimit"].(float64); ok && v > 0 {
		s.StickyRoundRobinLimit = int(v)
	}
	if v, ok := raw["forceFallback"].(bool); ok {
		s.ForceFallback = v
	}
	if cs := handlerutil.GetString(raw, "comboStrategy"); cs != "" {
		s.ComboStrategy = cs
	}
	if v, ok := raw["comboStickyRoundRobinLimit"].(float64); ok && v > 0 {
		s.ComboStickyRoundRobinLimit = int(v)
	}
}
