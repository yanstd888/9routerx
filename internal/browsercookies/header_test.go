// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package browsercookies

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBuildHeaderUsesTheCanonicalOrder pins the order of the header.
//
// The order is fixed by the reference bridge
// (azrinaldi/gemini-stealth-bridge internal/cookies/jar.go, EssentialNames).
// It does not change what the site accepts, and it does change what two
// reads look like side by side, which is what an operator compares when
// asking whether the session was renewed.
func TestBuildHeaderUsesTheCanonicalOrder(t *testing.T) {
	cookies := []Cookie{
		{Host: ".google.com", Name: "NID", Value: "nid-value"},
		{Host: ".google.com", Name: "__Secure-1PSIDTS", Value: "ts-value"},
		{Host: ".google.com", Name: "__Secure-1PSID", Value: "psid-value"},
		{Host: ".google.com", Name: "SID", Value: "sid-value"},
		// A cookie outside the session set is not part of the header.
		{Host: ".google.com", Name: "COMPASS", Value: "compass-value"},
	}

	got := buildGoogleHeader(cookies)
	want := "SID=sid-value; __Secure-1PSID=psid-value; __Secure-1PSIDTS=ts-value; NID=nid-value"
	if got != want {
		t.Errorf("buildHeader() = %q, want %q", got, want)
	}
}

// TestBuildHeaderPrefersTheCookieThatCoversEveryHost proves which of two
// cookies of the same name is used.
//
// A cookie held for `.google.com` is sent to every Google host; one held for
// `accounts.google.com` is not. The one that covers every host is the one
// that works everywhere, so it is the one that goes in.
func TestBuildHeaderPrefersTheCookieThatCoversEveryHost(t *testing.T) {
	cookies := []Cookie{
		{Host: ".google.com", Name: "SID", Value: "the-wide-one"},
		{Host: "accounts.google.com", Name: "SID", Value: "the-narrow-one"},
	}
	got := buildGoogleHeader(cookies)
	if !strings.Contains(got, "SID=the-wide-one") {
		t.Errorf("buildHeader() = %q, want the cookie that covers every host", got)
	}
}

// TestBuildHeaderSkipsAnEmptyValue proves a nameless value is left out.
//
// An empty cookie is not a cookie, and sending the name without a value
// would be sending something the site has to make sense of.
func TestBuildHeaderSkipsAnEmptyValue(t *testing.T) {
	got := buildGoogleHeader([]Cookie{
		{Host: ".google.com", Name: "SID", Value: ""},
		{Host: ".google.com", Name: "NID", Value: "nid-value"},
	})
	if strings.Contains(got, "SID=") {
		t.Errorf("buildHeader() = %q, want no empty cookie", got)
	}
	if got != "NID=nid-value" {
		t.Errorf("buildHeader() = %q, want %q", got, "NID=nid-value")
	}
}

// chromeUserDataDir points the browser discovery at a temp directory and
// returns Chrome's user-data directory inside it, so a path test does not
// depend on what is installed on the machine running it.
func chromeUserDataDir(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	t.Setenv("LOCALAPPDATA", filepath.Join(root, "AppData", "Local"))
	return filepath.Join(root, "AppData", "Local", "Google", "Chrome", "User Data")
}

// TestFindCookieDBFindsAProfilePath proves a path is looked at.
//
// An operator who knows which database holds the session should be able to
// name it, rather than hoping the guess about which browser is on the
// machine is the right one.
func TestFindCookieDBFindsAProfilePath(t *testing.T) {
	userData := chromeUserDataDir(t)
	profile := filepath.Join(userData, "Default", "Network")
	if err := os.MkdirAll(profile, 0o755); err != nil {
		t.Fatalf("make the profile: %v", err)
	}
	dbPath := filepath.Join(profile, "Cookies")
	if err := os.WriteFile(dbPath, []byte("sqlite"), 0o600); err != nil {
		t.Fatalf("write the database: %v", err)
	}

	got, err := FindCookieDB(dbPath)
	if err != nil {
		t.Fatalf("FindCookieDB() error = %v", err)
	}
	if got != dbPath {
		t.Errorf("FindCookieDB() = %q, want %q", got, dbPath)
	}
}

// TestFindCookieDBRefusesAPathOutsideBrowserDirs proves a path hint is
// confined to the browser profiles this package discovers
// (F-3b1f247d4a).
//
// The hint comes from a dashboard caller, and a write-scoped token is not
// meant to receive secrets. An arbitrary path would let it read the cookie
// rows of any SQLite database the process can open, such as another OS
// user's browser profile.
func TestFindCookieDBRefusesAPathOutsideBrowserDirs(t *testing.T) {
	chromeUserDataDir(t) // deterministic browser dirs, none of them under the path below
	outside := filepath.Join(t.TempDir(), "Default", "Network")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatalf("make the directory: %v", err)
	}
	dbPath := filepath.Join(outside, "Cookies")
	if err := os.WriteFile(dbPath, []byte("sqlite"), 0o600); err != nil {
		t.Fatalf("write the database: %v", err)
	}

	if got, err := FindCookieDB(dbPath); err == nil {
		t.Errorf("FindCookieDB(%q) = %q, want the path refused", dbPath, got)
	}
}

