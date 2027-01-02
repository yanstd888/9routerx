// 9RouterX — derived from xrouter's venice executor (MIT,
// open-sse/executors/venice.js). Port and modifications by the maintainers.
package executor

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"

	json "encoding/json/v2"

	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/proxy"
	"github.com/yanstd888/9routerx/internal/tlsstealth"
	"github.com/yanstd888/9routerx/internal/translator"
)

// Venice keyless webchat lane (XRPORT T2a). The outerface endpoint wants a
// short-lived client-attestation token, minted anonymously (no account), and
// then answers a line-delimited JSON stream. This port keeps xrouter's wire
// contract but dials through 9RouterX's own tlsstealth stack instead of a
// wreq port.
const (
	veniceOuterfaceURL    = "https://outerface.venice.ai"
	veniceMiddleface      = "0.1.1272"
	veniceDefaultModel    = "deepseek-v4-1-flash-uncensored"
	veniceTLSProfile      = "chrome_146/windows"
	veniceMintCount       = 5
	veniceTokenGraceSecs  = 60
	veniceFallbackExpiry  = 300
	veniceMaxErrorBodyLen = 300
)

// URLs are variables so tests can point them at an httptest server; production
// never changes them.
var (
	veniceMintURL = veniceOuterfaceURL + "/api/app/user/client_attestation/mint"
	veniceChatURL = veniceOuterfaceURL + "/api/inference/chat"
)

// veniceNewClient is the transport seam: the lane dials with a browser TLS
// fingerprint, tests with a plain httptest client.
var veniceNewClient = func() (*http.Client, error) {
	return tlsstealth.Transport(veniceTLSProfile)
}

var veniceFreeEnabled atomic.Bool

// VeniceFreeEnabled reports whether the keyless venice lane may run. Default
// false (OFF): it is an unofficial keyless lane against a consumer endpoint.
// VENICE_FREE_ENABLED=true forces it on, =false is the operator kill-switch.
func VeniceFreeEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("VENICE_FREE_ENABLED"))) {
	case "true", "1":
		return true
	case "false", "0":
		return false
	}
	return veniceFreeEnabled.Load()
}

// CheckVeniceFreeAllowed writes a 403 when the lane is disabled.
func CheckVeniceFreeAllowed(w http.ResponseWriter) bool {
	if !VeniceFreeEnabled() {
		handlerutil.WriteJSONErrorCode(w, http.StatusForbidden, "venice_free_disabled",
			"venice-free is disabled by policy (unofficial keyless lane; set VENICE_FREE_ENABLED=true to enable)")
		return false
	}
	return true
}

// veniceTokenPool caches the attestation tokens one mint returns. A token is
// bound to the TLS session that minted it, so the pool and the client must
// come from the same process stack.
type veniceTokenPool struct {
	mu        sync.Mutex
	tokens    []string
	expiresAt int64 // unix seconds
	mint      singleflight.Group
}

var venicePool veniceTokenPool

// take returns a fresh token, minting a batch when the pool is empty or the
// batch is within the grace window of expiring. The lock is never held across
// the mint network call; concurrent callers coalesce on one mint.
func (p *veniceTokenPool) take(ctx context.Context, client *http.Client) (string, error) {
	if token, ok := p.pop(); ok {
		return token, nil
	}
	if _, err, _ := p.mint.Do("mint", func() (any, error) {
		if _, ok := p.pop(); ok {
			// Another caller already published a fresh batch while this
			// goroutine waited for the flight.
			return nil, nil
		}
		tokens, expiresAt, err := mintVeniceTokens(ctx, client)
		if err != nil {
			return nil, err
		}
		p.mu.Lock()
		p.tokens, p.expiresAt = tokens, expiresAt
		p.mu.Unlock()
		return nil, nil
	}); err != nil {
		return "", err
	}
	if token, ok := p.pop(); ok {
		return token, nil
	}
	return "", fmt.Errorf("venice-free: mint returned no tokens")
}

