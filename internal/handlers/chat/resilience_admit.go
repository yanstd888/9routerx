// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/url"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/middleware"
	"github.com/yanstd888/9routerx/internal/providers"
	"github.com/yanstd888/9routerx/internal/resilience"
)

// Provider-level admission control helpers.
//
// The keys used here are deliberately derived rather than threaded through the
// call chain: forwardRequest already receives the provider config and the API
// key, and every OpenAI-compatible lane converges on it, so deriving the
// account and proxy identity at that one point covers all of them without
// changing a signature per lane.
//
// The account key is a digest of the credential, not the credential itself, so
// it can appear in logs and the dashboard's resilience panel without disclosing
// a key. The proxy component is the proxy pool id carried on the config's
// HeaderOverrides by the connection that built it; absent that, the request is
// direct and the semaphore key groups all direct traffic for the provider.

// resilienceAdmit consults the breaker then reserves the account's slot.
//
// The breaker is checked first and the semaphore only entered when it passes:
// queueing behind an account while the provider itself is failing would hold
// requests for a reset timeout no account slot can shorten.
//
// allowed=false means the request must not go out. The caller reports it to the
// client as a 503, which is what the caller would have received from the
// failing provider anyway — the breaker only saves the round trip.
func (h *ChatHandler) resilienceAdmit(ctx context.Context, provider string, cfg *providers.ProviderConfig, apiKeys ...string) (func(), bool) {
	release, _, ok := h.resilienceAdmitProbe(ctx, provider, cfg, apiKeys...)
	return release, ok
}

// resilienceAdmitProbe is resilienceAdmit plus the HALF_OPEN probe token, so a
// client cancellation or a neutral upstream answer can return it with
// ProbeToken.Release.
func (h *ChatHandler) resilienceAdmitProbe(ctx context.Context, provider string, cfg *providers.ProviderConfig, apiKeys ...string) (func(), *resilience.ProbeToken, bool) {
	if h.Resilience == nil {
		return func() {}, nil, true
	}
	apiKey := ""
	if len(apiKeys) > 0 {
		apiKey = apiKeys[0]
	}
	account := resilienceAccountKey(cfg, apiKeyForResilience(cfg, apiKey))
	proxy := resilienceProxyKey(cfg)
	if handlerutil.IsProbeContext(ctx) {
		// A dashboard probe is diagnostic traffic. It must not be refused by a
		// breaker that a bulk check may itself have opened, or the next check
		// of a healthy model reports the provider dead; it must not charge the
		// breaker either (resilienceReport skips probes). The account
		// semaphore still applies, unweighted like every dashboard diagnostic,
		// so a probe cannot pile onto a busy account.
		release, err := resilience.Acquire(ctx,
			resilience.SemaphoreKey(providers.ResolveAlias(provider), account, proxy), h.Resilience.SemaphoreOptions())
		if err != nil {
			return nil, nil, false
		}
		return release, nil, true
	}
	// N4 fair-share: the caller's identity rides the admission so a
	// contended account slot goes to the client key that has been served the
	// least. A request without an authenticated caller (health probes, the
	// dashboard's own diagnostics) reserves unweighted, which is the FIFO
	// order.
	if caller := middleware.AuthenticatedApiKeyFromContext(ctx); caller != nil {
		release, probe, ok := h.Resilience.ReserveForKeyProbe(ctx, providers.ResolveAlias(provider), account, proxy, db.LedgerKeyID(caller))
		if !ok {
			return nil, nil, false
		}
		return release, probe, true
	}
	release, probe, ok := h.Resilience.ReserveProbe(ctx, providers.ResolveAlias(provider), account, proxy)
	if !ok {
		return nil, nil, false
	}
	return release, probe, true
}

// resilienceReport charges a provider-level outcome to the breaker and releases
// the account slot. It returns whether the outcome reached the breaker: a
// neutral answer (401, 429, a plain 400) or a diagnostic probe changes nothing,
// and the caller must then release any HALF_OPEN probe token itself.
//
// Only provider-level statuses count. A 401, 429 or plain 400 says something
// about the account or the request, and charging it to the breaker would trip
// the breaker for every healthy account sharing the provider — which is the
// opposite of what the layer is for.
func (h *ChatHandler) resilienceReport(ctx context.Context, provider string, cfg *providers.ProviderConfig, status int, apiKeys ...string) bool {
	apiKey := ""
	if len(apiKeys) > 0 {
		apiKey = apiKeys[0]
	}
	if h.Resilience == nil {
		return false
	}
	if handlerutil.IsProbeContext(ctx) {
		// Dashboard probes neither charge nor clear the provider breaker: a
		// bulk check of many models would otherwise open it and 503 healthy
		// production traffic (and later probes) for the whole reset timeout.
		return false
	}
	if status == 0 {
		// No response was produced: a dial failure, a reset connection, a
		// context that expired before headers. There is no status to classify,
		// and from the breaker's side the provider did not answer — which is
		// exactly what a 503 means. Counting it is what lets a provider that
		// stopped accepting connections be held back.
		h.Resilience.ReportFailure(providers.ResolveAlias(provider),
			resilienceAccountKey(cfg, apiKeyForResilience(cfg, apiKey)), resilienceProxyKey(cfg), nil, 0)
		return true
	}
	if !resilienceIsProviderFailure(status) {
		// Not a provider failure: the breaker is neither charged nor cleared.
		// A 2xx still counts as success, which is what lets a provider recover.
		if status >= 200 && status < 300 {
			h.Resilience.ReportSuccess(providers.ResolveAlias(provider),
				resilienceAccountKey(cfg, apiKeyForResilience(cfg, apiKey)), resilienceProxyKey(cfg), nil)
			return true
		}
		return false
	}
	h.Resilience.ReportFailure(providers.ResolveAlias(provider),
		resilienceAccountKey(cfg, apiKeyForResilience(cfg, apiKey)), resilienceProxyKey(cfg), nil, status)
	return true
}

