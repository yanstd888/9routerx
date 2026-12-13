// 9RouterX — derived from muse2api (github.com/www222fff/muse2api, MIT) and the
// 9RouterX web-executor patterns. Port and modifications by the maintainers.
package executor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	json "encoding/json/v2"

	"9routerx/proxy/internal/handlerutil"
	"9routerx/proxy/internal/proxy"
)

// Muse.ai (muse.ai) web-session lane. The Muse chat app is a HATCH agent-VM
// framework: a session bootstrap under hatch_sess cookie, an optional device
// auth cookie, and short-lived Set-Cookie rotation from /api/session.
//
// This file ports the HTTP half faithfully (cookie parsing, session rotation,
// VM wake). The browser half (driving the chat UI over CDP and reading its
// snapshot deltas) is NOT mapped here: muse2api's own HTTP driver is 501 and the
// DOM selectors are only knowable from a live page, which this build cannot
// reach. The task's own rule for that case is to answer 501 rather than fake it,
// so ForwardMusatWeb does exactly that in browser mode until the protocol is
// mapped. The session-mode endpoints below are real and testable offline.
const (
	musatSite        = "https://muse.ai"
	musatSessionAPI  = "https://muse.ai/api/session"
	musatVMWakeAPI   = "https://muse.ai/api/hatch/vm/wake"
	musatUserAgent   = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/146.0.0.0 Safari/537.36"
	musatSessionTTL  = 10 * time.Minute
	musatWakeConfirm = 20 * time.Second
	musatWakePoll    = 2 * time.Second
)

// musatRequiredCookies are the cookies a Muse session cannot work without;
// musatOptionalCookies are forwarded when the operator's DevTools line has them.
// Upstream (decolua/9router muse-web/session.js, 1742745) requires hatch_sess
// alone: the other three only enrich the jar.
var (
	musatRequiredCookies = []string{"hatch_sess"}
	musatOptionalCookies = []string{"hatch_gw", "hatch_vml", "hatch_native_auth_device"}
)

// musatSessionCache holds the rotated cookie header per account, keyed by the
// sha256 of the original header. Same shape as the meta-web token cache: a
// short TTL because /api/session rotates Set-Cookie frequently.
type musatSessionEntry struct {
	cookie  string
	expires time.Time
}

var (
	musatSessionMu    sync.Mutex
	musatSessionCache = map[string]musatSessionEntry{}
)

// parseMusatCookie accepts either a bare hatch_sess value or a full DevTools
// cookie line and returns a normalized Cookie header value. It mirrors
// normalizeMetaAiCookieHeader: a value with no "=" is treated as the primary
// cookie, anything that already looks like a cookie line passes through.
func parseMusatCookie(input string) (string, bool) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return "", false
	}
	if !strings.Contains(trimmed, "=") {
		// A bare value is the hatch_sess token, and hatch_sess is the only
		// required cookie (upstream parity), so the pair is complete.
		return "hatch_sess=" + trimmed, true
	}
	// Full cookie line: keep the pairs we know, in a stable order.
	pairs := map[string]string{}
	for _, part := range strings.Split(trimmed, ";") {
		name, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		pairs[strings.TrimSpace(name)] = strings.TrimSpace(value)
	}
	var ordered []string
	complete := true
	for _, name := range musatRequiredCookies {
		if v, ok := pairs[name]; ok && v != "" {
			ordered = append(ordered, name+"="+v)
		} else {
			complete = false
		}
	}
	for _, name := range musatOptionalCookies {
		if v, ok := pairs[name]; ok && v != "" {
			ordered = append(ordered, name+"="+v)
		}
	}
	return strings.Join(ordered, "; "), complete
}

// renewMusatSession calls /api/session with the current cookie and returns the
// rotated Set-Cookie header. Pure HTTP, no browser.
func renewMusatSession(ctx context.Context, client *http.Client, cookie string) (string, error) {
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, musatSessionAPI, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Cookie", cookie)
	req.Header.Set("User-Agent", musatUserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", fmt.Errorf("muse session rejected (%d): cookie invalid or expired", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("muse session rotate: status %d", resp.StatusCode)
	}
	// Merge Set-Cookie values onto the existing header.
	setCookies := resp.Header.Values("Set-Cookie")
	if len(setCookies) == 0 {
		return cookie, nil
	}
	return mergeMusatCookies(cookie, setCookies), nil
}

// mergeMusatCookies folds Set-Cookie pairs into an existing Cookie header,
// keeping the first-seen order of the original and appending new names.
func mergeMusatCookies(cookie string, setCookies []string) string {
	order := []string{}
	values := map[string]string{}
	for _, part := range strings.Split(cookie, ";") {
		name, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if _, seen := values[name]; !seen {
			order = append(order, name)
		}
		values[name] = strings.TrimSpace(value)
	}
	for _, sc := range setCookies {
		first := strings.SplitN(sc, ";", 2)[0]
		name, value, ok := strings.Cut(strings.TrimSpace(first), "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if _, seen := values[name]; !seen {
			order = append(order, name)
		}
		values[name] = strings.TrimSpace(value)
	}
	out := make([]string, 0, len(order))
	for _, name := range order {
		out = append(out, name+"="+values[name])
	}
	return strings.Join(out, "; ")
}

