// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package middleware

import (
	"compress/gzip"
	"net/http"
	"os"
	"strings"
)

// responseCompressionMinBytes is the smallest body worth gzipping: below it the
// gzip header/footer overhead can exceed the saving.
const responseCompressionMinBytes = 1024

// maxCompressedResponseBytes caps the buffered response at 32 MiB (D4-FA-2).
const maxCompressedResponseBytes = 32 << 20

// ResponseCompressionEnabled reports whether response compression negotiation
// (A10) is on. Default OFF: unset keeps responses uncompressed, byte-identical.
func ResponseCompressionEnabled() bool {
	return os.Getenv("9ROUTERX_RESPONSE_COMPRESSION") == "1"
}

// acceptsGzip reports whether the client advertised gzip in Accept-Encoding.
func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		if strings.EqualFold(strings.TrimSpace(strings.SplitN(part, ";", 2)[0]), "gzip") {
			return true
		}
	}
	return false
}

// ResponseCompression buffers a non-streaming response and gzips it when the
// client accepts gzip. SSE / event-stream responses are NEVER compressed: that
// content type is excluded outright so a stream is never buffered or held.
//
// The middleware is a no-op unless ResponseCompressionEnabled() is true, so an
// unconfigured gateway streams exactly as before.
func ResponseCompression(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !ResponseCompressionEnabled() || !acceptsGzip(r) {
			next.ServeHTTP(w, r)
			return
		}
		cw := &compressingResponseWriter{ResponseWriter: w, req: r}
		defer cw.finish()
		next.ServeHTTP(cw, r)
	})
}

// compressingResponseWriter buffers headers and body, then decides on finish
// whether to gzip. A stream (text/event-stream) or a short body is flushed
// through uncompressed.
type compressingResponseWriter struct {
	http.ResponseWriter
	req         *http.Request
	status      int
	wroteHeader bool
	// passthrough is set once the response is known to be a stream; from then
	// on bytes go straight to the client (nothing is buffered or held).
	passthrough bool
	buf         []byte
}

func (c *compressingResponseWriter) WriteHeader(status int) {
	if c.wroteHeader {
		return
	}
	c.wroteHeader = true
	c.status = status
}

func (c *compressingResponseWriter) Write(p []byte) (int, error) {
	if !c.wroteHeader {
		c.wroteHeader = true
		c.status = http.StatusOK
	}
	// A stream is detected from the Content-Type the handler set before its
	// first write; switch to passthrough immediately so no byte is buffered and
	// streaming is never defeated by the buffer.
	if !c.passthrough && strings.HasPrefix(strings.ToLower(c.Header().Get("Content-Type")), "text/event-stream") {
		c.passthrough = true
		c.ResponseWriter.WriteHeader(c.status)
		c.flushBuffered()
	}
	if c.passthrough {
		return c.ResponseWriter.Write(p)
	}
	// D4-FA-2: cap the buffered response at 32 MiB. A handler that emits a
	// very large non-streaming response (batch embeddings, large tool output)
	// would otherwise be held entirely in memory. Past the cap, switch to
	// passthrough — the client loses compression but keeps the response.
	if len(c.buf)+len(p) > maxCompressedResponseBytes {
		c.passthrough = true
		c.ResponseWriter.WriteHeader(c.status)
		c.flushBuffered()
		return c.ResponseWriter.Write(p)
	}
	c.buf = append(c.buf, p...)
	return len(p), nil
}

// Flush forwards a flushing handler's call to the underlying writer and marks
// the response passthrough so a flushing handler never has its bytes buffered.
func (c *compressingResponseWriter) Flush() {
	c.passthrough = true
	if !c.wroteHeader {
		c.wroteHeader = true
		c.status = http.StatusOK
	}
	c.ResponseWriter.WriteHeader(c.status)
	c.flushBuffered()
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (c *compressingResponseWriter) finish() {
	if c.passthrough {
		c.flushBuffered()
		return
	}
	if len(c.buf) < responseCompressionMinBytes || c.status == http.StatusNoContent {
		c.ResponseWriter.WriteHeader(c.status)
		c.flushBuffered()
		return
	}
	c.Header().Set("Content-Encoding", "gzip")
	c.Header().Del("Content-Length")
	c.ResponseWriter.WriteHeader(c.status)
	gz := gzip.NewWriter(c.ResponseWriter)
	_, _ = gz.Write(c.buf)
	_ = gz.Close()
}

func (c *compressingResponseWriter) flushBuffered() {
	if len(c.buf) > 0 {
		_, _ = c.ResponseWriter.Write(c.buf)
		c.buf = nil
	}
}
