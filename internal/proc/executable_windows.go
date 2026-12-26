//go:build windows

// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package proc

import (
	"fmt"
	"strings"

	"golang.org/x/sys/windows"
)

// QueryFullProcessImageName is the Windows equivalent of reading /proc/<pid>/exe.
// It needs PROCESS_QUERY_LIMITED_INFORMATION, which a process may deny to other
// users but always grants for one it owns, which is the case that matters: the
// daemon compares its own recorded claim against a PID the OS may have recycled.
func executablePath(pid int) (string, error) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return "", fmt.Errorf("open process %d: %w", pid, err)
	}
	defer func() { _ = windows.CloseHandle(handle) }()

	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(handle, 0, &buf[0], &n); err != nil {
		return "", fmt.Errorf("query image name for pid %d: %w", pid, err)
	}
	return windows.UTF16ToString(buf[:n]), nil
}

// longPath expands 8.3 short components (C:\Users\SMATTA~1 -> C:\Users\SM Atta
// Farid) so a path reported for a live process matches the one os.Executable
// gives this process. A path that no longer exists, or any failure, returns
// the input unchanged: comparison then falls back to its cleaned form.
func longPath(path string) string {
	if path == "" {
		return ""
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return path
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetLongPathName(p, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) > len(buf) {
		return path
	}
	return windows.UTF16ToString(buf[:n])
}

// equalPath compares two resolved paths the way Windows names files: case
// insensitively. C:\Foo\9routerx.exe and c:\foo\9routerx.exe are one binary.
func equalPath(a, b string) bool { return strings.EqualFold(a, b) }