// wakeMusatVM asks the HATCH VM to start and polls until it is running or the
// confirm window elapses. Wake is best-effort: a VM already running answers ok.
func wakeMusatVM(ctx context.Context, client *http.Client, cookie string) error {
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, musatVMWakeAPI, bytes.NewReader([]byte("{}")))
	if err != nil {
		return err
	}
	req.Header.Set("Cookie", cookie)
	req.Header.Set("User-Agent", musatUserAgent)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("muse vm wake: status %d", resp.StatusCode)
	}
	// Poll the same endpoint until it reports running, or give up after the
	// confirm window. We re-POST because the API is idempotent for a running VM.
	deadline := time.Now().Add(musatWakeConfirm)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(musatWakePoll):
		}
		pollReq, err := http.NewRequestWithContext(ctx, http.MethodPost, musatVMWakeAPI, bytes.NewReader([]byte("{}")))
		if err != nil {
			return err
		}
		pollReq.Header.Set("Cookie", cookie)
		pollReq.Header.Set("User-Agent", musatUserAgent)
		pollResp, err := client.Do(pollReq)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(pollResp.Body, 1<<20))
		_ = pollResp.Body.Close()
		var state map[string]any
		if json.Unmarshal(body, &state) == nil {
			if running, ok := state["running"].(bool); ok && running {
				return nil
			}
		}
	}
	return fmt.Errorf("muse VM did not confirm running within %s", musatWakeConfirm)
}

// cachedMusatCookie returns the rotated cookie for this header, rotating it
// first if the cached entry is missing or stale.
func cachedMusatCookie(ctx context.Context, client *http.Client, cookie string) string {
	key := sha256Hex(cookie)
	musatSessionMu.Lock()
	entry, ok := musatSessionCache[key]
	musatSessionMu.Unlock()
	if ok && time.Now().Before(entry.expires) {
		return entry.cookie
	}
	rotated, err := renewMusatSession(ctx, client, cookie)
	if err != nil {
		return cookie
	}
	musatSessionMu.Lock()
	musatSessionCache[key] = musatSessionEntry{cookie: rotated, expires: time.Now().Add(musatSessionTTL)}
	musatSessionMu.Unlock()
	return rotated
}

// ForwardMusatWeb handles chat completions for the Muse AI web-session lane.
// It is double-gated: ENABLE_WEB_EXECUTORS (global) and MUSE_WEB_ENABLED (this
// provider), both default OFF.
func ForwardMusatWeb(w http.ResponseWriter, req *Request) error {
	if !CheckWebExecutorAllowed(w, "musat-web") {
		return &proxy.UpstreamError{StatusCode: http.StatusForbidden,
			Body: []byte(`{"error":{"code":"web_executors_disabled","message":"musat-web is disabled by policy","type":"policy_error"}}`)}
	}
	if !CheckMusatWebAllowed(w, "musat-web") {
		return &proxy.UpstreamError{StatusCode: http.StatusForbidden,
			Body: []byte(`{"error":{"code":"muse_web_disabled","message":"musat-web is disabled","type":"policy_error"}}`)}
	}

	rawCookie := musatCredential(req)
	cookie, complete := parseMusatCookie(rawCookie)
	if cookie == "" || !complete {
		handlerutil.WriteJSONErrorCode(w, http.StatusUnauthorized, "missing_session",
			"musat-web: paste the hatch_sess cookie value (optionally hatch_gw, hatch_vml, hatch_native_auth_device) or the full DevTools cookie line from muse.ai; only hatch_sess is required")
		return &proxy.UpstreamError{StatusCode: http.StatusUnauthorized,
			Body: []byte(`{"error":{"code":"missing_session","message":"musat-web: incomplete cookie","type":"auth_error"}}`)}
	}

	ctx := req.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	client := req.Client
	if client == nil {
		client = http.DefaultClient
	}

	mode := "browser"
	if req.ConnData != nil {
		if m, ok := req.ConnData["mode"].(string); ok && strings.TrimSpace(m) != "" {
			mode = strings.TrimSpace(m)
		}
	}

	liveCookie := cachedMusatCookie(ctx, client, cookie)

	if mode == "session" {
		// Session mode is HTTP-only: validate the cookie by rotating it and
		// try to wake the VM, then report status. Full chat stays unimplemented
		// until the HATCH protocol is mapped (see the file header).
		if err := wakeMusatVM(ctx, client, liveCookie); err != nil {
			handlerutil.WriteJSONErrorCode(w, http.StatusBadGateway, "hatch_vm_unavailable",
				"musat-web: "+err.Error())
			return &proxy.UpstreamError{StatusCode: http.StatusBadGateway,
				Body: []byte(`{"error":{"code":"hatch_vm_unavailable","message":"muse VM unavailable","type":"upstream_error"}}`)}
		}
		handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
			"status": "ok", "mode": "session", "vm": "running",
			"note": "session validated and VM running; chat requires browser mode (HATCH protocol not yet mapped)",
		})
		return nil
	}

	// Browser mode: driving the Muse chat UI over CDP and reading its snapshot
	// deltas needs live DOM selectors that cannot be verified from this build.
	// Answer honestly instead of faking a chat.
	handlerutil.WriteJSONErrorCode(w, http.StatusNotImplemented, "feature_not_implemented",
		"musat-web browser mode is not mapped yet; use mode=session to validate the cookie")
	return &proxy.UpstreamError{StatusCode: http.StatusNotImplemented,
		Body: []byte(`{"error":{"code":"feature_not_implemented","message":"musat-web browser mode not mapped","type":"not_implemented"}}`)}
}

// musatCredential resolves the cookie from the connection data or API key.
func musatCredential(req *Request) string {
	if req.APIKey != "" && req.APIKey != "anonymous" {
		return strings.TrimSpace(req.APIKey)
	}
	if req.ConnData != nil {
		for _, key := range []string{"cookie", "hatch_sess", "sessionToken", "apiKey", "accessToken"} {
			if v, ok := req.ConnData[key].(string); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
	}
	return ""
}

// sha256Hex keys the session cache so two accounts never share a rotated cookie.
func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
