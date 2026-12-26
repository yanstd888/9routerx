// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/urfave/cli/v2"
	"go.uber.org/fx"

	"github.com/yanstd888/9routerx/internal/app"
	"github.com/yanstd888/9routerx/internal/backup"
	"github.com/yanstd888/9routerx/internal/config"
	"github.com/yanstd888/9routerx/internal/daemon"
	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/handlers/dashboard"
	"github.com/yanstd888/9routerx/internal/handoff"
	"github.com/yanstd888/9routerx/internal/shutdown"
	"github.com/yanstd888/9routerx/internal/updater"
)

// binaryName lets the same executable answer to `opencode-go`, so a renamed
// copy (or symlink) shows the matching name in help and errors.
func binaryName() string {
	if base := filepath.Base(os.Args[0]); strings.HasPrefix(base, "opencode-go") {
		return "opencode-go"
	}
	return "9routerx"
}

func main() {
	// Only set a soft memory limit when the operator opted in; the Go default
	// stays in place otherwise so existing installations keep their behaviour.
	if err := app.ApplyMemoryLimit(config.MemoryLimitFromEnvOrFile()); err != nil {
		log.Printf("invalid 9ROUTERX_GOMEMLIMIT: %v", err)
	}
	self := binaryName()
	app := &cli.App{
		Name:  self,
		Usage: "AI API proxy gateway with token saver features",
		Flags: []cli.Flag{
			&cli.IntFlag{Name: "port", Hidden: true},
			&cli.StringFlag{Name: "data-dir", Hidden: true},
			&cli.StringFlag{Name: "db-path", Hidden: true},
			&cli.BoolFlag{Name: "service-process", Hidden: true},
			&cli.BoolFlag{
				Name:  "rtk",
				Value: os.Getenv("RTK_ENABLED") != "false",
				Usage: "enable RTK input compression (env: RTK_ENABLED)",
			},
			&cli.BoolFlag{
				Name:  "caveman",
				Value: os.Getenv("CAVEMAN_ENABLED") == "true",
				Usage: "enable Caveman terse output style (env: CAVEMAN_ENABLED)",
			},
			&cli.BoolFlag{
				Name:  "ponytail",
				Value: os.Getenv("PONYTAIL_ENABLED") == "true",
				Usage: "enable Ponytail lazy dev code style (env: PONYTAIL_ENABLED)",
			},
			&cli.BoolFlag{
				Name:  "adhd",
				Value: os.Getenv("ADHD_ENABLED") == "true",
				Usage: "enable I have ADHD action-first output style (env: ADHD_ENABLED)",
			},
			&cli.BoolFlag{
				Name:  "auto-update",
				Value: os.Getenv("AUTO_UPDATE") == "true",
				Usage: "automatically download and install updates if available (env: AUTO_UPDATE)",
			},
			&cli.BoolFlag{
				Name:  "no-injection-guard",
				Value: os.Getenv("INJECTION_GUARD_DISABLED") == "true",
				Usage: "disable the prompt-injection detector (on by default; env: INJECTION_GUARD_DISABLED)",
			},
			&cli.BoolFlag{
				Name:    daemon.BackgroundName,
				Aliases: []string{"d"},
				Usage:   "run as a background daemon: detaches from the terminal and returns (env: 9ROUTERX_BACKGROUND)",
			},
		},
		Commands: []*cli.Command{
			newConnectCommand(),
			newReset2FACommand(),
			{
				Name:  "version",
				Usage: "Display version details and check for updates",
				Action: func(cCtx *cli.Context) error {
					info, err := updater.CheckUpdate(cCtx.Context)
					if err != nil {
						fmt.Printf("9routerx version %s (%s/%s)\nUpdate check failed: %v\n", updater.CurrentVersion, runtime.GOOS, runtime.GOARCH, err)
						return nil
					}
					fmt.Printf("9routerx version %s (%s/%s)\n", info.CurrentVersion, info.OS, info.Arch)
					fmt.Printf("Latest version: %s\n", info.LatestVersion)
					if info.HasUpdate {
						fmt.Printf("\n[UPDATE] v%s available — run '9routerx update'\nNotes: %s\n", info.LatestVersion, info.ReleaseNotes)
					} else {
						fmt.Println("App is up to date.")
					}
					return nil
				},
			},
			{
				Name:  "update",
				Usage: "Check and perform self-update to the latest version",
				Action: func(cCtx *cli.Context) error {
					fmt.Printf("Checking for updates (current: %s)...\n", updater.CurrentVersion)
					info, err := updater.CheckUpdate(cCtx.Context)
					if err != nil {
						return fmt.Errorf("update check failed: %w", err)
					}
					if !info.HasUpdate {
						fmt.Printf("9routerx is already on the latest version (%s).\n", info.CurrentVersion)
						return nil
					}
					fmt.Printf("Downloading update v%s...\n", info.LatestVersion)
					if err := updater.PerformSelfUpdate(info.DownloadURL, info.SHA256); err != nil {
						return fmt.Errorf("update failed: %w", err)
					}
					fmt.Println("[OK] 9routerx updated successfully!")
					return nil
				},
			},
			{
				Name:  "db",
				Usage: "Database operations (backup, restore)",
				Subcommands: []*cli.Command{
					{
						Name:      "restore",
						Usage:     "Restore database from a backup file (.sqlite or .json)",
						ArgsUsage: "<file>",
						Action: func(cCtx *cli.Context) error {
							filePath := cCtx.Args().First()
							if filePath == "" {
								return fmt.Errorf("usage: 9routerx db restore <file>")
							}
							cfg := config.LoadConfig()
							conn, err := db.OpenDatabase(cfg.DatabasePath)
							if err != nil {
								return fmt.Errorf("open database: %w", err)
							}
							defer func() { _ = conn.Close() }()
							repo := db.NewRepo(conn)
							dashH := dashboard.NewDashboardHandler(repo)
							if err := backup.RestoreDatabase(cCtx.Context, repo, filePath, dashH.ImportDatabaseJSON); err != nil {
								return fmt.Errorf("restore failed: %w", err)
							}
							fmt.Printf("[OK] Database successfully restored from %s\n", filePath)
							return nil
						},
					},
					{
						Name:  "backup",
						Usage: "Create an immediate backup of the database",
						Action: func(cCtx *cli.Context) error {
							cfg := config.LoadConfig()
							conn, err := db.OpenDatabase(cfg.DatabasePath)
							if err != nil {
								return fmt.Errorf("open database: %w", err)
							}
							defer func() { _ = conn.Close() }()
							repo := db.NewRepo(conn)
							dashH := dashboard.NewDashboardHandler(repo)
							bm := backup.NewManager(repo)
							res, err := bm.CreateBackup(cCtx.Context, dashH.ExportDatabaseJSON)
							if err != nil {
								return fmt.Errorf("backup failed: %w", err)
							}
							fmt.Printf("[OK] Backup created successfully:\n  SQLite: %s\n  JSON:   %s\n  Size:   %d bytes\n",
								res.SQLitePath, res.JSONPath, res.SizeBytes)
							return nil
						},
					},
				},
			},
			{
				Name:  "mitm",
				Usage: "Manage MITM proxy for CLI tool traffic interception",
				Subcommands: []*cli.Command{
					{
						Name:   "enable",
						Usage:  "Start MITM proxy (DNS redirect + TLS intercept on :443)",
						Action: mitmEnable,
					},
					{
						Name:   "disable",
						Usage:  "Stop MITM proxy and remove DNS entries",
						Action: mitmDisable,
					},
					{
						Name:   "status",
						Usage:  "Show MITM proxy status",
						Action: mitmStatus,
					},
				},
			},
			{
				Name:   "start",
				Usage:  "Start the gateway in the background and return (same as --background)",
				Action: startDetached,
			},
			{
				Name:   "stop",
				Usage:  "Stop the background gateway",
				Action: stopDetached,
			},
			{
				Name:   "restart",
				Usage:  "Restart the background gateway",
				Action: restartDetached,
			},
			{
				Name:   "status",
				Usage:  "Show whether the background gateway is running",
				Action: statusDetached,
			},
			{
				Name:  "logs",
				Usage: "Print the tail of the background run log",
				Flags: []cli.Flag{
					&cli.IntFlag{Name: "lines", Aliases: []string{"n"}, Value: 40, Usage: "number of log lines to print"},
				},
				Action: logsDetached,
			},
			{
				Name:  "service",
				Usage: "Manage the gateway service: boot autostart plus start/stop/restart",
				Subcommands: []*cli.Command{
					{
						Name:  "install",
						Usage: "Install autostart (systemd user unit, launchd agent, OpenRC/runit service, cron @reboot, or scheduled task)",
						Flags: []cli.Flag{
							&cli.StringFlag{Name: "backend", Usage: "force a backend: systemd, launchd, openrc, runit, cron"},
						},
						Action: serviceInstall,
					},
					{
						Name:   "take-over",
						Usage:  "Replace an old gateway and matching legacy autostart, then verify 9RouterX",
						Flags:  []cli.Flag{&cli.BoolFlag{Name: "yes", Usage: "approve reported stop, force fallback, autostart and service actions without prompts"}},
						Action: serviceTakeOver,
					},
					{
						Name:   "uninstall",
						Usage:  "Remove the autostart entry",
						Action: serviceUninstall,
					},
					{
						Name:   "start",
						Usage:  "Start the supervised service now (falls back to background daemon)",
						Action: serviceStart,
					},
					{
						Name:   "stop",
						Usage:  "Stop the supervised service now, stays enabled for boot",
						Action: serviceStop,
					},
					{
						Name:   "restart",
						Usage:  "Restart the supervised service now",
						Action: serviceRestart,
					},
					{
						Name:   "status",
						Usage:  "Show the autostart entry in effect",
						Action: serviceStatus,
					},
				},
			},
		},
		Before: applyServiceConfig,
		Action: foregroundOrBackground,
	}
	app.Commands = append(app.Commands, syncBundleCommands()...)
	if err := app.Run(os.Args); err != nil {
		log.Fatal(err)
	}
}

