package freemilk

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProfileRejectsRedirectAndSecretEcho(t *testing.T) {
	SetEnabled(true)
	t.Cleanup(func() { SetEnabled(false) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/auth/me" {
			t.Error("followed a redirect")
		}
		if r.Header.Get("Authorization") == "Bearer rejected" {
			http.Error(w, "echo rejected", http.StatusForbidden)
			return
		}
		http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	c := Client{HTTP: server.Client(), BaseURL: server.URL}
	for _, tt := range []struct{ name, access string }{{"reject", "rejected"}, {"redirect", "redirected"}} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := c.Profile(t.Context(), Credential{AccessToken: tt.access})
			if err == nil || strings.Contains(err.Error(), tt.access) {
				t.Error("expected a safe failure")
			}
		})
	}
}
