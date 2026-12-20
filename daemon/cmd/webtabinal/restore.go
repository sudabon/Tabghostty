package main

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/sudabon/webtabinal/internal/config"
	"github.com/sudabon/webtabinal/internal/restore"
	"github.com/sudabon/webtabinal/internal/resume"
	"github.com/sudabon/webtabinal/internal/session"
	"github.com/sudabon/webtabinal/internal/tabgroup"
)

// restoreSessions is the slice of session.Manager a restore pass needs. Keeping
// it narrow lets the startup path be tested without a PTY or an HTTP server.
type restoreSessions interface {
	List() []session.Info
	ListWithLayout() ([]session.Info, session.Layout)
	RestoreGroups([]tabgroup.Definition, map[string]string)
	// CreateRestored's preamble is the tab's saved screen, or nil.
	// Tabghostty: restore-scrollback. Its size is the size to create the tab
	// at, the zero Size for the default. Tabghostty: restore-tab-size.
	CreateRestored(cwd, memo string, notificationsMuted bool, preamble []byte, size session.Size) (*session.Session, error)
	SendWhenReady(s *session.Session, input string)
	// ResumeRecord is the session's resume record, which the listing never
	// carries. Tabghostty: add-precise-agent-resume.
	ResumeRecord(id string) (resume.Record, bool)
}

func observeLayout(mgr restoreSessions) restore.Observation {
	list, layout := mgr.ListWithLayout()
	view := restore.Observation{Sessions: observedFrom(list, mgr.ResumeRecord)}
	membership := make(map[string]string)
	for _, g := range layout.Groups {
		view.Groups = append(view.Groups, g.Definition)
		for _, id := range g.Members {
			membership[id] = g.ID
		}
	}
	for i, o := range view.Sessions {
		view.Sessions[i].TabGroupID = membership[o.ID]
	}
	return view
}

// observedFrom maps a live session listing onto what the recorder persists.
// Manager.List already fills Agent in through its detector; the resume record
// is not in the listing, so records looks it up by session ID (nil records
// none).
func observedFrom(list []session.Info, records func(id string) (resume.Record, bool)) []restore.Observed {
	out := make([]restore.Observed, 0, len(list))
	for _, info := range list {
		o := restore.Observed{
			ID:                 info.ID, // Tabghostty: restore-scrollback
			Order:              info.Order,
			Cwd:                info.Cwd,
			Memo:               info.Memo,
			Agent:              info.Agent,
			NotificationsMuted: info.NotificationsMuted,
			Exited:             info.State == session.StateExited,
			// Tabghostty: restore-tab-size design D2.
			Cols: int(info.Cols),
			Rows: int(info.Rows),
		}
		if records != nil {
			if r, ok := records(info.ID); ok {
				o.Argv = r.Argv
				o.ResumeSource = r.Source
				o.Flags = r.Flags // Tabghostty: resume-keep-flags
			}
		}
		out = append(out, o)
	}
	return out
}

