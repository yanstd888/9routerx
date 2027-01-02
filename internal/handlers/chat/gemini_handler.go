// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"github.com/yanstd888/9routerx/internal/log"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/yanstd888/9routerx/internal/constants"
	"github.com/yanstd888/9routerx/internal/guardrails"
	"github.com/yanstd888/9routerx/internal/handlers/shared"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/providers"
	"github.com/yanstd888/9routerx/internal/proxy"
	"github.com/yanstd888/9routerx/internal/proxy/executor"
	"github.com/yanstd888/9routerx/internal/proxy/oauth"
	"github.com/yanstd888/9routerx/internal/translator"
)

// antigravityConnData resolves a connection's data blob for the Antigravity
// onboarding path. The chat lane knows only the connection id, but the
// discovery RPCs must be sent as the client that connection signed in as — see
// antigravityProjectUserAgent for why the identity changes the answer.
//
// A nil result is safe: the caller falls back to the CLI profile, which is the
// identity that keeps working for the Gemini 4 Argon tiers.
func (h *ChatHandler) antigravityConnData(connectionID string) *shared.ConnectionData {
	if connectionID == "" || h.Repo == nil {
		return nil
	}
	conn, err := h.Repo.GetProviderConnectionByID(connectionID)
	if err != nil || conn == nil || strings.TrimSpace(conn.Data) == "" {
		return nil
	}
	var cd shared.ConnectionData
	if err := json.Unmarshal([]byte(conn.Data), &cd); err != nil {
		return nil
	}
	return &cd
}

