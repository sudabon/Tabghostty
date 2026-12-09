package restore

import (
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/sudabon/webtabinal/internal/config"
)

// PlanItem is one session the daemon should recreate.
type PlanItem struct {
	// Kind is KindAgent or KindShell. A shell item has no Agent, no Command and
	// no Autorun, so nothing is typed into it.
	Kind    string
	Order   int
	Cwd     string
	Memo    string
	Agent   string
	Command string
	// NotificationsMuted is the mute the tab is created with.
	NotificationsMuted bool
	// Autorun is false for the second and later items sharing an agent and CWD.
	// `claude --continue` and `codex resume --last` both pick the most recent
	// conversation for the directory, so running two of them would open the same
	// conversation twice; the later tabs get the command staged on their input
	// line instead and the user decides.
	Autorun bool
}

// Skip records an entry the daemon will not restore, with why.
type Skip struct {
	Entry  Entry
	Reason string
}

// Plan is the ordered result of evaluating a snapshot.
type Plan struct {
	Items []PlanItem
	Skips []Skip
}

// PlanOpts carries the inputs a plan needs beyond the snapshot and config.
type PlanOpts struct {
	// Now is the reference time for the age check. Zero means time.Now.
	Now time.Time
	// DirExists reports whether a recorded CWD is still a directory. Nil means
	// a real filesystem check.
	DirExists func(string) bool
}

// BuildPlan decides what to restore from a snapshot. Entries are taken in
// recorded order, agent and shell entries together, so restored tabs keep their
// order across both kinds; every rejected entry lands in Skips with a reason so
// the caller can log it. Restore being disabled yields an empty plan, so a
// caller that forgets to check the flag still creates nothing.
//
// Agent entries are limited by restore.max_sessions and shell entries by
// restore.max_shell_tabs. Each limit counts only the restored entries of its own
// kind, so a skipped entry or one of the other kind never uses a slot.
func BuildPlan(snap Snapshot, cfg config.RestoreConfig, opts PlanOpts) Plan {
	if !cfg.Enabled {
		return Plan{}
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	dirExists := opts.DirExists
	if dirExists == nil {
		dirExists = isDir
	}

	entries := append([]Entry(nil), snap.Sessions...)
	// Recorded order is what the user saw as tab order; sorting on it keeps the
	// plan stable even if the file was edited or written out of order.
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Order < entries[j].Order })

	plan := Plan{}
	skip := func(entry Entry, reason string) {
		plan.Skips = append(plan.Skips, Skip{Entry: entry, Reason: reason})
	}
	agents, shells := 0, 0
	// autorunTaken tracks which agent+directory pairs already have a tab that
	// will execute the command.
	autorunTaken := make(map[string]bool, len(entries))
	for _, entry := range entries {
		switch entry.Kind {
		case "", KindAgent:
			// An entry without a kind is an agent entry, as Load reads it. Argv
			// is not read here: nothing types a recorded command until a trust
			// check for it exists, so every agent entry resumes with the
			// resolved command.
			resolution := ResolveCommand(entry.Agent, cfg.Commands)
			if !resolution.OK {
				skip(entry, resolution.Reason)
				continue
			}
			if reason, ok := placeable(entry, cfg, now, dirExists); !ok {
				skip(entry, reason)
				continue
			}
			if agents >= cfg.MaxSessions {
				skip(entry, fmt.Sprintf("restore limit of %d sessions reached", cfg.MaxSessions))
				continue
			}
			agents++

			key := entry.Agent + "\x00" + entry.Cwd
			autorun := !autorunTaken[key]
			autorunTaken[key] = true
			plan.Items = append(plan.Items, PlanItem{
				Kind:               KindAgent,
				Order:              entry.Order,
				Cwd:                entry.Cwd,
				Memo:               entry.Memo,
				Agent:              entry.Agent,
				Command:            resolution.Command,
				Autorun:            autorun,
				NotificationsMuted: entry.NotificationsMuted,
			})
		case KindShell:
			// The setting comes first: it is the clearest reason to give, and
			// it spares a stat of a directory that will not be used.
			if !cfg.ShellTabs {
				skip(entry, "shell tab restore is turned off (restore.shell_tabs is false)")
				continue
			}
			if reason, ok := placeable(entry, cfg, now, dirExists); !ok {
				skip(entry, reason)
				continue
			}
			if shells >= cfg.MaxShellTabs {
				skip(entry, fmt.Sprintf("restore limit of %d shell tabs reached", cfg.MaxShellTabs))
				continue
			}
			shells++
			plan.Items = append(plan.Items, PlanItem{
				Kind:               KindShell,
				Order:              entry.Order,
				Cwd:                entry.Cwd,
				Memo:               entry.Memo,
				NotificationsMuted: entry.NotificationsMuted,
			})
		default:
			skip(entry, fmt.Sprintf("kind %q is not restored", entry.Kind))
		}
	}
	return plan
}

// placeable checks what agent and shell entries share: the recorded directory
// must still exist — a tab is never opened anywhere else in its place — and the
// entry must be within restore.max_age_hours when that is set.
func placeable(entry Entry, cfg config.RestoreConfig, now time.Time, dirExists func(string) bool) (string, bool) {
	if entry.Cwd == "" || !dirExists(entry.Cwd) {
		return fmt.Sprintf("directory %q no longer exists", entry.Cwd), false
	}
	if cfg.MaxAgeHours > 0 {
		maxAge := time.Duration(cfg.MaxAgeHours) * time.Hour
		if age := now.Sub(entry.SeenAt); age > maxAge {
			return fmt.Sprintf("last seen %s ago, older than the %dh limit", age.Round(time.Minute), cfg.MaxAgeHours), false
		}
	}
	return "", true
}

// Input is what a restored session should receive: the command, plus a newline
// only when it is meant to run.
func (p PlanItem) Input() string {
	if p.Autorun {
		return p.Command + "\n"
	}
	return p.Command
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
