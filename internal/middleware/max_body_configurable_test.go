// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package middleware

import (
	"testing"
)

// TestResolveMaxBodyBytes pins A1: an operator-set global ceiling wins when it
// is positive; a zero/negative value (unset) keeps the current 10MB default, so
// an unconfigured gateway is byte-identical to before.
func TestResolveMaxBodyBytes(t *testing.T) {
	cases := []struct {
		name       string
		configured int64
		want       int64
	}{
		{"unset (0) keeps default", 0, DefaultMaxBodySize},
		{"negative keeps default", -5, DefaultMaxBodySize},
		{"positive override wins", 25 * 1024 * 1024, 25 * 1024 * 1024},
	}
	for _, tc := range cases {
		if got := ResolveMaxBodyBytes(tc.configured); got != tc.want {
			t.Errorf("%s: ResolveMaxBodyBytes(%d) = %d, want %d", tc.name, tc.configured, got, tc.want)
		}
	}
}

// TestResolveMaxBodyBytesNeverShrinksMedia pins that a configured JSON default
// never drops a media ceiling: the media rules are absolute larger overrides
// applied after the default. Most carry MediaMaxBodySize; the batch file rule
// carries its handler's own smaller ceiling, still above the JSON default.
func TestMaxBodyGlobalDoesNotLowerMediaRules(t *testing.T) {
	rules := MediaBodyLimitRules()
	for _, r := range rules {
		want := int64(MediaMaxBodySize)
		if r.Suffix == "/files" {
			want = MediaMaxFileUploadBytes
		}
		if r.MaxBytes != want {
			t.Errorf("media rule %s = %d, want %d", r.Suffix, r.MaxBytes, want)
		}
		if r.MaxBytes <= DefaultMaxBodySize {
			t.Errorf("media rule %s = %d, not above the JSON default %d", r.Suffix, r.MaxBytes, DefaultMaxBodySize)
		}
	}
}

// TestMaxRequestBodyBytesFromEnv pins the operator-facing knob: the env var
// 9ROUTERX_MAX_REQUEST_BODY_BYTES raises the ceiling; unset (or garbage) keeps
// the 10MB default so an unconfigured gateway is byte-identical.
func TestMaxRequestBodyBytesFromEnv(t *testing.T) {
	t.Setenv("9ROUTERX_MAX_REQUEST_BODY_BYTES", "")
	if got := MaxRequestBodyBytesFromEnv(); got != DefaultMaxBodySize {
		t.Errorf("unset env = %d, want default %d", got, DefaultMaxBodySize)
	}
	t.Setenv("9ROUTERX_MAX_REQUEST_BODY_BYTES", "not-a-number")
	if got := MaxRequestBodyBytesFromEnv(); got != DefaultMaxBodySize {
		t.Errorf("garbage env = %d, want default %d", got, DefaultMaxBodySize)
	}
	t.Setenv("9ROUTERX_MAX_REQUEST_BODY_BYTES", "33554432") // 32MB
	if got := MaxRequestBodyBytesFromEnv(); got != 32<<20 {
		t.Errorf("32MB env = %d, want %d", got, int64(32<<20))
	}
}
