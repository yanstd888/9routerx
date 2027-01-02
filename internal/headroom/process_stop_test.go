package headroom

import (
	"errors"
	"os"
	"testing"
)

func stubTerminate(t *testing.T, ok bool) {
	t.Helper()
	orig := terminateProcess
	t.Cleanup(func() { terminateProcess = orig })
	terminateProcess = func(int, int) bool { return ok }
}

func TestStopHeadroomProxyKeepsPidFileWhenTerminateFails(t *testing.T) {
	dir := t.TempDir()
	pid := os.Getpid()
	if err := writePid(dir, pid); err != nil {
		t.Fatalf("write pid: %v", err)
	}
	stubTerminate(t, false)

	_, err := StopHeadroomProxy(dir)
	if !errors.Is(err, ErrStopFailed) {
		t.Fatalf("StopHeadroomProxy error = %v, want ErrStopFailed", err)
	}
	if got := readPid(dir); got != pid {
		t.Fatalf("pid file = %d, want %d kept for a later retry", got, pid)
	}
}