// forwardGeminiNativeRequest handles forwarding for gemini-native providers (antigravity).
func (h *ChatHandler) forwardGeminiNativeRequest(
	ctx context.Context,
	w http.ResponseWriter,
	provider string,
	cfg *providers.ProviderConfig,
	apiKey string,
	connectionID string,
	body []byte,
	isStream bool,
	translateResponse bool,
	metrics *streamMetrics,
	// httpClient is the connection's client, proxy pool included.
	httpClient *http.Client,
) error {
	// Extract model
	var reqMeta struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &reqMeta); err != nil {
		log.Warn("gemini", "parse model failed", "error", err)
	}
	modelName := reqMeta.Model
	if modelName == "" {
		modelName = "gemini-3-flash"
	}

	// OAuth refresh for providers using Gemini-native format (antigravity, etc)
	var projectID string
	refreshedKey, pid, err := h.refreshOAuthTokenIfExpiredCtx(ctx, connectionID, apiKey)
	if err != nil {
		log.Warn("gemini", "token refresh error", "conn", connectionID, "error", err)
	} else {
		projectID = pid
	}
	// A failed persist still returns the rotated token: use it for this
	// request instead of replaying the expired one.
	if refreshedKey != "" {
		apiKey = refreshedKey
	}

	if (provider == "antigravity" || provider == "gemini-cli") && projectID == "" && !projectProbeCached(connectionID) {
		pid, authFailed, noProject := fetchAntigravityProjectID(ctx, httpClient, apiKey, h.antigravityConnData(connectionID))
		switch {
		case pid != "":
			projectID = pid
			h.storeAntigravityProjectID(connectionID, pid)
		case authFailed:
			// Upstream rejected the token (401/403) — refresh once and retry.
			// A missing/empty project is NOT an auth failure; refreshing there
			// only hammers the onboarding RPCs (the 429 source) without helping.
			log.Info("gemini", "force refresh OAuth token", "conn", connectionID)
			refreshedKey, pid2, err2 := h.forceRefreshOAuthTokenCtx(ctx, connectionID)
			if err2 != nil {
				log.Warn("gemini", "force refresh error", "conn", connectionID, "error", err2)
			}
			if refreshedKey != "" {
				apiKey = refreshedKey
				if pid2 != "" {
					projectID = pid2
					h.storeAntigravityProjectID(connectionID, pid2)
				} else if pid2, _, _ := fetchAntigravityProjectID(ctx, httpClient, apiKey, h.antigravityConnData(connectionID)); pid2 != "" {
					projectID = pid2
					h.storeAntigravityProjectID(connectionID, pid2)
				}
			}
		case noProject:
			// Google definitively said this token has no project. Cache it so
			// client retries stop re-probing the onboarding RPCs.
			cacheProjectMissing(connectionID)
		}
	}

	if projectID == "" {
		// antigravity has no OpenAI-compatible endpoint without a project ID — a
		// bare POST to cloudcode-pa.googleapis.com is a guaranteed 404. Bail with
		// an error so the fallback chain moves on instead of burning a request on
		// a dead lane.
		if provider == "antigravity" {
			return fmt.Errorf("antigravity: no project ID — onboard the account in Antigravity (antigravity.google) then re-login")
		}
		// gemini-cli keeps its OpenAI-style fallback.
		log.Info("gemini", "no projectID, fallback to OpenAI", "provider", provider)
		return h.forwardRequest(ctx, w, cfg, apiKey, body, isStream, translateResponse, metrics, httpClient, provider, false, false)
	}

	upstreamStarted := time.Now()
	resp, err := proxy.ForwardGemini(ctx, httpClient, cfg, apiKey, string(body), isStream, projectID, modelName) //nolint:bodyclose // closed through bodyCloser below: the stall reader may replace it
	// The one number that separates "the model was thinking" from "the
	// gateway was slow": everything this handler does before dialing is
	// milliseconds, so a large value here is the upstream's first-token
	// wait, not the router's.
	log.Info("gemini", "upstream response headers",
		"ms", time.Since(upstreamStarted).Milliseconds(), "provider", provider, "model", modelName)
	if err != nil {
		var uErr *proxy.UpstreamError
		if errors.As(err, &uErr) {
			if uErr.StatusCode == http.StatusConflict || uErr.StatusCode == http.StatusTooManyRequests {
				if dur, ok := extractResetDuration(uErr.Body); ok {
					BlockAntigravityModelUntil(connectionID, modelName, time.Now().UTC().Add(dur))
				}
				HandleAntigravityQuotaError(AntigravityQuotaError{
					Ctx: ctx, Client: httpClient, ConnectionID: connectionID,
					Status: uErr.StatusCode, Model: modelName, AccessToken: apiKey,
					ProjectID: projectID, ErrorMessage: string(uErr.Body),
				})
			}
		}
		return fmt.Errorf("ForwardGemini (%s/%s): %w", provider, modelName, err)
	}

	var bodyCloser io.Closer = resp.Body
	defer func() {
		if bodyCloser != nil {
			_ = bodyCloser.Close()
		}
	}()

	// Handle response — antigravity wraps non-streaming response in {"response": {...}}
	// For streaming (SSE), the events are NOT wrapped — pipe directly.
	if projectID != "" && !isStream {
		raw, err := io.ReadAll(io.LimitReader(resp.Body, constants.MaxUpstreamBodyBytes))
		if err != nil {
			log.Error("gemini", "read response body failed", "error", err)
			return fmt.Errorf("read gemini response body: %w", err)
		}
		unwrapped := translator.UnwrapAntigravityResponse(raw)
		return h.handleGeminiNonStream(ctx, w, bytes.NewReader(unwrapped), translateResponse, metrics)
	}
	if isStream {
		contentType := resp.Header.Get("Content-Type")
		if !strings.HasPrefix(strings.ToLower(contentType), "text/event-stream") {
			return h.handleGeminiNonStream(ctx, w, resp.Body, translateResponse, metrics)
		}
		// First-event watchdog (OMP GOOGLE_GEMINI_CLI_STREAM_LIMITS): Flash
		// gets a 60s budget, everything else 5m — headers without an SSE
		// event fail over fast instead of holding the client until stall.
		firstEventTimeout := proxy.DefaultFirstEventTimeout
		if strings.Contains(modelName, "flash") {
			firstEventTimeout = proxy.FlashFirstEventTimeout
		}
		stallReader := proxy.NewStallReaderWithFirstEvent(ctx, resp.Body, cfg.ResolveStallTimeout(proxy.ResolveDefaultStallTimeout()), firstEventTimeout, provider)
		bodyCloser = stallReader
		return h.handleGeminiStream(ctx, w, stallReader, translateResponse, metrics)
	}
	return h.handleGeminiNonStream(ctx, w, resp.Body, translateResponse, metrics)
}