// runRestore recreates the tabs recorded in the snapshot at path, agent and
// shell tabs in their recorded order, and returns how many it created. It never
// fails startup: an unusable snapshot is logged and treated as empty. The
// snapshot is only read, never removed, so turning restore off does not throw
// the recorded set away.
//
// With restore.scrollback on, a tab whose screen was saved in screensDir at the
// last shutdown starts with that screen and a separator line above its new
// shell. Whatever happens, screensDir is removed before runRestore returns, so
// no saved screen outlives the restore pass; an empty screensDir means there
// are none. Tabghostty: restore-scrollback design D6.
func runRestore(mgr restoreSessions, cfg config.RestoreConfig, path, screensDir string, logger *log.Logger) int {
	defer discardSavedScreens(screensDir, cfg, logger)
	if !cfg.Enabled {
		logf(logger, "restore: disabled, leaving %s untouched", path)
		return 0
	}
	if existing := len(mgr.List()); existing > 0 {
		logf(logger, "restore: skipped, %d session(s) already exist", existing)
		return 0
	}

	snap, err := restore.Load(path)
	if err != nil {
		// Load returns an empty snapshot alongside the reason, so continuing
		// here simply restores nothing.
		logf(logger, "restore: %v", err)
	}

	// The trust rules in force now decide whether a recorded command is typed.
	// Rules config.json gets wrong are logged once at startup (runServe).
	rules, _ := resume.BuildRules(cfg)
	// Likewise the restore.keep_flags in force decide which recorded flags
	// are typed; entries config.json gets wrong are logged at startup
	// (logKeepFlagProblems). Tabghostty: resume-keep-flags design D6.
	allow, _ := resume.ParseAllow(cfg.KeepFlags)
	plan := restore.BuildPlan(snap, cfg, restore.PlanOpts{Trust: rules, KeepFlags: allow})
	for _, skip := range plan.Skips {
		if skip.Entry.Kind == restore.KindShell {
			logf(logger, "restore: skipped %s (shell): %s", skip.Entry.Cwd, skip.Reason)
			continue
		}
		logf(logger, "restore: skipped %s (agent %s): %s", skip.Entry.Cwd, skip.Entry.Agent, skip.Reason)
	}

	membership := make(map[string]string)
	agents, shells := 0, 0
	for _, item := range plan.Items {
		var preamble []byte
		if cfg.Scrollback {
			preamble = savedScreen(screensDir, item.Order, logger)
		}
		// The mute is set before the resume command is typed, so an agent that
		// asks for input straight away raises no banner on a muted tab. The
		// tab is created at its recorded size, so the resume command starts
		// at the size the app will resize it to; a size that is missing or out
		// of range gives the default. Tabghostty: restore-tab-size design D3.
		size := session.RestoreSize(item.Cols, item.Rows)
		s, err := mgr.CreateRestored(item.Cwd, item.Memo, item.NotificationsMuted, preamble, size)
		if err != nil {
			logf(logger, "restore: create session at %s: %v", item.Cwd, err)
			continue
		}
		if item.TabGroupID != "" {
			membership[s.ID] = item.TabGroupID
		}
		if preamble != nil {
			what := item.Agent
			if item.Kind == restore.KindShell {
				what = "shell tab"
			}
			logf(logger, "restore: %s at %s restored %d bytes of saved screen", what, item.Cwd, len(preamble))
		}
		if item.Kind == restore.KindShell {
			// A shell tab reopens with nothing typed into it: whatever it was
			// running is not recorded.
			shells++
			logf(logger, "restore: shell tab at %s reopened", item.Cwd)
			continue
		}
		mgr.SendWhenReady(s, item.Input())
		agents++
		if item.ArgvRejected != "" {
			logf(logger, "restore: %s at %s: recorded resume command is not trusted (%s), using the resume command instead", item.Agent, item.Cwd, item.ArgvRejected)
		}
		if item.FromArgv {
			// The recorded command can hold a conversation ID or other
			// secrets, so it is never logged; of its kept flags only the
			// names are.
			with := ""
			if len(item.KeptFlags) > 0 {
				with = " with kept flags " + strings.Join(item.KeptFlags, ", ")
			}
			if item.Autorun {
				logf(logger, "restore: %s at %s runs its recorded resume command%s", item.Agent, item.Cwd, with)
			} else {
				logf(logger, "restore: %s at %s staged its recorded resume command without running it%s", item.Agent, item.Cwd, with)
			}
			logDroppedFlags(logger, item)
			continue
		}
		if item.Autorun {
			logf(logger, "restore: %s at %s runs %q", item.Agent, item.Cwd, item.Command)
		} else {
			// Two tabs on the same conversation would resume it twice, so the
			// later ones are staged for the user to run.
			logf(logger, "restore: %s at %s staged %q without running it", item.Agent, item.Cwd, item.Command)
		}
	}
	// No clients are accepted until runRestore returns. Only successful
	// creations have an ID here, regardless of skipped or failed entries.
	mgr.RestoreGroups(snap.TabGroups, membership)
	created := agents + shells
	if created > 0 || len(plan.Skips) > 0 {
		logf(logger, "restore: restored %d tab(s) (%d agent, %d shell), skipped %d", created, agents, shells, len(plan.Skips))
	}
	return created
}

// savedScreen returns what a restored tab at order starts with: its saved
// screen, trimmed to the size limit and without its last line break, then the
// separator line. nil means the tab has no saved screen. Tabghostty:
// restore-scrollback design D6.
func savedScreen(dir string, order int, logger *log.Logger) []byte {
	content, savedAt, ok, err := restore.LoadScreen(dir, order)
	if err != nil {
		logf(logger, "restore: saved screen of tab %d: %v", order, err)
		return nil
	}
	if !ok {
		return nil
	}
	// A file over the limit can only have been put there by hand; it is
	// trimmed the way a saved screen is.
	content = bytes.TrimRight(restore.TrimScreen(content, restore.MaxScreenBytes), "\r\n")
	return append(content, restore.Separator(savedAt)...)
}

// discardSavedScreens removes the saved screens after the restore pass,
// whether or not they were used. Tabghostty: restore-scrollback design D6.
func discardSavedScreens(dir string, cfg config.RestoreConfig, logger *log.Logger) {
	if dir == "" {
		return
	}
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return
	}
	if !cfg.Scrollback {
		logf(logger, "restore: restore.scrollback is false, discarding saved screens")
	}
	if err := restore.RemoveScreens(dir); err != nil {
		logf(logger, "restore: remove saved screens: %v", err)
		return
	}
	logf(logger, "restore: removed saved screens in %s", dir)
}

// ScreenSaveTimeout bounds saving the tabs' screens at shutdown, leaving most
// of launchd's stop timeout to closing the sessions. Tabghostty:
// restore-scrollback design A2.
const ScreenSaveTimeout = 3 * time.Second

