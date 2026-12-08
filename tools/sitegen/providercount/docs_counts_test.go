// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package main

import (
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"testing"
)

// markerRe matches the generated provider-count spans in the README:
// <!-- GEN:PROVIDERCOUNT total -->395<!-- /GEN -->.
var markerRe = regexp.MustCompile(`GEN:PROVIDERCOUNT(?:\s+([A-Za-z]+))? -->(\d+)`)

// TestDocsCountsMatchSource is the red-first guard for the "248 vs 227" class of
// drift: a README number that no longer matches the provider registry. It reads
// the generated spans out of README.md and compares each against the live count
// derived from the same registry the dashboard uses.
//
// It is deliberately strict: a number in the README that silently stops matching
// the code is the exact failure this exists to catch, so any mismatch fails.
func TestDocsCountsMatchSource(t *testing.T) {
	// Production runs from the repo root; package tests run from tools/sitegen/providercount.
	var data []byte
	var err error
	for _, rel := range []string{"README.md", "../../README.md", "../../../README.md"} {
		data, err = os.ReadFile(rel)
		if err == nil {
			break
		}
	}
	if err != nil {
		t.Fatalf("read README.md: %v", err)
	}
	c := collect()
	for _, m := range markerRe.FindAllStringSubmatch(string(data), -1) {
		key := m[1]
		if key == "" {
			key = "total"
		}
		got, err := strconv.Atoi(m[2])
		if err != nil {
			t.Fatalf("non-numeric marker value %q: %v", m[2], err)
		}
		wantStr, ok := c.value(key)
		if !ok {
			t.Fatalf("unknown provider-count marker field %q", key)
		}
		want, err := strconv.Atoi(wantStr)
		if err != nil {
			t.Fatalf("non-numeric live value %q for %s: %v", wantStr, key, err)
		}
		if got != want {
			t.Errorf("README %s = %d, but the provider registry says %d — regenerate with `go run ./tools/sitegen/providercount -write`", key, got, want)
		}
	}
	// counts.json is the committed snapshot other tooling reads; it must match
	// the live count too, so a stale snapshot cannot be shipped.
	for _, rel := range []string{"../counts.json", "counts.json", "../../tools/sitegen/counts.json"} {
		data, err = os.ReadFile(rel)
		if err == nil {
			break
		}
		data = nil
	}
	if len(data) == 0 {
		t.Skip("counts.json not found (not yet committed)")
	}
	var snap counts
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatalf("parse counts.json: %v", err)
	}
	if snap != c {
		t.Errorf("counts.json = %+v, but the live count is %+v — regenerate with `go run ./tools/sitegen/providercount > tools/sitegen/counts.json`", snap, c)
	}
}