// StoreAntigravityProjectID persists a discovered Antigravity project ID on the
// connection so later requests skip the onboarding RPCs entirely.
func (h *ChatHandler) StoreAntigravityProjectID(connectionID, pid string) {
	h.storeAntigravityProjectID(connectionID, pid)
}

func (h *ChatHandler) storeAntigravityProjectID(connectionID, pid string) {
	if connectionID == "" || pid == "" || h.Repo == nil || h.Repo.RawDB() == nil {
		return
	}
	go func() {
		if h.Repo == nil || h.Repo.RawDB() == nil {
			return
		}
		if _, err := h.Repo.RawDB().ExecContext(context.Background(), "UPDATE providerConnections SET data = json_set(data, '$.projectId', ?) WHERE id = ?", pid, connectionID); err != nil {
			log.Warn("gemini", "update projectId failed", "conn", connectionID, "error", err)
		}
	}()
}

type oauthTokenResult struct {
	token     string
	projectID string
	// passthrough marks a result carrying no new token — the connection was
	// healthy or unreadable. A waiter sharing the leader's flight must keep
	// its own token rather than adopting the leader's.
	passthrough bool
}

// RefreshOAuthTokenIfExpired checks and refreshes OAuth token for any provider with refreshToken.
func (h *ChatHandler) RefreshOAuthTokenIfExpired(connectionID, currentToken string) (string, string, error) {
	return h.refreshOAuthTokenIfExpired(connectionID, currentToken)
}

// ForceRefreshOAuthToken refreshes unconditionally, for a media lane whose
// upstream answered 401 on a token the lazy check considered valid.
func (h *ChatHandler) ForceRefreshOAuthToken(connectionID string) (string, string, error) {
	return h.forceRefreshOAuthToken(connectionID)
}

func (h *ChatHandler) refreshOAuthTokenIfExpired(connectionID, currentToken string) (string, string, error) {
	return h.refreshOAuthTokenIfExpiredCtx(context.Background(), connectionID, currentToken)
}

