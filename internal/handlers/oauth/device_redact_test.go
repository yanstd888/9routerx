// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

// A malformed redirect can echo the poll URL in the wrapped error even though
// the outer URL is already redacted.
func TestRedactURLError_ScrubsWrappedURL(t *testing.T) {
	const poll = "https://qoder.example/api/v1/deviceToken/poll?nonce=nonce-secret&verifier=verifier-secret"
	urlErr := &url.Error{Op: "Get", URL: poll, Err: errors.New(`failed to parse Location header "` + poll + `": invalid`)}
	got := redactURLError(urlErr)
	for _, secret := range []string{"nonce-secret", "verifier-secret"} {
		if strings.Contains(got, secret) {
			t.Errorf("wrapped error leaked %q: %s", secret, got)
		}
	}
	if !strings.Contains(got, "Get") || !strings.Contains(got, "failed to parse Location") {
		t.Errorf("operation or reason lost: %s", got)
	}
}

// Relative redirect targets never reach url.Parse as a URL, so the query-value
// pass must cover them too.
func TestRedactURLError_ScrubsRelativeQuery(t *testing.T) {
	urlErr := &url.Error{Op: "Get", URL: "https://qoder.example/poll", Err: errors.New(`bad redirect "/poll?nonce=n1&state=s1"`)}
	got := redactURLError(urlErr)
	if strings.Contains(got, "n1") || strings.Contains(got, "s1") {
		t.Errorf("relative query values leaked: %s", got)
	}
}