// pop removes and returns a token when the batch is outside the grace window.
func (p *veniceTokenPool) pop() (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.tokens) == 0 || time.Now().Unix()+veniceTokenGraceSecs >= p.expiresAt {
		return "", false
	}
	token := p.tokens[0]
	p.tokens = p.tokens[1:]
	return token, true
}

// invalidate drops the cached batch, so the next take mints a new one.
func (p *veniceTokenPool) invalidate() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tokens, p.expiresAt = nil, 0
}

// mintVeniceTokens asks outerface for a batch of attestation tokens.
func mintVeniceTokens(ctx context.Context, client *http.Client) ([]string, int64, error) {
	body := fmt.Sprintf(`{"count":%d,"env":{"nativeIntegrityOk":true,"webdriver":false,"unexpectedGlobalsCount":0}}`, veniceMintCount)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, veniceMintURL, strings.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	for k, v := range veniceMiddlefaceHeaders() {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("venice-free: mint transport: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("venice-free: mint HTTP %d: %s", resp.StatusCode, truncateForError(raw))
	}
	var parsed struct {
		ExpiresAt int64 `json:"expiresAt"`
		Tokens    []struct {
			Token string `json:"token"`
		} `json:"tokens"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, 0, fmt.Errorf("venice-free: mint response: %w", err)
	}
	tokens := make([]string, 0, len(parsed.Tokens))
	for _, t := range parsed.Tokens {
		if t.Token != "" {
			tokens = append(tokens, t.Token)
		}
	}
	if len(tokens) == 0 {
		return nil, 0, fmt.Errorf("venice-free: mint returned no tokens")
	}
	expiresAt := parsed.ExpiresAt
	if expiresAt == 0 {
		expiresAt = time.Now().Unix() + veniceFallbackExpiry
	}
	return tokens, expiresAt, nil
}

// veniceMiddlefaceHeaders is the header set the official middleface client
// sends. Sec-CH-UA is the one the owner pinned; the rest are the fields
// xrouter sends beside it.
func veniceMiddlefaceHeaders() map[string]string {
	return map[string]string{
		"Content-Type":                  "application/json",
		"Accept":                        "application/json",
		"Origin":                        "https://venice.ai",
		"Referer":                       "https://venice.ai/chat/v2",
		"User-Agent":                    "venice-middleface/" + veniceMiddleface,
		"x-venice-middleface-version":   veniceMiddleface,
		"x-venice-request-timestamp-ms": fmt.Sprint(time.Now().UnixMilli()),
		"Sec-CH-UA":                     `"Not(A:Brand";v="99", "Google Chrome";v="133", "Chromium";v="133"`,
		"Sec-CH-UA-Mobile":              "?0",
		"Sec-CH-UA-Platform":            `"Windows"`,
		"Sec-Fetch-Dest":                "empty",
		"Sec-Fetch-Mode":                "cors",
		"Sec-Fetch-Site":                "same-site",
	}
}

// truncateForError keeps an upstream error body short enough for a log line.
func truncateForError(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > veniceMaxErrorBodyLen {
		return s[:veniceMaxErrorBodyLen]
	}
	return s
}

// resolveVeniceModel strips the routing prefixes and fills the default.
func resolveVeniceModel(raw string) string {
	id := strings.TrimSpace(raw)
	for _, prefix := range []string{"venice-free/", "venice/", "venice-ai/", "veniceai/"} {
		id = strings.TrimPrefix(id, prefix)
	}
	if id == "" || id == "auto" {
		return veniceDefaultModel
	}
	return id
}

// buildVenicePayload converts the OpenAI request into outerface's body: system
// turns become systemPrompt, tool results and assistant tool calls become
// plain prompt text (the endpoint has no tool channel).
func buildVenicePayload(model string, messages []translator.OpenAIMessage, temperature, topP *float64) map[string]any {
	var system []string
	prompt := make([]map[string]string, 0, len(messages))
	for _, m := range messages {
		text := veniceMessageText(m)
		switch m.Role {
		case "system":
			system = append(system, text)
		case "tool":
			label := "[Tool Result]"
			if m.ToolCallID != "" {
				label = "[Tool Result " + m.ToolCallID + "]"
			}
			prompt = append(prompt, map[string]string{"role": "user", "content": label + ":\n" + text})
		case "assistant":
			if len(m.ToolCalls) > 0 {
				var calls strings.Builder
				calls.WriteString(text)
				for _, tc := range m.ToolCalls {
					if calls.Len() > 0 {
						calls.WriteString("\n")
					}
					fmt.Fprintf(&calls, `<tool_call>{"name":%q,"arguments":%s}</tool_call>`,
						tc.Function.Name, tc.Function.Arguments)
				}
				text = calls.String()
			}
			prompt = append(prompt, map[string]string{"role": "assistant", "content": text})
		default:
			prompt = append(prompt, map[string]string{"role": "user", "content": text})
		}
	}
	hasUser := false
	for _, m := range prompt {
		if m["role"] == "user" {
			hasUser = true
			break
		}
	}
	if !hasUser {
		prompt = append(prompt, map[string]string{"role": "user", "content": "Hello"})
	}
	payload := map[string]any{
		"requestId":   veniceRequestID(),
		"modelId":     model,
		"prompt":      prompt,
		"temperature": 0.7,
		"topP":        0.9,
		"simpleMode":  false,
	}
	if temperature != nil {
		payload["temperature"] = *temperature
	}
	if topP != nil {
		payload["topP"] = *topP
	}
	if len(system) > 0 {
		payload["systemPrompt"] = strings.Join(system, "\n\n")
	}
	return payload
}

// veniceMessageText is a message's content as text: a string as-is, anything
// else (a parts array with images) serialized, the way xrouter forwards it.
func veniceMessageText(m translator.OpenAIMessage) string {
	if s, ok := m.Content.(string); ok {
		return s
	}
	if m.Content == nil {
		return ""
	}
	b, err := json.Marshal(m.Content)
	if err != nil {
		return ""
	}
	return string(b)
}

// veniceRequestID is the UUID-shaped id the endpoint expects; crypto/rand is
// enough and adds no dependency.
func veniceRequestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("req-%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// ForwardVeniceFree handles chat completions for the venice-free lane.
func ForwardVeniceFree(w http.ResponseWriter, req *Request) error {
	if !CheckVeniceFreeAllowed(w) {
		return fmt.Errorf("venice-free: disabled")
	}
	var parsed struct {
		Model       string                     `json:"model"`
		Messages    []translator.OpenAIMessage `json:"messages"`
		Stream      bool                       `json:"stream"`
		Temperature *float64                   `json:"temperature"`
		TopP        *float64                   `json:"top_p"`
	}
	if err := json.Unmarshal(req.Body, &parsed); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "venice-free: invalid request body")
		return err
	}
	model := resolveVeniceModel(parsed.Model)
	payloadBytes, err := json.Marshal(buildVenicePayload(model, parsed.Messages, parsed.Temperature, parsed.TopP))
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "venice-free: marshal error")
		return err
	}
	ctx := req.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	client, err := veniceNewClient()
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "venice-free: "+err.Error())
		return err
	}
	endpoint := veniceChatURL
	if req.Config != nil && strings.TrimSpace(req.Config.BaseURL) != "" {
		endpoint = req.Config.BaseURL
	}

	resp, err := veniceInferenceWithRetry(ctx, client, endpoint, payloadBytes)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadGateway, "venice-free: "+err.Error())
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		handlerutil.WriteJSONError(w, resp.StatusCode, fmt.Sprintf("venice-free: upstream error %d: %s", resp.StatusCode, truncateForError(bodyBytes)))
		return &proxy.UpstreamError{StatusCode: resp.StatusCode, Body: bodyBytes}
	}
	return streamVeniceFreeResponse(w, resp.Body, model, req.IsStream)
}

// veniceInferenceWithRetry sends one chat request, and on 401/403 (a stale or
// session-bound attestation token) mints once more and retries.
func veniceInferenceWithRetry(ctx context.Context, client *http.Client, endpoint string, payload []byte) (*http.Response, error) {
	resp, err := veniceInference(ctx, client, endpoint, payload)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
		return resp, nil
	}
	_ = resp.Body.Close()
	venicePool.invalidate()
	return veniceInference(ctx, client, endpoint, payload)
}

// veniceInference sends one chat request with a fresh attestation token.
func veniceInference(ctx context.Context, client *http.Client, endpoint string, payload []byte) (*http.Response, error) {
	token, err := venicePool.take(ctx, client)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	for k, v := range veniceMiddlefaceHeaders() {
		httpReq.Header.Set(k, v)
	}
	httpReq.Header.Set("Accept", "text/event-stream, application/json, */*")
	httpReq.Header.Set("x-venice-client-attestation", token)
	return client.Do(httpReq)
}

// veniceContentDelta extracts the text from one line of the outerface stream.
func veniceContentDelta(line []byte) (string, bool) {
	var event struct {
		Kind    string `json:"kind"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(line, &event); err != nil {
		return "", false
	}
	if event.Kind == "content" && event.Content != "" {
		return event.Content, true
	}
	return "", false
}

// streamVeniceFreeResponse converts the line-JSON stream into OpenAI SSE, or
// aggregates it into one completion for a non-streaming caller.
func streamVeniceFreeResponse(w http.ResponseWriter, upstream io.Reader, model string, isStream bool) error {
	scanner := bufio.NewScanner(cappedStream(upstream))
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	flusher, isFlusher := w.(http.Flusher)
	if isStream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.WriteHeader(http.StatusOK)
		if isFlusher {
			flusher.Flush()
		}
	}
	var accumulated strings.Builder
	id := fmt.Sprintf("chatcmpl-venice-%d", time.Now().UnixMilli())
	for scanner.Scan() {
		delta, ok := veniceContentDelta(scanner.Bytes())
		if !ok {
			continue
		}
		accumulated.WriteString(delta)
		if !isStream {
			continue
		}
		chunk := map[string]any{
			"id": id, "object": "chat.completion.chunk", "created": time.Now().Unix(), "model": model,
			"choices": []any{map[string]any{
				"index": 0, "delta": map[string]string{"content": delta}, "finish_reason": nil,
			}},
		}
		chunkBytes, _ := json.Marshal(chunk)
		_, _ = fmt.Fprintf(w, "data: %s\n\n", chunkBytes)
		if isFlusher {
			flusher.Flush()
		}
	}
	if err := scanner.Err(); err != nil {
		if isStream {
			// HTTP 200 went out before the body was read, so a read failure is
			// only reportable in-band: the frame carries the closing [DONE].
			_, _ = w.Write(proxy.BuildStreamErrorBytes(http.StatusBadGateway, "venice-free: stream read: "+err.Error(), proxy.SSEFormatOpenAI))
			if isFlusher {
				flusher.Flush()
			}
		}
		return fmt.Errorf("venice-free: stream read: %w", err)
	}
	if isStream {
		termChunk := map[string]any{
			"id": id, "object": "chat.completion.chunk", "created": time.Now().Unix(), "model": model,
			"choices": []any{map[string]any{"index": 0, "delta": map[string]string{}, "finish_reason": "stop"}},
		}
		termBytes, _ := json.Marshal(termChunk)
		_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", termBytes)
		if isFlusher {
			flusher.Flush()
		}
		return nil
	}
	fullText := accumulated.String()
	fullResp := map[string]any{
		"id": id, "object": "chat.completion", "created": time.Now().Unix(), "model": model,
		"choices": []any{map[string]any{
			"index":         0,
			"message":       map[string]string{"role": "assistant", "content": fullText},
			"finish_reason": "stop",
		}},
		"usage": map[string]int{
			"prompt_tokens":     15,
			"completion_tokens": (len(fullText) + 3) / 4,
			"total_tokens":      15 + (len(fullText)+3)/4,
		},
	}
	handlerutil.WriteJSON(w, http.StatusOK, fullResp)
	return nil
}
