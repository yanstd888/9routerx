// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// Poll URLs carry the PKCE verifier, the device code or the OAuth state, and
// net/http wraps transport failures in *url.Error, whose text prints the full
// URL. The error returned to the caller must keep the reason and drop the URL.
func TestDevicePollErrorsRedactURLSecrets(t *testing.T) {
	cases := []struct {
		name string
		poll func(context.Context, string) (deviceTokens, error)
	}{
		{"kilocode", kilocodePoll},
		{"megabrain", megabrainPoll},
	}
	const code = "code/../with?query=secret"
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			orig := deviceClient.Transport
			t.Cleanup(func() { deviceClient.Transport = orig })
			var gotPath string
			deviceClient.Transport = deviceRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
				gotPath = req.URL.EscapedPath()
				return nil, errors.New("dial tcp: connection refused")
			})

			_, err := tc.poll(context.Background(), code)
			if err == nil {
				t.Fatal("expected a poll error")
			}
			for _, secret := range []string{"secret", "query"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("poll error leaked the device code: %v", err)
				}
			}
			if !strings.Contains(err.Error(), "connection refused") {
				t.Errorf("poll error lost the underlying reason: %v", err)
			}
			if !strings.HasSuffix(gotPath, "code%2F..%2Fwith%3Fquery=secret") {
				t.Errorf("device code not path-escaped, got path %q", gotPath)
			}
		})
	}
}

func TestQoderPollErrorRedactsVerifier(t *testing.T) {
	orig := deviceClient.Transport
	t.Cleanup(func() { deviceClient.Transport = orig })
	deviceClient.Transport = deviceRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return nil, errors.New("dial tcp: connection refused")
	})

	const verifier = "verifier-secret"
	_, err := qoderPoll(context.Background(), "qoder",
		map[string]any{"verifier": verifier, "machineId": "machine-1"}, "nonce-secret")
	if err == nil {
		t.Fatal("expected a poll error")
	}
	if strings.Contains(err.Error(), verifier) || strings.Contains(err.Error(), "nonce-secret") {
		t.Errorf("poll error leaked the PKCE verifier/nonce: %v", err)
	}
}
