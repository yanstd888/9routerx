package headroom

import (
	"errors"
	"os"
	"testing"
)

func TestRestartHeadroomProxyAbortsWhenTerminateFails(t *testing.T) {
	dir := t.TempDir()
	pid := os.Getpid()
	if err := writePid(dir, pid); err != nil {
		t.Fatalf("write pid: %v", err)
	}
	orig := restartTerminate
	t.Cleanup(func() { restartTerminate = orig })
	restartTerminate = func(int, int) bool { return false }

	res, err := RestartHeadroomProxy(dir, 0, false, false)
	if !errors.Is(err, ErrStopFailed) {
		t.Fatalf("RestartHeadroomProxy error = %v, want ErrStopFailed", err)
	}
	if res.PID != pid {
		t.Fatalf("RestartHeadroomProxy pid = %d, want %d", res.PID, pid)
	}
	if got := readPid(dir); got != pid {
		t.Fatalf("pid file = %d, want %d kept", got, pid)
	}
}