// resilienceReportProbe is resilienceReport for a request that may hold a
// HALF_OPEN probe token. A successful probe closes the breaker through its own
// token, so a straggler success cannot close a breaker the probe has not yet
// proved. The return value has the same meaning as resilienceReport's.
func (h *ChatHandler) resilienceReportProbe(ctx context.Context, provider string, cfg *providers.ProviderConfig, status int, probe *resilience.ProbeToken, apiKeys ...string) bool {
	if probe != nil && h.Resilience != nil && !handlerutil.IsProbeContext(ctx) {
		apiKey := ""
		if len(apiKeys) > 0 {
			apiKey = apiKeys[0]
		}
		if status >= 200 && status < 300 {
			h.Resilience.ReportProbeSuccess(providers.ResolveAlias(provider),
				resilienceAccountKey(cfg, apiKeyForResilience(cfg, apiKey)), resilienceProxyKey(cfg), nil, probe)
			return true
		}
		if status == 0 || resilienceIsProviderFailure(status) {
			h.Resilience.ReportProbeFailure(providers.ResolveAlias(provider),
				resilienceAccountKey(cfg, apiKeyForResilience(cfg, apiKey)), resilienceProxyKey(cfg), nil, probe, status)
			return true
		}
	}
	return h.resilienceReport(ctx, provider, cfg, status, apiKeys...)
}

// resilienceIsProviderFailure reports whether a status counts against the
// breaker. It delegates to resilience.IsProviderFailureStatus so the chat lane
// and the breaker share ONE definition: the FASE 5 task doc pinned the set to
// exactly {408, 500, 502, 503, 504}, and this file's old local copy still
// counted Cloudflare's 520/524 — inert today only because
// Controller.ReportFailure re-guards, but a trap for the next caller. 429 is
// deliberately absent from the shared set: it is per-account/per-model rate
// limiting (modellockout.go), and counting it would trip the breaker once a
// few accounts are individually throttled, blocking every healthy account
// with them.
func resilienceIsProviderFailure(status int) bool {
	return resilience.IsProviderFailureStatus(status)
}

func apiKeyForResilience(cfg *providers.ProviderConfig, apiKey string) string {
	if apiKey != "" && apiKey != "public" && apiKey != "anonymous" {
		return apiKey
	}
	if cfg != nil {
		return cfg.DefaultAPIKey
	}
	return ""
}

// resilienceAccountKey digests the credential so it can be logged and shown in
// the dashboard without disclosing the key. Two connections to the same
// provider with different credentials get different gates, which is what stops
// one account's concurrency from throttling another's.
func resilienceAccountKey(cfg *providers.ProviderConfig, apiKey string) string {
	if apiKey == "" {
		// No credential to distinguish accounts by: key on the endpoint so at
		// least separate compatible nodes do not share a gate.
		return "host:" + resilienceHost(cfg)
	}
	sum := sha256.Sum256([]byte(apiKey))
	return "key:" + hex.EncodeToString(sum[:8])
}

// resilienceProxyKey returns the proxy component of the semaphore key. The
// connection that built the config records its pool on HeaderOverrides; absent
// that the traffic is direct.
func resilienceProxyKey(cfg *providers.ProviderConfig) string {
	if cfg == nil || cfg.HeaderOverrides == nil {
		return "direct"
	}
	for _, k := range []string{"x-9router-proxy-pool", "X-9Router-Proxy-Pool"} {
		if v, ok := cfg.HeaderOverrides[k]; ok && v != "" {
			return v
		}
	}
	return "direct"
}

// resilienceHost extracts the host from a provider's base URL, for the
// no-credential keying case.
func resilienceHost(cfg *providers.ProviderConfig) string {
	if cfg == nil || cfg.BaseURL == "" {
		return "unknown"
	}
	u, err := url.Parse(cfg.BaseURL)
	if err != nil || u.Host == "" {
		return cfg.BaseURL
	}
	return u.Host
}
