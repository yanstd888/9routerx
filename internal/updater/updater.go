// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
// Package updater handles app versioning, release update checks, safe self-updating, and background auto-update.
package updater

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"encoding/hex"
	json "encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"9routerx/proxy/internal/daemon"
	"9routerx/proxy/internal/log"
	"9routerx/proxy/internal/shutdown"
	"net/url"
)

// CurrentVersion is the active 9routerx application version.
// Can be overridden at build time via -ldflags "-X 9routerx/proxy/internal/updater.CurrentVersion=1.8.8"
// Default fallback is read from version.json at init if not overridden.
var CurrentVersion = "1.8.3"

// DefaultUpdateURL is the primary remote version manifest URL.
var DefaultUpdateURL = "https://raw.githubusercontent.com/yanstd888/9routerx/main/version.json"

// DefaultGitHubRepo is the repository for GitHub Releases API fallback.
var DefaultGitHubRepo = "yanstd888/9routerx"

// pinnedManifestHost is the only host the manifest channel may ever be pointed
// at, no matter what the environment says (anti-SSRF; see manifestURL). The
// releases fallback is pinned the same way by the hard-coded api.github.com
// template in githubReleasesAPI.
const pinnedManifestHost = "raw.githubusercontent.com"

// DefaultCheckInterval is the periodic background update check interval (6 hours).
const DefaultCheckInterval = 6 * time.Hour

var (
	cachedInfo        *UpdateInfo
	cacheMu           sync.RWMutex
	lastCheckTime     time.Time
	autoUpdateEnabled bool
	autoUpdateMu      sync.RWMutex
	updateInProgress  bool
	updateProgressMu  sync.Mutex
)

// UpdateInfo holds detailed version and asset information.
//
// The field set is the merged version.json contract: the keys the original
// manifest carried (latestVersion/downloadUrl/sha256/releaseNotes) plus the
// keys the release pipeline (Bagian B) publishes (version/minVersion/
// releaseUrl/publishedAt). The full contract — which side fills what, and the
// wire example — lives in docs/updater-contract.md.
type UpdateInfo struct {
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	HasUpdate      bool   `json:"hasUpdate"`
	DownloadURL    string `json:"downloadUrl"`
	ReleaseNotes   string `json:"releaseNotes"`
	GoVersion      string `json:"goVersion"`
	OS             string `json:"os"`
	Arch           string `json:"arch"`
	CheckedAt      string `json:"checkedAt"`
	SHA256         string `json:"sha256,omitempty"`
	Source         string `json:"source,omitempty"` // "manifest" or "github_releases"
	// Release-channel fields from the merged contract. MinVersion is the oldest
	// release the publisher still supports; ReleaseURL is the human release
	// page (the banner links it only when its host is github.com/yanstd888).
	MinVersion  string `json:"minVersion,omitempty"`
	ReleaseURL  string `json:"releaseUrl,omitempty"`
	PublishedAt string `json:"publishedAt,omitempty"`
}

// UpdaterStatus represents the live background auto-update engine status.
type UpdaterStatus struct {
	CurrentVersion    string      `json:"currentVersion"`
	LatestVersion     string      `json:"latestVersion"`
	HasUpdate         bool        `json:"hasUpdate"`
	AutoUpdateEnabled bool        `json:"autoUpdateEnabled"`
	UpdateInProgress  bool        `json:"updateInProgress"`
	LastCheckTime     string      `json:"lastCheckTime,omitempty"`
	CheckInterval     string      `json:"checkInterval"`
	CachedInfo        *UpdateInfo `json:"cachedInfo,omitempty"`
}

// SetAutoUpdate sets the auto-update flag in memory.
func SetAutoUpdate(enabled bool) {
	autoUpdateMu.Lock()
	defer autoUpdateMu.Unlock()
	autoUpdateEnabled = enabled
}

// IsAutoUpdateEnabled returns whether auto-update is currently active.
func IsAutoUpdateEnabled() bool {
	autoUpdateMu.RLock()
	defer autoUpdateMu.RUnlock()
	return autoUpdateEnabled
}

// HasCheckResult reports whether any real check has completed in this process
// (as opposed to GetCachedInfo, which synthesizes a no-update answer for a
// never-checked process). /api/update/check uses it to decide "cache hit"
// versus "cache empty, trigger a fetch".
func HasCheckResult() bool {
	cacheMu.RLock()
	defer cacheMu.RUnlock()
	return cachedInfo != nil
}

// GetCachedInfo returns the latest cached UpdateInfo or a default.
func GetCachedInfo() *UpdateInfo {
	cacheMu.RLock()
	defer cacheMu.RUnlock()

	if cachedInfo != nil {
		return cachedInfo
	}

	return &UpdateInfo{
		CurrentVersion: CurrentVersion,
		LatestVersion:  CurrentVersion,
		HasUpdate:      false,
		GoVersion:      runtime.Version(),
		OS:             runtime.GOOS,
		Arch:           runtime.GOARCH,
		CheckedAt:      time.Now().UTC().Format(time.RFC3339),
	}
}

