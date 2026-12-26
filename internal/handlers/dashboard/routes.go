// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/freeresilience"
	"github.com/yanstd888/9routerx/internal/handlers/shared"
	"github.com/yanstd888/9routerx/internal/middleware"
	"github.com/yanstd888/9routerx/internal/modelhealth"
	"github.com/yanstd888/9routerx/internal/observ"
	"github.com/yanstd888/9routerx/internal/proxyprobe"
	"github.com/yanstd888/9routerx/internal/resilience"
	"github.com/yanstd888/9routerx/internal/semanticcache"
	"github.com/yanstd888/9routerx/internal/webexec"
)

// Default probe URLs for proxy pool health checks.
const (
	DefaultPrimaryProbeURL   = proxyprobe.DefaultPrimaryProbeURL
	DefaultSecondaryProbeURL = proxyprobe.DefaultSecondaryProbeURL
)

// DashboardHandler handles dashboard REST API endpoints.
type DashboardHandler struct {
	Repo              *db.Repo
	PrimaryProbeURL   string
	SecondaryProbeURL string
	TokenSaver        *shared.TokenSaverConfig
	SemanticCache     *semanticcache.Cache
	// Resilience is the provider-level admission control the data plane
	// consults. Held here so the dashboard reports the same layer a request was
	// judged against rather than a second estimate that can drift from it. Nil
	// when the handler was built outside a boot (tests, tooling).
	Resilience *resilience.Controller
	// Limiter is the process-wide rate limiter, shared with the data plane so the
	// dashboard reports the same provider windows the dispatch gate enforces. It
	// is optional: a handler built outside a boot (tests, tooling) has none, and
	// the live usage fields then read zero rather than being invented.
	Limiter *middleware.RateLimiter
	// jailbreakImport fetches prompt collections from GitHub for the preset
	// library. Nil means the production importer; a test points it at an
	// httptest server.
	jailbreakImport *jailbreakImporter
	// ModelHealth is the automatic model-health loop. It is optional for the
	// same reason Limiter is: a handler built outside a boot has none, and the
	// operator-action recording the disabled-models write performs is skipped
	// rather than invented. Wiring it matters — without it a model the operator
	// re-enables stays marked scheduler-owned, so the loop either refuses to
	// disable it again or silently re-enables it on the next good probe.
	//
	// It is read per request rather than snapshotted: the router is built
	// before the app's OnStart hook starts the scheduler, so a handler that
	// captured the loop at construction would hold nil in production and
	// record nothing.
	ModelHealth *modelhealth.Loop
	// WebExec is the FASE 10.0 web-executor health runner (session pool +
	// 15-minute validation pass). Optional like ModelHealth: a handler built
	// outside a boot falls back to webexec.ActiveRunner, and when neither
	// exists the status endpoint reports the settings switches while the test
	// endpoint answers 503 rather than inventing health state.
	WebExec *webexec.HealthRunner
	// FreeResilience is the free-tier resilience suite's tracker — the same
	// instance the request path records into and the fallback chain reads.
	// Held here so the health panel reports what the chain would act on.
	// Nil when the handler was built outside a boot.
	FreeResilience *freeresilience.Tracker
}

// NewDashboardHandler initializes a DashboardHandler with the provided Repo.
func NewDashboardHandler(repo *db.Repo, ts ...*shared.TokenSaverConfig) *DashboardHandler {
	h := &DashboardHandler{
		Repo:              repo,
		PrimaryProbeURL:   DefaultPrimaryProbeURL,
		SecondaryProbeURL: DefaultSecondaryProbeURL,
	}
	if len(ts) > 0 && ts[0] != nil {
		h.TokenSaver = ts[0]
	}
	return h
}

// importer returns the configured GitHub importer, or the production one.
func (h *DashboardHandler) importer() *jailbreakImporter {
	if h.jailbreakImport != nil {
		return h.jailbreakImport
	}
	return defaultJailbreakImporter
}

// getURLParam retrieves a route parameter from Chi URLParam or standard PathValue.
func getURLParam(r *http.Request, key string) string {
	if v := chi.URLParam(r, key); v != "" {
		return v
	}
	if key == "key" {
		if v := chi.URLParam(r, "*"); v != "" {
			return v
		}
	}
	return r.PathValue(key)
}

