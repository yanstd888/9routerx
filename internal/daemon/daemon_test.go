// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package daemon

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"9routerx/proxy/internal/auth"
	"9routerx/proxy/internal/proc"
)

// isolate points DATA_DIR at a temp directory so the tests never read or write
// the operator's real pid file.
func isolate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	return dir
}

func TestChildArgsDropsBackgroundFlag(t *testing.T) {
	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{
			name: "drops long flag so the child never re-spawns itself",
			in:   []string{"--background", "--rtk=false"},
			want: []string{"--rtk=false"},
		},
		{
			name: "drops short alias",
			in:   []string{"-d", "--caveman"},
			want: []string{"--caveman"},
		},
		{
			name: "drops explicit true in both spellings",
			in:   []string{"--background=true", "-d=true"},
			want: []string{},
		},
		{
			name: "drops explicit false in both spellings",
			in:   []string{"--background=false", "-d=false", "--rtk"},
			want: []string{"--rtk"},
		},
		{
			name: "keeps unrelated flags in order",
			in:   []string{"--rtk=false", "-d", "--auto-update=true"},
			want: []string{"--rtk=false", "--auto-update=true"},
		},
		{
			name: "empty stays empty",
			in:   nil,
			want: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := childArgs(tt.in)
			if len(got) != len(tt.want) {
				t.Fatalf("childArgs(%v) = %v, want %v", tt.in, got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("childArgs(%v) = %v, want %v", tt.in, got, tt.want)
				}
			}
		})
	}
}

// The whole point of the pid file: a stale entry must read as "not running"
// and be cleaned up, never as a live daemon that blocks every later start.
func TestRunningPIDIgnoresStaleFile(t *testing.T) {
	isolate(t)
	writePIDFile(t, strconv.Itoa(deadPID(t)))

	if pid := RunningPID(); pid != 0 {
		t.Fatalf("RunningPID() = %d for a dead process, want 0", pid)
	}
	if _, err := os.Stat(PIDFile()); !os.IsNotExist(err) {
		t.Fatalf("stale pid file must be removed, stat err = %v", err)
	}
}

func TestRunningPIDMissingFile(t *testing.T) {
	isolate(t)
	if pid := RunningPID(); pid != 0 {
		t.Fatalf("RunningPID() = %d with no pid file, want 0", pid)
	}
}

func TestRunningPIDMalformedFile(t *testing.T) {
	isolate(t)
	writePIDFile(t, "not-a-pid\n")
	if pid := RunningPID(); pid != 0 {
		t.Fatalf("RunningPID() = %d for a malformed file, want 0", pid)
	}
}

// A live PID is what makes "already running" work: the second start must be
// refused instead of binding the same port twice. The claim has to name this
// binary as well as the number — a bare PID that later belongs to an unrelated
// process is not a daemon (issue #74).
func TestRunningPIDReportsLiveProcess(t *testing.T) {
	isolate(t)
	pid := livePID(t)
	writePIDFile(t, pidLine(pid, selfExecutable(t)))

	if got := RunningPID(); got != pid {
		t.Fatalf("RunningPID() = %d, want the live pid %d", got, pid)
	}
}

