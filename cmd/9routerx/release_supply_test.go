// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// usesRe matches a workflow step's action reference, with or without the
// leading "- " and with an optional trailing comment.
var usesRe = regexp.MustCompile(`^\s*(?:-\s*)?uses:\s*(\S+)(?:\s+#.*)?$`)

// shaPinRe is a full 40-hex commit id: the only immutable ref GitHub resolves.
var shaPinRe = regexp.MustCompile(`^[0-9a-f]{40}$`)

// TestWorkflowActionsArePinnedToCommitSHA pins the supply-chain rule for the
// workflows that hold a write token or a publishing secret: a third-party
// action referenced by a mutable tag can be moved to new code after review.
func TestWorkflowActionsArePinnedToCommitSHA(t *testing.T) {
	for _, rel := range []string{
		"../../.github/workflows/release.yml",
		"../../.github/workflows/npm-publish.yml",
	} {
		data, err := os.ReadFile(rel)
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		seen := 0
		for i, line := range strings.Split(string(data), "\n") {
			m := usesRe.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			seen++
			ref := m[1]
			at := strings.LastIndex(ref, "@")
			if at < 0 {
				t.Errorf("%s:%d: uses %q has no ref", rel, i+1, ref)
				continue
			}
			if !shaPinRe.MatchString(ref[at+1:]) {
				t.Errorf("%s:%d: uses %q is not pinned to a commit SHA", rel, i+1, ref)
			}
		}
		if seen == 0 {
			t.Errorf("%s: no uses: entries found; the parser is wrong", rel)
		}
	}
}

// TestInstallScriptsVerifyReleaseChecksum requires both installers to check the
// downloaded binary against the release's SHA256SUMS.txt before it is installed
// and executed. The manifest is fetched from the same release as the asset, so
// the check catches a swapped or corrupted artifact, not a compromised release
// account; that is still strictly better than executing whatever arrived.
func TestInstallScriptsVerifyReleaseChecksum(t *testing.T) {
	t.Run("install.sh", func(t *testing.T) {
		body := readRepoFile(t, "../../install.sh")
		sums := strings.Index(body, "SHA256SUMS.txt")
		if sums < 0 {
			t.Fatal("install.sh never downloads SHA256SUMS.txt")
		}
		hash := strings.Index(body, "sha256sum")
		if hash < 0 {
			hash = strings.Index(body, "shasum")
		}
		if hash < 0 {
			t.Fatal("install.sh never computes a SHA-256 of the download")
		}
		// The comparison must happen before the binary becomes runnable or is
		// installed: verifying afterwards would execute/install it anyway.
		if chmod := strings.Index(body, "chmod +x"); chmod < 0 || hash > chmod {
			t.Errorf("install.sh computes the checksum after chmod +x (hash=%d chmod=%d)", hash, chmod)
		}
		if mv := strings.Index(body, "mv "); mv < 0 || hash > mv {
			t.Errorf("install.sh computes the checksum after installing the binary (hash=%d mv=%d)", hash, mv)
		}
	})

	t.Run("install.ps1", func(t *testing.T) {
		body := readRepoFile(t, "../../install.ps1")
		if !strings.Contains(body, "SHA256SUMS.txt") {
			t.Error("install.ps1 never downloads SHA256SUMS.txt")
		}
		hash := strings.Index(body, "Get-FileHash")
		if hash < 0 {
			t.Fatal("install.ps1 never computes a SHA-256 of the download")
		}
		if move := strings.Index(body, "Move-Item"); move < 0 || hash > move {
			t.Errorf("install.ps1 computes the checksum after installing the binary (hash=%d move=%d)", hash, move)
		}
	})
}

// TestNpmPublishVerifiesReleaseAssets requires the npm workflow to check each
// downloaded release binary against the digest version.json on main publishes
// (the same digests the Go updater verifies) before it is packaged and pushed.
func TestNpmPublishVerifiesReleaseAssets(t *testing.T) {
	body := readRepoFile(t, "../../.github/workflows/npm-publish.yml")
	manifest := strings.Index(body, "raw.githubusercontent.com/${GITHUB_REPOSITORY}/main/version.json")
	if manifest < 0 {
		t.Fatal("npm-publish.yml does not read version.json from main")
	}
	if !strings.Contains(body, "sha256sum") {
		t.Error("npm-publish.yml never computes a SHA-256 of the downloaded binary")
	}
	publish := strings.Index(body, "npm publish --access public")
	if publish < 0 {
		t.Fatal("npm-publish.yml has no npm publish step; the test is stale")
	}
	if manifest > publish {
		t.Errorf("npm-publish.yml reads the manifest after publishing (manifest=%d publish=%d)", manifest, publish)
	}
}

// readRepoFile reads a file that lives outside the package directory.
func readRepoFile(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(rel)
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(data)
}
