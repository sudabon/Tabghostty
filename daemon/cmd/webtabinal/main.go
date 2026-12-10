package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/sudabon/webtabinal/internal/config"
	"github.com/sudabon/webtabinal/internal/imagedrop"
	"github.com/sudabon/webtabinal/internal/integration"
	"github.com/sudabon/webtabinal/internal/launchd"
	"github.com/sudabon/webtabinal/internal/logging"
	"github.com/sudabon/webtabinal/internal/paths"
	"github.com/sudabon/webtabinal/internal/restore"
	"github.com/sudabon/webtabinal/internal/resume"
	"github.com/sudabon/webtabinal/internal/server"
	"github.com/sudabon/webtabinal/internal/session"
	"github.com/sudabon/webtabinal/internal/static"
	"github.com/sudabon/webtabinal/internal/vtscreen"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "serve":
		if err := runServe(); err != nil {
			fmt.Fprintf(os.Stderr, "serve error: %v\n", err)
			os.Exit(1)
		}
	case "state":
		opts, err := parseStateArgs(os.Args[2:])
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			os.Exit(2)
		}
		cfg, err := config.LoadOrCreate()
		if err != nil {
			fatal(err)
		}
		os.Exit(runStateSnapshot(os.Stdout, os.Stderr, cfg, nil, opts))
	case "notify":
		opts, err := parseNotifyArgs(os.Args[2:], sessionFromEnv(os.Getenv))
		if err != nil {
			// Exit 1, never 2: a stop hook exiting 2 blocks the agent's turn,
			// and a mistyped flag must not wedge an agent.
			fmt.Fprintf(os.Stderr, "%v\n", err)
			os.Exit(1)
		}
		cfg, err := config.LoadOrCreate()
		if err != nil {
			os.Exit(0)
		}
		os.Exit(runNotify(os.Stdout, os.Stderr, cfg, nil, opts))
	case "resume-report":
		// Tabghostty: add-precise-agent-resume. A SessionStart hook: exit 0
		// whatever happens, and never write to standard output.
		cfg, err := config.LoadOrCreate()
		if err != nil {
			os.Exit(0)
		}
		os.Exit(runResumeReport(os.Stdin, os.Stderr, cfg, nil, os.Args[2:], os.Getenv))
	case "hooks":
		os.Exit(runHooksPrint(os.Stdout, os.Stderr, os.Args[2:], resolvedExecutable()))
	// Tabghostty: add-automation-cli (automation.go and one file per subcommand).
	case "ls", "new", "send", "capture", "wait", "events", "focus":
		os.Exit(runAutomation(os.Args[1], os.Args[2:]))
	case "skill":
		os.Exit(runSkill(os.Stdout, os.Stderr, os.Args[2:], resolvedExecutable(), os.UserHomeDir))
	case "install":
		bin := resolvedExecutable()
		if bin == "" {
			fatal(errors.New("cannot determine this binary's path"))
		}
		if err := launchd.Install(bin); err != nil {
			fatal(err)
		}
		fmt.Println("installed LaunchAgent", launchd.Label)
	case "uninstall":
		if err := launchd.Uninstall(); err != nil {
			fatal(err)
		}
		fmt.Println("uninstalled LaunchAgent")
	case "status":
		st, err := launchd.Status()
		if err != nil {
			fatal(err)
		}
		fmt.Println(st)
		cfg, err := config.LoadOrCreate()
		if err == nil {
			fmt.Printf("url: http://127.0.0.1:%d\n", cfg.Get().Port)
		}
	case "open":
		cfg, err := config.LoadOrCreate()
		if err != nil {
			fatal(err)
		}
		url := fmt.Sprintf("http://127.0.0.1:%d", cfg.Get().Port)
		var cmd *exec.Cmd
		if runtime.GOOS == "darwin" {
			cmd = exec.Command("open", url)
		} else {
			cmd = exec.Command("xdg-open", url)
		}
		if err := cmd.Start(); err != nil {
			fatal(err)
		}
		fmt.Println(url)
	default:
		usage()
		os.Exit(2)
	}
}

