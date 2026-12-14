// 9RouterX — first-use browser provisioning for musat-web.
// Based on decolua/9router lazyRuntime.js and browserExecutableCheck.js (MIT, 1742745).
package browserfetch

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"9routerx/proxy/internal/browserlogin"
	"9routerx/proxy/internal/config"
	json "9routerx/proxy/internal/fastjson"
	"9routerx/proxy/internal/log"
)

type source string

const (
	fromEnv      source = "env"
	fromPath     source = "path"
	fromRuntime  source = "runtime"
	fromDownload source = "download"
)

type resolver struct {
	root, platform string
	getenv         func(string) string
	find           func() string
	fetch          func(context.Context) (string, error)

	logged atomic.Bool
	once   sync.Once
	done   chan struct{}
	path   string
	err    error
}

// BROWSER_AUTO_DOWNLOAD defaults to on only once the caller has passed its
// provider gates. Disabling downloads still permits a previously installed copy.
func (r *resolver) resolve(ctx context.Context) (string, error) {
	start := time.Now()
	path, src, err := r.choose(ctx)
	if err != nil {
		log.WarnCtx(ctx, "browserfetch", "resolution failed", "source", src, "duration", time.Since(start).String())
		return "", err
	}
	if r.logged.CompareAndSwap(false, true) {
		log.InfoCtx(ctx, "browserfetch", "resolved", "source", src, "version", r.version(ctx, src, path),
			"duration", time.Since(start).String(), "runtime_bytes", runtimeBytes(r.root))
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return path, nil
}

func (r *resolver) version(ctx context.Context, src source, path string) string {
	if src == fromEnv || src == fromPath {
		if v, err := probe(ctx, path); err == nil {
			return v
		}
		return "unknown"
	}
	// Verified installations already carry their version in the directory name.
	rel, _ := filepath.Rel(r.root, path)
	dir, _, _ := strings.Cut(rel, string(filepath.Separator))
	return strings.TrimPrefix(dir, "chrome-")
}

func runtimeBytes(root string) int64 {
	var size int64
	_ = filepath.Walk(root, func(_ string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() {
			size += info.Size()
		}
		return nil
	})
	return size
}

func (r *resolver) choose(ctx context.Context) (string, source, error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	if path := strings.TrimSpace(r.getenv("CHROME_PATH")); executable(path) {
		abs, err := filepath.Abs(path)
		return abs, fromEnv, err
	}
	if path := r.find(); executable(path) {
		return path, fromPath, nil
	}
	if path := cached(r.root, r.platform); path != "" {
		return path, fromRuntime, nil
	}
	path, err := r.fetchOnce(ctx)
	return path, fromDownload, err
}

func (r *resolver) fetchOnce(ctx context.Context) (string, error) {
	if strings.EqualFold(strings.TrimSpace(r.getenv("BROWSER_AUTO_DOWNLOAD")), "false") {
		return "", errors.New("automatic download disabled by BROWSER_AUTO_DOWNLOAD=false")
	}
	// Only the first caller provisions. Other accounts can abandon their
	// wait without canceling the first caller's download.
	first := false
	r.once.Do(func() {
		r.done = make(chan struct{})
		first = true
	})
	if first {
		r.path, r.err = r.fetch(ctx)
		close(r.done)
	}
	select {
	case <-r.done:
		return r.path, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func executable(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && (runtime.GOOS == "windows" || info.Mode()&0o111 != 0)
}

func binary(platform string) string {
	name := "chrome"
	switch platform {
	case "win32", "win64":
		name = "chrome.exe"
	case "mac-arm64", "mac-x64":
		name = "Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing"
	}
	return filepath.Join("chrome-"+platform, name)
}

var versionPattern = regexp.MustCompile(`^[0-9]{1,9}([.][0-9]{1,9}){3}$`)

func cached(root, platform string) string {
	dirs, _ := os.ReadDir(root)
	var best [4]int
	var path string
	for _, d := range dirs {
		version, ok := strings.CutPrefix(d.Name(), "chrome-")
		if !d.IsDir() || !ok || !versionPattern.MatchString(version) {
			continue
		}
		var parts [4]int
		for i, s := range strings.Split(version, ".") {
			parts[i], _ = strconv.Atoi(s)
		}
		base := filepath.Join(root, d.Name())
		marker, err := os.Lstat(filepath.Join(base, "READY"))
		candidate := filepath.Join(base, binary(platform))
		if err == nil && marker.Mode().IsRegular() && slices.Compare(parts[:], best[:]) > 0 && executable(candidate) {
			best, path = parts, candidate
		}
	}
	return path
}

func platformID(goos, arch string) string {
	return map[string]string{
		"linux/amd64": "linux64", "linux/arm64": "linux-arm64",
		"darwin/amd64": "mac-x64", "darwin/arm64": "mac-arm64",
		"windows/386": "win32", "windows/amd64": "win64",
	}[goos+"/"+arch]
}

type downloader struct {
	root, platform string
	metadata, base string
	timeout        time.Duration
	client         *http.Client
}

var local = sync.OnceValue(func() *resolver {
	d := downloader{
		root:     filepath.Join(config.ResolveDataDir(), "browser-runtime"),
		platform: platformID(runtime.GOOS, runtime.GOARCH),
		metadata: "https://googlechromelabs.github.io/chrome-for-testing/last-known-good-versions-with-downloads.json",
		base:     "https://storage.googleapis.com/chrome-for-testing-public",
		timeout:  downloadTimeout(os.Getenv("BROWSER_DOWNLOAD_TIMEOUT")),
		client:   &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	return &resolver{
		root: d.root, platform: d.platform,
		getenv: os.Getenv, find: browserlogin.FindBrowser, fetch: d.fetch,
	}
})

// Resolve selects a local browser or provisions Chrome for Testing on first use.
func Resolve(ctx context.Context) (string, error) { return local().resolve(ctx) }

func downloadTimeout(raw string) time.Duration {
	seconds, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 32)
	if err != nil || seconds == 0 {
		return 600 * time.Second
	}
	return time.Duration(seconds) * time.Second
}

// FetchLatest installs the Stable channel if no completed install exists.
func FetchLatest(ctx context.Context) (string, error) {
	return local().fetchOnce(ctx)
}

func (d *downloader) fetch(ctx context.Context) (string, error) {
	path, err := d.lockAndInstall(ctx)
	if err != nil {
		return "", fmt.Errorf("provision Chrome for Testing: %w (install Chrome manually or set CHROME_PATH)", err)
	}
	return path, nil
}

func (d *downloader) lockAndInstall(ctx context.Context) (string, error) {
	if d.platform == "" {
		return "", fmt.Errorf("unsupported platform %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	if err := os.MkdirAll(d.root, 0o700); err != nil {
		return "", err
	}
	lock := filepath.Join(d.root, ".lock")
	f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, os.ErrExist) {
		return d.wait(ctx, lock)
	}
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(lock) }()
	if err := f.Close(); err != nil {
		return "", err
	}
	// A competing installer may have finished just before we took the lock.
	if path := cached(d.root, d.platform); path != "" {
		return path, nil
	}
	ctx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()
	return d.install(ctx)
}

func (d *downloader) wait(ctx context.Context, lock string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		_, err := os.Stat(lock)
		if path := cached(d.root, d.platform); path != "" {
			return path, nil
		}
		if err != nil {
			return "", fmt.Errorf("installer exited without READY: %w", err)
		}
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("waiting for READY: %w", ctx.Err())
		case <-tick.C:
		}
	}
}