func (h *ChatHandler) refreshOAuthTokenIfExpiredCtx(ctx context.Context, connectionID, currentToken string) (string, string, error) {
	if connectionID == "" {
		return currentToken, "", nil
	}
	if h.Repo == nil || h.Repo.RawDB() == nil {
		return currentToken, "", nil
	}

	// The per-connection slot serialises the whole read → refresh → persist
	// sequence, so N concurrent callers produce exactly one exchange. A caller
	// that queued learns from the slot state that the winner already refreshed
	// and adopts the fresh token instead of issuing a second exchange with the
	// same single-use refresh token.
	//
	// The iFlow/Kiro special case (caller's apiKey must not be replaced by the
	// stored accessToken) is handled inside refreshOAuthLocked: when no
	// refresh turns out to be needed the passthrough flag keeps the caller's
	// own credential, and on failure each caller keeps the token it arrived
	// with.
	projectID := ""
	outcome := oauth.RunRefreshDeferred(connectionID,
		oauth.RefreshDeferralEnabled(),
		func() (bool, error) {
			needs, pid, rerr := h.oauthRefreshNeeded(connectionID)
			projectID = pid
			return needs, rerr
		},
		func() (string, error) {
			res, rerr := h.refreshOAuthLocked(ctx, connectionID, currentToken)
			if res.passthrough {
				return "", rerr
			}
			// A failed persist still rotated the token, so hand it to this
			// request even though the error stays visible to the caller.
			return res.token, rerr
		},
	)
	if outcome.Err != nil {
		// A failed persist still leaves a rotated token that works for this
		// request: prefer it over the stale arrival token, which the upstream
		// would reject and whose refresh token is already spent.
		if outcome.Token != "" {
			return outcome.Token, projectID, outcome.Err
		}
		// A failed exchange is not a reason to hand one caller's credential
		// to another: each caller keeps the token it arrived with.
		return currentToken, projectID, outcome.Err
	}
	if outcome.Token != "" {
		return outcome.Token, projectID, nil
	}
	// RunRefresh returned empty token because needsFn reported false inside
	// the lock. That happens in two distinct situations:
	//
	//   1. The winner refreshed while we queued — the DB now holds a fresh
	//      token that differs from the one this caller arrived with, so the
	//      caller must adopt it. Returning the caller's own stale token here
	//      is the "33/33 active but nothing connects" bug in miniature.
	//   2. The token was already valid when the caller arrived — iFlow and
	//      Kiro store an HMAC platform key in apiKey and sign requests with
	//      it, so substituting the stored accessToken would sign every
	//      healthy connection with the wrong secret.
	//
	// The two are told apart by comparing the stored accessToken against the
	// caller's own credential: a difference means someone refreshed while we
	// queued, an identical value means the caller already holds the current
	// credential.
	//
	// iFlow and Kiro are the exception that makes the comparison necessary
	// rather than merely an optimisation: they store an HMAC platform key in
	// apiKey and sign requests with it, so a caller whose own credential is
	// NOT the stored accessToken must never have it substituted. Those
	// providers are excluded by checking whether the caller's token is the
	// stored accessToken before adopting anything.
	stored, _, readErr := h.oauthRefreshNeeded(connectionID)
	if readErr == nil && !stored {
		db := h.Repo.RawDB()
		row := db.QueryRowContext(context.Background(),
			"SELECT data FROM providerConnections WHERE id = ?", connectionID)
		var rawData string
		if err := row.Scan(&rawData); err == nil {
			var connMap map[string]any
			if json.Unmarshal([]byte(rawData), &connMap) == nil {
				at, _ := connMap["accessToken"].(string)
				// Adopt the stored token only when it differs from the
				// caller's own credential AND the caller's credential is not
				// an apiKey-style secret (iFlow/Kiro). A caller that arrived
				// with the stored accessToken already holds the current
				// credential and keeps it.
				if at != "" && at != currentToken && currentToken != "" {
					// The caller arrived with a credential that is neither
					// the stored accessToken nor an apiKey. That is the
					// iFlow/Kiro shape: keep the caller's own secret.
					if _, hasAPIKey := connMap["apiKey"].(string); !hasAPIKey {
						return at, projectID, nil
					}
				}
			}
		}
	}
	// No exchange happened and the caller already holds the current
	// credential (or the DB read failed): the caller keeps its own token.
	return currentToken, projectID, nil
}

// oauthRefreshNeeded reports whether the stored connection's token is expired
// and a refresher exists for its provider. It also returns the project id the
// connection carries, so a caller that skips the refresh still propagates it.
func (h *ChatHandler) oauthRefreshNeeded(connectionID string) (needs bool, projectID string, err error) {
	db := h.Repo.RawDB()
	row := db.QueryRowContext(context.Background(), "SELECT provider, data FROM providerConnections WHERE id = ?", connectionID)
	var provider string
	var rawData string
	if scanErr := row.Scan(&provider, &rawData); scanErr != nil {
		return false, "", nil
	}
	var connMap map[string]any
	if jsonErr := json.Unmarshal([]byte(rawData), &connMap); jsonErr != nil {
		return false, "", nil
	}
	oauthData := providers.ParseOAuthConnection(connMap)
	if oauthData == nil {
		return false, "", nil
	}
	projectID = oauthData.ProjectID
	if oauthData.RefreshToken == "" || !oauthData.IsExpired() {
		return false, projectID, nil
	}
	if oauth.Get(provider) == nil {
		return false, projectID, nil
	}
	return true, projectID, nil
}

// persistRefreshedConnection writes a rotated token payload back to the
// connection and reports a failed write as an error. The exchange already
// spent the single-use refresh token, so a silent failure would leave the DB
// holding a dead one and the connection could never refresh again. No retry:
// the honest signal is an error so the operator can re-authenticate.
func (h *ChatHandler) persistRefreshedConnection(connectionID, provider string, existing map[string]any) error {
	mergedJSON, err := json.Marshal(existing)
	if err != nil {
		log.Error("oauth", "marshal conn data failed", "conn", connectionID, "error", err)
		return fmt.Errorf("marshal refreshed OAuth connection %s: %w", connectionID, err)
	}
	// Through the repo, not a raw UPDATE: sealOnWrite is what keeps the
	// refreshed access/refresh tokens out of cleartext when the vault is on.
	if err := h.Repo.UpdateConnectionData(connectionID, string(mergedJSON)); err != nil {
		log.Error("oauth", "persist refreshed token failed", "provider", provider, "conn", connectionID, "error", err)
		return fmt.Errorf("persist refreshed OAuth token for %s: %w", connectionID, err)
	}
	return nil
}

