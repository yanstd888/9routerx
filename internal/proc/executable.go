// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package proc

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
)

// Executable reports the image path of the process owning pid, with symlinks
// resolved so it compares equal to SelfExecutable.
//
// This is what tells "our daemon" from "some unrelated process that happens to
// hold this PID number": a bare PID survives in a pid file after a crash, and the
// OS reuses those numbers. The daemon verifies the claim with this before it
// signals anything, so a recycled PID cannot make `stop` kill a stranger.
//
// Platform support is best-effort. Where the path cannot be read the error says
// so, and callers must treat that as "unverified" rather than as a match.
func Executable(pid int) (string, error) {
	if pid <= 0 {
		return "", fmt.Errorf("proc.Executable: invalid pid %d", pid)
	}

	path, err := executablePath(pid)
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", fmt.Errorf("proc.Executable: no image path available for pid %d on %s", pid, runtime.GOOS)
	}
	return resolveImagePath(path), nil
}

// resolveImagePath normalizes a path so two lookups of the same binary agree.
// Windows reports \Device\HarddiskVolume… prefixes, 8.3 short components
// (C:\Users\SMATTA~1) and mixed case, and macOS reports symlinked install
// locations — none of which matches the form os.Executable returns.
func resolveImagePath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	path = longPath(path)
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	// A vanished path still has to compare: EvalSymlinks fails on it, and the
	// caller's own binary is the common case for a process exiting mid-lookup.
	return filepath.Clean(path)
}

// sameExecutable reports whether two image paths name the same binary.
func sameExecutable(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ra, rb := resolveImagePath(a), resolveImagePath(b)
	if ra == "" || rb == "" {
		return false
	}
	return equalPath(ra, rb)
}

// SameExecutable is sameExecutable for callers outside this package: a PID
// claim is verified against a live process by comparing the two image paths
// the same way this package does, so Windows short-name and case differences
// do not make a live daemon look like a stranger.
func SameExecutable(a, b string) bool { return sameExecutable(a, b) }