func (d *downloader) get(ctx context.Context, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("GET %s: HTTP %d", url, resp.StatusCode)
	}
	return resp.Body, nil
}

func (d *downloader) stable(ctx context.Context) (string, string, error) {
	body, err := d.get(ctx, d.metadata)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = body.Close() }()
	var manifest struct {
		Channels struct {
			Stable struct {
				Version   string `json:"version"`
				Downloads struct {
					Chrome []struct {
						Platform string `json:"platform"`
						URL      string `json:"url"`
					} `json:"chrome"`
				} `json:"downloads"`
			} `json:"Stable"`
		} `json:"channels"`
	}
	if err := json.UnmarshalRead(io.LimitReader(body, 1<<20), &manifest); err != nil {
		return "", "", fmt.Errorf("decode metadata: %w", err)
	}
	s := manifest.Channels.Stable
	if !versionPattern.MatchString(s.Version) {
		return "", "", errors.New("invalid Stable version")
	}
	for _, item := range s.Downloads.Chrome {
		if item.Platform != d.platform {
			continue
		}
		// Only execute the expected artifact from the official CfT bucket.
		if item.URL != fmt.Sprintf("%s/%s/%s/chrome-%s.zip", d.base, s.Version, d.platform, d.platform) {
			return "", "", errors.New("unexpected Chrome download URL")
		}
		return s.Version, item.URL, nil
	}
	return "", "", fmt.Errorf("no Stable chrome download for %s", d.platform)
}

