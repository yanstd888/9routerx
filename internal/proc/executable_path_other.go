//go:build !windows

// 9RouterX — path comparison helpers for non-Windows hosts.
package proc

// longPath is a no-op outside Windows: POSIX filesystems have no 8.3 short
// names, so the path the kernel reports is already the canonical one.
func longPath(path string) string { return path }

// equalPath compares resolved POSIX paths byte for byte: /Foo and /foo are
// different files on every supported non-Windows platform.
func equalPath(a, b string) bool { return a == b }
