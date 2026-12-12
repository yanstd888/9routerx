// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package providers

import "testing"

// TestClassifyErrorKindAndScope pins the routing vocabulary added beside the
// cooldown verdict: what failed and which resource it implicates. The
// ShouldFallback column also guards that the addition changed no existing
// decision.
func TestClassifyErrorKindAndScope(t *testing.T) {
	cases := []struct {
		name         string
		status       int
		text         string
		wantKind     ErrorKind
		wantScope    ErrorScope
		wantFallback bool
	}{
		{"throttle by status", 429, "", KindRateLimit, ScopeAccount, true},
		{"throttle by text", 400, "rate limit reached", KindRateLimit, ScopeAccount, true},
		{"quota spent", 402, "insufficient balance", KindQuotaExhausted, ScopeAccount, true},
		{"auth by status", 401, "", KindAuth, ScopeAccount, true},
		{"auth prose behind a 400 wrapper", 400, "invalid api key", KindAuth, ScopeAccount, false},
		{"model gone", 404, "", KindModelUnavailable, ScopeModel, true},
		{"timeout", 504, "", KindTimeout, ScopeProvider, true},
		{"upstream over capacity", 503, "", KindUpstream, ScopeProvider, true},
		{"plain bad request", 400, "missing field foo", KindBadRequest, ScopeRequest, false},
		{"context overflow", 400, "This model's maximum context length is 8192 tokens", KindContextWindow, ScopeModel, false},
		{"throttle that mentions tokens", 400, "rate limit exceeded: too many tokens per min", KindRateLimit, ScopeAccount, true},
		{"content filter", 400, "your request was rejected as a result of our safety system", KindContentFilter, ScopeRequest, false},
		{"unmatched 5xx is upstream", 500, "boom", KindUpstream, ScopeProvider, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyError(tc.status, tc.text, 0)
			if got.Kind != tc.wantKind || got.Scope != tc.wantScope {
				t.Errorf("kind/scope = %q/%q, want %q/%q", got.Kind, got.Scope, tc.wantKind, tc.wantScope)
			}
			if got.ShouldFallback != tc.wantFallback {
				t.Errorf("ShouldFallback = %v, want %v (the kind addition must not change the decision)", got.ShouldFallback, tc.wantFallback)
			}
		})
	}
}
