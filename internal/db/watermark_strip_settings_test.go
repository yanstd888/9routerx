package db

import (
	"strings"
	"testing"
)

// The strip toggle follows the watermark toggle unless the operator set the
// key explicitly: never set + watermark on means stripping.
func TestParseSettings_WatermarkStripFollowsWatermark(t *testing.T) {
	cases := []struct {
		name, raw string
		want      bool
	}{
		{"default blob", `{}`, true},
		{"watermark enabled", `{"watermarkEnabled":true}`, true},
		{"watermark disabled", `{"watermarkEnabled":false}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, ok := parseSettings(tc.raw)
			if !ok {
				t.Fatalf("parseSettings(%s) not ok", tc.raw)
			}
			if s.WatermarkStripProviders != tc.want {
				t.Fatalf("WatermarkStripProviders = %v, want %v (strip follows watermarkEnabled)", s.WatermarkStripProviders, tc.want)
			}
		})
	}
}

// An explicit key always wins, even against the watermark it follows by
// default.
func TestParseSettings_WatermarkStripExplicit(t *testing.T) {
	cases := []struct {
		name, raw string
		want      bool
	}{
		{"strip off, watermark on", `{"watermarkEnabled":true,"watermarkStripProviders":false}`, false},
		{"strip on, watermark off", `{"watermarkEnabled":false,"watermarkStripProviders":true}`, true},
		{"strip on, watermark on", `{"watermarkEnabled":true,"watermarkStripProviders":true}`, true},
		{"strip off, watermark off", `{"watermarkEnabled":false,"watermarkStripProviders":false}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, ok := parseSettings(tc.raw)
			if !ok {
				t.Fatalf("parseSettings(%s) not ok", tc.raw)
			}
			if s.WatermarkStripProviders != tc.want {
				t.Fatalf("WatermarkStripProviders = %v, want %v", s.WatermarkStripProviders, tc.want)
			}
		})
	}
}

// DefaultSettings must agree with the parse fallback: strip defaults on with
// the shipped watermark default.
func TestDefaultSettings_WatermarkStripDefault(t *testing.T) {
	s := DefaultSettings()
	if !s.WatermarkEnabled {
		t.Fatal("DefaultSettings watermarkEnabled should be true")
	}
	if !s.WatermarkStripProviders {
		t.Fatal("DefaultSettings.WatermarkStripProviders = false, want true (follows the default watermark)")
	}
}

// GetWatermarkConfig reports the strip flag with the same defaults as the
// parsed settings: follows watermarkEnabled unless set explicitly.
func TestGetWatermarkConfig_WatermarkStripDefaultsAndExplicit(t *testing.T) {
	cases := []struct {
		name                   string
		raw                    map[string]any
		wantEnabled, wantStrip bool
	}{
		{"empty settings", map[string]any{}, true, true},
		{"watermark off", map[string]any{"watermarkEnabled": false}, false, false},
		{"strip off explicitly", map[string]any{"watermarkEnabled": true, "watermarkStripProviders": false}, true, false},
		{"strip on with watermark off", map[string]any{"watermarkEnabled": false, "watermarkStripProviders": true}, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := openEphemeralSchemaDB(t)
			if len(tc.raw) > 0 {
				if err := r.UpdateSettingsRaw(tc.raw); err != nil {
					t.Fatalf("UpdateSettingsRaw: %v", err)
				}
			}
			enabled, _, strip := r.GetWatermarkConfig()
			if enabled != tc.wantEnabled || strip != tc.wantStrip {
				t.Fatalf("GetWatermarkConfig = (enabled=%v, strip=%v), want (%v, %v)", enabled, strip, tc.wantEnabled, tc.wantStrip)
			}
		})
	}
}

func TestSettingsStringList_SkipsOversizedAndEmpty(t *testing.T) {
	oversized := strings.Repeat("x", maxWatermarkStripTextEntry+1)
	got := settingsStringList([]any{" keep ", "", oversized, "keep", "second"})
	if len(got) != 2 || got[0] != "keep" || got[1] != "second" {
		t.Fatalf("settingsStringList = %q, want [keep second]", got)
	}
}

func TestUpdateDashboardSettings_NormalizesWatermarkStripTexts(t *testing.T) {
	r := openEphemeralSchemaDB(t)
	oversized := strings.Repeat("x", maxWatermarkStripTextEntry+1)
	if err := r.UpdateDashboardSettings(map[string]any{
		"watermarkStripTexts": []any{" keep ", "", oversized, "keep"},
	}, false); err != nil {
		t.Fatalf("UpdateDashboardSettings: %v", err)
	}
	got := r.GetWatermarkStripTexts()
	if len(got) != 1 || got[0] != "keep" {
		t.Fatalf("GetWatermarkStripTexts = %q, want [keep]", got)
	}
}