// mergeRefreshedConnection folds one rotated token result into the stored
// connection payload and writes it back. It runs from the request path and from
// oauth.Params.Persist, so the detached refresh flight applies the same fields
// even when the caller is gone.
func (h *ChatHandler) mergeRefreshedConnection(connectionID, provider, rawData string, result *oauth.TokenResult) error {
	var existing map[string]any
	if err := json.Unmarshal([]byte(rawData), &existing); err != nil {
		log.Error("oauth", "unmarshal connection data failed", "conn", connectionID, "error", err)
		existing = make(map[string]any)
	}
	prevAccess, _ := existing["accessToken"].(string)
	oauth.SyncMirroredAPIKey(existing, provider, prevAccess, result.AccessToken)
	for k, v := range oauth.BuildConnectionUpdate(result) {
		existing[k] = v
	}
	oauth.MergeProviderSpecificData(existing, result.ProviderSpecificData)
	if result.ProjectID != "" {
		existing["projectId"] = result.ProjectID
	}
	return h.persistRefreshedConnection(connectionID, provider, existing)
}

func projectIDAfterRefresh(current string, result *oauth.TokenResult) string {
	if result != nil && result.ProjectID != "" {
		return result.ProjectID
	}
	return current
}

// refreshOAuthLocked performs the exchange and persists the result. The caller
// must hold the connection's refresh lock.
func (h *ChatHandler) refreshOAuthLocked(ctx context.Context, connectionID, currentToken string) (oauthTokenResult, error) {
	db := h.Repo.RawDB()
	row := db.QueryRowContext(context.Background(), "SELECT provider, data FROM providerConnections WHERE id = ?", connectionID)
	var provider string
	var rawData string
	if err := row.Scan(&provider, &rawData); err != nil {
		return oauthTokenResult{token: currentToken, passthrough: true}, nil
	}
	var connMap map[string]any
	if err := json.Unmarshal([]byte(rawData), &connMap); err != nil {
		return oauthTokenResult{token: currentToken, passthrough: true}, nil
	}
	oauthData := providers.ParseOAuthConnection(connMap)
	if oauthData == nil || oauthData.RefreshToken == "" {
		return oauthTokenResult{token: currentToken, passthrough: true}, nil
	}
	projectID := oauthData.ProjectID

	log.Info("oauth", "token expired, refreshing", "provider", provider, "project", projectID)
	var connPSD map[string]any
	if raw, ok := connMap["providerSpecificData"].(map[string]any); ok {
		connPSD = raw
	}
	refreshResult, err := oauth.Refresh(ctx, &oauth.Params{
		Client:               h.Client,
		Provider:             provider,
		RefreshToken:         oauthData.RefreshToken,
		AccessToken:          currentToken,
		ProviderSpecificData: oauth.StringMap(connPSD),
		Persist: func(ctx context.Context, result *oauth.TokenResult) error {
			return h.mergeRefreshedConnection(connectionID, provider, rawData, result)
		},
	})
	if err != nil {
		if refreshResult != nil {
			// The exchange rotated the credential but the write-back failed;
			// keep the rotated token usable for this request.
			return oauthTokenResult{token: refreshResult.AccessToken, projectID: projectIDAfterRefresh(projectID, refreshResult)}, err
		}
		if ctx.Err() != nil {
			return oauthTokenResult{token: currentToken, projectID: projectID, passthrough: true}, ctx.Err()
		}
		h.parkRejectedOAuthAccount(connectionID, err)
		return oauthTokenResult{token: currentToken, projectID: projectID, passthrough: true},
			fmt.Errorf("OAuth refresh for %s: %w", provider, err)
	}
	if refreshResult == nil {
		log.Error("oauth", "refresh returned no result", "provider", provider, "connection", connectionID)
		return oauthTokenResult{token: currentToken, projectID: projectID, passthrough: true},
			fmt.Errorf("OAuth refresh for %s: refresher returned no token", provider)
	}
	newPID := projectIDAfterRefresh(projectID, refreshResult)
	log.Info("oauth", "token refreshed", "provider", provider, "project", newPID)
	h.clearOAuthAccountPark(connectionID)
	return oauthTokenResult{token: refreshResult.AccessToken, projectID: newPID}, nil
}

