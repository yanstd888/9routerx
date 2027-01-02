// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package proxy

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/yanstd888/9routerx/internal/constants"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/log"
	"github.com/yanstd888/9routerx/internal/providers"
	"github.com/yanstd888/9routerx/internal/translator"
)

// antigravityDailyBaseURL is the Cloud Code host that serves Antigravity
// chat for entitled accounts; antigravityFallbackBaseURL is the current
// host, kept as a second attempt for when the legacy daily host is gone
// (transport failure, 404/410, gateway 5xx). Quota/auth/client errors
// (429/401/403/400) never fall back: the second host would only repeat
// them, and a real quota 429 must surface for cooldown handling.
const (
	antigravityDailyBaseURL    = "https://daily-cloudcode-pa.googleapis.com"
	antigravityFallbackBaseURL = "https://cloudcode-pa.googleapis.com"
)

// ForwardGemini sends an OpenAI-format request to a Gemini-native endpoint.
// projectID is non-empty for antigravity. Antigravity/gemini-cli chat
// targets the daily host first and falls back to the current host only
// when the daily host itself appears gone (see hostFallbackEligible).
func ForwardGemini(ctx context.Context, client *http.Client, cfg *providers.ProviderConfig, apiKey, bodyStr string, isStream bool, projectID, modelName string) (*http.Response, error) {
	resp, err := forwardGeminiOnce(ctx, client, cfg, apiKey, bodyStr, isStream, projectID, modelName, "")
	if err == nil || projectID == "" || cfg == nil || !hostFallbackEligible(ctx, err) {
		return resp, err
	}
	base := strings.TrimRight(cfg.BaseURL, "/")
	var alt string
	switch base {
	case antigravityDailyBaseURL:
		alt = antigravityFallbackBaseURL
	case antigravityDailyBaseURL + "/v1internal":
		alt = antigravityFallbackBaseURL + "/v1internal"
	default:
		return resp, err
	}
	log.Warn("gemini", "daily cloudcode host unreachable, retrying on fallback host", "model", modelName, "error", err)
	fbResp, fbErr := forwardGeminiOnce(ctx, client, cfg, apiKey, bodyStr, isStream, projectID, modelName, alt)
	if fbErr == nil {
		return fbResp, nil
	}
	// The fallback host answers 429 RESOURCE_EXHAUSTED to entitled Starter
	// accounts even when quota is untouched. If the daily attempt was not
	// itself a quota/auth verdict, a fallback 429/401/403 must not become
	// one: the handler would block the model as if quota were spent.
	// Surface the original daily error instead.
	var fbUErr *UpstreamError
	if errors.As(fbErr, &fbUErr) {
		switch fbUErr.StatusCode {
		case http.StatusTooManyRequests, http.StatusUnauthorized, http.StatusForbidden:
			log.Warn("gemini", "fallback host verdict discarded; daily error stands", "model", modelName, "fallbackStatus", fbUErr.StatusCode, "error", err)
			return nil, err
		}
	}
	return nil, fmt.Errorf("fallback host also failed (%s); original daily error: %w", fbErr.Error(), err)
}

// hostFallbackEligible reports whether a failed daily-host attempt may be
// retried on the fallback host: transport failures and host-gone/gateway
// statuses only. Context cancellation and quota/auth/client verdicts are
// final.
func hostFallbackEligible(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil {
		return false
	}
	var uErr *UpstreamError
	if errors.As(err, &uErr) {
		switch uErr.StatusCode {
		case http.StatusNotFound, http.StatusGone,
			http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			return true
		}
		return false
	}
	// Only a genuine transport failure may retry. Translation, wrap, and
	// request-construction errors are deterministic: retrying them on the
	// second host repeats the same failure and buries the original error.
	var urlErr *url.Error
	return errors.As(err, &urlErr)
}

