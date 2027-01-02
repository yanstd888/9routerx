// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// A failed forced refresh must not hide the static fallback: Sonus/Cantus are
// accepted by chat even when /model/list never lists them, so an upstream
// outage must not make an available model look unavailable.
func TestQoderModelConfig_StaticFallbackSurvivesRefreshFailure(t *testing.T) {
	creds := QoderCosyCreds{UserID: "user-334-static", AuthToken: "dt-334-static"}
	failing := QoderDoer(func(context.Context, string, string, map[string]string, []byte) (int, []byte, error) {
		return 0, nil, errors.New("upstream down")
	})

	config, err := qoderModelConfig(context.Background(), failing, creds, QoderRegionIntl, "smodel")
	if err != nil {
		t.Fatalf("qoderModelConfig(smodel) failed while the static block is available: %v", err)
	}
	if config == nil || config["key"] != "smodel" {
		t.Fatalf("qoderModelConfig(smodel) = %v, want the static Sonus block", config)
	}
}

// For a model without a static block the refresh error still wins, but it must
// carry the first fetch error rather than discard it.
func TestQoderModelConfig_RefreshErrorKeepsFirstFetchError(t *testing.T) {
	creds := QoderCosyCreds{UserID: "user-334-join", AuthToken: "dt-334-join"}
	calls := 0
	failing := QoderDoer(func(context.Context, string, string, map[string]string, []byte) (int, []byte, error) {
		calls++
		if calls == 1 {
			return 0, nil, errors.New("first fetch failed")
		}
		return 0, nil, errors.New("refresh failed")
	})

	_, err := qoderModelConfig(context.Background(), failing, creds, QoderRegionIntl, "unknown-model")
	if err == nil {
		t.Fatal("expected an error for a model with no static block")
	}
	for _, want := range []string{"first fetch failed", "refresh failed"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}
