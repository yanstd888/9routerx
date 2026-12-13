// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package tunnel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// TestCloudflaredReleaseURLIsPinned stops the download from following
// releases/latest: a moving URL means the artifact executed as the gateway can
// change without any change here.
func TestCloudflaredReleaseURLIsPinned(t *testing.T) {
	if strings.Contains(releaseBaseURL, "/latest/") {
		t.Errorf("releaseBaseURL = %q, want a pinned release, not latest", releaseBaseURL)
	}
	pinned := regexp.MustCompile(`/releases/download/[0-9]{4}\.[0-9]+\.[0-9]+$`)
	if !pinned.MatchString(releaseBaseURL) {
		t.Errorf("releaseBaseURL = %q, want .../releases/download/<version>", releaseBaseURL)
	}
}

// TestEnsureCloudflaredRejectsUnverifiedDownload serves a file that passes the
// size and magic-byte checks but does not match the pinned digest. It must be
// rejected and must not be installed: magic bytes only prove the shape of a
// file, not who produced it.
func TestEnsureCloudflaredRejectsUnverifiedDownload(t *testing.T) {
	isolateDataDir(t)
	origLook := binLookPathFn
	binLookPathFn = func(string) (string, error) { return "", errors.New("not found") }
	t.Cleanup(func() { binLookPathFn = origLook })

	fake := append(append([]byte{}, magicFor()[0]...), make([]byte, minBinarySize)...)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(fake)
	}))
	defer srv.Close()
	origBase := releaseBaseURL
	releaseBaseURL = srv.URL
	t.Cleanup(func() { releaseBaseURL = origBase })

	_, err := EnsureCloudflared(context.Background())
	if err == nil {
		t.Fatal("EnsureCloudflared installed a download that matches no pinned digest")
	}
	if !strings.Contains(err.Error(), "sha256") {
		t.Errorf("error = %v, want a checksum failure", err)
	}
	if _, statErr := os.Stat(BinPath()); statErr == nil {
		t.Error("unverified binary was left in the data dir")
	}
}

// TestEnsureCloudflaredAcceptsPinnedDigest is the other half of the check: a
// download whose digest matches the pin is installed, so the guard rejects
// tampered artifacts rather than every download.
func TestEnsureCloudflaredAcceptsPinnedDigest(t *testing.T) {
	asset, err := assetName()
	if err != nil {
		t.Skipf("platform %s/%s has no published asset", runtime.GOOS, runtime.GOARCH)
	}
	if strings.HasSuffix(asset, ".tgz") {
		// The tgz path verifies the archive before extracting it (covered by
		// the rejection test); building a valid archive here would only test
		// the tar reader.
		t.Skip("tgz extraction is not exercised by this test")
	}
	isolateDataDir(t)
	origLook := binLookPathFn
	binLookPathFn = func(string) (string, error) { return "", errors.New("not found") }
	t.Cleanup(func() { binLookPathFn = origLook })

	fake := append(append([]byte{}, magicFor()[0]...), make([]byte, minBinarySize)...)
	sum := sha256.Sum256(fake)
	origSum, hadSum := cloudflaredSHA256[asset]
	cloudflaredSHA256[asset] = hex.EncodeToString(sum[:])
	t.Cleanup(func() {
		if hadSum {
			cloudflaredSHA256[asset] = origSum
		} else {
			delete(cloudflaredSHA256, asset)
		}
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(fake)
	}))
	defer srv.Close()
	origBase := releaseBaseURL
	releaseBaseURL = srv.URL
	t.Cleanup(func() { releaseBaseURL = origBase })

	got, err := EnsureCloudflared(context.Background())
	if err != nil {
		t.Fatalf("EnsureCloudflared rejected a download matching the pinned digest: %v", err)
	}
	if got != BinPath() {
		t.Errorf("EnsureCloudflared = %q, want %q", got, BinPath())
	}
}

// TestEnsureCloudflaredRefusesUnpinnedAsset pins fail-closed behaviour: an
// asset without a digest is never downloaded, because "no digest" must not
// mean "no check".
func TestEnsureCloudflaredRefusesUnpinnedAsset(t *testing.T) {
	asset, err := assetName()
	if err != nil {
		t.Skipf("platform %s/%s has no published asset", runtime.GOOS, runtime.GOARCH)
	}
	isolateDataDir(t)
	origLook := binLookPathFn
	binLookPathFn = func(string) (string, error) { return "", errors.New("not found") }
	t.Cleanup(func() { binLookPathFn = origLook })

	origSum, hadSum := cloudflaredSHA256[asset]
	delete(cloudflaredSHA256, asset)
	t.Cleanup(func() {
		if hadSum {
			cloudflaredSHA256[asset] = origSum
		}
	})

	_, err = EnsureCloudflared(context.Background())
	if err == nil {
		t.Fatal("EnsureCloudflared downloaded an asset with no pinned digest")
	}
	if !strings.Contains(err.Error(), "no pinned digest") {
		t.Errorf("error = %v, want a missing-digest failure", err)
	}
}
