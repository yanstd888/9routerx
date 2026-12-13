// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"9routerx/proxy/internal/auth"
	"9routerx/proxy/internal/config"
	"9routerx/proxy/internal/constants"
	"9routerx/proxy/internal/log"
	"9routerx/proxy/internal/proc"
)

// StartupTimeout bounds how long Start waits for the daemon to answer /health
// before declaring the spawn a failure.
const StartupTimeout = 20 * time.Second

// stopGraceMS is how long Stop waits for the daemon to exit before killing it.
const stopGraceMS = 5000

const (
	// shutdownAPI is the endpoint the dashboard button and the updater already
	// use to drain the process; Stop reuses it so every platform gets the same
	// orderly shutdown instead of a platform-specific signal.
	shutdownAPI = "/api/version/shutdown"
	// defaultPort matches config.LoadConfig's fallback when no port is set.
	defaultPort = 20128
)

// ErrAlreadyRunning is returned when a live daemon already owns the port.
var ErrAlreadyRunning = errors.New("9routerx is already running")

// StopTimeout is how long Restart waits for the old daemon's port to be
// released before giving up.
const StopTimeout = 10 * time.Second

// StartResult reports what a start request did.
type StartResult struct {
	PID      int
	URL      string
	Existing bool
}

// StopResult reports what a stop request did.
type StopResult struct {
	Stopped bool
	PID     int
	Reason  string
}

// Dir returns the directory holding the pid file and the daemon log.
func Dir() string {
	return filepath.Join(config.ResolveDataDir(), "run")
}

// PIDFile returns the path of the pid file for the running daemon.
func PIDFile() string {
	return filepath.Join(Dir(), "gateway.pid")
}

// LogPath returns the path of the background run log.
func LogPath() string {
	return filepath.Join(Dir(), "gateway.log")
}

// RegisterPID records this process as the running daemon, which is what lets
// stop/status/restart find it after the launching terminal is gone. The
// spawning parent writes the same file first, so the daemon overwrites the
// parent's entry with its own rather than waiting for it to go stale.
func RegisterPID() {
	if err := writePID(os.Getpid()); err != nil {
		log.Warn("daemon", "could not record pid", "pid", os.Getpid(), "path", PIDFile(), "error", err)
	}
}

// UnregisterPID removes the pid file, but only when it still names this
// process: the updater's replacement process claims it before the old instance
// exits, and the old one must not delete the new one's claim.
func UnregisterPID() {
	if c := readClaim(); c.pid == os.Getpid() {
		clearPID()
	}
}

// RunningPID returns the PID of the daemon running right now, or 0.
//
// The pid file is a claim, not a fact: the PID must still be alive *and* still
// be running the executable the claim recorded. A file left behind by a killed
// daemon therefore reads as 0 even once the OS hands that PID to an unrelated
// process. So does a bare-number file written by an older build: it cannot be
// checked against anything, and an unverifiable claim is not a running daemon.
// Either way the file is removed, so the next command starts from a clean
// slate.
func RunningPID() int {
	c := readClaim()
	if c.pid == 0 {
		return 0
	}
	if !c.owner() {
		clearPID()
		return 0
	}
	return c.pid
}

