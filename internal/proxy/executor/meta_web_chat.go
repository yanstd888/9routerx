// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and
// modifications by the maintainers — https://t.me/aiclub_id
//
// Meta AI (meta.ai) web-session chat executor for the meta-web provider.
// Orchestrator ported from OmniRoute muse-spark-web.ts (v3.8.55 @ cc595e50, MIT).
//
// Chat flow: (1) GraphQL warmup initialises the conversation, (2) GraphQL
// mode-switch sets the reasoning level, (3) a WebSocket prompt frame carries
// the prompt and streams the reply as full/patch JSON events. The OpenAI
// response is built from the accumulated text and streamed as SSE.
//
// The conversation-continuation cache lets a stateless OpenAI history present
// as one growing meta.ai conversation (see upstream muse-spark-web.ts for the
// reasoning). Caching is keyed by connection + model + a SHA-256 of the
// normalized history prefix ending at the last assistant turn.
package executor

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	json "encoding/json/v2"

	"github.com/gorilla/websocket"

	"9routerx/proxy/internal/handlerutil"
	"9routerx/proxy/internal/proxy"
	"9routerx/proxy/internal/translator"
)

const (
	// metaAIWarmupDocID initialises a new conversation on Meta's side.
	metaAIWarmupDocID = "e7f802582dbfed8e181b012e010993eb"
	// metaAIModeSwitchDocID sets the reasoning level (think_fast/hard).
	metaAIModeSwitchDocID = "c32bbe999c48e64e855dc63177d5153f"
	// metaAIWSAppID is the Meta web client app id sent in the WS URL params.
	metaAIWSAppID = "1522763855472543"
	// metaAIWSChatTimeout bounds one WS chat exchange. A hung gateway must
	// not block the request indefinitely.
	metaAIWSChatTimeout = 60 * time.Second
	// metaAIWSWriteTimeout bounds a single WS write.
	metaAIWSWriteTimeout = 10 * time.Second
	// metaAIWSMsgSizeLimit bounds one inbound WS message (the gateway sends
	// JSON text frames; a runaway reply must not OOM the process).
	metaAIWSMsgSizeLimit = 4 << 20
	// metaAIWSReplyBytesLimit bounds the whole reply. The per-message limit
	// alone leaves the total to the link speed and the exchange timeout.
	metaAIWSReplyBytesLimit = 8 << 20
	// metaConvCacheMax caps the continuation cache; entries are ~250 B so
	// 5000 is ~1.25 MB.
	metaConvCacheMax = 5000
	// metaConvCacheTTL bounds how long a cached conversation id stays valid.
	metaConvCacheTTL = 30 * time.Minute
)

// metaAIWSURL is the WebSocket gateway endpoint; var so the test suite can aim
// it at a fake gateway.
var metaAIWSURL = "wss://gateway.meta.ai/ws/clippy"

// metaAIConversation is a cached (connection, model, history-prefix) -> meta.ai
// conversation mapping.
type metaAIConversation struct {
	conversationID string
	branchPath     string
	expiresAt      time.Time
}

var (
	metaConvCacheMu sync.Mutex
	metaConvCache   = map[string]metaAIConversation{}
)