// UnregisterPID must not delete a claim made by a replacement process: the
// updater's new instance writes the pid before the old one exits.
func TestUnregisterPIDKeepsForeignClaim(t *testing.T) {
	isolate(t)

	RegisterPID()
	foreign := deadPID(t)
	writePIDFile(t, strconv.Itoa(foreign))

	UnregisterPID()

	data, err := os.ReadFile(PIDFile())
	if err != nil {
		t.Fatalf("pid file removed although another process owns it: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != strconv.Itoa(foreign) {
		t.Fatalf("pid file = %s, want the replacement's %d", got, foreign)
	}
}

func TestRegisterPIDReplacesStaleFile(t *testing.T) {
	isolate(t)
	writePIDFile(t, strconv.Itoa(deadPID(t)))

	RegisterPID()

	if pid := RunningPID(); pid != os.Getpid() {
		t.Fatalf("RunningPID() = %d after RegisterPID, want this process %d", pid, os.Getpid())
	}
}

func TestStopWithoutDaemonIsNoop(t *testing.T) {
	isolate(t)
	res, err := Stop()
	if err != nil {
		t.Fatalf("Stop() with no daemon = %v, want nil", err)
	}
	if res.Stopped {
		t.Fatal("Stop() must report not running when no pid file exists")
	}
	if res.Reason != "not_running" {
		t.Fatalf("Stop() reason = %q, want not_running", res.Reason)
	}
}

func TestLogTailReturnsLastLines(t *testing.T) {
	dir := isolate(t)

	logFile := filepath.Join(dir, "run", "gateway.log")
	if err := os.MkdirAll(filepath.Dir(logFile), 0755); err != nil {
		t.Fatalf("create log dir: %v", err)
	}
	if err := os.WriteFile(logFile, []byte("one\ntwo\nthree\nfour\n"), 0644); err != nil {
		t.Fatalf("write log: %v", err)
	}

	if got, want := LogTail(2), "three\nfour"; got != want {
		t.Fatalf("LogTail(2) = %q, want %q", got, want)
	}
	if got, want := LogTail(99), "one\ntwo\nthree\nfour"; got != want {
		t.Fatalf("LogTail(99) = %q, want %q", got, want)
	}
	if got := LogTail(0); got != "one\ntwo\nthree\nfour" {
		t.Fatalf("LogTail(0) = %q, want the whole log", got)
	}
}

func TestLogTailMissingFile(t *testing.T) {
	isolate(t)
	if got := LogTail(10); got != "" {
		t.Fatalf("LogTail with no log file = %q, want empty", got)
	}
}

// writePIDFile puts content in the pid file, creating the run directory.
func writePIDFile(t *testing.T, content string) {
	t.Helper()
	if err := os.MkdirAll(Dir(), 0755); err != nil {
		t.Fatalf("create run dir: %v", err)
	}
	if err := os.WriteFile(PIDFile(), []byte(content), 0644); err != nil {
		t.Fatalf("write pid file: %v", err)
	}
}

// livePID starts a process that stays alive for the duration of the test, so
// liveness checks have a real positive to answer.
func livePID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=TestDaemonLivePIDHelper")
	cmd.Env = append(os.Environ(), "9ROUTERX_PID_HELPER=1")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper process: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	return cmd.Process.Pid
}

// TestDaemonLivePIDHelper is the payload livePID spawns; it only sleeps when
// the environment marker says it is the helper rather than a real test run.
func TestDaemonLivePIDHelper(t *testing.T) {
	if os.Getenv("9ROUTERX_PID_HELPER") != "1" {
		t.Skip("helper payload, only meaningful as a spawned child")
	}
	time.Sleep(30 * time.Second)
}

// deadPID returns a PID that is not running, so liveness has a real negative.
func deadPID(t *testing.T) int {
	t.Helper()
	for pid := 4_000_000; pid < 4_002_000; pid++ {
		if !proc.Alive(pid) {
			return pid
		}
	}
	t.Skip("no unused PID found in the probe range")
	return 0
}

// TestRequestGracefulStopDoesNotSendTokenToForeignListener proves the CLI
// token only goes to the daemon that RunningPID verified (F-1fdeb079d9).
//
// The shutdown port comes from configuration, so a stale config or a
// different PORT environment can point it at another local process. That
// process must not receive x-9r-cli-token, which the real daemon accepts as
// admin-equivalent dashboard auth.
func TestRequestGracefulStopDoesNotSendTokenToForeignListener(t *testing.T) {
	isolate(t)
	var mu sync.Mutex
	var gotToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotToken = r.Header.Get(auth.CLITokenHeader)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	_, port, err := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatalf("split test server address: %v", err)
	}
	t.Setenv("PORT", port)

	// A live process that is not the one listening on that port.
	pid := livePID(t)
	writePIDFile(t, pidLine(pid, selfExecutable(t)))

	if requestGracefulStop() {
		t.Error("graceful stop reported success from a foreign listener")
	}
	mu.Lock()
	defer mu.Unlock()
	if gotToken != "" {
		t.Errorf("CLI token sent to a foreign listener: %q", gotToken)
	}
}
