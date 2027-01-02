// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package chat

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

// glmResetBody is the Z.AI GLM Coding Plan quota refusal (codes 1308/1310/
// 1316-1321): no Retry-After header, the reset instant is naive
// "YYYY-MM-DD HH:MM:SS" prose in error.message, in UTC+8.
func glmResetBody(reset time.Time) string {
	cst := time.FixedZone("CST", 8*3600)
	return fmt.Sprintf(`{"error":{"code":"1308","message":"Usage limit reached for 5 hour. Your limit will reset at %s"}}`,
		reset.In(cst).Format("2006-01-02 15:04:05"))
}

// TestRetryAfterWait_ProviderResetFormats pins the reset carriers of the
// providers actually routed here that the router used to miss: GLM's prose
// reset instant, Google's quotaResetTimeStamp metadata, the OpenAI-style
// x-ratelimit-reset* headers Synthetic-style gateways send, and the numeric
// retry_after / resets_at body fields an OpenAI-compatible 429 carries.
func TestRetryAfterWait_ProviderResetFormats(t *testing.T) {
	now := time.Now()
	tests := []struct {
		name   string
		header http.Header
		body   string
		want   time.Duration
	}{
		{"glm 1308 prose reset 3h", nil, glmResetBody(now.Add(3 * time.Hour)), 3 * time.Hour},
		{"glm 1310 prose reset 6d", nil, glmResetBody(now.Add(6 * 24 * time.Hour)), 6 * 24 * time.Hour},
		{"google quotaResetTimeStamp", nil,
			`{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"QUOTA_EXHAUSTED","metadata":{"quotaResetTimeStamp":"` +
				now.Add(4*time.Hour).UTC().Format(time.RFC3339) + `"}}]}}`, 4 * time.Hour},
		{"x-ratelimit-reset-requests duration", http.Header{"X-Ratelimit-Reset-Requests": {"6m0s"}}, rateLimitedBody, 6 * time.Minute},
		{"x-ratelimit-reset-tokens duration", http.Header{"X-Ratelimit-Reset-Tokens": {"1m30s"}}, rateLimitedBody, 90 * time.Second},
		{"x-ratelimit-reset epoch", http.Header{"X-Ratelimit-Reset": {fmt.Sprint(now.Add(time.Hour).Unix())}}, rateLimitedBody, time.Hour},
		{"x-ratelimit-reset epoch ms", http.Header{"X-Ratelimit-Reset": {fmt.Sprint(now.Add(time.Hour).UnixMilli())}}, rateLimitedBody, time.Hour},
		{"ratelimit-reset delta", http.Header{"Ratelimit-Reset": {"120"}}, rateLimitedBody, 2 * time.Minute},
		{"retry-after-ms header", http.Header{"Retry-After-Ms": {"45000"}}, rateLimitedBody, 45 * time.Second},
		// Groq-style: every window's reset is sent, only the token window
		// is exhausted. The explicit Retry-After (and the remaining
		// headers) must keep the wait at 2s, not the 3h request reset.
		{"groq explicit retry-after beats non-exhausted window", http.Header{
			"Retry-After":                    {"2"},
			"X-Ratelimit-Remaining-Requests": {"14370"},
			"X-Ratelimit-Reset-Requests":     {"3h"},
			"X-Ratelimit-Remaining-Tokens":   {"0"},
			"X-Ratelimit-Reset-Tokens":       {"2s"},
		}, rateLimitedBody, 2 * time.Second},
		{"non-exhausted window skipped without retry-after", http.Header{
			"X-Ratelimit-Remaining-Requests": {"14370"},
			"X-Ratelimit-Reset-Requests":     {"3h"},
			"X-Ratelimit-Remaining-Tokens":   {"0"},
			"X-Ratelimit-Reset-Tokens":       {"2s"},
		}, rateLimitedBody, 2 * time.Second},
		{"reset-only windows keep longest", http.Header{
			"X-Ratelimit-Reset-Requests": {"3h"},
			"X-Ratelimit-Reset-Tokens":   {"2s"},
		}, rateLimitedBody, 3 * time.Hour},
		{"numeric retry_after seconds", nil, `{"error":{"message":"rate limited","retry_after":180}}`, 3 * time.Minute},
		{"numeric retryAfter seconds", nil, `{"error":{"message":"rate limited","retryAfter":90}}`, 90 * time.Second},
		{"numeric retry_after_ms", nil, `{"error":{"message":"rate limited","retry_after_ms":90000}}`, 90 * time.Second},
		{"epoch resets_at", nil, fmt.Sprintf(`{"error":{"message":"rate limited","resets_at":%d}}`, now.Add(10*time.Minute).Unix()), 10 * time.Minute},
		{"epoch ms resets_at", nil, fmt.Sprintf(`{"error":{"message":"rate limited","resets_at":%d}}`, now.Add(10*time.Minute).UnixMilli()), 10 * time.Minute},
		{"rfc3339 reset_at nested", nil,
			`{"error":{"message":"rate limited","reset_at":"` + now.Add(10*time.Minute).UTC().Format(time.RFC3339) + `"}}`, 10 * time.Minute},
		{"past epoch resets_at ignored", nil, fmt.Sprintf(`{"error":{"resets_at":%d}}`, now.Add(-time.Hour).Unix()), 0},
		{"zero numeric retry_after ignored", nil, `{"error":{"retry_after":0}}`, 0},
		{"negative numeric retry_after ignored", nil, `{"error":{"retry_after":-30}}`, 0},
		{"glm reset in the past ignored", nil, glmResetBody(now.Add(-time.Hour)), 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ue := &upstreamError{StatusCode: http.StatusTooManyRequests, Body: []byte(tt.body), Header: tt.header}
			got, ok := retryAfterWait(ue)
			if tt.want == 0 {
				if ok {
					t.Errorf("retryAfterWait = (%v, true), want no usable wait", got)
				}
				return
			}
			if !ok {
				t.Fatalf("retryAfterWait found no wait, want %v", tt.want)
			}
			if diff := got - tt.want; diff < -2*time.Second || diff > 2*time.Second {
				t.Errorf("retryAfterWait = %v, want %v (+/-2s)", got, tt.want)
			}
		})
	}
}

