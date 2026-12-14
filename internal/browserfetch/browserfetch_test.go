// 9RouterX — offline tests for first-use Chrome provisioning.
package browserfetch

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"9routerx/proxy/internal/log"
)

func writeFixture(t *testing.T, name string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte("fixture"), 0o755); err != nil {
		t.Fatal(err)
	}
	return name
}

func seedCache(t *testing.T, root string) string {
	t.Helper()
	var newest string
	for _, version := range []string{"99.0.0.1", "100.0.0.1", "101.0.0.1"} {
		base := filepath.Join(root, "chrome-"+version)
		bin := writeFixture(t, filepath.Join(base, "chrome-linux64", "chrome"))
		if version != "101.0.0.1" {
			writeFixture(t, filepath.Join(base, "READY"))
			newest = bin
		}
	}
	writeFixture(t, filepath.Join(root, "chrome-102.0.0.1", "READY"))
	return newest
}

func TestResolve(t *testing.T) {
	for _, tt := range []struct {
		name, override, system, auto, want string
		cached                             bool
	}{
		{"explicit Chrome wins", "env", "system", "", "env", true},
		{"blank override falls through", "   ", "system", "", "system", true},
		{"missing override falls through", "missing", "system", "", "system", true},
		{"newest complete runtime wins", "", "", "", "runtime", true},
		{"offline cache allowed", "", "", "false", "runtime", true},
		{"download by default", "", "", "", "download", false},
		{"disabled", "", "", " FALSE ", "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			paths := map[string]string{
				"env":      writeFixture(t, filepath.Join(dir, "env.exe")),
				"system":   writeFixture(t, filepath.Join(dir, "system.exe")),
				"missing":  filepath.Join(dir, "missing.exe"),
				"download": filepath.Join(dir, "download.exe"),
			}
			root := filepath.Join(dir, "browser-runtime")
			if tt.cached {
				paths["runtime"] = seedCache(t, root)
			}
			env := map[string]string{"CHROME_PATH": " " + paths[tt.override] + " ", "BROWSER_AUTO_DOWNLOAD": tt.auto}
			calls := 0
			r := resolver{root: root, platform: "linux64",
				getenv: func(k string) string { return env[k] },
				find:   func() string { return paths[tt.system] },
				fetch: func(context.Context) (string, error) {
					calls++
					return paths["download"], nil
				},
			}
			for range 2 {
				got, err := r.resolve(t.Context())
				if got != paths[tt.want] || (err != nil) != (tt.want == "") {
					t.Fatalf("resolve = %q, %v, want %q", got, err, paths[tt.want])
				}
				if err != nil && !strings.Contains(err.Error(), "BROWSER_AUTO_DOWNLOAD=false") {
					t.Errorf("missing opt-out reason in %v", err)
				}
			}
			if (tt.want == "download" && calls != 1) || (tt.want != "download" && calls != 0) {
				t.Errorf("fetch called %d times for %s", calls, tt.want)
			}
		})
	}
}

func TestProcessDownloadIsShared(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	r := resolver{root: t.TempDir(), platform: "linux64", getenv: func(string) string { return "" }, find: func() string { return "" }}
	r.fetch = func(ctx context.Context) (string, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
			return "", os.ErrPermission
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	first := make(chan error, 1)
	go func() {
		_, err := r.resolve(ctx)
		first <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	waiter, stop := context.WithTimeout(ctx, 50*time.Millisecond)
	defer stop()
	if _, err := r.resolve(waiter); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second account did not stop waiting: %v", err)
	}
	close(release)
	if err := <-first; !errors.Is(err, os.ErrPermission) {
		t.Fatalf("first account: %v", err)
	}
	if _, err := r.resolve(ctx); !errors.Is(err, os.ErrPermission) || calls.Load() != 1 {
		t.Fatalf("later account got %v after %d fetches", err, calls.Load())
	}
}

func TestFirstResolutionLog(t *testing.T) {
	level := log.GetLevel()
	t.Cleanup(func() { log.SetLevel(level) })
	log.SetLevel(log.LevelInfo)
	root := t.TempDir()
	want := seedCache(t, root)
	r := resolver{root: root, platform: "linux64", getenv: func(string) string { return "" }, find: func() string { return "" }}
	start := len(log.ConsoleEntries())
	for range 2 {
		if got, err := r.resolve(t.Context()); err != nil || got != want {
			t.Fatalf("resolve = %q, %v", got, err)
		}
	}
	lines := log.ConsoleEntries()[start:]
	if len(lines) != 1 {
		t.Fatalf("expected one resolution log, got %d", len(lines))
	}
	for _, field := range []string{"source", "runtime", "version", "100.0.0.1", "duration", "runtime_bytes", "42"} {
		if !strings.Contains(lines[0].Line, field) {
			t.Errorf("missing %q from %q", field, lines[0].Line)
		}
	}
}

const fakeVersion = "100.0.123.4"

// On Windows the test program itself doubles as chrome.exe. No shell or
// installed browser is required and only the exact probe can return success.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println("Chromium", fakeVersion)
		return
	}
	os.Exit(m.Run())
}