// ForwardMetaWeb handles chat completions for Meta AI via web session.
// Distinct from muse (Meta Model API) and muse-web (Baidu Yiyan/ERNIE).
func ForwardMetaWeb(w http.ResponseWriter, req *Request) error {
	if !CheckWebExecutorAllowed(w, "meta-web") {
		return &proxy.UpstreamError{
			StatusCode: http.StatusForbidden,
			Body:       []byte(`{"error":{"code":"web_executors_disabled","message":"meta-web is disabled by policy","type":"policy_error"}}`),
		}
	}

	var parsed struct {
		Model    string                     `json:"model"`
		Messages []translator.OpenAIMessage `json:"messages"`
		Stream   bool                       `json:"stream"`
	}
	if err := json.Unmarshal(req.Body, &parsed); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "meta-web: invalid request body")
		return err
	}

	rawCookie := resolveMetaAiCookieInput(req)
	if rawCookie == "" {
		return metaAIWriteError(w, http.StatusUnauthorized, "missing_session",
			"meta-web: missing meta.ai session cookie (ecto_1_sess)")
	}
	wsAuth := resolveMetaAiWSAuthorization(req, rawCookie)

	ctx := req.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	client := req.Client
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}

	model := strings.TrimPrefix(parsed.Model, "meta-web/")
	modelInfo := metaAIModelInfoFor(model)

	// Normalize OpenAI messages into a folded prompt (new conversation) or a
	// latest-user-content (continuation).
	foldedPrompt, latestUser, lastAssistantIndex, historyPrefix := renderMetaAiMessages(parsed.Messages)

	// Conversation continuation cache lookup.
	var conversationID, branchPath string
	var isNewConversation bool
	cacheKey := metaAIContinuationCacheKey(req, model, historyPrefix, lastAssistantIndex)
	if cacheKey != "" && latestUser != "" {
		if cached := metaAILookupConversation(cacheKey); cached != nil {
			conversationID = cached.conversationID
			branchPath = cached.branchPath
			isNewConversation = false
		}
	}
	if conversationID == "" {
		conversationID = metaAIGenerateConversationID()
		branchPath = "0"
		isNewConversation = true
	}
	prompt := latestUser
	if isNewConversation {
		prompt = foldedPrompt
	}
	templateB64 := metaWSHomeTemplateB64
	if !isNewConversation {
		templateB64 = metaWSChatTemplateB64
	}

	// Step 1: warmup.
	if err := metaAIGraphqlPost(ctx, client, rawCookie, metaAIWarmupDocID, map[string]any{
		"conversationId": conversationID,
	}); err != nil {
		return metaAIWriteError(w, 502, "meta_ai_warmup_failed", err.Error())
	}

	// Step 2: mode-switch.
	if err := metaAIGraphqlPost(ctx, client, rawCookie, metaAIModeSwitchDocID, map[string]any{
		"input": map[string]any{
			"conversationId": conversationID,
			"mode":           modelInfo.mode,
		},
	}); err != nil {
		return metaAIWriteError(w, 502, "meta_ai_mode_switch_failed", err.Error())
	}

	// Step 3: WS chat.
	wsResult := metaAIWSChat(ctx, wsAuth, rawCookie, prompt, conversationID, templateB64)
	if wsResult.error != "" {
		status := 502
		lower := strings.ToLower(wsResult.error)
		if strings.Contains(lower, "auth") || strings.Contains(lower, "401") {
			status = 401
		}
		return metaAIWriteError(w, status, "meta_ai_ws_error", wsResult.error)
	}

	content := wsResult.content
	if content == "" && len(wsResult.deltas) == 0 {
		return metaAIWriteError(w, 502, "meta_ai_empty_response", "Meta AI returned no assistant content")
	}

	// Cache the conversation for continuation on the next request. The cache
	// key hashes the history prefix ending at the assistant turn we are
	// about to create — exactly what the next request with the full history
	// will compute on its way in.
	if content != "" && cacheKey != "" {
		metaAIRememberConversation(cacheKey, conversationID, branchPath)
	}

	return streamMetaAiResponse(w, wsResult.deltas, content, model, parsed.Stream)
}