// foregroundOrBackground is the flag-free entry point: with --background (or
// -d, or the `start` sub-command) it detaches and returns, otherwise it runs
// the server in this terminal exactly as before.
//
// Any positional argument reaching here matched no command, so it is a typo
// or a stale name — never boot the server on it. Booting on unknown input is
// what trapped users behind `bind: address already in use`: typing a
// renamed command while the supervised unit already held the port started a
// second gateway instead of running the intended subcommand.
func foregroundOrBackground(cCtx *cli.Context) error {
	if args := cCtx.Args(); args.Len() > 0 {
		return unknownCommandError(args.Slice())
	}
	if cCtx.Bool(daemon.BackgroundName) {
		return startDetached(cCtx)
	}
	if cCtx.Bool("service-process") {
		return runServer(cCtx)
	}
	// Bare `9routerx` starts the gateway in the foreground, so the operator
	// does not have to pick from the interactive menu. Set 9ROUTERX_MENU=1 to
	// restore the old interactive picker.
	if stdinIsTerminal() && os.Getenv("9ROUTERX_MENU") == "1" {
		return runMenu(cCtx)
	}
	return runServer(cCtx)
}

// unknownCommandError turns a missed command dispatch into guidance instead
// of a boot.
func unknownCommandError(args []string) error {
	return fmt.Errorf("unknown command %q — see '%s help'", args[0], binaryName())
}