// RegisterRoutes registers all dashboard REST endpoints under /api on the router.
func RegisterRoutes(r chi.Router, h *DashboardHandler) {
	r.Route("/api", func(r chi.Router) {
		// Connections
		r.Get("/connections", h.HandleGetConnections)
		r.Post("/connections", h.HandleCreateConnection)
		r.Put("/connections/{id}", h.HandleUpdateConnection)
		r.Put("/providers/{id}", h.HandleUpdateConnection)
		r.Delete("/connections/{id}", h.HandleDeleteConnection)
		r.Delete("/providers/{id}", h.HandleDeleteConnection)
		r.Post("/connections/{id}/test", h.HandleTestConnection)
		r.Post("/providers/{id}/test", h.HandleTestConnection)
		r.Get("/providers/{id}/models", h.HandleGetConnectionModels)
		r.Get("/providers/{id}/export-keys", h.HandleExportProviderKeys)
		// Bulk removal for the rows the import path writes; the single-row form
		// stays at DELETE /models/custom/{key}.
		r.Delete("/providers/{id}/models", h.HandleDeleteProviderModels)
		r.Get("/providers/{id}/overrides", h.HandleGetProviderOverrides)
		r.Put("/providers/{id}/overrides", h.HandleSaveProviderOverrides)
		r.Post("/providers/validate", h.HandleValidateProvider)
		// The provider registry is the single source of truth for the dashboard's
		// catalog (category, icon, colour, auth type, service kinds), so the SPA
		// fetches it instead of shipping a second copy that can drift.
		r.Get("/providers/catalog", h.HandleGetProviderCatalog)

		// Provider Nodes (Custom Endpoints)
		r.Get("/provider-nodes", h.HandleGetProviderNodes)
		r.Post("/provider-nodes", h.HandleCreateProviderNode)
		r.Put("/provider-nodes/{id}", h.HandleUpdateProviderNode)
		r.Post("/provider-nodes/validate", h.HandleValidateProviderNode)
		r.Delete("/provider-nodes/{id}", h.HandleDeleteProviderNode)
		// Per-node capacity limits (docs/provider-limits-plan.md). The GET list
		// above carries them too; these two write the policy and lift a spent
		// token quota without touching the history the analytics reads.
		r.Put("/provider-nodes/{id}/limits", h.HandleUpdateProviderNodeLimits)
		r.Post("/provider-nodes/{id}/quota/reset", h.HandleResetProviderNodeQuota)

		// Combos
		r.Get("/combos", h.HandleGetCombos)
		r.Post("/combos", h.HandleCreateCombo)
		r.Post("/combos/auto-free", h.HandleAutoFreeCombo)
		r.Post("/combos/auto-family", h.HandleAutoFamilyCombos)
		r.Post("/combos/auto-intelligence", h.HandleAutoIntelligenceCombo)
		r.Get("/combos/presets", h.HandleGetComboPresets)
		r.Post("/combos/presets", h.HandleCreateComboPresets)
		r.Put("/combos/{id}", h.HandleUpdateCombo)
		// Smart select combo: dry-run a rule list, and apply every combo's rules
		// on demand. The automatic half runs on each model write.
		r.Post("/combos/reconcile", h.HandleReconcileSmartCombos)
		r.Post("/combos/{id}/smart/preview", h.HandleComboSmartPreview)
		r.Post("/combos/{id}/smart/load", h.HandleComboSmartLoad)
		r.Get("/models/meta", h.HandleGetModelMeta)
		r.Delete("/combos/{id}", h.HandleDeleteCombo)

		// Proxy Pools
		r.Get("/proxy-pools", h.HandleGetProxyPools)
		r.Post("/proxy-pools", h.HandleCreateProxyPool)
		r.Put("/proxy-pools/{id}", h.HandleUpdateProxyPool)
		r.Delete("/proxy-pools/{id}", h.HandleDeleteProxyPool)
		r.Post("/proxy-pools/{id}/test", h.HandleTestProxyPool)
		// N14: bulk ingest + probe (mirrored in the real router — a route
		// added to one table alone 404s on the other).
		r.Post("/proxy-pools/{id}/harvest", h.HandleHarvestProxyPool)
		// N18b: the model comparison arena (mirrored in the real router).
		r.Post("/arena/run", h.HandleArenaRun)
		// B/C: generic web-login + profile reset (mirrored in the real router).
		r.Post("/providers/{id}/browser-login", h.HandleProviderWebBrowserLogin)
		r.Post("/providers/{id}/import-chrome", h.HandleProviderWebImportChrome)
		r.Post("/providers/{id}/reset-profile", h.HandleProviderResetProfile)

		// API Keys
		r.Get("/keys", h.HandleGetApiKeys)
		r.Post("/keys", h.HandleCreateApiKey)
		r.Delete("/keys/{id}", h.HandleDeleteApiKey)
		r.Put("/keys/{id}/toggle", h.HandleToggleApiKey)
		r.Post("/keys/{id}/rotate", h.HandleRotateApiKey)
		r.Get("/keys/{id}/models", h.HandleGetApiKeyModels)
		r.Put("/keys/{id}/models", h.HandleSetApiKeyModels)
		// FASE 10.3 model visibility: the per-key hide list. One segment beside
		// the allowlist routes, same id param, different column.
		r.Get("/keys/{id}/hidden-models", h.HandleGetApiKeyHiddenModels)
		r.Put("/keys/{id}/hidden-models", h.HandleSetApiKeyHiddenModels)
		r.Put("/keys/{id}", h.HandleUpdateApiKey)

		// F-3 Plans: reusable policy templates the keys inherit from.
		r.Get("/plans", h.HandleListPlans)
		r.Post("/plans", h.HandleCreatePlan)
		r.Get("/plans/{id}", h.HandleGetPlan)
		r.Put("/plans/{id}", h.HandleUpdatePlan)
		r.Delete("/plans/{id}", h.HandleDeletePlan)
		r.Post("/plans/{id}/apply-keys", h.HandleApplyPlanToKeys)
		r.Get("/settings/history", h.HandleGetSettingsHistory)
		r.Post("/settings/history/{id}/rollback", h.HandleRollbackSettingsKey)
		r.Post("/cli-tools/connect", h.HandleConnectClient)
		r.Get("/plans/{id}/keys", h.HandlePlanKeys)

		// Teams: tenant cost centers (OmniRoute port) and the per-key billing
		// attribution their usage reports read.
		r.Get("/teams", h.HandleListTeams)
		r.Post("/teams", h.HandleCreateTeam)
		r.Put("/teams/{id}", h.HandleUpdateTeam)
		r.Delete("/teams/{id}", h.HandleArchiveTeam)
		r.Get("/teams/{id}/usage", h.HandleTeamUsage)
		r.Put("/keys/{id}/billing-team", h.HandleSetApiKeyBillingTeam)

		// F-5 Credential vault: status and master-key rotation.
		r.Get("/vault/status", h.HandleGetVaultStatus)
		r.Post("/vault/rotate", h.HandleRotateVault)

		// FASE 10.0 Web executor session pool: per-provider status, switch and
		// manual health pass for the four web-session executors.
		r.Get("/webexec", h.HandleGetWebExec)
		r.Put("/webexec/{provider}/toggle", h.HandleToggleWebExec)
		r.Post("/webexec/{provider}/test", h.HandleTestWebExec)

		// Agent memory over the same session vault: list the stored sessions,
		// read the distilled memories, and run a distill on request.
		r.Get("/sessions", h.HandleSessions)
		r.Get("/sessions/memories", h.HandleSessionMemories)
		r.Post("/sessions/distill", h.HandleDistillSessions)

		// FASE 10.7 TLS stealth banner: the yellow compliance banner reads this
		// on load and while the flag is on it cannot be dismissed.
		r.Get("/tls-stealth/status", h.HandleGetTLSStealthStatus)

		r.Get("/metrics", observ.Handler().ServeHTTP)

		// Statusline (B5): mirrors the real-server mount in
		// SetupDashboardRoutes (under session auth) so a route added in one
		// place cannot 404 in the other.
		r.Get("/statusline", h.HandleGetStatusline)

		// Guardrails: policy CRUD and the audit log.
		r.Get("/guardrails/policies", h.HandleGetGuardrailPolicies)
		r.Post("/guardrails/policies", h.HandleCreateGuardrailPolicy)
		r.Put("/guardrails/policies/{id}", h.HandleUpdateGuardrailPolicy)
		r.Delete("/guardrails/policies/{id}", h.HandleDeleteGuardrailPolicy)
		r.Get("/guardrails/logs", h.HandleListGuardrailLogs)

		// Jailbreak: agent prompt presets library; per-model preset binding.
		r.Get("/jailbreak", h.HandleGetJailbreak)
		r.Put("/jailbreak", h.HandlePutJailbreak)
		r.Get("/jailbreak/presets", h.HandleListJailbreakPresets)
		r.Put("/jailbreak/presets", h.HandlePutJailbreakPreset)
		r.Delete("/jailbreak/presets/{id}", h.HandleDeleteJailbreakPreset)
		r.Post("/jailbreak/presets/{id}/duplicate", h.HandleDuplicateJailbreakPreset)
		r.Get("/jailbreak/models", h.HandleListJailbreakModels)
		r.Get("/jailbreak/models/catalog", h.HandleJailbreakModelCatalog)
		r.Put("/jailbreak/models", h.HandleSetJailbreakModel)
		r.Delete("/jailbreak/models", h.HandleDeleteJailbreakModel)
		r.Get("/jailbreak/excludes", h.HandleGetJailbreakExcludes)
		r.Put("/jailbreak/excludes", h.HandlePutJailbreakExcludes)
		r.Post("/jailbreak/import", h.HandleImportJailbreak)
		r.Post("/jailbreak/resolve", h.HandleExplainJailbreak)
		r.Get("/jailbreak/usage", h.HandleJailbreakUsage)
		r.Post("/jailbreak/preview", h.HandlePreviewJailbreak)
		r.Put("/jailbreak/presets/order", h.HandleReorderJailbreakPresets)
		r.Post("/jailbreak/presets/upload", h.HandleUploadJailbreakPreset)

		// Models
		r.Get("/models/available", h.HandleAvailableModels)
		r.Get("/models/custom", h.HandleGetCustomModels)
		r.Get("/models/caps", h.HandleGetModelCaps)
		r.Post("/models/custom", h.HandleSaveCustomModel)
		r.Delete("/models/custom/{key}", h.HandleDeleteCustomModel)
		r.Delete("/models/custom/*", h.HandleDeleteCustomModel)
		r.Get("/models/disabled", h.HandleGetDisabledModels)
		r.Put("/models/disabled/{provider}", h.HandleSaveDisabledModels)
		r.Post("/models/auto-disable", h.HandleAutoDisableModels)
		r.Get("/models/health", h.HandleGetModelHealth)
		r.Put("/models/health", h.HandleSaveModelHealth)

		// Settings
		r.Get("/settings", h.HandleGetSettings)
		r.Put("/settings", h.HandleUpdateSettings)
		r.Patch("/settings", h.HandleUpdateSettings)

		// Two-factor state for the signed-in dashboard user. Not admin-only:
		// every scope may inspect its own factor, and enroll/disable verify it.
		r.Get("/totp/status", h.HandleTOTPStatus)
		r.Post("/totp/enroll/start", h.HandleTOTPEnrollStart)
		r.Post("/totp/enroll/verify", h.HandleTOTPEnrollVerify)
		r.Post("/totp/disable", h.HandleTOTPDisable)
		r.Put("/settings/freemilk-toggle", h.HandleToggleFreeMilk)
		// Update check (banner) — mirrors the real-server mount in
		// SetupDashboardRoutes so a route added in one place cannot 404 in the other.
		r.Get("/update/check", h.HandleUpdateCheck)
		r.Get("/update/debug", h.HandleUpdateDebug)
		r.Get("/settings/database", h.HandleExportDatabase)
		r.Post("/settings/database", h.HandleImportDatabase)
		r.Get("/settings/database/stats", h.HandleGetDatabaseStats)
		r.Post("/settings/database/prune", h.HandlePruneDatabase)
		r.Post("/settings/database/prune-usage", h.HandlePruneUsageHistory)
		r.Post("/settings/database/vacuum", h.HandleVacuumDatabase)
		r.Post("/settings/proxy-test", h.HandleProxyTest)
		r.Post("/settings/currency/refresh", h.HandleRefreshCurrencyRates)

		// Token Saver Testing Benches
		r.Post("/tokensaver/rtk/test", h.HandleTestRTK)
		r.Post("/tokensaver/caveman/test", h.HandleTestCaveman)

		// Tunnel & Tailscale
		r.Get("/tunnel/status", h.HandleTunnelStatus)
		r.Post("/tunnel/enable", h.HandleTunnelEnable)
		r.Post("/tunnel/disable", h.HandleTunnelDisable)
		// Rewrites the tunnel's ingress rule to point at this gateway's own
		// origin. Separate from enable: an operator who moved the gateway to a
		// new port needs the rule fixed without tearing the tunnel down.
		r.Post("/tunnel/repair-origin", h.HandleTunnelRepairOrigin)
		r.Get("/tunnel/tailscale-check", h.HandleTailscaleCheck)
		// Installs the Tailscale CLI in place, so a bare server or container
		// no longer has to paste a `curl | sh` by hand to reach Funnel.
		r.Post("/tunnel/tailscale-install", h.HandleTailscaleInstall)
		r.Post("/tunnel/tailscale-enable", h.HandleTailscaleEnable)
		r.Post("/tunnel/tailscale-disable", h.HandleTailscaleDisable)
		// Usage & Quotas
		r.Get("/usage/providers", h.HandleGetUsageProviders)
		r.Get("/usage/{connectionId}", h.HandleGetConnectionUsage)
		// Codex reset credits. These sit one segment deeper than the
		// per-connection usage route, so chi matches them without the static
		// before-parameter ordering that /usage/providers needs.
		r.Get("/usage/{connectionId}/reset-credits", h.HandleListCodexResetCredits)
		r.Post("/usage/{connectionId}/reset-credits/consume", h.HandleConsumeCodexResetCredit)

		// GLM Reset Cards (Z.ai international). Only for provider == "glm".
		r.Get("/usage/{connectionId}/glm-reset-cards", h.HandleGetGLMResetCards)
		r.Post("/usage/{connectionId}/glm-reset-cards", h.HandleRedeemGLMResetCard)

		// FASE 10.1 free-tier live tracking: each tracked provider's budget and
		// this period's spend. The free-tier page polls it every 60s and joins
		// the rows onto its curated catalog by provider id.
		r.Get("/free-tier/live", h.HandleGetFreeTierLive)

		// Free-tier resilience suite: per-provider health (success rate,
		// latency p95, recent 429/403, cooling state) and the operator's
		// cooldown reset.
		r.Get("/providers/health", h.HandleGetProvidersHealth)
		r.Post("/providers/health/reset", h.HandleResetProvidersHealth)

		// Cache Analytics & Management
		r.Get("/resilience", h.HandleGetResilience)
		r.Get("/routing-explain", h.HandleGetRoutingExplain)
		r.Post("/resilience/reset", h.HandleResetResilience)
		r.Get("/cache", h.HandleGetCache)
		r.Delete("/cache", h.HandleDeleteCache)
		r.Get("/cache/entries", h.HandleGetCacheEntries)
		r.Delete("/cache/entries", h.HandleDeleteCacheEntry)

		// Dashboard access tokens (N5 RBAC): mint, list and revoke scoped
		// bearer credentials for scripting callers. Minting itself demands
		// the admin caller class, checked in the handler.
		r.Get("/dashboard-tokens", h.HandleListDashboardTokens)
		r.Post("/dashboard-tokens", h.HandleMintDashboardToken)
		r.Delete("/dashboard-tokens/{id}", h.HandleRevokeDashboardToken)

		// Compression Analytics
		r.Get("/analytics/compression", h.HandleGetCompressionAnalytics)
		r.Get("/savings/summary", h.HandleGetSavingsSummary)
		r.Get("/burn-rate", h.HandleGetBurnRate)
	})
}
