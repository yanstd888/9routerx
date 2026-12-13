// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"9routerx/proxy/internal/constants"
)

type mimoCountingBody struct {
	r io.Reader
	n *int64
}

func (c mimoCountingBody) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	*c.n += int64(n)
	return n, err
}

func (c mimoCountingBody) Close() error { return nil }

// The MiMo lanes buffer upstream bodies, so each read must stop at the
// package's upstream cap instead of trusting the peer's Content-Length.
func TestMimoUpstreamReadsAreBounded(t *testing.T) {
	oversized := int(constants.MaxUpstreamBodyBytes) * 2

	t.Run("non-200 body", func(t *testing.T) {
		var read int64
		h := NewChatHandler(nil)
		h.Client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusInternalServerError,
				Header:     make(http.Header),
				Body:       mimoCountingBody{r: bytes.NewReader(bytes.Repeat([]byte("e"), oversized)), n: &read},
			}, nil
		})}
		mimoJWTMu.Lock()
		oldJWT, oldExp := mimoJWT, mimoJWTExp
		mimoJWT, mimoJWTExp = "test-jwt", time.Now().Add(time.Hour)
		mimoJWTMu.Unlock()
		t.Cleanup(func() {
			mimoJWTMu.Lock()
			mimoJWT, mimoJWTExp = oldJWT, oldExp
			mimoJWTMu.Unlock()
		})
		if err := h.MimoFreeChat(context.Background(), httptest.NewRecorder(), []byte(`{"model":"m","messages":[]}`), false, nil); err == nil {
			t.Fatal("expected an upstream error")
		}
		if read >= int64(oversized) {
			t.Fatalf("buffered the whole %d-byte error body, want a bounded read", oversized)
		}
	})

	t.Run("bootstrap body", func(t *testing.T) {
		var read int64
		payload := []byte(`{"jwt":"` + strings.Repeat("j", oversized) + `"}`)
		oldClient := http.DefaultClient
		http.DefaultClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       mimoCountingBody{r: bytes.NewReader(payload), n: &read},
			}, nil
		})}
		t.Cleanup(func() { http.DefaultClient = oldClient })
		mimoJWTMu.Lock()
		oldJWT, oldExp := mimoJWT, mimoJWTExp
		mimoJWT, mimoJWTExp = "", time.Time{}
		mimoJWTMu.Unlock()
		t.Cleanup(func() {
			mimoJWTMu.Lock()
			mimoJWT, mimoJWTExp = oldJWT, oldExp
			mimoJWTMu.Unlock()
		})
		if _, err := getMimoJWT(context.Background()); err == nil {
			t.Error("expected the oversized bootstrap body to be an error")
		}
		if read >= int64(len(payload)) {
			t.Fatalf("buffered the whole %d-byte bootstrap body, want a bounded read", len(payload))
		}
	})
}