// GetStatus returns the complete updater subsystem status.
func GetStatus() *UpdaterStatus {
	cacheMu.RLock()
	info := cachedInfo
	lastCheck := ""
	if !lastCheckTime.IsZero() {
		lastCheck = lastCheckTime.UTC().Format(time.RFC3339)
	}
	cacheMu.RUnlock()

	updateProgressMu.Lock()
	inProg := updateInProgress
	updateProgressMu.Unlock()

	latestVer := CurrentVersion
	hasUp := false
	if info != nil {
		latestVer = info.LatestVersion
		hasUp = info.HasUpdate
	}

	return &UpdaterStatus{
		CurrentVersion:    CurrentVersion,
		LatestVersion:     latestVer,
		HasUpdate:         hasUp,
		AutoUpdateEnabled: IsAutoUpdateEnabled(),
		UpdateInProgress:  inProg,
		LastCheckTime:     lastCheck,
		CheckInterval:     DefaultCheckInterval.String(),
		CachedInfo:        info,
	}
}

// githubReleasesAPI is the GitHub Releases endpoint template. The host is a
// compiled-in constant on purpose (anti-SSRF): no environment variable or
// config field may point the release fallback at another host. It stays a
// package variable with a single verb so a test can point the fallback at a
// local server; production code never writes it.
var githubReleasesAPI = "https://api.github.com/repos/%s/releases/latest"

// manifestURL resolves the manifest channel. UPDATE_URL may only ever select a
// different manifest PATH on the pinned update host — a fork's branch, a
// staging manifest — never a different host, and never a downgrade to
// plaintext. Anything else is ignored with a warning: an env var is untrusted
// input, and letting it redirect the update channel would let a compromised
// shell (or a typo like UPDAT_URL) feed this process someone else's release
// feed. The compiled-in default is code, and rebrand_test.go pins its host.
func manifestURL() string {
	if env := strings.TrimSpace(os.Getenv("UPDATE_URL")); env != "" {
		if u, err := url.Parse(env); err == nil &&
			u.Scheme == "https" && strings.EqualFold(u.Host, pinnedManifestHost) {
			return env
		}
		log.Warn("updater", "ignoring UPDATE_URL override: only https on the pinned update host is accepted (anti-SSRF)",
			"pinnedHost", pinnedManifestHost)
	}
	return DefaultUpdateURL
}

// repoName resolves the GitHub Releases fallback repository. Like the manifest
// URL, the env override is validated before use: the repo only ever becomes a
// path segment on the pinned api.github.com template, so it cannot move the
// request to another host — the pattern check keeps path-splitting or query
// characters out of the segment.
func repoName() string {
	if env := strings.TrimSpace(os.Getenv("UPDATE_REPO")); env != "" {
		if isSafeRepo(env) {
			return env
		}
		log.Warn("updater", "ignoring UPDATE_REPO override: expected owner/name", "repo", "[redacted]")
	}
	return DefaultGitHubRepo
}

// isSafeRepo reports whether s is a plain GitHub owner/name pair. "." and ".."
// are not real GitHub names and are rejected explicitly so a relative-looking
// repo cannot slip through the charset check.
func isSafeRepo(s string) bool {
	owner, name, ok := strings.Cut(s, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return false
	}
	for _, part := range []string{owner, name} {
		if part == "." || part == ".." {
			return false
		}
		c := part[0]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
		for i := 1; i < len(part); i++ {
			c := part[i]
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
				return false
			}
		}
	}
	return true
}

// CheckUpdate queries remote version sources (manifest or GitHub Releases API) and compares semver.
//
// The manifest is tried first, but it is only allowed to answer when it can
// actually produce an installable update. Since #72 made the digest mandatory,
// a manifest that carries no sha256 is a dead end: PerformSelfUpdate refuses
// every install that reaches it, and the fallback that CAN fill the digest from
// the release's SHA256SUMS.txt would never run. version.json ships exactly
// three keys — downloadUrl, latestVersion, releaseNotes — so taking it on trust
// made the checksum path unreachable in production and broke `9routerx
// update` outright. A manifest without a digest therefore falls through to the
// GitHub Releases API, and its version metadata is used only if that fails too.
func CheckUpdate(ctx context.Context) (*UpdateInfo, error) {
	updateURL := manifestURL()
	repo := repoName()
	// An unconfigured channel is a fork that links both defaults empty, not a
	// reason to dial someone else's release API. Refusing here keeps a build
	// with no channel from silently reaching upstream's manifest or repo.
	//
	// It has to be both: a build that configures only one of the two sources
	// has a channel, and refusing it would turn a working manifest-only (or
	// repo-only) fork off entirely. Each source below is skipped when its own
	// setting is empty instead.
	if updateURL == "" && repo == "" {
		return nil, fmt.Errorf("update channel is not configured")
	}

	// 1. Try manifest URL first
	var info *UpdateInfo
	var manifestErr error
	if updateURL != "" {
		info, manifestErr = checkManifest(ctx, updateURL)
	} else {
		manifestErr = fmt.Errorf("no manifest channel configured")
	}
	if manifestErr == nil && info != nil {
		if info.SHA256 != "" || !info.HasUpdate {
			cacheUpdateInfo(info)
			return info, nil
		}
		// A manifest that advertises an update it cannot describe with a digest
		// is not an answer, only a lead. Keep it as the fallback so an outage
		// in the Releases API still shows the notes.
		log.Debug("updater", "manifest has no sha256, trying github releases", "url", updateURL)
		manifestErr = fmt.Errorf("manifest carries no sha256 for %s", info.LatestVersion)
	}

	// 2. Fallback to GitHub Releases API
	var ghInfo *UpdateInfo
	var ghErr error
	if repo != "" {
		ghURL := fmt.Sprintf(githubReleasesAPI, repo)
		log.Debug("updater", "checking github releases fallback", "repo", repo)
		ghInfo, ghErr = checkGitHubReleases(ctx, ghURL)
	} else {
		ghErr = fmt.Errorf("no repo channel configured")
	}
	if ghErr == nil && ghInfo != nil {
		cacheUpdateInfo(ghInfo)
		return ghInfo, nil
	}

	if manifestErr != nil {
		return nil, fmt.Errorf("check update failed: manifest error (%w), github releases error (%w)", manifestErr, ghErr)
	}
	return nil, ghErr
}

