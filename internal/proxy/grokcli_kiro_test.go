// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package proxy

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/providers"
)

// countingRoundTripper records whether the kiro forwarder reached the network.
type countingRoundTripper struct{ calls int }

func (c *countingRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	c.calls++
	return nil, errors.New("unexpected request")
}

// Upstream tries the Amazon surfaces before the Kiro IDE gateway
// (open-sse/executors/kiro.js getOrderedBaseUrls), regionalizing the AWS hosts.
func TestKiroEndpointsOrdering(t *testing.T) {
	t.Run("amazon surfaces first, IDE gateway last", func(t *testing.T) {
		got, err := kiroEndpoints(&providers.ProviderConfig{}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(got) != 3 {
			t.Fatalf("expected 3 kiro endpoints, got %d (%v)", len(got), got)
		}
		if !strings.Contains(got[0], "://q.") {
			t.Errorf("expected the q surface first, got %q", got[0])
		}
		if !strings.Contains(got[1], "://codewhisperer.") {
			t.Errorf("expected the codewhisperer surface second, got %q", got[1])
		}
		if !strings.Contains(got[2], "kiro.dev") {
			t.Errorf("expected the Kiro IDE gateway last, got %q", got[2])
		}
	})

	t.Run("aws hosts follow the account region", func(t *testing.T) {
		got, err := kiroEndpoints(&providers.ProviderConfig{}, map[string]any{"region": "eu-west-1"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(got[0], "q.eu-west-1.amazonaws.com") {
			t.Errorf("expected the q host in eu-west-1, got %q", got[0])
		}
		if !strings.Contains(got[1], "codewhisperer.eu-west-1.amazonaws.com") {
			t.Errorf("expected the codewhisperer host in eu-west-1, got %q", got[1])
		}
	})

	t.Run("a configured non-amazon mirror is the only endpoint", func(t *testing.T) {
		cfg := &providers.ProviderConfig{BaseURL: "https://mirror.internal/kiro"}
		got, err := kiroEndpoints(cfg, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(got) != 1 || got[0] != "https://mirror.internal/kiro" {
			t.Errorf("expected only the configured mirror, got %v", got)
		}
	})

	t.Run("every aws partition keeps its region shape", func(t *testing.T) {
		for _, region := range []string{"us-gov-west-1", "cn-north-1", "us-iso-east-1", "eusc-de-east-1"} {
			got, err := kiroEndpoints(&providers.ProviderConfig{}, map[string]any{"region": region})
			if err != nil {
				t.Fatalf("region %q rejected: %v", region, err)
			}
			if !strings.Contains(got[0], "q."+region+".amazonaws.com") {
				t.Errorf("expected the q host in %q, got %q", region, got[0])
			}
		}
	})
}

// A region from provider-specific data is interpolated into the AWS hosts, so
// it must never carry URL authority syntax (userinfo, port, path).
func TestForwardKiroRejectsInjectedRegion(t *testing.T) {
	for _, region := range []string{"x@evil.example", "x/y", "evil.example:443/", "us-east-1@evil.example"} {
		t.Run(region, func(t *testing.T) {
			rt := &countingRoundTripper{}
			client := &http.Client{Transport: rt}
			_, err := ForwardKiro(context.Background(), client, &providers.ProviderConfig{}, "token", []byte(`{}`), false, map[string]any{"region": region})
			if err == nil {
				t.Fatalf("region %q accepted", region)
			}
			if rt.calls != 0 {
				t.Fatalf("region %q sent %d request(s)", region, rt.calls)
			}
		})
	}
}

func TestKiroTokenType(t *testing.T) {
	tests := []struct {
		authMethod string
		want       string
	}{
		{authMethod: "api_key", want: "API_KEY"},
		{authMethod: "external_idp", want: "EXTERNAL_IDP"},
		{authMethod: "imported", want: ""},
		{authMethod: "builder-id", want: ""},
		{authMethod: "", want: ""},
	}
	for _, tt := range tests {
		psd := map[string]any{}
		if tt.authMethod != "" {
			psd["authMethod"] = tt.authMethod
		}
		if got := kiroTokenType(psd); got != tt.want {
			t.Errorf("kiroTokenType(%q) = %q, want %q", tt.authMethod, got, tt.want)
		}
	}
}

// Upstream KIRO_ENDPOINT_FALLBACK_STATUSES: 400 is a payload problem and must
// never be retried against another surface.
func TestKiroEndpointFallbackStatus(t *testing.T) {
	fallback := []int{401, 403, 404}
	for _, status := range fallback {
		if !kiroEndpointFallbackStatus(status) {
			t.Errorf("expected %d to rotate to the next kiro surface", status)
		}
	}
	for _, status := range []int{200, 400, 429, 500, 503} {
		if kiroEndpointFallbackStatus(status) {
			t.Errorf("expected %d to be terminal for kiro", status)
		}
	}
}