// Start spawns a detached daemon, records its PID, and waits for it to become
// healthy. It returns ErrAlreadyRunning when the port is already served.
func Start(url string, extraArgs []string) (StartResult, error) {
	if conflict := DescribePortConflict(url); conflict.Busy {
		if pid := RunningPID(); pid > 0 && pid == conflict.Process.PID {
			return StartResult{PID: pid, URL: url, Existing: true}, ErrAlreadyRunning
		}
		return StartResult{URL: url, Existing: true}, fmt.Errorf("%s", conflict.Error())
	}

	execPath, err := proc.SelfExecutable()
	if err != nil {
		return StartResult{}, fmt.Errorf("daemon.Start: locate binary: %w", err)
	}

	if err := os.MkdirAll(Dir(), constants.FilePermDir); err != nil {
		return StartResult{}, fmt.Errorf("daemon.Start: create run dir: %w", err)
	}

	logFile, err := openRunLog()
	if err != nil {
		return StartResult{}, fmt.Errorf("daemon.Start: %w", err)
	}
	defer logFile.Close()

	// Only what the child writes may signal its own bind failure: the log is
	// appended to across starts and request logging can put any text in it.
	logStart, _ := logSize()

	cmd := exec.Command(execPath, childArgs(extraArgs)...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Stdin = nil
	cmd.Env = append(os.Environ(), EnvBackground+"=1")
	cmd.SysProcAttr = proc.Detached()

	if err := cmd.Start(); err != nil {
		return StartResult{}, fmt.Errorf("daemon.Start: spawn background process: %w", err)
	}
	pid := cmd.Process.Pid

	if err := writePID(pid); err != nil {
		_ = proc.ForceKill(pid)
		return StartResult{PID: pid}, fmt.Errorf("daemon.Start: write pid file: %w", err)
	}

	// The parent must not hold the child: on Windows the process is killed
	// with the parent job, and on POSIX an unreaped child keeps its PID as a
	// zombie. Releasing it lets the daemon outlive this terminal.
	if err := cmd.Process.Release(); err != nil {
		return StartResult{PID: pid}, fmt.Errorf("daemon.Start: release background process: %w", err)
	}

	if err := waitHealthy(url, pid, logStart); err != nil {
		return StartResult{PID: pid}, cleanupFailedStart(pid, execPath, err, proc.ForceKill)
	}

	return StartResult{PID: pid, URL: url}, nil
}

func cleanupFailedStart(pid int, execPath string, startErr error, forceKill func(int) error) error {
	if proc.Alive(pid) {
		if err := forceKill(pid); err != nil {
			return errors.Join(startErr, fmt.Errorf("daemon.Start: kill failed startup pid %d: %w", pid, err))
		}
		if !waitExit(pid, 2000) {
			return errors.Join(startErr, fmt.Errorf("daemon.Start: pid %d is still alive after forced startup cleanup", pid))
		}
	}

	// A replacement can claim the file while the failed child is exiting.
	if c := readClaim(); c.pid == pid && c.exePath == execPath {
		if err := os.Remove(PIDFile()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errors.Join(startErr, fmt.Errorf("daemon.Start: remove failed startup pid file: %w", err))
		}
	}
	return fmt.Errorf("daemon.Start: failed startup daemon stopped (pid %d): %w", pid, startErr)
}

// Stop terminates the daemon, escalating to a kill when it does not exit
// within the graceful window.
//
// The request goes through the server's own shutdown endpoint first, because a
// signal is not a portable option: Windows has no SIGTERM and TerminateProcess
// cuts every in-flight SSE stream and any open SQLite write off mid-transaction.
// The endpoint is what the dashboard button and the updater already use, it is
// the one path that lets server.Shutdown drain, and the force-kill below stays
// as the fallback for a daemon too broken to answer.
//
// Only a claim RunningPID verified is signalled: the PID still has to be the
// executable the pid file recorded, so a recycled PID can never turn this into
// a kill against an unrelated process.
func Stop() (StopResult, error) {
	pid := RunningPID()
	if pid == 0 {
		return StopResult{Reason: "not_running"}, nil
	}

	if requestGracefulStop() && waitExit(pid, stopGraceMS) {
		clearPID()
		return StopResult{Stopped: true, PID: pid}, nil
	}

	if !proc.Terminate(pid, stopGraceMS) {
		return StopResult{PID: pid}, fmt.Errorf("daemon.Stop: pid %d ignored the stop request and could not be killed", pid)
	}
	clearPID()
	return StopResult{Stopped: true, PID: pid}, nil
}

// requestGracefulStop asks the daemon to drain over the loopback HTTP endpoint
// it already serves, so the listener closes in an orderly shutdown instead of
// a TerminateProcess. It reports whether the request was accepted; a refusal
// means the caller falls back to the force path.
func requestGracefulStop() bool {
	pid := RunningPID()
	if pid == 0 {
		return false
	}
	base := daemonLocalURL()
	// The port comes from configuration, not from the process RunningPID
	// verified, so it can be stale or belong to a stranger's listener. Send
	// the CLI token only when the process owning that port is the daemon
	// itself; otherwise the stop falls back to the force path on the verified
	// PID (F-1fdeb079d9).
	conflict := DescribePortConflict(base)
	if !conflict.Busy || conflict.Process.PID != pid {
		return false
	}
	url := strings.TrimSuffix(base, "/") + shutdownAPI
	// The endpoint is always-protected, so a bare POST is refused with 401 and
	// would send every stop down the force-kill path. The CLI token is this
	// machine's own credential and is the one non-session caller it accepts.
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader("{}"))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.CLITokenHeader, auth.CLIToken())
	resp, err := healthClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode == http.StatusOK
}