// resolveMetaAiCookieInput pulls the operator-pasted cookie from the request.
func resolveMetaAiCookieInput(req *Request) string {
	if req.APIKey != "" && req.APIKey != "anonymous" {
		return strings.TrimSpace(req.APIKey)
	}
	if req.ConnData != nil {
		for _, key := range []string{"cookie", "Cookie", "sessionCookie", "ecto_1_sess", "apiKey", "accessToken"} {
			if v, ok := req.ConnData[key].(string); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
	}
	return ""
}

// resolveMetaAiWSAuthorization extracts the WS `ecto1:...` token from
// providerSpecificData.authorization or from the pasted cookie line. A missing
// token is non-fatal here — the WS chat will fail with a specific error if the
// gateway rejects the anonymous frame.
func resolveMetaAiWSAuthorization(req *Request, cookieHeader string) string {
	if req.ConnData != nil {
		if auth, ok := req.ConnData["authorization"].(string); ok && strings.TrimSpace(auth) != "" {
			return strings.TrimSpace(auth)
		}
	}
	return extractMetaAiWSAuthorization(cookieHeader)
}

// renderMetaAiMessages flattens an OpenAI message array into (folded prompt,
// latest user content, last assistant index, normalized history prefix). The
// folded prompt joins every message as "role: content"; the latest user content
// is used for continuations; the history prefix is the normalized messages up
// to and including the last assistant turn, which is what a continuation is
// keyed on.
func renderMetaAiMessages(messages []translator.OpenAIMessage) (foldedPrompt, latestUser string, lastAssistantIndex int, historyPrefix string) {
	type normalized struct {
		role    string
		content string
	}
	var extracted []normalized
	lastUserIndex := -1

	for _, m := range messages {
		role := m.Role
		if role == "developer" {
			role = "system"
		}
		content := extractMetaAiMessageText(m.Content)
		if content == "" {
			continue
		}
		extracted = append(extracted, normalized{role: role, content: content})
		if role == "user" {
			lastUserIndex = len(extracted) - 1
		}
		if role == "assistant" {
			lastAssistantIndex = len(extracted) - 1
		}
	}

	if len(extracted) == 0 {
		return "", "", -1, ""
	}

	var parts []string
	for i, m := range extracted {
		if i == lastUserIndex {
			parts = append(parts, m.content)
		} else {
			parts = append(parts, m.role+": "+m.content)
		}
	}
	foldedPrompt = strings.Join(parts, "\n\n")
	if lastUserIndex >= 0 {
		latestUser = extracted[lastUserIndex].content
	}
	var prefix strings.Builder
	for i := 0; i <= lastAssistantIndex; i++ {
		prefix.WriteString(extracted[i].role)
		prefix.WriteString(": ")
		prefix.WriteString(extracted[i].content)
		prefix.WriteString("\n")
	}
	return foldedPrompt, latestUser, lastAssistantIndex, prefix.String()
}

// extractMetaAiMessageText flattens OpenAI content (string or typed blocks) to
// a single string.
func extractMetaAiMessageText(content any) string {
	switch v := content.(type) {
	case string:
		return strings.TrimSpace(v)
	case []any:
		var parts []string
		for _, block := range v {
			m, ok := block.(map[string]any)
			if !ok {
				continue
			}
			if text, ok := m["text"].(string); ok && strings.TrimSpace(text) != "" {
				parts = append(parts, strings.TrimSpace(text))
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

// metaAIContinuationCacheKey derives the SHA-256 cache key for a conversation
// continuation. Returns "" when the request cannot be a continuation (no prior
// assistant turn or no connection id).
//
// The entry names one meta.ai conversation, so its key has to bind to the
// conversation it names: the normalized history prefix (through the last
// assistant turn) and the dispatching API key, not just the connection and the
// assistant-turn count. Without them any client on the same connection with the
// same model and turn count continues another client's conversation.
func metaAIContinuationCacheKey(req *Request, model, historyPrefix string, lastAssistantIndex int) string {
	if lastAssistantIndex < 0 || req.ConnectionID == "" {
		return ""
	}
	h := sha256.New()
	writeMetaAIKeyField(h, "conn", req.ConnectionID)
	writeMetaAIKeyField(h, "key", authenticatedKeyID(req.Ctx))
	writeMetaAIKeyField(h, "model", model)
	writeMetaAIKeyField(h, "history", historyPrefix)
	return hex.EncodeToString(h.Sum(nil))
}

// writeMetaAIKeyField writes one length-delimited field so a separator inside a
// value cannot imitate the boundary between fields.
func writeMetaAIKeyField(h io.Writer, label, value string) {
	_, _ = fmt.Fprintf(h, "%s:%d:", label, len(value))
	_, _ = io.WriteString(h, value)
	_, _ = h.Write([]byte{'\n'})
}

func metaAILookupConversation(key string) *metaAIConversation {
	metaConvCacheMu.Lock()
	defer metaConvCacheMu.Unlock()
	entry, ok := metaConvCache[key]
	if !ok || time.Now().After(entry.expiresAt) {
		return nil
	}
	return &entry
}

func metaAIRememberConversation(key, conversationID, branchPath string) {
	metaConvCacheMu.Lock()
	defer metaConvCacheMu.Unlock()
	if len(metaConvCache) >= metaConvCacheMax {
		if !metaAIEvictOldestLocked() {
			return // cache full and nothing evictable
		}
	}
	metaConvCache[key] = metaAIConversation{
		conversationID: conversationID,
		branchPath:     branchPath,
		expiresAt:      time.Now().Add(metaConvCacheTTL),
	}
}

// metaAIEvictOldestLocked drops the soonest-expiring entry to make room.
func metaAIEvictOldestLocked() bool {
	var oldestKey string
	var oldestTime time.Time
	found := false
	for k, v := range metaConvCache {
		if !found || v.expiresAt.Before(oldestTime) {
			oldestKey = k
			oldestTime = v.expiresAt
			found = true
		}
	}
	if found {
		delete(metaConvCache, oldestKey)
	}
	return found
}

// metaAIGenerateConversationID produces a Meta AI conversation id in the
// `c.<base62>` format the gateway expects.
func metaAIGenerateConversationID() string {
	return "c." + metaWSRandomBase62(22)
}

// metaWSRandomBase62 encodes n random bytes as a base62 string of the given
// character length.
func metaWSRandomBase62(length int) string {
	const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	raw := make([]byte, length)
	_, _ = rand.Read(raw)
	for i := range raw {
		raw[i] = alphabet[int(raw[i])%len(alphabet)]
	}
	return string(raw)
}

// metaAIGraphqlPost performs a persisted-query GraphQL POST for warmup or
// mode-switch.
func metaAIGraphqlPost(ctx context.Context, client *http.Client, cookieHeader, docID string, variables map[string]any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	body := map[string]any{"doc_id": docID, "variables": variables}
	bodyBytes, _ := json.Marshal(body)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, metaAIGraphqlAPI, strings.NewReader(string(bodyBytes)))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "multipart/mixed, application/json")
	httpReq.Header.Set("Cookie", cookieHeader)
	httpReq.Header.Set("User-Agent", metaAIUserAgent)
	httpReq.Header.Set("Origin", "https://meta.ai")

	resp, err := client.Do(httpReq)
	if err != nil {
		return fmt.Errorf("meta-web: warmup fetch: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("meta-web: warmup HTTP %d: %s", resp.StatusCode, string(respBody))
	}
	var parsed struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.Unmarshal(respBody, &parsed) == nil && len(parsed.Errors) > 0 {
		return fmt.Errorf("meta-web: warmup GraphQL: %s", parsed.Errors[0].Message)
	}
	return nil
}

// metaAIWSChat opens a WebSocket to gateway.meta.ai, sends the intro + prompt
// frames, accumulates response events until close or timeout, and returns the
// assembled content + deltas.
func metaAIWSChat(ctx context.Context, wsAuth string, cookieHeader, prompt, conversationID, templateB64 string) metaWSChatResult {
	var result metaWSChatResult

	if wsAuth == "" {
		result.error = "meta-web: missing WS authorization (ecto1:... token); paste it inline or in providerSpecificData.authorization"
		return result
	}

	requestID := metaWSRandomUUID()
	wsURL := metaAIBuildWSURL(wsAuth, requestID)

	dialCtx, cancel := context.WithTimeout(ctx, metaAIWSChatTimeout)
	defer cancel()

	dialer := &websocket.Dialer{
		HandshakeTimeout:  15 * time.Second,
		EnableCompression: false,
	}

	conn, resp, err := dialer.DialContext(dialCtx, wsURL, http.Header{
		"Cookie":     []string{cookieHeader},
		"User-Agent": []string{metaAIUserAgent},
		"Origin":     []string{"https://meta.ai"},
	})
	if resp != nil && resp.Body != nil {
		defer func() { _ = resp.Body.Close() }()
	}
	if err != nil {
		result.error = fmt.Sprintf("meta-web: WS dial: %v", err)
		return result
	}
	defer func() { _ = conn.Close() }()
	// Bound one inbound message on the established connection. The Dialer
	// struct carries no MaxMessageSize field; the limit lives on the Conn.
	conn.SetReadLimit(metaAIWSMsgSizeLimit)

	_ = conn.SetWriteDeadline(time.Now().Add(metaAIWSWriteTimeout))
	if err := conn.WriteMessage(websocket.BinaryMessage, metaWSBuildIntroFrame(conversationID)); err != nil {
		result.error = fmt.Sprintf("meta-web: WS intro write: %v", err)
		return result
	}
	promptFrame, err := metaWSBuildPromptFrame(prompt, conversationID, templateB64, requestID, "", 0)
	if err != nil {
		result.error = fmt.Sprintf("meta-web: WS prompt build: %v", err)
		return result
	}
	if err := conn.WriteMessage(websocket.BinaryMessage, promptFrame); err != nil {
		result.error = fmt.Sprintf("meta-web: WS prompt write: %v", err)
		return result
	}

	replyBytes := 0
	for {
		if dialCtx.Err() != nil {
			if result.content == "" {
				result.error = "meta-web: WS chat timed out"
			}
			return result
		}

		_ = conn.SetReadDeadline(time.Now().Add(metaAIWSChatTimeout))
		_, raw, err := conn.ReadMessage()
		if err != nil {
			if websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
				return result
			}
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				if result.content == "" {
					result.error = "meta-web: WS read timeout"
				}
				return result
			}
			if result.content != "" {
				return result
			}
			result.error = fmt.Sprintf("meta-web: WS read: %v", err)
			return result
		}

		replyBytes += len(raw)
		if replyBytes > metaAIWSReplyBytesLimit {
			result.error = fmt.Sprintf("meta-web: WS reply exceeded %d bytes", metaAIWSReplyBytesLimit)
			return result
		}

		events := metaWSParseEvents(string(raw))
		result.accumulate(events)
	}
}

// metaAIBuildWSURL constructs the WebSocket URL with the dgw-* query params.
func metaAIBuildWSURL(authorization, requestID string) string {
	params := url.Values{
		"x-dgw-appid":                 []string{metaAIWSAppID},
		"x-dgw-appversion":            []string{"1.0.0"},
		"x-dgw-authtype":              []string{"15:0"},
		"x-dgw-version":               []string{"5"},
		"x-dgw-uuid":                  []string{"0"},
		"x-dgw-tier":                  []string{"prod"},
		"Authorization":               []string{authorization},
		"x-dgw-app-origin":            []string{"meta.ai"},
		"x-dgw-app-clippy-request-id": []string{requestID},
		"x-dgw-app-clippy-async":      []string{"true"},
	}
	return metaAIWSURL + "?" + params.Encode()
}

// streamMetaAiResponse writes the accumulated Meta AI response to the client
// as SSE (stream) or a single JSON object (non-stream).
func streamMetaAiResponse(w http.ResponseWriter, deltas []string, content, model string, isStream bool) error {
	flusher, isFlusher := w.(http.Flusher)

	if !isStream {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		message := map[string]any{"role": "assistant", "content": content}
		resp := map[string]any{
			"id":      fmt.Sprintf("chatcmpl-maweb-%d", time.Now().UnixMilli()),
			"object":  "chat.completion",
			"created": time.Now().Unix(),
			"model":   model,
			"choices": []any{map[string]any{
				"index":         0,
				"message":       message,
				"finish_reason": "stop",
			}},
			"usage": map[string]int{
				"prompt_tokens":     len(content) / 4,
				"completion_tokens": len(content) / 4,
				"total_tokens":      len(content) / 2,
			},
		}
		respBytes, _ := json.Marshal(resp, json.Deterministic(true))
		_, _ = w.Write(respBytes)
		if isFlusher {
			flusher.Flush()
		}
		return nil
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	if isFlusher {
		flusher.Flush()
	}

	id := fmt.Sprintf("chatcmpl-maweb-%d", time.Now().UnixMilli())

	roleChunk := map[string]any{
		"id": id, "object": "chat.completion.chunk", "created": time.Now().Unix(), "model": model,
		"choices": []any{map[string]any{
			"index": 0, "delta": map[string]string{"role": "assistant"}, "finish_reason": nil,
		}},
	}
	roleBytes, _ := json.Marshal(roleChunk, json.Deterministic(true))
	_, _ = fmt.Fprintf(w, "data: %s\n\n", string(roleBytes))
	if isFlusher {
		flusher.Flush()
	}

	for _, delta := range deltas {
		chunk := map[string]any{
			"id": id, "object": "chat.completion.chunk", "created": time.Now().Unix(), "model": model,
			"choices": []any{map[string]any{
				"index": 0, "delta": map[string]string{"content": delta}, "finish_reason": nil,
			}},
		}
		chunkBytes, _ := json.Marshal(chunk, json.Deterministic(true))
		_, _ = fmt.Fprintf(w, "data: %s\n\n", string(chunkBytes))
		if isFlusher {
			flusher.Flush()
		}
	}

	termChunk := map[string]any{
		"id": id, "object": "chat.completion.chunk", "created": time.Now().Unix(), "model": model,
		"choices": []any{map[string]any{
			"index": 0, "delta": map[string]any{}, "finish_reason": "stop",
		}},
	}
	termBytes, _ := json.Marshal(termChunk, json.Deterministic(true))
	_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", string(termBytes))
	if isFlusher {
		flusher.Flush()
	}
	return nil
}

// metaAIWriteError writes an error response in the OpenAI error shape.
func metaAIWriteError(w http.ResponseWriter, status int, code, message string) error {
	handlerutil.WriteJSONErrorCode(w, status, code, message)
	return &proxy.UpstreamError{
		StatusCode: status,
		Body:       []byte(fmt.Sprintf(`{"error":{"code":%q,"message":%q,"type":"upstream_error"}}`, code, message)),
	}
}