// TestCopyFileRefusesAnOversizedDatabase proves the copy is bounded
// (F-3b1f247d4a): a hint that passes the directory check must still not make
// the process copy an arbitrarily large file.
func TestCopyFileRefusesAnOversizedDatabase(t *testing.T) {
	src := filepath.Join(t.TempDir(), "Cookies")
	f, err := os.Create(src)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := f.Truncate(64<<20 + 1); err != nil {
		_ = f.Close()
		t.Fatalf("truncate: %v", err)
	}
	_ = f.Close()

	if err := copyFile(src, filepath.Join(t.TempDir(), "copy")); err == nil {
		t.Errorf("copyFile copied a file larger than %d bytes", 64<<20)
	}
}

// TestFindCookieDBReportsAMissingPath proves a missing database is an error
// and not a silent empty answer.
//
// An empty answer would look like a browser with no session, which is a
// different thing and a different fix.
func TestFindCookieDBReportsAMissingPath(t *testing.T) {
	_, err := FindCookieDB(filepath.Join(t.TempDir(), "nope", "Cookies"))
	if err == nil {
		t.Fatal("FindCookieDB() accepted a path that does not exist")
	}
}

// TestDetectProfileLockFindsTheLock proves a running browser is noticed.
//
// The lock is the browser saying it is running with that profile, and that
// is what makes the imported session expire and then sign the account out.
func TestDetectProfileLockFindsTheLock(t *testing.T) {
	dir := t.TempDir()
	profile := filepath.Join(dir, "Default")
	if err := os.MkdirAll(filepath.Join(profile, "Network"), 0o755); err != nil {
		t.Fatalf("make the profile: %v", err)
	}
	lock := filepath.Join(profile, "SingletonLock")
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		t.Fatalf("write the lock: %v", err)
	}

	got := DetectProfileLock(filepath.Join(profile, "Network", "Cookies"))
	if got != lock {
		t.Errorf("DetectProfileLock() = %q, want %q", got, lock)
	}
}

// TestDetectProfileLockReportsNoLock proves a closed browser is not
// reported as running.
func TestDetectProfileLockReportsNoLock(t *testing.T) {
	dir := t.TempDir()
	profile := filepath.Join(dir, "Default")
	if err := os.MkdirAll(filepath.Join(profile, "Network"), 0o755); err != nil {
		t.Fatalf("make the profile: %v", err)
	}
	if got := DetectProfileLock(filepath.Join(profile, "Network", "Cookies")); got != "" {
		t.Errorf("DetectProfileLock() = %q, want nothing", got)
	}
}

// TestExpiringSessionCookiesIgnoresTheRotatingOne pins what counts as a dead
// session.
//
// `__Secure-1PSIDTS` is rotated every few minutes, so treating a rotation
// as a sign of a dead session would cry wolf on every single read.
func TestExpiringSessionCookiesIgnoresTheRotatingOne(t *testing.T) {
	result := &Result{Cookies: []Cookie{
		{Name: "__Secure-1PSIDTS", ExpiresAt: 1},
		{Name: "SID", ExpiresAt: 1},
	}}
	got := ExpiringSessionCookies(result, 0)
	if len(got) != 1 || got[0] != "SID" {
		t.Errorf("ExpiringSessionCookies() = %v, want [SID]", got)
	}
}

// TestBrowserFromDBPathNamesTheBrowser proves the path is read for what it
// is.
//
// It is what picks the one Keychain service to ask on macOS, so that the
// user approves one item rather than one per browser on the machine.
func TestBrowserFromDBPathNamesTheBrowser(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		{path: "/home/u/.config/google-chrome/Default/Network/Cookies", want: "chrome"},
		{path: "/home/u/.config/BraveSoftware/Brave-Browser/Default/Cookies", want: "brave"},
		{path: `/home/u/AppData/Local/Microsoft/Edge/User Data/Default/Cookies`, want: "edge"},
		{path: "/home/u/.config/chromium/Default/Cookies", want: "chromium"},
		{path: "/home/u/.config/vivaldi/Default/Cookies", want: "vivaldi"},
	}
	for _, tt := range tests {
		if got := browserFromDBPath(tt.path); got != tt.want {
			t.Errorf("browserFromDBPath(%q) = %q, want %q", tt.path, got, tt.want)
		}
	}
}

// TestBuildGoogleHeaderIgnoresLookAlikeHost pins the host to the domain or a
// subdomain of it. A dot-prefixed look-alike host ties .google.com on score
// and could win on expiry, putting a page's cookie in the session header
// (F-8ba23d901a).
func TestBuildGoogleHeaderIgnoresLookAlikeHost(t *testing.T) {
	cookies := []Cookie{
		{Host: ".google.com", Name: "SID", Value: "genuine", ExpiresAt: 10},
		{Host: ".google.com.evil.example", Name: "SID", Value: "attacker", ExpiresAt: 20},
	}
	got := buildGoogleHeader(cookies)
	if !strings.Contains(got, "SID=genuine") {
		t.Errorf("buildGoogleHeader() = %q, want the genuine host's cookie", got)
	}
	if strings.Contains(got, "attacker") {
		t.Errorf("buildGoogleHeader() = %q, took a cookie from a look-alike host", got)
	}
}