// screenExporter writes a session's screen out at shutdown (session.Manager).
type screenExporter interface {
	ExportFinalScreen(id string) ([]byte, error)
}

// screenSave is what saveScreens works with.
type screenSave struct {
	// Dir is where the screens are saved (paths.RestoreScreensDir).
	Dir string
	// Restore is the restore configuration in force at shutdown.
	Restore config.RestoreConfig
	// Exporter is nil when this build cannot write screens out.
	Exporter screenExporter
	// Timeout defaults to ScreenSaveTimeout and Now to time.Now.
	Timeout time.Duration
	Now     func() time.Time
	Logger  *log.Logger
}

// saveScreens saves the screen of each tab in the final snapshot, as the
// recorder's Final at a graceful shutdown, while the sessions are still alive.
// The previous screens are removed first. Nothing is saved unless both
// restore.enabled and restore.scrollback are on, a shell tab's screen is not
// saved while restore.shell_tabs is off, and tabs not reached within the time
// limit are logged and skipped. Each screen comes from the session its entry
// was made from, by ID: a tab closed after the final comparison renumbers the
// tabs after it. Tabghostty: restore-scrollback design D4.
func saveScreens(o screenSave, recorded []restore.Recorded) {
	if err := restore.RemoveScreens(o.Dir); err != nil {
		logf(o.Logger, "restore: remove previous saved screens: %v", err)
	}
	if o.Dir == "" || !o.Restore.Enabled || !o.Restore.Scrollback {
		return
	}
	if o.Exporter == nil {
		logf(o.Logger, "restore: restore.scrollback is on, but this build cannot save screens (no libghostty terminal)")
		return
	}
	now, timeout := o.Now, o.Timeout
	if now == nil {
		now = time.Now
	}
	if timeout <= 0 {
		timeout = ScreenSaveTimeout
	}
	todo := make([]restore.Recorded, 0, len(recorded))
	for _, r := range recorded {
		if r.Kind == restore.KindShell && !o.Restore.ShellTabs {
			continue
		}
		todo = append(todo, r)
	}
	if len(todo) == 0 {
		return
	}
	if err := restore.PrepareScreens(o.Dir); err != nil {
		logf(o.Logger, "restore: save screens: %v", err)
		return
	}
	// One export cannot be cut short, so the limit is checked before each.
	deadline := now().Add(timeout)
	saved := 0
	for i, r := range todo {
		if !now().Before(deadline) {
			logf(o.Logger, "restore: saving screens took longer than %v; not saved: %s", timeout, describeTabs(todo[i:]))
			break
		}
		content, err := o.Exporter.ExportFinalScreen(r.SessionID)
		if err != nil {
			logf(o.Logger, "restore: screen of tab %d at %s not saved: %v", r.Order, r.Cwd, err)
			continue
		}
		if err := restore.WriteScreen(o.Dir, r.Order, restore.TrimScreen(content, restore.MaxScreenBytes)); err != nil {
			logf(o.Logger, "restore: screen of tab %d at %s not saved: %v", r.Order, r.Cwd, err)
			continue
		}
		saved++
	}
	logf(o.Logger, "restore: saved the screens of %d tab(s) in %s", saved, o.Dir)
}

// describeTabs names tabs by order and working directory.
func describeTabs(tabs []restore.Recorded) string {
	names := make([]string, len(tabs))
	for i, r := range tabs {
		names[i] = fmt.Sprintf("%d (%s)", r.Order, r.Cwd)
	}
	return strings.Join(names, ", ")
}

func logf(logger *log.Logger, format string, args ...any) {
	if logger != nil {
		logger.Printf(format, args...)
	}
}

// logDroppedFlags says that recorded flags were not typed, with how many
// elements and the known flag names among them, never a value. Tabghostty:
// resume-keep-flags design D6.
func logDroppedFlags(logger *log.Logger, item restore.PlanItem) {
	if item.DroppedFlags == 0 {
		return
	}
	why := "not kept by restore.keep_flags"
	if item.FlagsTooLong {
		why = "the line would be too long"
	}
	names := ""
	if len(item.DroppedFlagNames) > 0 {
		names = " (" + strings.Join(item.DroppedFlagNames, ", ") + ")"
	}
	logf(logger, "restore: %s at %s: dropped %d recorded flag element(s)%s: %s", item.Agent, item.Cwd, item.DroppedFlags, names, why)
}

// logKeepFlagProblems logs, once at startup, each restore.keep_flags entry
// config.json gets wrong; it is ignored and the others still apply.
// Tabghostty: resume-keep-flags design D5.
func logKeepFlagProblems(entries []string, logger *log.Logger) {
	_, problems := resume.ParseAllow(entries)
	for _, p := range problems {
		logf(logger, "restore.keep_flags: %v", p)
	}
}