func fakeZip(t *testing.T, name string, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, err := w.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func fakeBrowser(t *testing.T, platform string) []byte {
	t.Helper()
	data := []byte("#!/bin/sh\n[ \"$1\" = --version ] && echo Chromium " + fakeVersion + "\n")
	if runtime.GOOS == "windows" {
		var err error
		data, err = os.ReadFile(os.Args[0])
		if err != nil {
			t.Fatal(err)
		}
	}
	return fakeZip(t, filepath.ToSlash(binary(platform)), data)
}

func fakeDownload(t *testing.T, archive http.HandlerFunc) (*downloader, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	p := platformID(runtime.GOOS, runtime.GOARCH)
	mux := http.NewServeMux()
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	url := "/" + fakeVersion + "/" + p + "/chrome-" + p + ".zip"
	mux.HandleFunc("GET /versions", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		fmt.Fprintf(w, `{"channels":{"Beta":{},"Stable":{"version":%q,"downloads":{"chromedriver":[{"platform":%q,"url":"/wrong"}],"chrome":[{"platform":"other"},{"platform":%q,"url":%q}]}}}}`, fakeVersion, p, p, s.URL+url)
	})
	mux.HandleFunc("GET "+url, archive)
	return &downloader{root: t.TempDir(), platform: p, metadata: s.URL + "/versions", base: s.URL, timeout: time.Minute, client: s.Client()}, &hits
}