// waitExit polls until the pid is gone or the budget runs out.
func waitExit(pid int, waitMS int) bool {
	deadline := time.Now().Add(time.Duration(waitMS) * time.Millisecond)
	for {
		if !proc.Alive(pid) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// daemonLocalURL mirrors the listener the server opened, so the stop request
// lands on the process this pid file claims rather than on whatever else
// answers the configured port.
func daemonLocalURL() string {
	cfg := config.LoadConfig()
	port := cfg.Port
	if port <= 0 {
		port = defaultPort
	}
	return "http://127.0.0.1:" + strconv.Itoa(port)
}

// Restart replaces the daemon with a fresh one.
//
// The stop happens before the port pre-flight, never after: probing first
// finds the still-listening old daemon and reports "already running", and
// probing again immediately after a kill inherits its socket state.
func Restart(url string, extraArgs []string) (StartResult, error) {
	if pid := RunningPID(); pid > 0 {
		if _, err := Stop(); err != nil {
			return StartResult{PID: pid}, err
		}
		if err := waitPortFree(url); err != nil {
			return StartResult{PID: pid}, err
		}
	}
	return Start(url, extraArgs)
}

// waitPortFree blocks until the listener is gone. TerminateProcess returns as
// soon as the process is told to die; the socket can outlive it for a moment,
// and a start that wins that race loses the port for good.
func waitPortFree(url string) error {
	deadline := time.Now().Add(StopTimeout)
	for {
		busy, _ := portBusy(url)
		if !busy {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("daemon.Restart: %s is still in use after stopping the daemon — is something else listening there?", url)
		}
		time.Sleep(150 * time.Millisecond)
	}
}

// childArgs drops the background flag from the forwarded arguments: the child
// runs the server directly and must never try to spawn another daemon.
func childArgs(args []string) []string {
	out := make([]string, 0, len(args))
	for _, a := range args {
		if a == BackgroundFlag || a == BackgroundAlias ||
			strings.HasPrefix(a, BackgroundFlag+"=") ||
			strings.HasPrefix(a, BackgroundAlias+"=") {
			continue
		}
		out = append(out, a)
	}
	return out
}

// portBusy reports whether the daemon's port already answers, and what it is.
// The pid file is not a reliable "is it running" oracle: the port outlives the
// daemon that owned it whenever the process is killed rather than stopped, so
// the listening socket is the authority.
func portBusy(url string) (bool, string) {
	host, port, ok := splitHostPort(url)
	if !ok {
		return false, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()

	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return false, ""
	}
	_ = conn.Close()

	if pid := RunningPID(); pid > 0 {
		return true, fmt.Sprintf("pid %d owns it", pid)
	}
	return true, "started outside this binary"
}

// splitHostPort pulls the dialable host and port out of a dashboard URL.
func splitHostPort(url string) (string, string, bool) {
	rest := strings.TrimPrefix(strings.TrimPrefix(url, "http://"), "https://")
	rest = strings.TrimSuffix(strings.SplitN(rest, "/", 2)[0], "/")
	host, port, err := net.SplitHostPort(rest)
	if err != nil {
		return "", "", false
	}
	if host == "" {
		host = "127.0.0.1"
	}
	return host, port, true
}