func cacheUpdateInfo(info *UpdateInfo) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	cachedInfo = info
	lastCheckTime = time.Now()
}

func checkManifest(ctx context.Context, url string) (*UpdateInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("manifest HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}

	var remote struct {
		Version       string            `json:"version"`
		LatestVersion string            `json:"latestVersion"`
		DownloadURL   string            `json:"downloadUrl"`
		DownloadURLs  map[string]string `json:"downloadUrls"`
		ReleaseNotes  string            `json:"releaseNotes"`
		Notes         string            `json:"notes"`
		SHA256        string            `json:"sha256"`
		// SHA256s maps "<goos>_<goarch>" (the same keys downloadUrls uses) to
		// the digest of the asset that platform installs. One flat sha256
		// cannot describe a multi-platform release, so the release pipeline
		// (release.yml) fills this map from SHA256SUMS.txt at publish time and
		// PerformSelfUpdate verifies the downloaded asset against the entry
		// selected here. A manifest advertising an update with neither a flat
		// digest nor a per-platform one stays a dead end (#72): the fallback
		// to the Releases API that used to fill the gap is exactly what a
		// transient GitHub 5xx took out in the field.
		SHA256s     map[string]string `json:"sha256s"`
		MinVersion  string            `json:"minVersion"`
		ReleaseURL  string            `json:"releaseUrl"`
		PublishedAt string            `json:"publishedAt"`
	}
	if err := json.Unmarshal(body, &remote); err != nil {
		return nil, err
	}
	recordRawResponse(body)

	// Release notes accept both spellings of the merged contract: the legacy
	// releaseNotes key and the newer notes key (docs/updater-contract.md).
	notes := remote.ReleaseNotes
	if notes == "" {
		notes = remote.Notes
	}

	versionStr := remote.LatestVersion
	if versionStr == "" {
		versionStr = remote.Version
	}
	if versionStr == "" {
		return nil, fmt.Errorf("manifest missing version field")
	}

	latestVersion := strings.TrimPrefix(versionStr, "v")
	current := strings.TrimPrefix(CurrentVersion, "v")
	hasUpdate := CompareVersions(latestVersion, current) > 0

	platformKey := fmt.Sprintf("%s_%s", runtime.GOOS, runtime.GOARCH)
	downloadURL := ""
	if remote.DownloadURLs != nil {
		downloadURL = remote.DownloadURLs[platformKey]
		if downloadURL == "" {
			downloadURL = remote.DownloadURLs["default"]
		}
	}
	if downloadURL == "" {
		downloadURL = remote.DownloadURL
	}

	// Digest precedence mirrors downloadUrls: the entry for THIS platform is
	// authoritative, the legacy flat sha256 (the old contract's "digest of the
	// platform asset") answers second, and the map's "default" fills only when
	// neither names one. A flat digest cannot be trusted for a platform it was
	// not computed for — which is exactly why the map exists.
	sha256 := remote.SHA256
	if digest := remote.SHA256s[platformKey]; digest != "" {
		sha256 = digest
	} else if sha256 == "" {
		sha256 = remote.SHA256s["default"]
	}

	return &UpdateInfo{
		CurrentVersion: CurrentVersion,
		LatestVersion:  latestVersion,
		HasUpdate:      hasUpdate,
		DownloadURL:    downloadURL,
		ReleaseNotes:   notes,
		GoVersion:      runtime.Version(),
		OS:             runtime.GOOS,
		Arch:           runtime.GOARCH,
		CheckedAt:      time.Now().UTC().Format(time.RFC3339),
		SHA256:         sha256,
		MinVersion:     remote.MinVersion,
		ReleaseURL:     remote.ReleaseURL,
		PublishedAt:    remote.PublishedAt,
		Source:         "manifest",
	}, nil
}

func checkGitHubReleases(ctx context.Context, apiURL string) (*UpdateInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github.v3+json")
	req.Header.Set("User-Agent", "9routerx/"+CurrentVersion)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github releases HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	recordRawResponse(body)

	var release struct {
		TagName string         `json:"tag_name"`
		Name    string         `json:"name"`
		Body    string         `json:"body"`
		Assets  []releaseAsset `json:"assets"`
	}

	if err := json.Unmarshal(body, &release); err != nil {
		return nil, err
	}

	latestVersion := strings.TrimPrefix(release.TagName, "v")
	current := strings.TrimPrefix(CurrentVersion, "v")
	hasUpdate := CompareVersions(latestVersion, current) > 0

	downloadURL := matchReleaseAsset(release.Assets, runtime.GOOS, runtime.GOARCH)

	// A missing digest only disables the install: PerformSelfUpdate refuses to
	// rename over the running binary without one, and the user can still see
	// the release notes and update manually.
	sha256 := ""
	if digest, err := lookupAssetSHA256(ctx, release.Assets, downloadURL); err != nil {
		logChecksumLookupFailure(latestVersion, err)
	} else {
		sha256 = digest
	}

	return &UpdateInfo{
		CurrentVersion: CurrentVersion,
		LatestVersion:  latestVersion,
		HasUpdate:      hasUpdate,
		DownloadURL:    downloadURL,
		ReleaseNotes:   release.Body,
		GoVersion:      runtime.Version(),
		OS:             runtime.GOOS,
		Arch:           runtime.GOARCH,
		SHA256:         sha256,
		CheckedAt:      time.Now().UTC().Format(time.RFC3339),
		Source:         "github_releases",
	}, nil
}

func archAliases(archKey string) []string {
	archKey = strings.ToLower(archKey)
	switch archKey {
	case "amd64", "x86_64", "x64":
		return []string{"amd64", "x86_64", "x64"}
	case "arm64", "aarch64":
		return []string{"arm64", "aarch64"}
	case "386", "x86", "i386":
		return []string{"386", "x86", "i386"}
	default:
		return []string{archKey}
	}
}

// matchReleaseAsset finds the best matching asset URL for target OS and
// Architecture.
//
// Tray companion assets ("9routerx-tray-<os>-<arch>.exe") are never a match:
// they carry the same OS and arch substrings as the main binary, and GitHub
// lists release assets alphabetically, so the tray sorts before
// 9routerx-windows-amd64.exe — the first-cut matcher "updated" a Windows
// install onto the tray binary, digest-verified against the tray's own
// SHA256SUMS entry so nothing complained. The tray never self-updates through
// this path, so it can never be the right answer here.
func matchReleaseAsset(assets []releaseAsset, targetOS, targetArch string) string {
	osKey := strings.ToLower(targetOS)
	archNames := archAliases(targetArch)

	for _, asset := range assets {
		name := strings.ToLower(asset.Name)
		// Check OS match
		if !strings.Contains(name, osKey) {
			continue
		}
		if isTrayAsset(name) {
			continue
		}
		// Check Arch match
		for _, arch := range archNames {
			if strings.Contains(name, arch) {
				return asset.BrowserDownloadURL
			}
		}
	}

	// D9-FA-4: fallback to first non-checksum asset, but prefer assets that
	// match the current platform. The old code took the first non-checksum
	// asset, which could be a different platform's binary (150 MB download,
	// wasted install cycle).
	fallback := ""
	for _, asset := range assets {
		name := strings.ToLower(asset.Name)
		if isTrayAsset(name) {
			continue
		}
		if strings.HasSuffix(name, ".sha256") || strings.HasSuffix(name, ".md5") || strings.HasSuffix(name, ".txt") {
			continue
		}
		// Prefer an asset that matches the current GOOS/GOARCH.
		if runtime.GOOS != "" && runtime.GOARCH != "" {
			if strings.Contains(name, runtime.GOOS) && strings.Contains(name, runtime.GOARCH) {
				return asset.BrowserDownloadURL
			}
		}
		if fallback == "" {
			fallback = asset.BrowserDownloadURL
		}
	}
	return fallback
}

// isTrayAsset reports whether name belongs to the tray companion binary: the
// dash form is the release asset spelling, the underscore and trailing forms
// cover any future spelling that still carries the word.
func isTrayAsset(name string) bool {
	return strings.Contains(name, "-tray-") || strings.Contains(name, "_tray_") ||
		strings.Contains(name, "tray-") || strings.Contains(name, "tray.")
}

// selfExecutable resolves the binary this process runs, so the tests can point
// the swap at a temp file instead of the live test binary.
var selfExecutable = os.Executable

// PerformSelfUpdate downloads, decompresses (tar.gz/zip if needed), verifies, and safely replaces the active binary.
// The downloaded asset (after archive extraction) is verified against expectedSHA256 before the binary is written
// to disk, and a mismatch aborts the update and keeps the running binary intact.
func PerformSelfUpdate(downloadURL, expectedSHA256 string) error {
	if downloadURL == "" {
		return fmt.Errorf("missing download URL for platform %s_%s", runtime.GOOS, runtime.GOARCH)
	}
	// Renaming over the running executable with no digest is exactly the
	// unverified install this refuses, so it is checked before any request.
	if expectedSHA256 == "" {
		return fmt.Errorf("refusing to install %s: release carries no checksum", downloadURL)
	}

	updateProgressMu.Lock()
	if updateInProgress {
		updateProgressMu.Unlock()
		return fmt.Errorf("update already in progress")
	}
	updateInProgress = true
	updateProgressMu.Unlock()

	defer func() {
		updateProgressMu.Lock()
		updateInProgress = false
		updateProgressMu.Unlock()
	}()

	execPath, err := selfExecutable()
	if err != nil {
		return fmt.Errorf("locate executable path: %w", err)
	}
	execPath, err = filepath.EvalSymlinks(execPath)
	if err != nil {
		return fmt.Errorf("resolve symlink path: %w", err)
	}

	log.Info("updater", "downloading update asset", "url", downloadURL, "target", execPath)

	// D9-FA-2: the manifest host is pinned (raw.githubusercontent.com over
	// HTTPS), but the download URL inside the manifest body is used verbatim. A
	// poisoned manifest could make the updater GET any URL (internal metadata,
	// internal admin panels) and then attempt to write the response over the
	// running binary. Every hop is judged, and the guarded transport re-checks
	// the resolved address at dial time so a redirect cannot walk around the
	// pre-flight check.
	if err := assertUpdateHopAllowed(downloadURL, updateAllowLocal()); err != nil {
		return fmt.Errorf("download URL: %w", err)
	}
	client := guardedUpdateClient(90 * time.Second)
	resp, err := client.Get(downloadURL)
	if err != nil {
		return fmt.Errorf("download binary asset: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download asset returned status %d", resp.StatusCode)
	}

	rawBytes, err := io.ReadAll(io.LimitReader(resp.Body, 150<<20)) // 150MB limit
	if err != nil {
		return fmt.Errorf("read downloaded asset: %w", err)
	}

	// Extract executable bytes from archive or raw binary
	binaryBytes, err := extractExecutableBytes(rawBytes, downloadURL)
	if err != nil {
		return fmt.Errorf("extract executable: %w", err)
	}

	actualSHA := ComputeSHA256(binaryBytes)
	if !strings.EqualFold(actualSHA, expectedSHA256) {
		return fmt.Errorf("SHA256 mismatch: expected %s, got %s", expectedSHA256, actualSHA)
	}
	log.Info("updater", "SHA256 checksum verified", "sha256", actualSHA)

	// Create temporary binary file in the target directory
	dir := filepath.Dir(execPath)
	tmpFile, err := os.CreateTemp(dir, ".9routerx-update-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	if _, err := tmpFile.Write(binaryBytes); err != nil {
		tmpFile.Close()
		return fmt.Errorf("write binary to temp file: %w", err)
	}
	tmpFile.Close()

	// Ensure executable permissions (0755)
	if err := os.Chmod(tmpPath, 0755); err != nil {
		return fmt.Errorf("chmod executable: %w", err)
	}

	// Replace the running binary. The old image moves aside first so the rename
	// below can restore it if it fails, and the fresh image is then renamed to
	// the real path: renaming over a path this process is still executing from
	// fails on windows, which is the platform that needs it.
	oldPath := execPath + ".old"
	newPath := execPath + ".new"
	_ = os.Remove(oldPath)
	_ = os.Remove(newPath)

	if err := os.Rename(execPath, oldPath); err != nil {
		return fmt.Errorf("backup active binary: %w", err)
	}

	if err := os.Rename(tmpPath, newPath); err != nil {
		_ = os.Rename(oldPath, execPath)
		return fmt.Errorf("stage updated binary: %w", err)
	}

	if err := os.Rename(newPath, execPath); err != nil {
		_ = os.Rename(oldPath, execPath)
		_ = os.Remove(newPath)
		return fmt.Errorf("swap binary asset: %w", err)
	}

	// D9-FA-3: keep the .old backup on disk. The new binary has NOT been
	// started yet — if it fails to launch (bad libc, missing .pgo asset,
	// corrupt write on power loss), the .old file is the only local fallback.
	// It will be cleaned up on the next successful update cycle.
	log.Info("updater", "self-update applied (old binary preserved as fallback)", "binary", execPath, "fallback", oldPath)
	return nil
}

const (
	// A 9RouterX binary is under 100 MB, so these caps leave ample room for a
	// compressed binary plus its docs while bounding what a hostile or
	// accidental archive can make the updater inflate before the digest is
	// checked: expansion beyond them is an error, never a truncated read.
	maxArchiveEntries    = 64
	maxArchiveEntryBytes = 256 << 20
	maxArchiveTotalBytes = 512 << 20
)

// archiveBudget accounts every member an archive declares, including
// directories and non-regular entries, because a reader still has to consume
// their data even when nothing is kept.
type archiveBudget struct {
	entries int
	total   int64
}

func (b *archiveBudget) account(name string, declared int64) error {
	b.entries++
	if b.entries > maxArchiveEntries {
		return fmt.Errorf("archive has more than %d entries", maxArchiveEntries)
	}
	if declared < 0 || declared > maxArchiveEntryBytes {
		return fmt.Errorf("archive entry %q declares %d bytes, over the %d-byte limit", name, declared, maxArchiveEntryBytes)
	}
	b.total += declared
	if b.total > maxArchiveTotalBytes {
		return fmt.Errorf("archive expands beyond %d bytes", maxArchiveTotalBytes)
	}
	return nil
}

// readArchiveEntry reads one member bounded by the size its header declared.
// One byte past the declaration is enough to detect a header that lies.
func readArchiveEntry(r io.Reader, name string, declared int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, declared+1))
	if err != nil {
		return nil, fmt.Errorf("read archive entry %q: %w", name, err)
	}
	if int64(len(data)) > declared {
		return nil, fmt.Errorf("archive entry %q expands past its declared %d bytes", name, declared)
	}
	return data, nil
}