func TestFetchLatest(t *testing.T) {
	p := platformID(runtime.GOOS, runtime.GOARCH)
	data := fakeBrowser(t, p)
	started, release := make(chan struct{}), make(chan struct{})
	var downloads atomic.Int32
	d, hits := fakeDownload(t, func(w http.ResponseWriter, r *http.Request) {
		if downloads.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
			_, _ = w.Write(data)
		case <-r.Context().Done():
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	// Simulate a previous incomplete install of this same Stable version.
	writeFixture(t, filepath.Join(d.root, "chrome-"+fakeVersion, "partial"))
	want := filepath.Join(d.root, "chrome-"+fakeVersion, binary(p))
	results := make(chan error, 2)
	fetch := func() {
		got, err := d.fetch(ctx)
		if err == nil && got != want {
			err = fmt.Errorf("fetch = %q, want %q", got, want)
		}
		results <- err
	}
	go fetch()
	select {
	case <-started:
	case err := <-results:
		t.Fatalf("fetch ended before serving zip: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := os.Stat(filepath.Join(d.root, ".lock")); err != nil || cached(d.root, p) != "" {
		t.Fatalf("expected lock and no published version: %v", err)
	}
	waitCtx, stop := context.WithCancel(ctx)
	stop()
	if _, err := d.fetch(waitCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled waiter: %v", err)
	}
	go fetch()
	close(release)
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if cached(d.root, p) != want || hits.Load() != 1 || downloads.Load() != 1 {
		t.Fatalf("cache %q, metadata %d, downloads %d", cached(d.root, p), hits.Load(), downloads.Load())
	}
	if entries, err := os.ReadDir(d.root); err != nil || len(entries) != 1 {
		t.Fatalf("unexpected runtime contents %v, %v", entries, err)
	}
}

func TestRepairMissingBrowser(t *testing.T) {
	p := platformID(runtime.GOOS, runtime.GOARCH)
	data := fakeBrowser(t, p)
	d, hits := fakeDownload(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(data) })
	base := filepath.Join(d.root, "chrome-"+fakeVersion)
	writeFixture(t, filepath.Join(base, "READY"))
	r := resolver{root: d.root, platform: p, getenv: func(string) string { return "" }, find: func() string { return "" }, fetch: d.fetch}
	for range 2 {
		got, err := r.resolve(t.Context())
		if err != nil || got != filepath.Join(base, binary(p)) || got != cached(d.root, p) {
			t.Fatalf("expected repaired cache, got %q, %v", got, err)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("repair made %d metadata requests", hits.Load())
	}
}

func TestInstallerWaitLimit(t *testing.T) {
	d := downloader{root: t.TempDir(), platform: "linux64"}
	lock := writeFixture(t, filepath.Join(d.root, ".lock"))
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		_, err := d.fetch(t.Context())
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 15*time.Minute {
			t.Fatalf("waited %v, got %v", time.Since(start), err)
		}
	})
	if _, err := os.Stat(lock); err != nil {
		t.Fatalf("waiter removed another installer's lock: %v", err)
	}
}

func TestFetchFailureCleansUp(t *testing.T) {
	for _, tt := range []struct {
		name string
		data []byte
	}{
		{"corrupt zip", []byte("bad zip")},
		{"traversal", fakeZip(t, "../escaped", nil)},
		{"failed probe", fakeZip(t, filepath.ToSlash(binary(platformID(runtime.GOOS, runtime.GOARCH))), []byte("#!/bin/sh\necho invalid\n"))},
		{"timeout", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d, _ := fakeDownload(t, func(w http.ResponseWriter, r *http.Request) {
				if tt.data == nil {
					<-r.Context().Done()
					return
				}
				_, _ = w.Write(tt.data)
			})
			if tt.data == nil {
				d.timeout = 200 * time.Millisecond
			}
			_, err := d.fetch(t.Context())
			if err == nil || !strings.Contains(err.Error(), "install") {
				t.Fatalf("expected manual install hint, got %v", err)
			}
			if tt.data == nil && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("expected download deadline, got %v", err)
			}
			if entries, err := os.ReadDir(d.root); err != nil || len(entries) != 0 {
				t.Fatalf("failed fetch left %v, %v", entries, err)
			}
		})
	}
}

func TestDownloadTimeout(t *testing.T) {
	for input, want := range map[string]time.Duration{"": 600 * time.Second, " 12 ": 12 * time.Second, "0": 600 * time.Second, "invalid": 600 * time.Second} {
		t.Run("seconds="+input, func(t *testing.T) {
			if got := downloadTimeout(input); got != want {
				t.Errorf("timeout = %v, want %v", got, want)
			}
		})
	}
}

func TestMissingPlatform(t *testing.T) {
	d, hits := fakeDownload(t, func(w http.ResponseWriter, _ *http.Request) { t.Error("unexpected archive request") })
	for _, platform := range []string{"", "missing"} {
		t.Run("platform="+platform, func(t *testing.T) {
			d.platform = platform
			if _, err := d.fetch(t.Context()); err == nil || !strings.Contains(err.Error(), "install") {
				t.Fatalf("expected platform error with install hint, got %v", err)
			}
		})
	}
	if hits.Load() != 1 {
		t.Errorf("expected only the mapped platform to query metadata, got %d requests", hits.Load())
	}
}

func TestPlatformID(t *testing.T) {
	for pair, want := range map[string]string{
		"linux/amd64": "linux64", "linux/arm64": "linux-arm64", "darwin/amd64": "mac-x64",
		"darwin/arm64": "mac-arm64", "windows/386": "win32", "windows/amd64": "win64", "freebsd/arm64": "",
	} {
		t.Run(pair, func(t *testing.T) {
			osName, arch, _ := strings.Cut(pair, "/")
			if got := platformID(osName, arch); got != want {
				t.Errorf("platform = %s, want %s", got, want)
			}
		})
	}
}