// forceRefreshOAuthToken unconditionally refreshes the OAuth token for a connection ID.
func (h *ChatHandler) forceRefreshOAuthToken(connectionID string) (string, string, error) {
	return h.forceRefreshOAuthTokenCtx(context.Background(), connectionID)
}

func (h *ChatHandler) forceRefreshOAuthTokenCtx(ctx context.Context, connectionID string) (string, string, error) {
	if connectionID == "" {
		return "", "", nil
	}
	if h.Repo == nil || h.Repo.RawDB() == nil {
		return "", "", fmt.Errorf("no database repository available")
	}

	// The same per-connection lock the lazy path uses: a forced refresh must
	// not race an in-flight lazy one on the same single-use refresh token.
	var forced oauthTokenResult
	err := oauth.WithRefreshLock(connectionID, func() error {
		res, ferr := h.forceRefreshLocked(ctx, connectionID)
		forced = res
		return ferr
	})
	// Even on a persist error the rotated token is returned: it is usable for
	// this request, and the error stays visible to the caller.
	return forced.token, forced.projectID, err
}

// forceRefreshLocked is the body of a forced refresh, run while the caller
// holds the connection's refresh lock.
func (h *ChatHandler) forceRefreshLocked(ctx context.Context, connectionID string) (oauthTokenResult, error) {
	db := h.Repo.RawDB()
	row := db.QueryRowContext(context.Background(), "SELECT provider, data FROM providerConnections WHERE id = ?", connectionID)
	var provider string
	var rawData string
	if err := row.Scan(&provider, &rawData); err != nil {
		return oauthTokenResult{}, err
	}

	var connMap map[string]any
	if err := json.Unmarshal([]byte(rawData), &connMap); err != nil {
		return oauthTokenResult{}, err
	}

	oauthData := providers.ParseOAuthConnection(connMap)
	if oauthData == nil || oauthData.RefreshToken == "" {
		return oauthTokenResult{}, fmt.Errorf("no refresh token available")
	}

	// Use global OAuth refresh with deduplication and caching
	log.Info("oauth", "force refresh via global dedup", "provider", provider)
	var forcePSD map[string]any
	if raw, ok := connMap["providerSpecificData"].(map[string]any); ok {
		forcePSD = raw
	}
	result, err := oauth.Refresh(ctx, &oauth.Params{
		Client:               h.Client,
		Provider:             provider,
		RefreshToken:         oauthData.RefreshToken,
		Force:                true,
		ProviderSpecificData: oauth.StringMap(forcePSD),
		Persist: func(ctx context.Context, result *oauth.TokenResult) error {
			return h.mergeRefreshedConnection(connectionID, provider, rawData, result)
		},
	})
	if result != nil {
		newPID := projectIDAfterRefresh(oauthData.ProjectID, result)
		if err != nil {
			// Persist failed after a successful exchange; do not fall back
			// to a second exchange with the same spent refresh token.
			return oauthTokenResult{token: result.AccessToken, projectID: newPID}, err
		}
		h.clearOAuthAccountPark(connectionID)
		return oauthTokenResult{token: result.AccessToken, projectID: newPID}, nil
	}
	if err != nil {
		if h.parkRejectedOAuthAccount(connectionID, err) {
			return oauthTokenResult{}, fmt.Errorf("OAuth refresh for %s: %w", provider, err)
		}
		log.Warn("oauth", "custom refresh failed, trying standard", "provider", provider, "conn", connectionID, "error", err)
	}
	if ctx.Err() != nil {
		return oauthTokenResult{}, ctx.Err()
	}

	// Fall back to standard OAuth2
	cfg, ok := providers.KnownOAuthConfigs[provider]
	if !ok {
		return oauthTokenResult{}, fmt.Errorf("no OAuth config for %s", provider)
	}

	log.Info("oauth", "force refresh (standard)", "provider", provider)
	tokenResp, err := providers.RefreshToken(cfg, oauthData.RefreshToken)
	if err != nil {
		h.parkRejectedOAuthAccount(connectionID, err)
		return oauthTokenResult{}, fmt.Errorf("OAuth refresh for %s: %w", provider, err)
	}

	update := tokenResp.BuildConnectionUpdate()
	var existing map[string]any
	if err := json.Unmarshal([]byte(rawData), &existing); err != nil {
		log.Error("oauth", "unmarshal conn data failed", "conn", connectionID, "error", err)
		existing = make(map[string]any)
	}
	prevAccess, _ := existing["accessToken"].(string)
	oauth.SyncMirroredAPIKey(existing, provider, prevAccess, tokenResp.AccessToken)
	for k, v := range update {
		existing[k] = v
	}
	pid := ""
	if v, ok := existing["projectId"].(string); ok {
		pid = v
	}
	if err := h.persistRefreshedConnection(connectionID, provider, existing); err != nil {
		return oauthTokenResult{token: tokenResp.AccessToken, projectID: pid}, err
	}

	h.clearOAuthAccountPark(connectionID)

	log.Info("oauth", "token refreshed", "provider", provider, "project", pid)
	return oauthTokenResult{token: tokenResp.AccessToken, projectID: pid}, nil
}