// extractExecutableBytes handles .tar.gz, .zip, and raw binaries.
// Uses a scoring heuristic to prefer the actual executable binary over
// README, LICENSE, checksum, or other non-executable files in the archive.
// A recognised archive that cannot be parsed, or that yields no executable for
// this platform, is an error: falling back to the raw bytes would install an
// archive over the binary.
func extractExecutableBytes(data []byte, filenameOrURL string) ([]byte, error) {
	lower := strings.ToLower(filenameOrURL)

	// 1. Handle .tar.gz or .tgz (or gzip magic bytes)
	if strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz") || isGzip(data) {
		gzReader, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("open gzip archive: %w", err)
		}
		defer gzReader.Close()
		tarReader := tar.NewReader(gzReader)
		budget := &archiveBudget{}
		var best []byte
		bestScore := 0
		for {
			header, err := tarReader.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("read tar entry: %w", err)
			}
			if err := budget.account(header.Name, header.Size); err != nil {
				return nil, err
			}
			if header.Typeflag != tar.TypeReg {
				continue
			}
			extracted, err := readArchiveEntry(tarReader, header.Name, header.Size)
			if err != nil {
				return nil, err
			}
			if score := scoreArchiveEntry(header.Name, extracted); score > bestScore {
				bestScore = score
				best = extracted
			}
		}
		return pickExecutable(best, bestScore)
	}

	// 2. Handle .zip (or ZIP magic bytes)
	if strings.HasSuffix(lower, ".zip") || isZip(data) {
		zipReader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, fmt.Errorf("open zip archive: %w", err)
		}
		budget := &archiveBudget{}
		var best []byte
		bestScore := 0
		for _, file := range zipReader.File {
			if file.UncompressedSize64 > uint64(maxArchiveEntryBytes) {
				return nil, fmt.Errorf("archive entry %q declares %d bytes, over the %d-byte limit", file.Name, file.UncompressedSize64, maxArchiveEntryBytes)
			}
			if err := budget.account(file.Name, int64(file.UncompressedSize64)); err != nil {
				return nil, err
			}
			if file.FileInfo().IsDir() {
				continue
			}
			if file.Mode()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("archive entry %q is a symlink", file.Name)
			}
			rc, err := file.Open()
			if err != nil {
				return nil, fmt.Errorf("open zip entry %q: %w", file.Name, err)
			}
			extracted, err := readArchiveEntry(rc, file.Name, int64(file.UncompressedSize64))
			rc.Close()
			if err != nil {
				return nil, err
			}
			if score := scoreArchiveEntry(file.Name, extracted); score > bestScore {
				bestScore = score
				best = extracted
			}
		}
		return pickExecutable(best, bestScore)
	}

	// 3. Raw executable binary
	if err := executableMatchesTarget(data); err != nil {
		return nil, err
	}
	return data, nil
}

