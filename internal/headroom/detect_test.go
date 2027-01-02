// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package headroom

import (
	"context"
	"testing"
	"time"
)

func TestIsLoopbackHeadroomUrl(t *testing.T) {
	loopback := []string{
		"http://localhost:8787",
		"http://127.0.0.1:8787",
		"http://0.0.0.0:8787",
		"http://[::1]:8787",
		"http://LOCALHOST:8787",
	}
	for _, u := range loopback {
		if !IsLoopbackHeadroomUrl(u) {
			t.Errorf("expected %q to be loopback", u)
		}
	}
	nonLoopback := []string{
		"http://example.com:8787",
		"http://192.168.1.10:8787",
		"https://headroom.mycompany.com",
		"not a url",
		"",
		"localhost:8787", // no scheme → not a URL
	}
	for _, u := range nonLoopback {
		if IsLoopbackHeadroomUrl(u) {
			t.Errorf("expected %q to NOT be loopback", u)
		}
	}
}

func TestRewriteDashboardHTML(t *testing.T) {
	cases := map[string]string{
		"fetch('/stats":                      "fetch('/api/headroom/proxy/stats",
		"fetch('/health'":                    "fetch('/api/headroom/proxy/health'",
		"fetch('/stats-history/recent":       "fetch('/api/headroom/proxy/stats-history/recent",
		"fetch('/transformations/feed":       "fetch('/api/headroom/proxy/transformations/feed",
		"fetch('/other":                      "fetch('/other",
		"fetch('https://x.example/stats":     "fetch('https://x.example/stats", // absolute URL, not a local fetch
		"fetch('/stats'); fetch('/health');": "fetch('/api/headroom/proxy/stats'); fetch('/api/headroom/proxy/health');",
		`fetch("/stats"):'`:                  `fetch("/stats"):'`, // double quotes untouched
	}
	for in, want := range cases {
		if got := RewriteDashboardHTML(in); got != want {
			t.Errorf("RewriteDashboardHTML(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParsePipList(t *testing.T) {
	fixture := `[
		{"name":"headroom-ai","version":"0.5.0"},
		{"name":"tree-sitter","version":"0.20.0"},
		{"name":"torch","version":"2.1.0"}
	]`
	st := ParsePipList([]byte(fixture))
	if !st.Installed {
		t.Fatal("expected installed=true")
	}
	if st.Version != "0.5.0" {
		t.Errorf("expected version 0.5.0, got %q", st.Version)
	}
	if !st.Extras.Code {
		t.Error("expected code extra from tree-sitter marker")
	}
	if !st.Extras.ML {
		t.Error("expected ml extra from torch marker")
	}

	// headroom-ai absent → not installed
	notInstalled := ParsePipList([]byte(`[{"name":"numpy","version":"1.0"}]`))
	if notInstalled.Installed {
		t.Error("expected installed=false when headroom-ai missing")
	}

	// Invalid JSON → not installed, no panic
	invalid := ParsePipList([]byte(`not json`))
	if invalid.Installed {
		t.Error("expected installed=false for invalid JSON")
	}
}

func TestGetInstalledHeadroomExtras(t *testing.T) {
	python := FindPython310(context.Background())
	if python == "" {
		t.Skip("no python found")
	}
	st := GetInstalledHeadroomExtras(context.Background(), python)
	if !st.Installed {
		t.Skip("headroom-ai not installed in environment")
	}
	if st.Version == "" {
		t.Errorf("expected non-empty version")
	}
}

func TestAbsentHeadroomSkipsPythonProbe(t *testing.T) {
	orig := runOutput
	defer func() { runOutput = orig }()

	var calls [][]string
	runOutput = func(ctx context.Context, name string, args ...string) (string, error) {
		calls = append(calls, append([]string{name}, args...))
		return "", context.DeadlineExceeded
	}

	start := time.Now()
	if got := FindPython310(context.Background()); got != "" {
		t.Fatalf("FindPython310() = %q, want empty when headroom absent", got)
	}
	if len(calls) != 1 {
		t.Fatalf("FindPython310() spawned %d probes (%v), want only which/where headroom", len(calls), calls)
	}
	if calls[0][0] != whichCommand() || len(calls[0]) != 2 || calls[0][1] != "headroom" {
		t.Fatalf("unexpected probe: %v", calls[0])
	}

	calls = nil
	st := GetHeadroomStatus(context.Background(), "http://127.0.0.1:1")
	if st["installed"] != false {
		t.Errorf("installed = %v, want false", st["installed"])
	}
	if st["python"] != nil {
		t.Errorf("python = %v, want nil", st["python"])
	}
	if len(calls) != 1 {
		t.Fatalf("GetHeadroomStatus() spawned %d probes (%v), want only which/where headroom", len(calls), calls)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("absent-headroom detection took %s, want bounded", elapsed)
	}
}

func TestFindHeadroomBinaryPassesContext(t *testing.T) {
	orig := runOutput
	defer func() { runOutput = orig }()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var sawDone bool
	runOutput = func(c context.Context, name string, args ...string) (string, error) {
		sawDone = c.Err() != nil
		return "", c.Err()
	}
	if got := FindHeadroomBinary(ctx); got != "" {
		t.Fatalf("FindHeadroomBinary(cancelled) = %q, want empty", got)
	}
	if !sawDone {
		t.Fatal("FindHeadroomBinary did not propagate the caller context")
	}
}
