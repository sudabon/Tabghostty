// Package restore persists the tabs a user had open — coding-agent tabs and
// plain shell tabs — and works out what to bring back on the next daemon
// start. It deliberately does not import internal/session: the policy here is
// pure data in, plan out, and the caller owns creating sessions.
package restore

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/sudabon/webtabinal/internal/tabgroup"
)

// Version is the snapshot schema version Save writes. Load reads versions 1
// and 2; a snapshot of any other version is treated as absent rather than as
// an error.
const Version = 2

// KindAgent marks an entry recorded from a coding-agent tab. An entry without
// a kind is read as this kind.
const KindAgent = "agent"

// KindShell marks an entry recorded from any other tab: one with no detected
// agent, or one whose agent has no resume command. It is reopened as a plain
// shell with nothing typed into it, so it carries no agent and no command.
// Adding it did not change Version: earlier readers of version 2 skip a kind
// they do not know. Tabghostty: restore-all-tabs.
const KindShell = "shell"

// Entry describes one recorded tab, an agent tab or a shell tab.
type Entry struct {
	TabGroupID string    `json:"tab_group_id,omitempty"`
	Order      int       `json:"order"`
	Cwd        string    `json:"cwd"`
	Memo       string    `json:"memo"`
	Agent      string    `json:"agent"`
	SeenAt     time.Time `json:"seen_at"`
	// Kind is the kind of tab the entry describes: KindAgent or KindShell.
	Kind string `json:"kind,omitempty"`
	// Argv is a resume command recorded as an argument list. BuildPlan types
	// it into a tab only when it passes the trust rules in force at the
	// restore (PlanOpts.Trust). Tabghostty: add-precise-agent-resume.
	Argv []string `json:"argv,omitempty"`
	// ResumeSource says where Argv was obtained.
	ResumeSource string `json:"resume_source,omitempty"`
	// ResumeFlags are the kept flags of a Claude Code hook record. An entry
	// carries them only with Argv and ResumeSource "hook:claude"; BuildPlan
	// examines them again with the restore.keep_flags in force and types the
	// ones that remain after Argv. Tabghostty: resume-keep-flags design D6.
	ResumeFlags []string `json:"resume_flags,omitempty"`
	// NotificationsMuted is whether the tab's notifications were muted.
	NotificationsMuted bool `json:"notifications_muted,omitempty"`
	// Cols and Rows are the tab's terminal size: the size a client last
	// resized it to, or the size it was created with. Zero means unknown.
	// They are read as int so a hand-edited value out of range cannot make
	// the whole snapshot unreadable; restoring checks the range. Adding them
	// did not change Version. Tabghostty: restore-tab-size design D1.
	Cols int `json:"cols,omitempty"`
	Rows int `json:"rows,omitempty"`
}

// Snapshot is the on-disk form of the recorded session set.
type Snapshot struct {
	TabGroups []tabgroup.Definition `json:"tab_groups,omitempty"`
	Version   int                   `json:"version"`
	UpdatedAt time.Time             `json:"updated_at"`
	Sessions  []Entry               `json:"sessions"`
}

// Save replaces the snapshot at path atomically. It writes a temporary file in
// the same directory and renames it over the target, so a concurrent reader
// sees either the whole previous snapshot or the whole new one.
func Save(path string, snap Snapshot) error {
	snap.Version = Version
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// Same directory as the target, so the rename stays within one filesystem.
	tmp, err := os.CreateTemp(dir, ".restore-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		// A no-op once the rename succeeded; cleans up on every failure path.
		_ = os.Remove(tmpName)
	}()
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// Load reads the snapshot at path. A missing file, unreadable file, unparsable
// JSON, or unknown schema version is not an error the daemon should fail on:
// Load returns an empty snapshot plus a reason the caller can log, so startup
// continues with no restored sessions.
//
// Versions 1 and 2 are both read, so the first start after an update still
// finds the tabs the previous daemon recorded. Whatever version was read, the
// result is in the current shape: every entry has a kind, and Version is the
// current one. Load never rewrites the file; the recorder's first write does.
func Load(path string) (Snapshot, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Snapshot{Version: Version}, fmt.Errorf("no restore snapshot at %s", path)
	}
	if err != nil {
		return Snapshot{Version: Version}, fmt.Errorf("read restore snapshot: %w", err)
	}
	// Decode the optional additions separately. Bad group data must never
	// make the underlying session records unreadable.
	var disk struct {
		Snapshot
		TabGroups json.RawMessage `json:"tab_groups"`
		Sessions  []struct {
			Entry
			TabGroupID json.RawMessage `json:"tab_group_id"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(data, &disk); err != nil {
		return Snapshot{Version: Version}, fmt.Errorf("parse restore snapshot %s: %w", path, err)
	}
	snap := disk.Snapshot
	if disk.Sessions != nil {
		snap.Sessions = make([]Entry, len(disk.Sessions))
		for i, item := range disk.Sessions {
			snap.Sessions[i] = item.Entry
		}
	}
	switch snap.Version {
	case 1:
		// Version 1 recorded agent tabs only and had none of the later keys.
		// Any found here were added by hand; argv in particular can be typed
		// into a tab, so it must not ride in on an old file.
		for i := range snap.Sessions {
			e := &snap.Sessions[i]
			e.Kind = KindAgent
			e.Argv = nil
			e.ResumeSource = ""
			e.ResumeFlags = nil
			e.NotificationsMuted = false
			// Tabghostty: restore-tab-size design D1.
			e.Cols = 0
			e.Rows = 0
		}
	case 2:
		snap.TabGroups = validGroups(disk.TabGroups)
		known := make(map[string]bool, len(snap.TabGroups))
		for _, g := range snap.TabGroups {
			known[g.ID] = true
		}
		for i := range snap.Sessions {
			var id string
			if json.Unmarshal(disk.Sessions[i].TabGroupID, &id) == nil {
				if id = tabgroup.CanonicalID(id); known[id] {
					snap.Sessions[i].TabGroupID = id
				}
			}
			if snap.Sessions[i].Kind == "" {
				snap.Sessions[i].Kind = KindAgent
			}
		}
	default:
		return Snapshot{Version: Version}, fmt.Errorf("restore snapshot %s has unsupported version %d (reads 1 and 2)", path, snap.Version)
	}
	snap.Version = Version
	return snap, nil
}

// Even a malformed second definition makes its ID ambiguous.
func validGroups(raw json.RawMessage) []tabgroup.Definition {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return nil
	}
	var candidates []tabgroup.Definition
	counts := make(map[string]int)
	for _, item := range items {
		var d tabgroup.Definition
		err := json.Unmarshal(item, &d)
		g, ok := d.Normalize()
		counts[g.ID]++
		if err == nil && ok {
			candidates = append(candidates, g)
		}
	}
	var out []tabgroup.Definition
	for _, g := range candidates {
		if counts[g.ID] == 1 {
			out = append(out, g)
		}
	}
	return out
}