// pickExecutable returns the best-scoring archive member once it is confirmed
// to be an executable for the running platform.
func pickExecutable(best []byte, bestScore int) ([]byte, error) {
	if bestScore < 3 || len(best) <= 1024 {
		return nil, fmt.Errorf("archive contains no executable for %s_%s", runtime.GOOS, runtime.GOARCH)
	}
	if err := executableMatchesTarget(best); err != nil {
		return nil, err
	}
	return best, nil
}

// executableMatchesTarget parses the candidate header instead of trusting its
// file name: only the parsed format and machine tell whether these bytes would
// run on this platform. A format this build does not know how to check falls
// back to the magic-byte gate.
func executableMatchesTarget(data []byte) error {
	switch runtime.GOOS {
	case "linux":
		return elfMatchesTarget(data)
	case "darwin":
		return machoMatchesTarget(data)
	case "windows":
		return peMatchesTarget(data)
	}
	if !isELF(data) && !isMachO(data) && !isPE(data) {
		return fmt.Errorf("downloaded asset is not a recognised executable")
	}
	return nil
}

func elfMatchesTarget(data []byte) error {
	f, err := elf.NewFile(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("downloaded asset is not a valid ELF executable: %w", err)
	}
	defer f.Close()
	wantClass, wantMachine, ok := elfTarget(runtime.GOARCH)
	if ok && (f.Class != wantClass || f.Machine != wantMachine) {
		return fmt.Errorf("downloaded ELF is %v/%v, this build runs %s/%s", f.Class, f.Machine, runtime.GOOS, runtime.GOARCH)
	}
	return nil
}