func runServer(cCtx *cli.Context) error {
	if logPath := os.Getenv("LOG_FILE"); logPath != "" {
		logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
		if err == nil {
			log.SetOutput(logFile)
			defer func() { _ = logFile.Close() }()
		} else {
			log.Printf("[config] warning: cannot open LOG_FILE=%s, using stderr: %v", logPath, err)
		}
	} else if daemon.IsBackgroundProcess() {
		// stderr is the background run log: bound it while this process writes
		// to it, not only at the next start.
		log.SetOutput(daemon.NewRunLogWriter(os.Stderr))
	}

	// Refuse misconfiguration before anything boots. Inside the fx graph these
	// same problems surface as a dependency-building dump that never names the
	// variable (or, for an unparseable .env, do not surface at all: every
	// setting in the file is silently discarded). One line naming the variable
	// and the fix is what an operator copying it into a shell can act on.
	if err := config.ValidateEnvFile(".env"); err != nil {
		return err
	}
	if err := config.LoadConfig().Validate(); err != nil {
		return err
	}

	cliParams := app.NewCLIParams(cCtx)

	// A process started to replace one mid-update can inherit its listening
	// socket, so the port never closes between them. Opt-in, and only where
	// the handoff exists; without it this is the same boot as before.
	var taken *handoff.Taken
	if handoff.Active() {
		exe, exeErr := os.Executable()
		if exeErr != nil {
			log.Printf("[handoff] cannot locate this binary: %v", exeErr)
		} else if t, takeErr := handoff.Take(config.ResolveDataDir(), exe, handoff.Hello{PID: os.Getpid(), Version: updater.CurrentVersion}, 5*time.Second); takeErr != nil {
			log.Printf("[handoff] taking the socket failed, starting fresh: %v", takeErr)
		} else if t != nil {
			taken = t
			handoff.SetServeListener(t.Listener)
		}
	}
	defer handoff.CloseHeld()

	fxApp := fx.New(
		app.AppModule,
		fx.Replace(cliParams),
		app.DefaultFxLogger(),
	)

	startCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := fxApp.Start(startCtx); err != nil {
		return err
	}
	// The gateway serves on the taken socket now; the process before may let
	// go of its copy.
	if taken != nil {
		if ackErr := taken.Ack(); ackErr != nil {
			log.Printf("[handoff] the process before didn't hear the ack: %v", ackErr)
		}
	}

	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)

	// A daemon records its PID so `9routerx stop|status|restart` can find it
	// after the launching terminal is long gone.
	if daemon.IsBackgroundProcess() {
		daemon.RegisterPID()
		defer daemon.UnregisterPID()
	}

	select {
	case <-signals: // ^C or a supervisor's SIGTERM
	case <-shutdown.StopRequested():
		// The dashboard shutdown button and the updater's restart hook both
		// land here. Windows cannot raise SIGTERM on itself, so this request
		// channel is the only portable way to stop this process.
	}

	// A second signal force-quits immediately (e.g. a stream stuck mid-drain).
	go func() {
		<-signals
		_, _ = fmt.Fprintln(os.Stdout, "\n  Force quitting...")
		os.Exit(1)
	}()

	stopCtx, stopCancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer stopCancel()
	stopErr := fxApp.Stop(stopCtx)

	// The listener is closed now, so a restart hook can bind the same port.
	shutdown.RunAfterStop()
	return stopErr
}
