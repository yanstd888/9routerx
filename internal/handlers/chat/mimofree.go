// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"bytes"
	"context"
	"crypto/sha256"
	json "encoding/json/v2"
	"fmt"
	"github.com/yanstd888/9routerx/internal/log"
	"io"
	"math/rand"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/yanstd888/9routerx/internal/constants"
	"github.com/yanstd888/9routerx/internal/providers"
	"github.com/yanstd888/9routerx/internal/proxy/executor"
	"github.com/yanstd888/9routerx/internal/thinking"
	"github.com/yanstd888/9routerx/internal/translator"
)

// MiMo anti-abuse: the free chat endpoint returns 403 "Illegal access"
// unless a system message contains this exact marker signature.
const mimoSystemMarker = "You are MiMoCode, an interactive CLI tool that helps users with software engineering tasks."

const mimoBootstrapURL = "https://api.xiaomimimo.com/api/free-ai/bootstrap"
const mimoChatURL = "https://api.xiaomimimo.com/api/free-ai/openai/chat"

// mimoProviderID is the provider key the thinking-level table is filed under.
const mimoProviderID = "mimo-free"

const sessionIDLength = 24
const sessionAffixPrefix = "ses_"
const sessionChars = "abcdefghijklmnopqrstuvwxyz0123456789"

// mimoBootstrapTimeout bounds the bootstrap fetch. The chat request context
// carries no deadline, so without it a stalled upstream pins the fetch forever.
// It is a variable so tests can shorten it.
var mimoBootstrapTimeout = 30 * time.Second

var (
	mimoJWT       string
	mimoJWTExp    time.Time
	mimoJWTMu     sync.Mutex
	mimoJWTFlight singleflight.Group
	mimoSession   string
	mimoOnce      sync.Once
)

func getMimoSessionID() string {
	mimoOnce.Do(func() {
		var sb strings.Builder
		sb.WriteString(sessionAffixPrefix)
		for i := 0; i < sessionIDLength; i++ {
			sb.WriteByte(sessionChars[rand.Intn(len(sessionChars))])
		}
		mimoSession = sb.String()
	})
	return mimoSession
}

func generateMimoFingerprint() string {
	host, _ := os.Hostname()
	username := "unknown"
	if u := os.Getenv("USER"); u != "" {
		username = u
	}
	seed := fmt.Sprintf("%s|%s|%s", host, "mimo-free", username)
	h := sha256.Sum256([]byte(seed))
	return fmt.Sprintf("%x", h)
}

// clampMimoFreeReasoning applies the mandatory-reasoning clamp to a mimo-free
// body. The combo path calls MimoFreeChat directly, so neither the thinking
// pass nor the clamp ran there: an explicit disable reached the provider
// unchanged, and a provider that mandates reasoning answered 400.
func clampMimoFreeReasoning(body []byte, model string) []byte {
	return thinking.ClampDisableToMinimalJSON(body, providers.GetCapabilitiesForModel(mimoProviderID, model))
}

// MimoFreeChat is an HTTP handler that forwards a request via the MiMo free tier.
// It bootstraps a JWT if needed, injects the anti-abuse system message marker,
// and forwards the request to the MiMo free endpoint.
func (h *ChatHandler) MimoFreeChat(ctx context.Context, w http.ResponseWriter, body []byte, isStream bool, metrics *streamMetrics) error {
	jwt, err := getMimoJWT(ctx)
	if err != nil {
		return fmt.Errorf("mimo bootstrap: %w", err)
	}

	upstreamBody := injectMimoMarker(body)
	fittedBody, fittedToolMap := translator.FitToolNames(upstreamBody)
	if len(fittedToolMap) > 0 {
		upstreamBody = fittedBody
		w = executor.NewToolNameRestoringWriter(w, fittedToolMap)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", mimoChatURL, bytes.NewReader(upstreamBody))
	if err != nil {
		return fmt.Errorf("mimo request: %w", err)
	}

	req.Header.Set(constants.HeaderContentType, constants.ContentTypeJSON)
	req.Header.Set(constants.HeaderAuthorization, constants.AuthPrefixBearer+jwt)
	req.Header.Set("X-Mimo-Source", "mimocode-cli-free")
	req.Header.Set("x-session-affinity", getMimoSessionID())
	req.Header.Set(constants.HeaderUserAgent, "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	if isStream {
		req.Header.Set("Accept", "text/event-stream")
	}

	resp, err := h.Client.Do(req)
	if err != nil {
		return fmt.Errorf("mimo upstream: %w", err)
	}

	// On auth failure, re-bootstrap and retry once
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		_ = resp.Body.Close()
		mimoJWTMu.Lock()
		mimoJWT = ""
		mimoJWTExp = time.Time{}
		mimoJWTMu.Unlock()

		jwt, err = getMimoJWT(ctx)
		if err != nil {
			return fmt.Errorf("mimo re-bootstrap: %w", err)
		}
		req.Header.Set(constants.HeaderAuthorization, constants.AuthPrefixBearer+jwt)
		// The first Do consumed req.Body, so the retry would send an empty
		// payload while ContentLength still advertises the original length.
		if req.GetBody == nil {
			return fmt.Errorf("mimo retry: request body cannot be replayed")
		}
		req.Body, err = req.GetBody()
		if err != nil {
			return fmt.Errorf("mimo retry body: %w", err)
		}
		resp, err = h.Client.Do(req)
		if err != nil {
			return fmt.Errorf("mimo retry: %w", err)
		}
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, constants.MaxUpstreamBodyBytes))
		return &upstreamError{StatusCode: resp.StatusCode, Body: errBody}
	}

	if translator.NeedsResponsesBridge(ctx) && !isStream {
		raw, rErr := readUpstreamBody(resp.Body)
		if rErr != nil {
			return fmt.Errorf("mimo read response: %w", rErr)
		}
		return h.respondAsResponses(ctx, w, raw)
	}

	if isStream {
		_ = h.handleStreamResponse(ctx, w, resp.Body, false, time.Now(), metrics)
	} else {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, resp.Body)
	}

	return nil
}

