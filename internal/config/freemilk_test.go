package config

import "testing"

func TestFreeMilkEnabled(t *testing.T) {
	for _, tt := range []struct {
		name, value string
		want        bool
	}{
		{"empty", "", false}, {"on", "true", true}, {"off", "false", false}, {"invalid", "oops", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("FREEMILK_ENABLED", tt.value)
			v := NewViperWithFile("")
			v.Set("DATA_DIR", t.TempDir())
			if got := LoadConfigFromViper(v).FreeMilkEnabled; got != tt.want {
				t.Errorf("FreeMilkEnabled = %v, want %v", got, tt.want)
			}
		})
	}
}