func elfTarget(goarch string) (elf.Class, elf.Machine, bool) {
	switch goarch {
	case "amd64":
		return elf.ELFCLASS64, elf.EM_X86_64, true
	case "arm64":
		return elf.ELFCLASS64, elf.EM_AARCH64, true
	case "386":
		return elf.ELFCLASS32, elf.EM_386, true
	case "arm":
		return elf.ELFCLASS32, elf.EM_ARM, true
	case "riscv64":
		return elf.ELFCLASS64, elf.EM_RISCV, true
	case "loong64":
		return elf.ELFCLASS64, elf.EM_LOONGARCH, true
	case "ppc64", "ppc64le":
		return elf.ELFCLASS64, elf.EM_PPC64, true
	case "s390x":
		return elf.ELFCLASS64, elf.EM_S390, true
	case "mips", "mipsle":
		return elf.ELFCLASS32, elf.EM_MIPS, true
	case "mips64", "mips64le":
		return elf.ELFCLASS64, elf.EM_MIPS, true
	}
	return 0, 0, false
}

func machoMatchesTarget(data []byte) error {
	f, err := macho.NewFile(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("downloaded asset is not a valid Mach-O executable: %w", err)
	}
	defer f.Close()
	want, ok := machoCPU(runtime.GOARCH)
	if ok && f.Cpu != want {
		return fmt.Errorf("downloaded Mach-O is CPU %v, this build runs %s/%s", f.Cpu, runtime.GOOS, runtime.GOARCH)
	}
	return nil
}

