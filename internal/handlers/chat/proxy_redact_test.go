// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
)

func TestRedactProxyURL_DropsUserinfo(t *testing.T) {
	cases := map[string]string{
		"http://user:pass@host:8080": "http://host:8080",
		"socks5://u:p@1.2.3.4:1080":  "socks5://1.2.3.4:1080",
		"http://user@host:3128/path": "http://host:3128",
		"http://host:8080":           "http://host:8080",
		"://bad":                     "<invalid-proxy-url>",
	}
	for in, want := range cases {
		if got := redactProxyURL(in); got != want {
			t.Errorf("redactProxyURL(%q) = %q, want %q", in, got, want)
		}
	}
}

// A parse error from net/url is a *url.Error that prints the URL verbatim, so
// redacting only the log field would still leak user:pass through the error.
func TestRedactProxyURLError_KeepsReasonDropsUserinfo(t *testing.T) {
	const raw = "http://user:secret@host:8080"

	urlErr := &url.Error{Op: "parse", URL: raw, Err: errors.New("invalid port")}
	got := redactProxyURLError(urlErr, raw)
	if strings.Contains(got, "secret") || strings.Contains(got, "user") {
		t.Errorf("redacted error still carries userinfo: %q", got)
	}
	if !strings.Contains(got, "invalid port") || !strings.Contains(got, "http://host:8080") {
		t.Errorf("redacted error lost the reason or the host: %q", got)
	}

	// A plain error that embeds the URL is scrubbed the same way.
	got = redactProxyURLError(fmt.Errorf("no scheme or host in %q", raw), raw)
	if strings.Contains(got, "secret") {
		t.Errorf("plain error still carries userinfo: %q", got)
	}
}

// net/url can echo only part of the authority in the inner error, so scrubbing
// the full URL is not enough: http://user:secret#suffix@host:8080 reports
// invalid port ":secret" after host.
func TestRedactProxyURLError_ScrubsAuthorityFragments(t *testing.T) {
	const raw = "http://user:secret#suffix@host:8080"
	urlErr := &url.Error{Op: "parse", URL: raw, Err: errors.New(`invalid port ":secret" after host`)}
	got := redactProxyURLError(urlErr, raw)
	if strings.Contains(got, "secret") || strings.Contains(got, "user") {
		t.Errorf("authority fragment leaked: %q", got)
	}
	if !strings.Contains(got, "invalid port") {
		t.Errorf("reason lost: %q", got)
	}
}
