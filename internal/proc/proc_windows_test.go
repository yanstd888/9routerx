//go:build windows

// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package proc

import (
	"os/exec"
	"testing"
)

func TestPidAliveAccessDeniedIsAlive(t *testing.T) {
	// PID 4 (System) always exists but cannot be queried unelevated.
	if !pidAlive(4) {
		t.Fatal("pidAlive(4) = false, want true: an unqueryable live process is not gone")
	}

	cmd := exec.Command("cmd", "/c", "exit", "0")
	if err := cmd.Start(); err != nil {
		t.Skipf("cannot start helper process: %v", err)
	}
	pid := cmd.Process.Pid
	if err := cmd.Wait(); err != nil {
		t.Fatalf("helper process: %v", err)
	}
	if pidAlive(pid) {
		t.Errorf("pidAlive(%d) = true after the process exited", pid)
	}
}