func machoCPU(goarch string) (macho.Cpu, bool) {
	switch goarch {
	case "amd64":
		return macho.CpuAmd64, true
	case "arm64":
		return macho.CpuArm64, true
	case "386":
		return macho.Cpu386, true
	case "arm":
		return macho.CpuArm, true
	}
	return 0, false
}

func peMatchesTarget(data []byte) error {
	f, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("downloaded asset is not a valid PE executable: %w", err)
	}
	defer f.Close()
	want, ok := peMachine(runtime.GOARCH)
	if ok && f.Machine != want {
		return fmt.Errorf("downloaded PE is machine %#x, this build runs %s/%s", f.Machine, runtime.GOOS, runtime.GOARCH)
	}
	return nil
}

func peMachine(goarch string) (uint16, bool) {
	switch goarch {
	case "amd64":
		return pe.IMAGE_FILE_MACHINE_AMD64, true
	case "arm64":
		return pe.IMAGE_FILE_MACHINE_ARM64, true
	case "386":
		return pe.IMAGE_FILE_MACHINE_I386, true
	case "arm":
		return pe.IMAGE_FILE_MACHINE_ARMNT, true
	}
	return 0, false
}

// scoreArchiveEntry returns a confidence score for an archive entry being the
// right binary. Higher = more likely to be the target executable.
func scoreArchiveEntry(name string, content []byte) int {
	score := 0
	low := strings.ToLower(name)

	// Prefer entries containing the project name over generic files. The new
	// 9routerx name and the legacy 9routerx asset names both score, so a
	// release published under either convention still self-updates.
	if strings.Contains(low, "9routerx") || strings.Contains(low, "9router_go") ||
		strings.Contains(low, "9routerx") {
		score += 10
	}

	// Match target OS
	if strings.Contains(low, runtime.GOOS) {
		score += 3
	}

	// Match target architecture
	for _, a := range archAliases(runtime.GOARCH) {
		if strings.Contains(low, strings.ToLower(a)) {
			score += 3
			break
		}
	}

	// Penalize non-executable extensions
	if strings.HasSuffix(low, ".md") || strings.HasSuffix(low, ".txt") ||
		strings.HasSuffix(low, ".sha256") || strings.HasSuffix(low, ".md5") ||
		strings.HasSuffix(low, ".yaml") || strings.HasSuffix(low, ".yml") ||
		strings.HasSuffix(low, ".json") || strings.HasSuffix(low, ".toml") {
		score -= 5
	}

	// Penalize well-known doc/asset names
	base := strings.TrimSuffix(low, ".exe")
	if base == "readme" || base == "license" || base == "changelog" ||
		base == "contributing" || base == "version" || base == "manifest" {
		score -= 10
	}

	// Bonus for executable magic bytes
	if isELF(content) || isMachO(content) || isPE(content) {
		score += 8
	}

	return score
}

func isELF(data []byte) bool {
	return len(data) > 4 && data[0] == 0x7f && data[1] == 'E' && data[2] == 'L' && data[3] == 'F'
}

func isMachO(data []byte) bool {
	if len(data) < 8 {
		return false
	}
	// Mach-O 32-bit (MH_MAGIC / MH_CIGAM)
	if data[0] == 0xfe && data[1] == 0xed && data[2] == 0xfa && data[3] == 0xce {
		return true
	}
	if data[0] == 0xce && data[1] == 0xfa && data[2] == 0xed && data[3] == 0xfe {
		return true
	}
	// Mach-O 64-bit (MH_MAGIC_64 / MH_CIGAM_64)
	if data[0] == 0xfe && data[1] == 0xed && data[2] == 0xfa && data[3] == 0xcf {
		return true
	}
	if data[0] == 0xcf && data[1] == 0xfa && data[2] == 0xed && data[3] == 0xfe {
		return true
	}
	return false
}

func isPE(data []byte) bool {
	return len(data) > 2 && data[0] == 'M' && data[1] == 'Z'
}

func isGzip(data []byte) bool {
	return len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b
}

func isZip(data []byte) bool {
	return len(data) >= 4 && data[0] == 'P' && data[1] == 'K' && data[2] == 0x03 && data[3] == 0x04
}