func (d *downloader) install(ctx context.Context) (string, error) {
	version, url, err := d.stable(ctx)
	if err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(d.root, ".tmp-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	archive := filepath.Join(tmp, "chrome.zip")
	body, err := d.get(ctx, url)
	if err != nil {
		return "", err
	}
	err = saveArchive(archive, body)
	_ = body.Close()
	if err != nil {
		return "", fmt.Errorf("download: %w", err)
	}
	stage := filepath.Join(tmp, "install")
	if err := extract(ctx, archive, stage); err != nil {
		return "", fmt.Errorf("extract: %w", err)
	}
	bin := filepath.Join(stage, binary(d.platform))
	if runtime.GOOS != "windows" {
		if err := os.Chmod(bin, 0o755); err != nil {
			return "", err
		}
	}
	if _, err := probe(ctx, bin); err != nil {
		return "", fmt.Errorf("verify --version: %w", err)
	}
	return d.publish(tmp, stage, version)
}

func (d *downloader) publish(tmp, stage, version string) (string, error) {
	if err := os.WriteFile(filepath.Join(stage, "READY"), nil, 0o600); err != nil {
		return "", err
	}
	final := filepath.Join(d.root, "chrome-"+version)
	// The lock holder already checked for a usable install. A stale READY
	// without its executable is incomplete too. Retire it only after verification.
	if err := os.Rename(final, filepath.Join(tmp, "partial")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("retire incomplete runtime: %w", err)
	}
	if err := os.Rename(stage, final); err != nil {
		return "", fmt.Errorf("publish runtime: %w", err)
	}
	return filepath.Join(final, binary(d.platform)), nil
}

func saveArchive(name string, body io.Reader) error {
	f, err := os.Create(name)
	if err != nil {
		return err
	}
	const maxSize = 512 << 20
	n, err := io.Copy(f, io.LimitReader(body, maxSize+1))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if n > maxSize {
		return errors.New("download exceeds 512 MiB")
	}
	return err
}

func extract(ctx context.Context, archive, stage string) error {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer func() { _ = z.Close() }()
	if err := os.Mkdir(stage, 0o700); err != nil {
		return err
	}
	root, err := os.OpenRoot(stage)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	remaining := uint64(2 << 30)
	for _, f := range z.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !filepath.IsLocal(f.Name) || f.UncompressedSize64 > remaining {
			return errors.New("invalid Chrome archive path or size")
		}
		remaining -= f.UncompressedSize64
		if err := extractEntry(root, f); err != nil {
			return err
		}
	}
	return nil
}

func extractEntry(root *os.Root, f *zip.File) error {
	name := filepath.FromSlash(f.Name)
	if f.Mode().IsDir() {
		return root.MkdirAll(name, 0o755)
	}
	if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	in, err := f.Open()
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	// macOS app bundles use relative framework links. Keep them inside the
	// private staging directory and preserve executable bits on helper tools.
	if f.Mode()&os.ModeSymlink != 0 {
		target, err := io.ReadAll(io.LimitReader(in, 4097))
		if err != nil || len(target) > 4096 || filepath.IsAbs(string(target)) ||
			!filepath.IsLocal(filepath.Join(filepath.Dir(name), string(target))) {
			return errors.New("invalid Chrome bundle link")
		}
		return root.Symlink(string(target), name)
	}
	out, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644|f.Mode()&0o111)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return err
}

var versionDigits = regexp.MustCompile(`[0-9]+([.][0-9]+)*`)

func probe(ctx context.Context, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	if version := versionDigits.FindString(string(out)); version != "" {
		return version, nil
	}
	return "", errors.New("browser returned no version digits")
}