// cachedMimoJWT returns a cached JWT that stays valid for more than the
// refresh margin.
func cachedMimoJWT() (string, bool) {
	mimoJWTMu.Lock()
	defer mimoJWTMu.Unlock()
	if mimoJWT != "" && time.Until(mimoJWTExp) > 5*time.Minute {
		return mimoJWT, true
	}
	return "", false
}

// getMimoJWT returns a valid JWT, bootstrapping one if necessary. The fetch is
// single-flighted and runs outside mimoJWTMu, so concurrent MiMo requests share
// one upstream bootstrap instead of queueing behind the lock.
func getMimoJWT(ctx context.Context) (string, error) {
	if jwt, ok := cachedMimoJWT(); ok {
		return jwt, nil
	}

	// The flight is shared across callers, so the bootstrap must not inherit
	// the initiating caller's cancellation: one client disconnecting would
	// otherwise cancel the HTTP request for everyone waiting on it.
	// WithoutCancel detaches the fetch from any single caller and the timeout
	// bounds it; DoChan lets each caller cancel only its own wait.
	ch := mimoJWTFlight.DoChan("bootstrap", func() (any, error) {
		if jwt, ok := cachedMimoJWT(); ok {
			return jwt, nil
		}
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mimoBootstrapTimeout)
		defer cancel()
		jwt, err := fetchMimoJWT(fetchCtx)
		if err != nil {
			return "", err
		}
		mimoJWTMu.Lock()
		mimoJWT, mimoJWTExp = jwt, time.Now().Add(50*time.Minute)
		mimoJWTMu.Unlock()
		return jwt, nil
	})

	select {
	case res := <-ch:
		if res.Err != nil {
			return "", res.Err
		}
		return res.Val.(string), nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// fetchMimoJWT bootstraps a JWT from the MiMo free endpoint.
func fetchMimoJWT(ctx context.Context) (string, error) {
	fingerprint := generateMimoFingerprint()
	bootstrapBody, err := json.Marshal(map[string]string{"client": fingerprint})
	if err != nil {
		return "", fmt.Errorf("bootstrap marshal: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, mimoBootstrapURL, bytes.NewReader(bootstrapBody))
	if err != nil {
		return "", fmt.Errorf("bootstrap request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("bootstrap request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("bootstrap status: %d", resp.StatusCode)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, constants.MaxUpstreamBodyBytes+1))
	if err != nil {
		return "", fmt.Errorf("bootstrap read: %w", err)
	}
	if int64(len(raw)) > constants.MaxUpstreamBodyBytes {
		return "", fmt.Errorf("bootstrap body exceeds %d bytes", constants.MaxUpstreamBodyBytes)
	}
	var result struct {
		JWT string `json:"jwt"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", fmt.Errorf("bootstrap decode: %w", err)
	}
	if result.JWT == "" {
		return "", fmt.Errorf("bootstrap returned empty JWT")
	}
	return result.JWT, nil
}

// injectMimoMarker ensures the request body has the anti-abuse system message and
// a reasoning_effort the MiMo backend will accept.
func injectMimoMarker(body []byte) []byte {
	var req map[string]any
	if err := json.Unmarshal(body, &req); err != nil {
		return body
	}

	clampMimoEffort(req)

	messages, ok := req["messages"].([]any)
	if !ok {
		return body
	}

	hasMarker := false
	for _, m := range messages {
		msg, ok := m.(map[string]any)
		if !ok {
			continue
		}
		if role, _ := msg["role"].(string); role == "system" {
			if content, _ := msg["content"].(string); strings.Contains(content, mimoSystemMarker) {
				hasMarker = true
				break
			}
		}
	}

	if hasMarker {
		return marshalMimoBody(req, body)
	}

	markerMsg := map[string]any{
		"role":    "system",
		"content": mimoSystemMarker,
	}
	newMessages := append([]any{markerMsg}, messages...)
	req["messages"] = newMessages

	return marshalMimoBody(req, body)
}

// clampMimoEffort downgrades reasoning_effort "max" to "high" for models whose
// declared thinking levels do not include it. mimo-v2.5-pro and v2.6 on this lane
// answer 400 to "max"; v2.5 accepts it, so the decision follows the declared
// levels rather than the model name. Port of upstream 1b72f02e.
func clampMimoEffort(req map[string]any) {
	model, _ := req["model"].(string)
	if model == "" {
		return
	}
	if effort, ok := req["reasoning_effort"].(string); ok && effort != "" {
		req["reasoning_effort"] = providers.ClampDeepseekEffort(mimoProviderID, model, effort)
		return
	}
	if reasoning, ok := req["reasoning"].(map[string]any); ok {
		if effort, ok := reasoning["effort"].(string); ok && effort != "" {
			reasoning["effort"] = providers.ClampDeepseekEffort(mimoProviderID, model, effort)
		}
	}
}

func marshalMimoBody(req map[string]any, original []byte) []byte {
	patched, err := json.Marshal(req, json.Deterministic(true))
	if err != nil {
		log.Error("mimo", "marshal patched request failed", "error", err)
		return original
	}
	return patched
}
