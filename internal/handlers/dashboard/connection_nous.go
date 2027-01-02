// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"cmp"
	"context"
	json "encoding/json/v2"
	"net/http"

	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/models"
	"github.com/yanstd888/9routerx/internal/providers"
	"github.com/yanstd888/9routerx/internal/proxy"
)

// Inference prefers the minted agent key. It can expire independently of
// the portal token, so a rejection can require one refresh before expiresAt.
func (h *DashboardHandler) probeNousOAuth(ctx context.Context, id string, cfg oauthProbeConfig, data connectionProbeData, client *http.Client) probeOutcome {
	bearer := cmp.Or(data.APIKey, data.AccessToken)
	if bearer == "" && data.RefreshToken == "" {
		return probeOutcome{message: "No access token"}
	}
	if data.RefreshToken == "" || (bearer != "" && !connectionTokenExpired("nous", data)) {
		attempt := runOAuthProbe(ctx, cfg, client, bearer, data)
		if data.RefreshToken == "" || (attempt.status != http.StatusUnauthorized && attempt.status != http.StatusForbidden) {
			return probeOutcome{valid: attempt.valid, message: attempt.message}
		}
	}

	tokens := h.refreshConnectionToken(ctx, id, "nous", data, client)
	if tokens == nil {
		return probeOutcome{message: "Nous token refresh failed"}
	}
	// A refresh may rotate the refresh token even if inference still fails.
	attempt := runOAuthProbe(ctx, cfg, client, cmp.Or(tokens.APIKey, tokens.AccessToken), data)
	return probeOutcome{valid: attempt.valid, message: attempt.message, refreshed: true, tokens: tokens}
}

// Discovery uses the portal access token, falling back to a pasted key.
// A public catalogue read must never mark an inference credential healthy.
func (h *DashboardHandler) writeNousModels(w http.ResponseWriter, r *http.Request, conn *models.ProviderConnection) {
	raw, _ := decodeConnectionData(conn.Data)
	data := parseConnectionProbeData(raw)
	bearer := cmp.Or(data.AccessToken, data.APIKey)
	canRefresh := isUsageRefreshable(conn, raw)
	if !canRefresh && bearer == "" {
		handlerutil.WriteJSONError(w, http.StatusBadGateway, "no Nous credential configured")
		return
	}
	// Resolve the pool before any catalogue or refresh request: a nil client
	// would be replaced by a default-transport one inside serveNousCatalog or
	// refreshConnectionToken, and the stored Nous credential would leave from
	// the host's own egress.
	client, _, err := h.probeHTTPClient(data, raw)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	// The catalogue read must take the same assigned egress as the refresh,
	// and must never be replayed directly after a pool refusal.
	if client != nil {
		r = r.WithContext(withProbeClient(r.Context(), proxy.ForbidDirectReplay(client)))
	}
	if !canRefresh || (bearer != "" && !connectionTokenExpired("nous", data)) {
		if serveNousCatalog(w, r, conn, bearer, canRefresh, data) {
			return
		}
	}
	tokens := h.refreshConnectionToken(r.Context(), conn.ID, "nous", data, client)
	if tokens == nil {
		handlerutil.WriteJSONError(w, http.StatusBadGateway, "Nous token refresh failed")
		return
	}
	// persistUsageTokens logs a write-back failure and still folds the rotated
	// token into raw, so this catalogue read keeps working from memory.
	_ = h.persistUsageTokens(conn, raw, tokens)
	serveNousCatalog(w, r, conn, tokens.AccessToken, false, parseConnectionProbeData(raw))
}

// Return false only when a credential rejection permits a single retry.
func serveNousCatalog(w http.ResponseWriter, r *http.Request, conn *models.ProviderConnection, bearer string, canRefresh bool, data connectionProbeData) bool {
	headers := map[string]string{"Authorization": "Bearer " + bearer}
	status, body, err := validateProbeDo(r.Context(), http.MethodGet, providers.NousModelsURL, headers, nil)
	if err != nil {
		code, _, message := ClassifyUpstreamNetworkError(err)
		handlerutil.WriteJSONError(w, code, "failed to fetch models: "+message)
		return true
	}
	if canRefresh && (status == http.StatusUnauthorized || status == http.StatusForbidden) {
		return false
	}
	if status != http.StatusOK {
		writeCatalogError(w, status, body, data.APIKey, data.AccessToken, data.RefreshToken)
		return true
	}
	writeNousCatalog(w, conn, body, data)
	return true
}

// Keep the full envelope, including bare arrays and results lists.
func writeNousCatalog(w http.ResponseWriter, conn *models.ProviderConnection, body []byte, data connectionProbeData) {
	var payload any
	if err := json.Unmarshal(body, &payload); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadGateway, "invalid JSON from Nous models")
		return
	}
	items := providers.NormalizeRoutedNousModels(payload)
	if items == nil {
		detail := providerErrorDetail(body, data.APIKey, data.AccessToken, data.RefreshToken)
		handlerutil.WriteJSONError(w, http.StatusBadGateway, cmp.Or(detail, "missing model list in Nous response"))
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"provider":     conn.Provider,
		"connectionId": conn.ID,
		"models":       items,
	})
}