// handleGeminiStream processes Gemini stream SSE chunks and translates to OpenAI format.
// The stream drops the first SSE line (model metadata), then translates each content block SSE.
func (h *ChatHandler) handleGeminiStream(ctx context.Context, w http.ResponseWriter, upstream io.Reader, translateResponse bool, metrics *streamMetrics) error {
	hw := proxy.NewHeartbeatWriter(ctx, w, 0)
	defer func() { _ = hw.Close() }()
	flusher := proxy.WriteSSEHeaders(hw)
	geminiState := &translator.GeminiStreamState{SessionID: handlerutil.GetSessionID(ctx)}
	start := time.Now()
	// A /v1/responses client is one hop further out: Gemini events become
	// OpenAI chunks here and those chunks become Responses events, so the
	// bridge consumes this branch's output instead of the raw writer.
	var bridge *executor.ResponsesBridge
	if translator.NeedsResponsesBridge(ctx) {
		bridge = newResponsesBridge(ctx, hw, flusher, metrics, start)
	}
	// One session per stream so the OpenAI→Claude translation state cannot
	// collide across concurrent requests; always cleared on exit.
	sessionKey := translator.NewSessionKey("gemini-stream")
	defer func() {
		if translateResponse {
			if endChunk := translator.EnsureStreamClosed(sessionKey); len(endChunk) > 0 {
				_, _ = hw.Write(endChunk)
				if flusher != nil {
					flusher.Flush()
				}
			}
		}
		translator.ClearStreamState(sessionKey)
	}()

	var totalChunks int
	var totalBytesWritten int
	err := proxy.ScanStream(upstream, func(chunk []byte) {
		chunkStr := strings.TrimSpace(string(chunk))
		if chunkStr == "" || chunkStr == "[DONE]" {
			return
		}

		// Unwrap antigravity envelope if present (SSE chunks may be wrapped as {"response": {...}})
		unwrapped := translator.UnwrapAntigravityResponse(chunk)

		// Translate each Gemini SSE chunk to OpenAI SSE chunk
		openaiChunk, err := translator.TranslateGeminiChunkToOpenAI(unwrapped, geminiState)
		if err != nil {
			log.Error("gemini", "chunk translate error", "error", err)
			return
		}
		if openaiChunk == nil {
			return
		}

		totalChunks++
		if metrics.TTFT == 0 {
			metrics.TTFT = time.Since(start).Milliseconds()
		}
		_, _ = metrics.ResponseBuf.Write(openaiChunk)

		if bridge != nil {
			bridge.FeedFrames(openaiChunk)
			totalBytesWritten += len(openaiChunk)
			return
		}

		if translateResponse {
			// openaiChunk may have multiple SSE lines -- split and translate each
			for _, sse := range strings.Split(string(openaiChunk), "\n") {
				sse = strings.TrimSpace(sse)
				if !strings.HasPrefix(sse, "data: ") {
					continue
				}
				claudeChunk, tErr := translator.TranslateOpenAIToClaudeStreamSession(sessionKey, []byte(strings.TrimPrefix(sse, "data: ")))
				if tErr != nil {
					log.Error("gemini", "claude translate error", "error", tErr)
					continue
				}
				if claudeChunk == nil {
					continue
				}
				n, _ := hw.Write(claudeChunk)
				totalBytesWritten += n
			}
		} else {
			n, _ := hw.Write(openaiChunk)
			totalBytesWritten += n
		}
		if flusher != nil {
			flusher.Flush()
		}
	})
	if bridge != nil {
		// The upstream is fully drained, so the completion watchdog has nothing
		// left to give up on and must not fire into hw after this returns.
		bridge.StopCompletionWatchdog()
		bridge.Close()
	}
	if !translateResponse && bridge == nil {
		n, _ := hw.Write([]byte("data: [DONE]\n\n"))
		totalBytesWritten += n
		if flusher != nil {
			flusher.Flush()
		}
	}
	log.Info("gemini", "stream ended", "chunks", totalChunks, "bytesWritten", totalBytesWritten, "duration_ms", time.Since(start).Milliseconds(), "err", err)
	// Pull actual accumulated usage (incl. cached tokens) out of the session so
	// the log sees real numbers instead of the fallback estimate.
	if translateResponse {
		if usage := translator.GetStreamUsage(sessionKey); usage != nil {
			translator.SetUsage(ctx, usage)
		}
	} else if geminiState.Usage != nil {
		translator.SetUsage(ctx, geminiState.Usage)
	}
	return err
}