// TestRetryableCooldownSec_NamedResetBounds pins the min/max around a
// provider-named reset: a 5-hour window (GLM/Synthetic) and a weekly window
// (GLM 1310, Antigravity) must park for the named window, not the old 2h
// cap, while a nonsense far-future reset still stops at the 7d ceiling and
// a 429 naming no reset keeps the classifier's exponential backoff.
func TestRetryableCooldownSec_NamedResetBounds(t *testing.T) {
	now := time.Now()
	tests := []struct {
		name   string
		base   time.Duration
		header http.Header
		body   string
		wantLo int
		wantHi int
	}{
		{"glm 5h window parks 5h", 2 * time.Second, nil, glmResetBody(now.Add(5 * time.Hour)), 5*3600 - 5, 5 * 3600},
		{"glm weekly window parks 6d", 2 * time.Second, nil, glmResetBody(now.Add(6 * 24 * time.Hour)), 6*86400 - 5, 6 * 86400},
		{"monthly reset capped at 7d", 2 * time.Second, nil, glmResetBody(now.Add(30 * 24 * time.Hour)), 7 * 86400, 7 * 86400},
		{"retry-after 5h parks 5h", 2 * time.Second, http.Header{"Retry-After": {"18000"}}, rateLimitedBody, 18000, 18000},
		{"retry-after nonsense capped at 7d", 2 * time.Second, http.Header{"Retry-After": {"99999999"}}, rateLimitedBody, 7 * 86400, 7 * 86400},
		{"no reset keeps classifier backoff", 16 * time.Second, nil, rateLimitedBody, 16, 16},
		{"sub-second named wait ceils to 1s", 2 * time.Second, http.Header{"Retry-After-Ms": {"400"}}, rateLimitedBody, 1, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ue := &upstreamError{StatusCode: http.StatusTooManyRequests, Body: []byte(tt.body), Header: tt.header}
			got := retryableCooldownSec(http.StatusTooManyRequests, tt.base, ue, "")
			if got < tt.wantLo || got > tt.wantHi {
				t.Errorf("retryableCooldownSec = %ds, want [%d,%d]", got, tt.wantLo, tt.wantHi)
			}
		})
	}
}