// ComputeSHA256 returns hex-encoded sha256 checksum of data.
func ComputeSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// StartBackgroundCheck initiates recurring background update check and executes auto-update when enabled.
func StartBackgroundCheck(ctx context.Context, initialAutoUpdate bool) {
	SetAutoUpdate(initialAutoUpdate)

	// Check custom interval from env
	interval := DefaultCheckInterval
	if envHours := os.Getenv("AUTO_UPDATE_INTERVAL_HOURS"); envHours != "" {
		if h, err := strconv.Atoi(envHours); err == nil && h > 0 {
			interval = time.Duration(h) * time.Hour
		}
	}

	go func() {
		// Initial startup check after 5 seconds
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}

		runCheckCycle(ctx)

		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				runCheckCycle(ctx)
			}
		}
	}()
}

func runCheckCycle(ctx context.Context) {
	// The cycle rides the one instrumented check path (check.go): same 5s
	// fetch bound, same structured log lines, same debug record as the banner
	// check — then adds the auto-APPLY decision on top, which is the only
	// difference between this cycle and a dashboard-open check.
	info, err := instrumentedCheck(ctx, "auto_update_cycle")
	if err != nil {
		log.Debug("updater", "periodic update check failed", "error", err)
		return
	}

	if !info.HasUpdate {
		log.Debug("updater", "9routerx is up to date", "version", info.CurrentVersion)
		return
	}

	log.Info("updater", "NEW 9ROUTERX VERSION AVAILABLE!",
		"current", info.CurrentVersion,
		"latest", info.LatestVersion,
		"downloadUrl", info.DownloadURL,
	)

	// An unattended install must not move a user on a final release onto a
	// prerelease of the next one. The CLI and the dashboard trigger keep
	// working, so an RC is still one command away.
	if !autoApplyAllowed(info.CurrentVersion, info.LatestVersion) {
		log.Info("updater", "auto-update skipped: prerelease does not replace a final release — install it manually",
			"current", info.CurrentVersion, "latest", info.LatestVersion)
		return
	}

	if IsAutoUpdateEnabled() || os.Getenv("AUTO_UPDATE") == "true" {
		log.Info("updater", "auto-update is enabled — applying update...", "version", info.LatestVersion)
		if err := PerformSelfUpdate(info.DownloadURL, info.SHA256); err != nil {
			log.Error("updater", "auto-update download/apply failed", "error", err)
		} else {
			log.Info("updater", "auto-update applied successfully! Restarting process...")
			restartSelf()
		}
	}
}

// RestartSelf replaces this process with a fresh one running the updated
// binary.
//
// The replacement is spawned from the after-stop hook rather than here: this
// process still holds the listening socket, and a child that starts a moment
// earlier races it for the port. main runs the hook once fxApp.Stop has closed
// the listener, so the new process always finds the port free.
func RestartSelf() {
	execPath, err := os.Executable()
	if err != nil {
		log.Error("updater", "locate binary for restart failed", "error", err)
		return
	}

	execPath, err = filepath.EvalSymlinks(execPath)
	if err != nil {
		log.Error("updater", "resolve symlink for restart failed", "error", err)
		return
	}

	spawn := func() {
		cmd := exec.Command(execPath, restartArgs()...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		cmd.Stdin = os.Stdin
		cmd.Env = os.Environ()

		if err := cmd.Start(); err != nil {
			log.Error("updater", "spawn updated process failed", "error", err)
			os.Exit(1)
		}

		log.Info("updater", "replacement process started, old instance exiting", "pid", cmd.Process.Pid)
		// Release the handle so the child is never killed with this process
		// (Windows job control) and does not stay a zombie on POSIX.
		_ = cmd.Process.Release()
		os.Exit(0)
	}

	shutdown.RestartAfterStop(spawn)
}

// restartSelf is the indirection the cycle restarts through; a test swaps it so
// an applied update cannot take the test process down with it.
var restartSelf = RestartSelf

// restartArgs drops the background flag: the replacement process is the
// daemon already, and re-honouring the flag would make it spawn another one.
func restartArgs() []string {
	out := make([]string, 0, len(os.Args))
	for _, a := range os.Args[1:] {
		if a == daemon.BackgroundFlag || a == daemon.BackgroundAlias ||
			strings.HasPrefix(a, daemon.BackgroundFlag+"=") ||
			strings.HasPrefix(a, daemon.BackgroundAlias+"=") {
			continue
		}
		out = append(out, a)
	}
	return out
}

// CompareVersions compares two semver strings (v1 > v2 -> 1, v1 < v2 -> -1, v1 == v2 -> 0).
func CompareVersions(v1, v2 string) int {
	return compareSemver(parseSemver(v1), parseSemver(v2))
}

// autoApplyAllowed decides whether the background cycle may install latest over
// current without a human in the loop. A prerelease never replaces a final
// release unattended: 1.9.7 must not silently become 1.9.8-rc1. Someone already
// running a prerelease is opted in, so prereleases keep rolling forward there,
// and a final release is always welcome.
func autoApplyAllowed(current, latest string) bool {
	return parseSemver(current).hasPrerelease() || !parseSemver(latest).hasPrerelease()
}