// handleGeminiNonStream translates a Gemini non-stream response to OpenAI format,
// and then to Claude format if translateResponse is true.
func (h *ChatHandler) handleGeminiNonStream(ctx context.Context, w http.ResponseWriter, upstream io.Reader, translateResp bool, metrics *streamMetrics) error {
	body, err := io.ReadAll(io.LimitReader(upstream, constants.MaxUpstreamBodyBytes))
	if err != nil {
		return fmt.Errorf("read gemini response body: %w", err)
	}

	if metrics != nil {
		_, _ = metrics.ResponseBuf.Write(body)
	}

	// Use the full translator which handles tool calls, thinking, etc.
	openaiResp, usage, err := translator.TranslateGeminiResponseToOpenAI(body)
	if err == nil && usage != nil {
		translator.SetUsage(ctx, usage)
	}
	if err != nil {
		// Fallback: write raw body
		return writeGuardedJSON(ctx, w, body)
	}

	if translator.NeedsResponsesBridge(ctx) {
		// The body is already Chat Completions at this point, so it goes
		// through the same converter the other non-streaming paths use.
		guarded, gerr := guardrails.ApplyBuffered(ctx, openaiResp)
		if gerr != nil {
			return guardrailBlockedError()
		}
		return h.respondAsResponsesKeepingUsage(ctx, w, guarded)
	}

	if translateResp {
		// OpenAI → Claude (Anthropic) format
		claudeResp, claudeUsage, tErr := translator.TranslateOpenAIToClaude(openaiResp)
		if tErr == nil && claudeUsage != nil {
			translator.SetUsage(ctx, claudeUsage)
		}
		if tErr != nil || claudeResp == nil {
			return writeGuardedJSON(ctx, w, openaiResp)
		}
		return writeGuardedJSON(ctx, w, claudeResp)
	}

	return writeGuardedJSON(ctx, w, openaiResp)
}

// writeGuardedJSON applies the outbound policy to a buffered answer and writes
// it. This lane writes the body itself, so the check happens here: the stream
// tap is a no-op for a non-stream response.
func writeGuardedJSON(ctx context.Context, w http.ResponseWriter, body []byte) error {
	filtered, err := guardrails.ApplyBuffered(ctx, body)
	if err != nil {
		return guardrailBlockedError()
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(filtered)
	return nil
}
