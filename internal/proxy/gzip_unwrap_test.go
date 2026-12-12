// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package proxy

import (
	"compress/gzip"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestGzipUnwrapForcedGzip pins (N15): an upstream that forces
// Content-Encoding: gzip on an identity request has its body transparently
// decoded.
func TestGzipUnwrapForcedGzip(t *testing.T) {
	inner := "hello from the unwrapped body"
	enc := &strings.Builder{}
	gz := gzip.NewWriter(enc)
	gz.Write([]byte(inner))
	gz.Close()

	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Encoding", "gzip")
	rec.Body.WriteString(enc.String())
	resp := rec.Result()

	req := httptest.NewRequest("POST", "https://upstream.invalid/v1/chat", nil)
	req.Header.Set("Accept-Encoding", "identity")
	UnwrapIdentityGzip(req, resp)
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(data) != inner {
		t.Errorf("body = %q, want %q", data, inner)
	}
	if resp.Header.Get("Content-Encoding") != "" {
		t.Errorf("Content-Encoding not cleared: %q", resp.Header.Get("Content-Encoding"))
	}
}

// TestGzipUnwrapNoGzipSkipped pins the pass-through: a non-gzip response is
// returned as-is.
func TestGzipUnwrapNoGzipSkipped(t *testing.T) {
	inner := "plain text body"
	rec := httptest.NewRecorder()
	rec.Body.WriteString(inner)
	resp := rec.Result()

	req := httptest.NewRequest("POST", "https://upstream.invalid/v1/chat", nil)
	req.Header.Set("Accept-Encoding", "identity")
	UnwrapIdentityGzip(req, resp)
	data, _ := io.ReadAll(resp.Body)
	if string(data) != inner {
		t.Errorf("body = %q, want %q", data, inner)
	}
}

// TestGzipUnwrapNotPinnedIdentitySkipped: a request that accepted gzip is left
// to the transport's own decompression, so the body is never decoded twice.
func TestGzipUnwrapNotPinnedIdentitySkipped(t *testing.T) {
	inner := "still compressed"
	enc := &strings.Builder{}
	gz := gzip.NewWriter(enc)
	gz.Write([]byte(inner))
	gz.Close()

	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Encoding", "gzip")
	rec.Body.WriteString(enc.String())
	resp := rec.Result()

	req := httptest.NewRequest("POST", "https://upstream.invalid/v1/chat", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	UnwrapIdentityGzip(req, resp)
	data, _ := io.ReadAll(resp.Body)
	if string(data) != enc.String() {
		t.Errorf("body was modified for a gzip-accepting request")
	}
}
