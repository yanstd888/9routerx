// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package proxy

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"

	"9routerx/proxy/internal/constants"
	"9routerx/proxy/internal/providers"
)

// ForwardOpenAI sends an OpenAI-format request to the provider endpoint.
func ForwardOpenAI(ctx context.Context, client *http.Client, cfg *providers.ProviderConfig, apiKey string, body []byte, isStream bool) (*http.Response, error) {
	headers := map[string]string{}
	if !cfg.NoAuth && (!cfg.AuthOptional || apiKey != "" && apiKey != "public" && apiKey != "anonymous") {
		switch cfg.AuthScheme {
		case "bearer":
			headers[cfg.AuthHeader] = "Bearer " + apiKey
		case "key":
			headers[cfg.AuthHeader] = "Key " + apiKey
		case "raw":
			headers[cfg.AuthHeader] = apiKey
		default:
			headers["Authorization"] = "Bearer " + apiKey
		}
	}
	for k, v := range cfg.StaticHeaders {
		headers[k] = v
	}
	if isStream {
		headers["Accept"] = "text/event-stream"
	}
	// Match Node's undici global fetch (user-agent "node", accept "*/*").
	// An operator StaticHeaders value always wins, whatever its casing.
	if !hasHeaderFold(headers, "User-Agent") {
		headers["User-Agent"] = constants.DefaultClientUserAgent
	}
	if !hasHeaderFold(headers, "Accept") {
		headers["Accept"] = "*/*"
	}
	// The operator's Custom Headers are applied last so they also win over the
	// defaults set just above, which is the order upstream uses
	// (open-sse/executors/base.js:132).
	headers = providers.ApplyHeaderOverrides(headers, cfg.HeaderOverrides)
	// The SSRF dispatch guard runs here, on the final upstream URL, before the
	// request exists: this is the one point every generic OpenAI-lane forward
	// passes through, and the lane where an operator-supplied baseUrl override
	// (connection providerSpecificData.baseUrl, a custom provider node) lands
	// with no URL-level check. The guard is literal-only — no DNS on this hot
	// path; resolved addresses are judged by the transport dialer at connect
	// time. See dispatch_guard.go for the layering contract with the
	// socket-level dialer guard.
	ctx, gerr := applyDispatchGuard(ctx, cfg)
	if gerr != nil {
		return nil, gerr
	}
	resp, err := DoRequest(ctx, client, "POST", cfg.BaseURL, headers, body)
	if err != nil {
		return nil, fmt.Errorf("forward to %s: %w", cfg.BaseURL, err)
	}
	return resp, nil
}

// ReadBody reads and returns the response body (capped to prevent
// unbounded memory use), closing it.
func ReadBody(resp *http.Response) ([]byte, error) {
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, 10*1024*1024))
}

// UpstreamBody reads the body and wraps non-200 as UpstreamError.
func UpstreamBody(resp *http.Response) ([]byte, error) {
	body, err := ReadBody(resp)
	if err != nil {
		return nil, fmt.Errorf("read upstream body: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &UpstreamError{StatusCode: resp.StatusCode, Body: body, Header: resp.Header}
	}
	return body, nil
}

// BuildURL joins a base URL with a path segment.
func BuildURL(base, path string) string {
	if base == "" {
		return path
	}
	if path == "" {
		return base
	}
	return fmt.Sprintf("%s/%s", base, path)
}

// hasHeaderFold reports whether headers already carries key under any casing.
func hasHeaderFold(headers map[string]string, key string) bool {
	for k := range headers {
		if strings.EqualFold(k, key) {
			return true
		}
	}
	return false
}
