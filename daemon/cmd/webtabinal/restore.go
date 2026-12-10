package main

import (
	"log"
	"strings"

	"github.com/sudabon/webtabinal/internal/config"
	"github.com/sudabon/webtabinal/internal/restore"
	"github.com/sudabon/webtabinal/internal/resume"
	"github.com/sudabon/webtabinal/internal/session"
)

// restoreSessions is the slice of session.Manager a restore pass needs. Keeping
// it narrow lets the startup path be tested without a PTY or an HTTP server.
type restoreSessions interface {
	List() []session.Info
	CreateRestored(cwd, memo string, notificationsMuted bool) (*session.Session, error)
	SendWhenReady(s *session.Session, input string)
	// ResumeRecord is the session's resume record, which the listing never
	// carries. Tabghostty: add-precise-agent-resume.
	ResumeRecord(id string) (resume.Record, bool)
}

// observedFrom maps a live session listing onto what the recorder persists.
// Manager.List already fills Agent in through its detector; the resume record
// is not in the listing, so records looks it up by session ID (nil records
// none).
func observedFrom(list []session.Info, records func(id string) (resume.Record, bool)) []restore.Observed {
	out := make([]restore.Observed, 0, len(list))
	for _, info := range list {
		o := restore.Observed{
			Order:              info.Order,
			Cwd:                info.Cwd,
			Memo:               info.Memo,
			Agent:              info.Agent,
			NotificationsMuted: info.NotificationsMuted,
			Exited:             info.State == session.StateExited,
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
func runRestore(mgr restoreSessions, cfg config.RestoreConfig, path string, logger *log.Logger) int {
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

	agents, shells := 0, 0
	for _, item := range plan.Items {
		// The mute is set before the resume command is typed, so an agent that
		// asks for input straight away raises no banner on a muted tab.
		s, err := mgr.CreateRestored(item.Cwd, item.Memo, item.NotificationsMuted)
		if err != nil {
			logf(logger, "restore: create session at %s: %v", item.Cwd, err)
			continue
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
	created := agents + shells
	if created > 0 || len(plan.Skips) > 0 {
		logf(logger, "restore: restored %d tab(s) (%d agent, %d shell), skipped %d", created, agents, shells, len(plan.Skips))
	}
	return created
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
