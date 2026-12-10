package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sudabon/webtabinal/internal/config"
	"github.com/sudabon/webtabinal/internal/restore"
	"github.com/sudabon/webtabinal/internal/session"
	"github.com/sudabon/webtabinal/internal/vtscreen"
)

// liveRestoreEnv builds a real session.Manager against an isolated HOME so the
// restore path can be exercised with real PTYs and real shells.
func liveRestoreEnv(t *testing.T, restoreJSON string) (*session.Manager, string) {
	t.Helper()
	if _, err := os.Stat("/bin/bash"); err != nil {
		t.Skipf("/bin/bash is not available: %v", err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	support := filepath.Join(home, "Library", "Application Support", "Tabghostty")
	if err := os.MkdirAll(support, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"shell":"/bin/bash","auth_token":"test","restore":` + restoreJSON + `}`
	if err := os.WriteFile(filepath.Join(support, "config.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	mgr := session.NewManager(store, nil)
	t.Cleanup(mgr.Close)
	return mgr, filepath.Join(support, "restore.json")
}

// waitForOutput polls a session's ring buffer until want shows up.
func waitForOutput(t *testing.T, mgr *session.Manager, id, want string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		s, ok := mgr.Get(id)
		if ok && strings.Contains(string(s.Ring.Bytes()), want) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	s, _ := mgr.Get(id)
	var got string
	if s != nil {
		got = string(s.Ring.Bytes())
	}
	t.Fatalf("session %s never produced %q\noutput:\n%s", id, want, got)
}

// The end-to-end restore path against real shells: tabs come back at their
// recorded directories with their memos, and the resume command actually runs.
// Harmless echo commands stand in for the agent CLIs.
func TestLiveRestoreRecreatesTabsAndRunsTheCommand(t *testing.T) {
	mgr, snapshotPath := liveRestoreEnv(t, `{"enabled":true,"max_sessions":8,"max_age_hours":72,
		"commands":{"claude":"echo WT_RESUMED_CLAUDE","codex":"echo WT_RESUMED_CODEX"}}`)

	root := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	projA, projB := filepath.Join(root, "alpha"), filepath.Join(root, "beta")
	for _, p := range []string{projA, projB} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	snap := restore.Snapshot{UpdatedAt: time.Now(), Sessions: []restore.Entry{
		{Order: 0, Cwd: projA, Memo: "alpha memo", Agent: "claude", SeenAt: time.Now()},
		{Order: 1, Cwd: projB, Memo: "beta memo", Agent: "codex", SeenAt: time.Now()},
	}}
	if err := restore.Save(snapshotPath, snap); err != nil {
		t.Fatal(err)
	}

	cfg := config.RestoreConfig{
		Enabled:     true,
		MaxSessions: 8,
		MaxAgeHours: 72,
		Commands:    map[string]string{"claude": "echo WT_RESUMED_CLAUDE", "codex": "echo WT_RESUMED_CODEX"},
	}
	if got := runRestore(mgr, cfg, snapshotPath, "", nil); got != 2 {
		t.Fatalf("restored = %d, want 2", got)
	}

	list := mgr.List()
	if len(list) != 2 {
		t.Fatalf("sessions = %d, want 2", len(list))
	}
	if list[0].Cwd != projA || list[0].Memo != "alpha memo" {
		t.Fatalf("session 0 = %+v, want cwd %s and its memo", list[0], projA)
	}
	if list[1].Cwd != projB || list[1].Memo != "beta memo" {
		t.Fatalf("session 1 = %+v, want cwd %s and its memo", list[1], projB)
	}

	waitForOutput(t, mgr, list[0].ID, "WT_RESUMED_CLAUDE")
	waitForOutput(t, mgr, list[1].ID, "WT_RESUMED_CODEX")
}

func TestLiveRestoreDisabledCreatesNoSession(t *testing.T) {
	mgr, snapshotPath := liveRestoreEnv(t, `{"enabled":false,"max_sessions":8,"max_age_hours":72}`)

	proj := t.TempDir()
	snap := restore.Snapshot{UpdatedAt: time.Now(), Sessions: []restore.Entry{
		{Order: 0, Cwd: proj, Agent: "claude", SeenAt: time.Now()},
	}}
	if err := restore.Save(snapshotPath, snap); err != nil {
		t.Fatal(err)
	}

	cfg := config.RestoreConfig{Enabled: false, MaxSessions: 8, MaxAgeHours: 72}
	if got := runRestore(mgr, cfg, snapshotPath, "", nil); got != 0 {
		t.Fatalf("restored = %d, want 0", got)
	}
	if list := mgr.List(); len(list) != 0 {
		t.Fatalf("sessions = %+v, want none", list)
	}
	if _, err := os.Stat(snapshotPath); err != nil {
		t.Fatalf("snapshot was removed: %v", err)
	}
}

// The second tab on the same conversation gets the command typed but not run,
// so the shell must stay at its prompt with the text pending.
func TestLiveRestoreStagesTheSecondTabWithoutRunningIt(t *testing.T) {
	mgr, snapshotPath := liveRestoreEnv(t, `{"enabled":true,"max_sessions":8,"max_age_hours":72,
		"commands":{"claude":"echo WT_STAGED"}}`)

	proj := t.TempDir()
	snap := restore.Snapshot{UpdatedAt: time.Now(), Sessions: []restore.Entry{
		{Order: 0, Cwd: proj, Agent: "claude", SeenAt: time.Now()},
		{Order: 1, Cwd: proj, Agent: "claude", SeenAt: time.Now()},
	}}
	if err := restore.Save(snapshotPath, snap); err != nil {
		t.Fatal(err)
	}

	cfg := config.RestoreConfig{
		Enabled: true, MaxSessions: 8, MaxAgeHours: 72,
		Commands: map[string]string{"claude": "echo WT_STAGED"},
	}
	if got := runRestore(mgr, cfg, snapshotPath, "", nil); got != 2 {
		t.Fatalf("restored = %d, want both tabs", got)
	}

	list := mgr.List()
	// The first tab runs it, so its output carries the echoed value on a line of
	// its own; the second only ever echoes the typed characters back.
	waitForOutput(t, mgr, list[0].ID, "WT_STAGED")
	waitForOutput(t, mgr, list[1].ID, "echo WT_STAGED")

	second, ok := mgr.Get(list[1].ID)
	if !ok {
		t.Fatal("second session went away")
	}
	// Give the staged tab the same grace the first needed, then confirm it never
	// executed: a run would leave the output on its own line after the echo.
	time.Sleep(500 * time.Millisecond)
	out := string(second.Ring.Bytes())
	if strings.Count(out, "WT_STAGED") != 1 {
		t.Fatalf("staged tab shows %d occurrences of the command, want only the typed one\noutput:\n%s",
			strings.Count(out, "WT_STAGED"), out)
	}
}

// Tabghostty: restore-all-tabs — against real shells, a shell entry reopens in
// its directory with its memo and mute and nothing typed, between agent tabs.
func TestLiveRestoreReopensAMutedShellTabWithNothingTyped(t *testing.T) {
	mgr, snapshotPath := liveRestoreEnv(t, `{"enabled":true,"max_sessions":8,"max_age_hours":72,
		"shell_tabs":true,"max_shell_tabs":32,"commands":{"claude":"echo WT_RESUMED_CLAUDE"}}`)

	root := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	shellDir, agentDir := filepath.Join(root, "shell"), filepath.Join(root, "agent")
	for _, p := range []string{shellDir, agentDir} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	snap := restore.Snapshot{UpdatedAt: time.Now(), Sessions: []restore.Entry{
		{Order: 0, Cwd: shellDir, Memo: "ビルド", Kind: restore.KindShell, NotificationsMuted: true, SeenAt: time.Now()},
		{Order: 1, Cwd: agentDir, Agent: "claude", Kind: restore.KindAgent, SeenAt: time.Now()},
	}}
	if err := restore.Save(snapshotPath, snap); err != nil {
		t.Fatal(err)
	}

	cfg := config.RestoreConfig{
		Enabled: true, MaxSessions: 8, MaxAgeHours: 72, ShellTabs: true, MaxShellTabs: 32,
		Commands: map[string]string{"claude": "echo WT_RESUMED_CLAUDE"},
	}
	if got := runRestore(mgr, cfg, snapshotPath, "", nil); got != 2 {
		t.Fatalf("restored = %d, want 2", got)
	}

	list := mgr.List()
	if len(list) != 2 {
		t.Fatalf("sessions = %d, want 2", len(list))
	}
	shell, agent := list[0], list[1]
	if shell.Cwd != shellDir || shell.Memo != "ビルド" || !shell.NotificationsMuted {
		t.Fatalf("shell tab = %+v, want cwd %s, its memo and muted", shell, shellDir)
	}
	if agent.Cwd != agentDir || agent.NotificationsMuted {
		t.Fatalf("agent tab = %+v, want cwd %s and not muted", agent, agentDir)
	}

	waitForOutput(t, mgr, agent.ID, "WT_RESUMED_CLAUDE")
	// The agent tab got its command; give the shell tab the same grace and
	// confirm nothing was ever typed into it.
	time.Sleep(500 * time.Millisecond)
	s, ok := mgr.Get(shell.ID)
	if !ok {
		t.Fatal("shell tab went away")
	}
	if out := string(s.Ring.Bytes()); strings.Contains(out, "echo") || strings.Contains(out, "WT_RESUMED") {
		t.Fatalf("shell tab received input, want nothing typed\noutput:\n%s", out)
	}
}

// Tabghostty: restore-scrollback — against real shells, the screens saved at
// shutdown come back above a separator line in the restored tabs, the files go
// away, and an old Claude permission box in a saved screen does not make the
// restored tab blocked (spec session-restore「Restoring a saved screen」「Saved
// content does not change the session」). Only a build whose screen model can
// export (the ghostty tag) saves screens, so the test runs only there.
func TestLiveRestoreFeedsSavedScreensAboveTheSeparator(t *testing.T) {
	if !vtscreen.FinalExportSupported() {
		t.Skip("this build's screen model cannot save screens (build with -tags ghostty)")
	}
	restoreJSON := `{"enabled":true,"scrollback":true,"max_sessions":8,"max_age_hours":72,
		"shell_tabs":true,"max_shell_tabs":32,"commands":{"claude":"echo WT_RESUMED_CLAUDE"}}`
	mgr, snapshotPath := liveRestoreEnv(t, restoreJSON)
	screensDir := filepath.Join(filepath.Dir(snapshotPath), "restore-screens")

	root := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	shellDir, agentDir := filepath.Join(root, "shell"), filepath.Join(root, "agent")
	for _, p := range []string{shellDir, agentDir} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// The previous daemon's tabs: a shell that printed a red line and BUILD OK,
	// and a tab that showed a Claude Code permission box.
	shell, err := mgr.Create(shellDir)
	if err != nil {
		t.Fatal(err)
	}
	agent, err := mgr.Create(agentDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := shell.Write([]byte(`printf '\033[31mRED %s\033[0m\nBUILD %s\n' LINE OK` + "\n")); err != nil {
		t.Fatal(err)
	}
	if err := agent.Write([]byte(`printf 'Do you want to %s?\n\342\235\257 1. Yes\n  2. No\n' proceed` + "\n")); err != nil {
		t.Fatal(err)
	}
	waitForOutput(t, mgr, shell.ID, "BUILD OK")
	waitForOutput(t, mgr, agent.ID, "Do you want to proceed?")

	// The shutdown: the final snapshot, then its tabs' screens.
	cfg := config.RestoreConfig{
		Enabled: true, Scrollback: true, MaxSessions: 8, MaxAgeHours: 72, ShellTabs: true, MaxShellTabs: 32,
		Commands: map[string]string{"claude": "echo WT_RESUMED_CLAUDE"},
	}
	entries := []restore.Entry{
		{Order: 0, Cwd: shellDir, Kind: restore.KindShell, SeenAt: time.Now()},
		{Order: 1, Cwd: agentDir, Agent: "claude", Kind: restore.KindAgent, SeenAt: time.Now()},
	}
	if err := restore.Save(snapshotPath, restore.Snapshot{UpdatedAt: time.Now(), Sessions: entries}); err != nil {
		t.Fatal(err)
	}
	saveScreens(screenSave{Dir: screensDir, Restore: cfg, Exporter: mgr}, []restore.Recorded{
		{Entry: entries[0], SessionID: shell.ID},
		{Entry: entries[1], SessionID: agent.ID},
	})
	mgr.Close()

	if got := mode(t, screensDir); got != 0o700 {
		t.Fatalf("restore-screens mode = %o, want 700", got)
	}
	preambles := make([][]byte, 2)
	for order := range preambles {
		path := filepath.Join(screensDir, fmt.Sprintf("%d.vt", order))
		if got := mode(t, path); got != 0o600 {
			t.Fatalf("%s mode = %o, want 600", path, got)
		}
		content, savedAt, ok, err := restore.LoadScreen(screensDir, order)
		if err != nil || !ok {
			t.Fatalf("saved screen %d: ok %v, err %v", order, ok, err)
		}
		preambles[order] = append(bytes.TrimRight(content, "\r\n"), restore.Separator(savedAt)...)
	}
	if !bytes.Contains(preambles[0], []byte("\x1b[")) || !bytes.Contains(preambles[0], []byte("RED LINE")) {
		t.Fatalf("saved shell screen = %q, want the red line with its style", preambles[0])
	}

	// The next start.
	store, err := config.LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	next := session.NewManager(store, nil)
	t.Cleanup(next.Close)
	if got := runRestore(next, cfg, snapshotPath, screensDir, nil); got != 2 {
		t.Fatalf("restored = %d, want 2", got)
	}
	if _, err := os.Stat(screensDir); !os.IsNotExist(err) {
		t.Fatalf("restore-screens still exists after the restore pass: %v", err)
	}

	list := next.List()
	if len(list) != 2 || list[0].Cwd != shellDir || list[1].Cwd != agentDir {
		t.Fatalf("sessions = %+v, want the shell and agent tabs", list)
	}
	waitForOutput(t, next, list[1].ID, "WT_RESUMED_CLAUDE")
	restoredShell, _ := next.Get(list[0].ID)
	deadline := time.Now().Add(20 * time.Second)
	for !restoredShell.Info().PromptSeen && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !restoredShell.Info().PromptSeen {
		t.Fatalf("the restored shell never showed its prompt:\n%q", restoredShell.Ring.Bytes())
	}

	for i, info := range list {
		s, _ := next.Get(info.ID)
		ring := s.Ring.Bytes()
		if !bytes.HasPrefix(ring, preambles[i]) {
			t.Fatalf("tab %d ring starts %q, want its saved screen and the separator first", i, ring[:min(len(ring), 80)])
		}
		if len(ring) == len(preambles[i]) {
			t.Fatalf("tab %d ring holds only the saved screen, want the new shell's output after it", i)
		}
		lines := s.ScreenSnapshot(vtscreen.SnapshotOptions{}).Lines
		saved, sep, prompt := -1, -1, -1
		for j, line := range lines {
			switch {
			case saved < 0 && (strings.Contains(line, "BUILD OK") || strings.Contains(line, "2. No")):
				saved = j
			case sep < 0 && strings.Contains(line, "のセッションから復元"):
				sep = j
			case sep >= 0 && prompt < 0 && strings.Contains(line, "$"):
				prompt = j
			}
		}
		if saved < 0 || sep <= saved || prompt <= sep {
			t.Fatalf("tab %d screen = %q, want saved lines, then the separator, then the new prompt", i, lines)
		}
	}

	// The saved permission box is above the new prompt, but no agent runs in
	// the tab, so the detector reports none and nothing is blocked.
	time.Sleep(2 * time.Second)
	for _, info := range next.List() {
		if info.AgentState == "blocked" || info.Agent != "" {
			t.Fatalf("restored tab %s = agent %q state %q, want no agent", info.Cwd, info.Agent, info.AgentState)
		}
	}
}

// Tabghostty: restore-tab-size — against real shells, a restored tab is
// created at its recorded size before any resize reaches it, and the recorder
// writes a tab's size into restore.json (spec session-restore「Recording tab
// size」「Restoring at the recorded size」).
func TestLiveRestoreCreatesTabsAtTheRecordedSize(t *testing.T) {
	mgr, snapshotPath := liveRestoreEnv(t, `{"enabled":true,"max_sessions":8,"max_age_hours":72,
		"shell_tabs":true,"max_shell_tabs":32,"commands":{"claude":"stty size"}}`)

	root := t.TempDir()
	shellDir, agentDir := filepath.Join(root, "shell"), filepath.Join(root, "agent")
	for _, p := range []string{shellDir, agentDir} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// The agent's resume command is `stty size`, so what it prints is the size
	// the resume command started at.
	snap := restore.Snapshot{UpdatedAt: time.Now(), Sessions: []restore.Entry{
		{Order: 0, Cwd: shellDir, Kind: restore.KindShell, SeenAt: time.Now(), Cols: 150, Rows: 50},
		{Order: 1, Cwd: agentDir, Agent: "claude", Kind: restore.KindAgent, SeenAt: time.Now(), Cols: 176, Rows: 63},
	}}
	if err := restore.Save(snapshotPath, snap); err != nil {
		t.Fatal(err)
	}

	cfg := config.RestoreConfig{
		Enabled: true, MaxSessions: 8, MaxAgeHours: 72, ShellTabs: true, MaxShellTabs: 32,
		Commands: map[string]string{"claude": "stty size"},
	}
	if got := runRestore(mgr, cfg, snapshotPath, "", nil); got != 2 {
		t.Fatalf("restored = %d, want 2", got)
	}
	list := mgr.List()
	if len(list) != 2 {
		t.Fatalf("sessions = %d, want 2", len(list))
	}

	waitForOutput(t, mgr, list[1].ID, "63 176")
	shell, ok := mgr.Get(list[0].ID)
	if !ok {
		t.Fatal("shell tab went away")
	}
	if err := shell.Write([]byte("stty size\n")); err != nil {
		t.Fatal(err)
	}
	waitForOutput(t, mgr, list[0].ID, "50 150")
}

func TestLiveRestoreRecordsTheResizedTabSize(t *testing.T) {
	mgr, snapshotPath := liveRestoreEnv(t, `{"enabled":true,"max_sessions":8,"max_age_hours":72}`)

	s, err := mgr.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Resize(176, 63); err != nil {
		t.Fatal(err)
	}
	recordOnce(t, snapshotPath, mgr, config.RestoreConfig{})

	data, err := os.ReadFile(snapshotPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"cols": 176`) || !strings.Contains(string(data), `"rows": 63`) {
		t.Fatalf("restore.json = %s, want cols 176 and rows 63", data)
	}
	snap, err := restore.Load(snapshotPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Sessions) != 1 || snap.Sessions[0].Cols != 176 || snap.Sessions[0].Rows != 63 {
		t.Fatalf("sessions = %+v, want one entry at 176x63", snap.Sessions)
	}
}