func forwardGeminiOnce(ctx context.Context, client *http.Client, cfg *providers.ProviderConfig, apiKey, bodyStr string, isStream bool, projectID, modelName, baseURLOverride string) (*http.Response, error) {
	body := []byte(bodyStr)
	if projectID != "" {
		// Body-inspecting tier resolution (upstream getModelUpstreamId): an
		// unadorned id follows the client's reasoning effort when the catalog
		// has that variant.
		modelName = translator.AntigravityTieredModel(modelName, body)
	}

	var sendBody []byte
	if projectID != "" && translator.IsAntigravityImageModel(modelName) {
		isStream = false
		cleanModel, aspectRatio := translator.ParseImageConfig(modelName)

		var oreq struct {
			Prompt   string `json:"prompt"`
			Messages []struct {
				Content any `json:"content"`
			} `json:"messages"`
		}
		prompt := ""
		if err := json.Unmarshal(body, &oreq); err == nil {
			if oreq.Prompt != "" {
				prompt = oreq.Prompt
			} else {
				for _, m := range oreq.Messages {
					if s, ok := m.Content.(string); ok && s != "" {
						prompt = s
					}
				}
			}
		}

		wrapped, err := translator.WrapAntigravityImageRequest(prompt, "", projectID, cleanModel, aspectRatio)
		if err != nil {
			return nil, fmt.Errorf("wrap antigravity image: %w", err)
		}
		sendBody = wrapped
	} else {
		// Translate OpenAI → Gemini native
		geminiBody, err := translator.TranslateOpenAIToGeminiWithSession(body, handlerutil.GetSessionID(ctx))
		if err != nil {
			return nil, fmt.Errorf("translate to Gemini: %w", err)
		}
		if translator.GeminiSafetyRequested(ctx) {
			geminiBody, err = translator.ApplyGeminiSafetySettings(geminiBody)
			if err != nil {
				return nil, fmt.Errorf("apply safetySettings: %w", err)
			}
		}

		// Wrap for antigravity if needed
		sendBody = geminiBody
		if projectID != "" {
			wrapped, err := translator.WrapForAntigravity(geminiBody, projectID, modelName)
			if err != nil {
				return nil, fmt.Errorf("wrap for antigravity: %w", err)
			}
			sendBody = wrapped
		}
	}

	// Build URL. A stored base may already carry a Gemini version segment
	// (/v1beta, /v1internal, /v1) or an OpenAI-compatible path; this function
	// appends its own version below, so keep only the origin up to it.
	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	if baseURLOverride != "" {
		baseURL = strings.TrimRight(baseURLOverride, "/")
	}
	if idx := strings.Index(baseURL, "/v1"); idx != -1 {
		baseURL = baseURL[:idx]
	}

	action := "generateContent"
	if isStream {
		action = "streamGenerateContent?alt=sse"
	}
	var requestURL string
	if projectID != "" {
		requestURL = fmt.Sprintf("%s/v1internal:%s", baseURL, action)
	} else {
		modelSeg, segErr := ModelURLSegment(modelName)
		if segErr != nil {
			return nil, &UpstreamError{
				StatusCode: http.StatusUnprocessableEntity,
				Body:       []byte(`{"error":{"message":"` + segErr.Error() + `","type":"invalid_request_error","code":422}}`),
			}
		}
		requestURL = fmt.Sprintf("%s/v1beta/models/%s:%s", baseURL, modelSeg, action)
	}

	headers := map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer " + apiKey,
		"User-Agent":    providers.AntigravityCLIUserAgent,
	}

	req, err := http.NewRequestWithContext(ctx, "POST", requestURL, bytes.NewReader(sendBody))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		if isTransientGeminiTransportError(err) {
			return nil, UpstreamFailure(http.StatusBadGateway, fmt.Sprintf("ForwardGemini antigravity transport: %v", err))
		}
		return nil, fmt.Errorf("upstream request: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		errBody, readErr := io.ReadAll(io.LimitReader(resp.Body, constants.UpstreamErrLimit))
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, &UpstreamError{StatusCode: resp.StatusCode, Body: errBody, Header: resp.Header, ReadErr: readErr}
		}
		// A request body can hold the operator's prompt and credentials. Only
		// write it to disk when the operator explicitly opted in; off by default.
		debugDump := os.Getenv("9RX_DEBUG_DUMP") == "1"
		if resp.StatusCode == http.StatusBadRequest {
			if debugDump {
				// GS-06: a fixed /tmp path follows a symlink planted by another
				// local user; CreateTemp creates a fresh 0600 file with a random
				// name instead.
				dumpPath, _ := writeDebugDump("9router-gemini-400-*.json", sendBody)
				preview := sendBody
				if len(preview) > 8000 {
					preview = preview[:8000]
				}
				log.Warn("gemini", "dumped 400 request", "path", dumpPath, "model", modelName, "bytes", len(sendBody), "error", string(errBody[:min(500, len(errBody))]), "preview", string(preview))
			} else {
				log.Warn("gemini", "gemini 400 rejected", "model", modelName, "error", string(errBody[:min(500, len(errBody))]))
			}
		}
		if bytes.Contains(errBody, []byte("thought signature")) || bytes.Contains(errBody, []byte("Thought signature")) {
			if debugDump {
				dumpPath, _ := writeDebugDump("9router-ag-debug-*.json", sendBody)
				log.Warn("gemini", "dumped thought-signature request", "path", dumpPath, "model", modelName, "bytes", len(sendBody), "error", string(errBody[:min(200, len(errBody))]))
				preview := sendBody
				if len(preview) > 4000 {
					preview = preview[:4000]
				}
				log.Warn("gemini", "thought-signature preview", "preview", string(preview))
			} else {
				log.Warn("gemini", "thought-signature rejected", "model", modelName, "error", string(errBody[:min(200, len(errBody))]))
			}

			// Retry with a known-valid default signature. Stripping makes
			// Gemini 3 complain about missing signature; replacing with the
			// default (same as Next.js backfill) gives the backend a
			// signature it accepts for the cloaked tool history.
			replaced := translator.ReplaceThoughtSignatures(sendBody, translator.DefaultThinkingSignature)
			if !bytes.Equal(replaced, sendBody) {
				log.Warn("gemini", "retrying with default thoughtSignature", "model", modelName)
				req2, err := http.NewRequestWithContext(ctx, "POST", requestURL, bytes.NewReader(replaced))
				if err == nil {
					for k, v := range headers {
						req2.Header.Set(k, v)
					}
					if resp2, err := client.Do(req2); err == nil {
						if resp2.StatusCode == http.StatusOK {
							return resp2, nil
						}
						errBody2, _ := io.ReadAll(io.LimitReader(resp2.Body, constants.UpstreamErrLimit))
						_ = resp2.Body.Close()
						log.Warn("gemini", "retry with default thoughtSignature also failed", "status", resp2.StatusCode, "body", string(errBody2[:min(500, len(errBody2))]))
						// Fall through to try stripping as last resort
						if bytes.Contains(errBody2, []byte("thought signature")) || bytes.Contains(errBody2, []byte("Thought signature")) {
							stripped := translator.StripThoughtSignatures(replaced)
							if !bytes.Equal(stripped, replaced) {
								log.Warn("gemini", "retrying without thoughtSignature", "model", modelName)
								req3, err := http.NewRequestWithContext(ctx, "POST", requestURL, bytes.NewReader(stripped))
								if err == nil {
									for k, v := range headers {
										req3.Header.Set(k, v)
									}
									if resp3, err := client.Do(req3); err == nil {
										if resp3.StatusCode == http.StatusOK {
											return resp3, nil
										}
										errBody3, _ := io.ReadAll(io.LimitReader(resp3.Body, constants.UpstreamErrLimit))
										_ = resp3.Body.Close()
										log.Warn("gemini", "retry without thoughtSignature also failed", "status", resp3.StatusCode, "body", string(errBody3[:min(500, len(errBody3))]))
										return nil, &UpstreamError{StatusCode: resp3.StatusCode, Body: errBody3, Header: resp3.Header}
									}
								}
							}
						}
						return nil, &UpstreamError{StatusCode: resp2.StatusCode, Body: errBody2, Header: resp2.Header}
					}
				}
			}
		}
		return nil, &UpstreamError{StatusCode: resp.StatusCode, Body: errBody, Header: resp.Header}
	}
	return resp, nil
}

// isTransientGeminiTransportError reports whether a client.Do failure is a
// transient upstream fault (header timeout, HTTP/2 stream timeout, EOF)
// that the combo layer should fail over on — mirroring upstream's
// ANTIGRAVITY_TRANSIENT_ERROR_PATTERNS (/timeout/i) and DEFAULT_RETRY_CONFIG
// 502 handling. A plain error here is not UpstreamError, so the combo loop
// treats it as a terminal 502 without the RetryableStatusCodes lock/
// exclusion path and without retrying.
func isTransientGeminiTransportError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Timeout() {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"http2: timeo",
		"timeout awaiting response headers",
		"awaiting response headers",
		"server closed idle connection",
		"eof",
		"connection reset by peer",
		"connection refused",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

// writeDebugDump writes a debug body to a fresh 0600 temp file with a random
// name (GS-06). A fixed path under /tmp can be pre-planted as a symlink by
// another local user, and os.WriteFile would follow it.
func writeDebugDump(pattern string, body []byte) (string, error) {
	f, err := os.CreateTemp("", pattern)
	if err != nil {
		return "", err
	}
	name := f.Name()
	if _, err := f.Write(body); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return "", err
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}
