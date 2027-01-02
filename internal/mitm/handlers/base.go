// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package handlers

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/yanstd888/9routerx/internal/constants"
)

var proxyBase = "http://localhost:20128"

// routerClient is shared across intercepted requests: a fresh client per call
// means a fresh transport, no idle-connection pool, and a new dial to the
// local router for every request the MITM proxy forwards.
//
// There is deliberately no Client.Timeout: it covers the whole body read,
// including an SSE stream, so a long LLM response would be cut after the
// timeout regardless of the caller's context. The request context bounds the
// call; the transport bounds only how long a silent upstream may take to send
// response headers.
var routerClient = &http.Client{Transport: newRouterTransport()}

func newRouterTransport() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 60 * time.Second
	transport.IdleConnTimeout = 90 * time.Second
	return transport
}

// FetchRouter sends a request body to the 9router proxy endpoint and returns the response.
func FetchRouter(ctx context.Context, body []byte, endpoint string, headers http.Header, apiKey string) (*http.Response, error) {
	url := proxyBase + endpoint
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	// Forward original headers
	if auth := headers.Get("Authorization"); auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if ct := headers.Get("Content-Type"); ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	if ua := headers.Get("User-Agent"); ua != "" {
		req.Header.Set("User-Agent", ua)
	}

	return routerClient.Do(req)
}

// PipeSSE copies streaming SSE chunks from upstream to the mitm client response.
func PipeSSE(upstream *http.Response, w http.ResponseWriter) error {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(upstream.StatusCode)

	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 64*1024)
	for {
		n, err := upstream.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return fmt.Errorf("write SSE chunk: %w", werr)
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if err != nil {
			break
		}
	}
	return nil
}

// PipeJSON copies a non-streaming JSON response from upstream to the mitm client.
// The body is capped at MaxUpstreamBodyBytes so a runaway upstream cannot flood
// handler memory; oversized bodies are rejected before any header is written,
// so callers can still emit a client error.
func PipeJSON(upstream *http.Response, w http.ResponseWriter) error {
	body, err := io.ReadAll(io.LimitReader(upstream.Body, constants.MaxUpstreamBodyBytes+1))
	if err != nil {
		return err
	}
	if len(body) > constants.MaxUpstreamBodyBytes {
		return fmt.Errorf("upstream response body exceeds %d bytes", constants.MaxUpstreamBodyBytes)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(upstream.StatusCode)
	_, _ = w.Write(body)
	return nil
}

// SendError writes a JSON error response to the mitm client.
//
// The message is encoded by json.Marshal, never interpolated into a template: a
// message carrying a quote or a backslash (a URL that failed to parse, a Windows
// path) would otherwise close the JSON string early and leave a bare token
// behind, which a JavaScript client reports as
// `JSON Parse error: Unrecognized token '\'`.
func SendError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	body, err := json.Marshal(map[string]any{
		"error": map[string]any{
			"message": msg,
			"type":    "mitm_error",
			"code":    status,
		},
	})
	if err != nil {
		body = []byte(`{"error":{"message":"mitm error","type":"mitm_error","code":500}}`)
	}
	_, _ = w.Write(body)
}