func runServe() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger, err := logging.Setup()
	if err != nil {
		return err
	}
	cfg, err := config.LoadOrCreate()
	if err != nil {
		return err
	}
	if err := integration.Write(); err != nil {
		return err
	}
	if integPath, err := paths.IntegrationPath(); err == nil {
		logger.Printf("zsh integration written to %s", integPath)
	}
	if bashPath, err := paths.BashIntegrationPath(); err == nil {
		logger.Printf("bash integration written to %s", bashPath)
	}

	// Tabghostty: add-precise-agent-resume. A trust rule config.json gets
	// wrong is logged and matches nothing; the daemon still starts.
	_, problems := resume.BuildRules(cfg.Get().Restore)
	for _, p := range problems {
		logger.Printf("restore.trust: %v", p)
	}
	// Tabghostty: resume-keep-flags. Likewise an invalid keep_flags entry.
	logKeepFlagProblems(cfg.Get().Restore.KeepFlags, logger)

	mgr := session.NewManager(cfg, logger)
	// One deferred call keeps the shutdown order: the recorder's last
	// comparison runs while the sessions (and their resume records) are still
	// alive, then the sessions close. It also runs when an early return comes
	// before the recorder exists. Tabghostty: add-precise-agent-resume design D14.
	var recorder *restore.Recorder
	defer func() { stopRestoreAndSessions(recorder, mgr) }()

	restorePath, err := paths.RestorePath()
	if err != nil {
		return err
	}
	screensDir, err := paths.RestoreScreensDir()
	if err != nil {
		return err
	}
	// Before the server starts listening, so a client that attaches straight
	// away already sees the restored tabs.
	runRestore(mgr, cfg.Get().Restore, restorePath, screensDir, logger)
	// Tabghostty: restore-scrollback design D1, D4. Final runs inside
	// recorder.Stop, so the screens are saved before mgr.Close ends the
	// sessions; the deferred order above is unchanged.
	var exporter screenExporter
	if vtscreen.FinalExportSupported() {
		exporter = mgr
	}
	recorder = restore.StartRecorder(restore.RecorderOpts{
		Path:      restorePath,
		Observe:   func() []restore.Observed { return observedFrom(mgr.List(), mgr.ResumeRecord) },
		Overrides: func() map[string]string { return cfg.Get().Restore.Commands },
		Logger:    logger,
		Final: func(recorded []restore.Recorded) {
			saveScreens(screenSave{Dir: screensDir, Restore: cfg.Get().Restore, Exporter: exporter, Logger: logger}, recorded)
		},
	})

	hub := server.NewHub(mgr, cfg, logger)
	srv := server.New(cfg, logger, hub, static.Handler())
	if dir, err := paths.ImagesDir(); err != nil {
		logger.Printf("warning: pasted images disabled: %v", err)
	} else {
		images := imagedrop.New(dir)
		// Sweep once at boot so a daemon that ran for weeks does not wait for
		// the next paste to drop images nobody will look at again.
		if removed, err := images.Prune(); err != nil {
			logger.Printf("warning: image prune: %v", err)
		} else if removed > 0 {
			logger.Printf("pruned %d stale pasted image(s) from %s", removed, dir)
		}
		srv.SetImageStore(images)
	}
	if err := srv.Run(ctx); err != nil {
		if errors.Is(err, server.ErrAlreadyRunning) {
			return nil
		}
		return err
	}
	return nil
}

// stopRestoreAndSessions writes the final snapshot and then closes the
// sessions, in that order (tested in shutdown_test.go). A nil recorder only
// closes the sessions.
func stopRestoreAndSessions(recorder interface{ Stop() }, mgr interface{ Close() }) {
	if recorder != nil {
		recorder.Stop()
	}
	mgr.Close()
}

func usage() {
	writeUsage(os.Stderr)
}

func writeUsage(w io.Writer) {
	fmt.Fprintf(w, "usage: %s <serve|install|uninstall|status|open|state|notify|resume-report|hooks|ls|new|send|capture|wait|events|focus|skill>\n", paths.CLIName)
	fmt.Fprintf(w, "       %s state snapshot <session-id> [--lines N] [--buffer active|primary|alternate] [--json]\n", paths.CLIName)
	fmt.Fprintf(w, "       %s\n", notifyUsage())
	fmt.Fprintf(w, "       %s\n", resumeReportUsage())
	fmt.Fprintf(w, "       %s\n", hooksUsage())
	fmt.Fprintf(w, "       %s\n", skillUsage())
	// Tabghostty: add-automation-cli.
	fmt.Fprintf(w, "\nautomation (TARGET: self, a session ID or a prefix of 4+ characters, a memo, or a position from 1):\n")
	for _, name := range automationCommands {
		fmt.Fprintf(w, "  %s\n", strings.TrimPrefix(automationUsage(name), "usage: "))
	}
	fmt.Fprintf(w, "exit codes: 0 success, 1 failure or timeout, 2 usage error, 3 no such tab or ambiguous, 4 daemon not reachable;\n")
	fmt.Fprintf(w, "            new --wait and wait --until command-exit exit with the command's code\n")
}

// resolvedExecutable is this binary's real path, used wherever a pasted or
// installed configuration must keep pointing at it. Empty if it cannot be told.
func resolvedExecutable() string {
	bin, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(bin); err == nil {
		return resolved
	}
	return bin
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "%v\n", err)
	os.Exit(1)
}
