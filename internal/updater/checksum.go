// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package updater

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"9routerx/proxy/internal/handlerutil"
	"9routerx/proxy/internal/log"
	"9routerx/proxy/internal/netguard"
)

// checksumsAssetName is the manifest release.yml publishes next to every
// binary asset; nothing else in the Go code used to read it.
const checksumsAssetName = "SHA256SUMS.txt"

// releaseAsset mirrors the subset of the GitHub release asset payload the
// updater needs. A named type keeps the JSON and the selection helpers on one
// shape instead of an anonymous struct repeated at every call site.
type releaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// findReleaseAssetURL returns the download URL of the named asset, or "" when
// the release does not carry it.
func findReleaseAssetURL(assets []releaseAsset, name string) string {
	for _, asset := range assets {
		if strings.EqualFold(asset.Name, name) {
			return asset.BrowserDownloadURL
		}
	}
	return ""
}

// assetFileName derives the checksum-file entry name from a download URL.
func assetFileName(downloadURL string) string {
	path := downloadURL
	if idx := strings.IndexAny(path, "?#"); idx != -1 {
		path = path[:idx]
	}
	path = strings.TrimSuffix(path, "/")
	if idx := strings.LastIndex(path, "/"); idx != -1 {
		path = path[idx+1:]
	}
	if unescaped, err := url.PathUnescape(path); err == nil {
		return unescaped
	}
	return path
}

// parseChecksumLine reads one `sha256sum` output line. The digest is followed
// by whitespace and a filename; a "*" marks binary mode, which is why the
// separator cannot simply be trimmed off.
func parseChecksumLine(line string) (digest, name string) {
	fields := strings.Fields(line)
	if len(fields) != 2 {
		return "", ""
	}
	name = strings.TrimPrefix(fields[1], "*")
	if !isSHA256Hex(fields[0]) {
		return "", ""
	}
	return fields[0], name
}

func isSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

// lookupAssetSHA256 fetches the release checksum manifest and returns the
// digest recorded for downloadURL.
func lookupAssetSHA256(ctx context.Context, assets []releaseAsset, downloadURL string) (string, error) {
	manifestURL := findReleaseAssetURL(assets, checksumsAssetName)
	if manifestURL == "" {
		return "", fmt.Errorf("release has no %s asset", checksumsAssetName)
	}
	if downloadURL == "" {
		return "", fmt.Errorf("no binary asset selected for this platform")
	}

	body, err := fetchChecksumManifest(ctx, manifestURL)
	if err != nil {
		return "", err
	}

	wanted := assetFileName(downloadURL)
	var fallback string
	for line := range strings.Lines(string(body)) {
		digest, name := parseChecksumLine(line)
		if name == "" {
			continue
		}
		if strings.EqualFold(name, wanted) {
			return digest, nil
		}
		// Some Windows publish paths fold `./9routerx.exe` into the name
		// (CMake treats the backslash as an escape, not a separator).
		if fallback == "" && strings.EqualFold(strings.TrimPrefix(name, "./"), wanted) {
			fallback = digest
		}
	}
	if fallback != "" {
		return fallback, nil
	}
	return "", fmt.Errorf("%s has no entry for %s", checksumsAssetName, wanted)
}

func fetchChecksumManifest(ctx context.Context, manifestURL string) ([]byte, error) {
	// The checksum asset URL comes from the release payload, not from code:
	// judge it like the binary download before fetching anything.
	if err := assertUpdateHopAllowed(manifestURL, updateAllowLocal()); err != nil {
		return nil, fmt.Errorf("%s URL: %w", checksumsAssetName, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build checksum request: %w", err)
	}
	resp, err := guardedUpdateClient(10 * time.Second).Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %w", checksumsAssetName, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s HTTP %d", checksumsAssetName, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", checksumsAssetName, err)
	}
	return body, nil
}

// updateAllowLocal reports whether the operator opted into private or loopback
// update endpoints (a local mirror): the same ALLOW_PRIVATE_NETWORKING switch
// the provider dispatch guard reads. Read here directly because internal/proxy
// imports this package's transitive importer (middleware -> guardrails ->
// translator), so importing it from the updater closes an import cycle in
// translator's tests.
func updateAllowLocal() bool {
	b, err := strconv.ParseBool(strings.TrimSpace(os.Getenv("ALLOW_PRIVATE_NETWORKING")))
	return err == nil && b
}

// assertUpdateHopAllowed judges one URL the updater is about to GET: cloud
// metadata endpoints are refused unconditionally, private/loopback targets only
// under the operator's opt-in, and anything else must be https. The resolved
// address is the guarded dialer's job.
//
// allowLocal covers the URL the operator configured. A redirect is judged with
// allowLocal=false: the opt-in names the mirror, not wherever it points next.
func assertUpdateHopAllowed(rawURL string, allowLocal bool) error {
	trimmed := strings.TrimSpace(rawURL)
	if handlerutil.IsCloudMetadataURLLiterals(trimmed) {
		return fmt.Errorf("update URL is not allowed: cloud metadata endpoint")
	}
	if !allowLocal {
		if err := handlerutil.AssertPublicURLLiterals(trimmed); err != nil {
			return err
		}
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid update URL %q", rawURL)
	}
	if u.Scheme == "https" {
		return nil
	}
	isLoopback := u.Hostname() == "127.0.0.1" || u.Hostname() == "::1" || strings.EqualFold(u.Hostname(), "localhost")
	if u.Scheme == "http" && allowLocal && isLoopback {
		return nil
	}
	return fmt.Errorf("update URL must use HTTPS, got %q", rawURL)
}

// guardedUpdateClient is the client every update download goes through: the
// transport refuses private/reserved dial targets after DNS resolution, and
// CheckRedirect re-judges each hop because a 30x target is the next URL fetched.
func guardedUpdateClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: guardedUpdateTransport(),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("stopped after 10 redirects")
			}
			return assertUpdateHopAllowed(req.URL.String(), false)
		},
	}
}

// guardedUpdateTransport is the direct (no proxy) transport of the update
// downloads, with a dial-time guard against private and reserved addresses.
// The predicate is netguard's, the same one internal/proxy's safe dialer uses;
// the dialer is built here rather than imported from internal/proxy because of
// the import cycle described on updateAllowLocal.
func guardedUpdateTransport() *http.Transport {
	dialer := &net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
		ControlContext: func(_ context.Context, _, address string, _ syscall.RawConn) error {
			if updateAllowLocal() {
				return nil
			}
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				host = address
			}
			if ip := netguard.ParseIP(host); ip != nil && netguard.IsPrivateOrReserved(ip) {
				return fmt.Errorf("updater: request to private/reserved IP %s blocked", ip)
			}
			return nil
		},
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = dialer.DialContext
	return transport
}

// logChecksumLookupFailure records why the checksum is missing. The check itself
// still succeeds: the user must see that an update exists and be able to read
// the notes even when the release ships no digest for their platform.
func logChecksumLookupFailure(release string, err error) {
	log.Warn("updater", "release checksum unavailable — update cannot be installed automatically",
		"latest", release, "error", err)
}
