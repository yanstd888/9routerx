//go:build integration

package integration

import (
	"bytes"
	"net/http"
	"testing"

	"9routerx/proxy/internal/providers/freemilk"
	_ "9routerx/proxy/internal/testnet"
)

func TestFreeMilkGate(t *testing.T) {
	env := newEnv(t)
	freemilk.SetEnabled(false)
	t.Cleanup(func() { freemilk.SetEnabled(false) })
	upstream := env.NewUpstream(t, chatCompletionResponder())
	env.AddConnection(t, "test-freemilk", "freemilk", "Test", upstream, "fake")
	// The free chain also lists this seed on GPTMe. Keep that candidate
	// local so a regression cannot dispatch the test to a real provider.
	env.AddConnection(t, "test-free-candidate", "gptme", "Fallback", upstream, "fake")
	for _, tt := range []struct {
		name, method, path string
		body               any
	}{
		{"authorize", http.MethodGet, "/api/oauth/freemilk/authorize", nil},
		{"exchange", http.MethodPost, "/api/oauth/freemilk/exchange", map[string]string{}},
		{"alias", http.MethodPost, "/v1/chat/completions", ChatBody("fm/gpt-6-luna", false)},
		{"canonical", http.MethodPost, "/v1/chat/completions", ChatBody("freemilk/gpt-6-luna", false)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res := env.Do(t, tt.method, tt.path, tt.body)
			if res.Status != 403 || !bytes.Contains(res.Body, []byte("FREEMILK_ENABLED")) {
				t.Errorf("gate status %d, missing flag or wrong status", res.Status)
			}
			if upstream.Count() != 0 {
				t.Error("disabled provider sent a request")
			}
		})
	}
	freemilk.SetEnabled(true)
	if res := env.Get(t, "/api/oauth/freemilk/authorize"); res.Status != 200 || res.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("authorize status %d or missing no-store", res.Status)
	}
}
