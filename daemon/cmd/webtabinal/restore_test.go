package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sudabon/webtabinal/internal/config"
	"github.com/sudabon/webtabinal/internal/restore"
	"github.com/sudabon/webtabinal/internal/resume"
	"github.com/sudabon/webtabinal/internal/session"
)

// fakeManager stands in for session.Manager. CreateRestored records the request
// and hands back a nil session, which is all SendWhenReady needs here.
type fakeManager struct {
	live    []session.Info
	created []created
	sent    []string
	failAt  map[string]error
	// records are the resume records by session ID.
	records map[string]resume.Record
}

type created struct {
	cwd   string
	memo  string
	muted bool
}

func (f *fakeManager) List() []session.Info { return f.live }

func (f *fakeManager) CreateRestored(cwd, memo string, muted bool) (*session.Session, error) {
	if err := f.failAt[cwd]; err != nil {
		return nil, err
	}
	f.created = append(f.created, created{cwd: cwd, memo: memo, muted: muted})
	// Mirror the real manager: a created session joins the live listing.
	f.live = append(f.live, session.Info{
		ID:                 fmt.Sprintf("s%d", len(f.live)),
		Order:              len(f.live),
		Cwd:                cwd,
		Memo:               memo,
		NotificationsMuted: muted,
		State:              session.StateStarting,
	})
	return nil, nil
}

func (f *fakeManager) SendWhenReady(_ *session.Session, input string) {
	f.sent = append(f.sent, input)
}

func (f *fakeManager) ResumeRecord(id string) (resume.Record, bool) {
	r, ok := f.records[id]
	return r, ok
}

// setRecord gives the live session at cwd a resume record.
func (f *fakeManager) setRecord(cwd string, argv []string, source string) {
	for _, info := range f.live {
		if info.Cwd == cwd {
			if f.records == nil {
				f.records = map[string]resume.Record{}
			}
			f.records[info.ID] = resume.Record{Argv: argv, Cwd: cwd, Source: source}
		}
	}
}

// setAgent marks a live session as running an agent, as the detector would.
func (f *fakeManager) setAgent(cwd, agent string) {
	for i := range f.live {
		if f.live[i].Cwd == cwd {
			f.live[i].Agent = agent
		}
	}
}

func restoreConfig() config.RestoreConfig {
	return config.RestoreConfig{
		Enabled: true, Commands: map[string]string{}, MaxSessions: 8, MaxAgeHours: 72,
		ShellTabs: true, MaxShellTabs: 32,
	}
}

// makeDirs creates each directory under dir and returns their paths.
func makeDirs(t *testing.T, dir string, names ...string) []string {
	t.Helper()
	out := make([]string, 0, len(names))
	for _, name := range names {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

func sameCreated(got, want []created) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func writeSnapshot(t *testing.T, dir string, entries ...restore.Entry) string {
	t.Helper()
	path := filepath.Join(dir, "restore.json")
	if err := restore.Save(path, restore.Snapshot{UpdatedAt: time.Now(), Sessions: entries}); err != nil {
		t.Fatal(err)
	}
	return path
}

func testLogger() (*log.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return log.New(&buf, "", 0), &buf
}

func TestRunRestoreRecreatesTabsInOrder(t *testing.T) {
	dir := t.TempDir()
	projA, projB := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	for _, p := range []string{projA, projB} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	path := writeSnapshot(t, dir,
		restore.Entry{Order: 1, Cwd: projB, Memo: "second", Agent: "codex", SeenAt: time.Now()},
		restore.Entry{Order: 0, Cwd: projA, Memo: "first", Agent: "claude", SeenAt: time.Now()},
	)
	mgr := &fakeManager{}
	logger, _ := testLogger()

	got := runRestore(mgr, restoreConfig(), path, logger)

	if got != 2 {
		t.Fatalf("restored = %d, want 2", got)
	}
	want := []created{{cwd: projA, memo: "first"}, {cwd: projB, memo: "second"}}
	if len(mgr.created) != 2 || mgr.created[0] != want[0] || mgr.created[1] != want[1] {
		t.Fatalf("created = %+v, want %+v", mgr.created, want)
	}
	wantSent := []string{"claude --continue\n", "codex resume --last\n"}
	if strings.Join(mgr.sent, "|") != strings.Join(wantSent, "|") {
		t.Fatalf("sent = %q, want %q", mgr.sent, wantSent)
	}
}

func TestRunRestoreDisabledCreatesNothingAndKeepsTheSnapshot(t *testing.T) {
	dir := t.TempDir()
	proj := filepath.Join(dir, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	path := writeSnapshot(t, dir, restore.Entry{Cwd: proj, Agent: "claude", SeenAt: time.Now()})
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg := restoreConfig()
	cfg.Enabled = false
	mgr := &fakeManager{}
	logger, logs := testLogger()

	got := runRestore(mgr, cfg, path, logger)

	if got != 0 || len(mgr.created) != 0 {
		t.Fatalf("created %d session(s), want none when restore is disabled", len(mgr.created))
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("snapshot was removed: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("snapshot content changed while restore was disabled")
	}
	if !strings.Contains(logs.String(), "disabled") {
		t.Fatalf("log = %q, want it to note restore is disabled", logs.String())
	}
}

func TestRunRestoreSkippedWhenSessionsAlreadyExist(t *testing.T) {
	dir := t.TempDir()
	proj := filepath.Join(dir, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	path := writeSnapshot(t, dir, restore.Entry{Cwd: proj, Agent: "claude", SeenAt: time.Now()})
	mgr := &fakeManager{live: []session.Info{{Cwd: "/somewhere"}}}
	logger, logs := testLogger()

	if got := runRestore(mgr, restoreConfig(), path, logger); got != 0 {
		t.Fatalf("restored = %d, want 0 when sessions already exist", got)
	}
	if len(mgr.created) != 0 {
		t.Fatalf("created = %+v, want none", mgr.created)
	}
	if !strings.Contains(logs.String(), "already exist") {
		t.Fatalf("log = %q, want it to say why restore was skipped", logs.String())
	}
}

func TestRunRestoreContinuesWithACorruptSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restore.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr := &fakeManager{}
	logger, logs := testLogger()

	got := runRestore(mgr, restoreConfig(), path, logger)

	if got != 0 || len(mgr.created) != 0 {
		t.Fatalf("created = %+v, want none from a corrupt snapshot", mgr.created)
	}
	if !strings.Contains(logs.String(), "parse restore snapshot") {
		t.Fatalf("log = %q, want the parse failure recorded", logs.String())
	}
}

func TestRunRestoreContinuesWithNoSnapshotFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "absent.json")
	mgr := &fakeManager{}
	logger, logs := testLogger()

	if got := runRestore(mgr, restoreConfig(), path, logger); got != 0 {
		t.Fatalf("restored = %d, want 0", got)
	}
	if !strings.Contains(logs.String(), "no restore snapshot") {
		t.Fatalf("log = %q, want the missing snapshot noted", logs.String())
	}
}

func TestRunRestoreLogsSkipReasons(t *testing.T) {
	dir := t.TempDir()
	proj := filepath.Join(dir, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	path := writeSnapshot(t, dir,
		restore.Entry{Order: 0, Cwd: filepath.Join(dir, "deleted"), Agent: "claude", SeenAt: time.Now()},
		restore.Entry{Order: 1, Cwd: proj, Agent: "generic", SeenAt: time.Now()},
		restore.Entry{Order: 2, Cwd: proj, Agent: "codex", SeenAt: time.Now().Add(-200 * time.Hour)},
	)
	mgr := &fakeManager{}
	logger, logs := testLogger()

	if got := runRestore(mgr, restoreConfig(), path, logger); got != 0 {
		t.Fatalf("restored = %d, want 0", got)
	}
	out := logs.String()
	for _, want := range []string{"no longer exists", "no resume command", "72h limit"} {
		if !strings.Contains(out, want) {
			t.Fatalf("log = %q, want it to contain %q", out, want)
		}
	}
}

func TestRunRestoreLogsRejectedCommand(t *testing.T) {
	dir := t.TempDir()
	proj := filepath.Join(dir, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	path := writeSnapshot(t, dir, restore.Entry{Cwd: proj, Agent: "claude", SeenAt: time.Now()})
	cfg := restoreConfig()
	cfg.Commands = map[string]string{"claude": "claude --continue\nrm -rf /"}
	mgr := &fakeManager{}
	logger, logs := testLogger()

	if got := runRestore(mgr, cfg, path, logger); got != 0 {
		t.Fatalf("restored = %d, want the rejected command to create nothing", got)
	}
	if !strings.Contains(logs.String(), "line break") {
		t.Fatalf("log = %q, want the rejection recorded", logs.String())
	}
}

func TestRunRestoreStagesSecondTabInTheSameDirectory(t *testing.T) {
	dir := t.TempDir()
	proj := filepath.Join(dir, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	path := writeSnapshot(t, dir,
		restore.Entry{Order: 0, Cwd: proj, Agent: "claude", SeenAt: time.Now()},
		restore.Entry{Order: 1, Cwd: proj, Agent: "claude", SeenAt: time.Now()},
	)
	mgr := &fakeManager{}
	logger, _ := testLogger()

	if got := runRestore(mgr, restoreConfig(), path, logger); got != 2 {
		t.Fatalf("restored = %d, want both tabs", got)
	}
	if mgr.sent[0] != "claude --continue\n" {
		t.Fatalf("first input = %q, want it executed", mgr.sent[0])
	}
	if mgr.sent[1] != "claude --continue" {
		t.Fatalf("second input = %q, want it staged without a newline", mgr.sent[1])
	}
}

// The first start after an update reads the snapshot the previous daemon wrote
// in version 1. Save only writes the current version, so the file is written
// by hand here.
func TestRunRestoreFromAVersion1Snapshot(t *testing.T) {
	dir := t.TempDir()
	projA, projB := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	for _, p := range []string{projA, projB} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	quote := func(s string) string {
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	seen := quote(time.Now().UTC().Format(time.RFC3339Nano))
	body := fmt.Sprintf(`{
  "version": 1,
  "updated_at": %[4]s,
  "sessions": [
    {"order": 2, "cwd": %[1]s, "memo": "", "agent": "claude", "seen_at": %[4]s},
    {"order": 0, "cwd": %[1]s, "memo": "first", "agent": "claude", "seen_at": %[4]s},
    {"order": 1, "cwd": %[2]s, "memo": %[3]s, "agent": "codex", "seen_at": %[4]s}
  ]
}
`, quote(projA), quote(projB), quote("レビュー"), seen)
	path := filepath.Join(dir, "restore.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr := &fakeManager{}
	logger, logs := testLogger()

	got := runRestore(mgr, restoreConfig(), path, logger)

	if got != 3 {
		t.Fatalf("restored = %d, want 3; log:\n%s", got, logs.String())
	}
	wantCreated := []created{{cwd: projA, memo: "first"}, {cwd: projB, memo: "レビュー"}, {cwd: projA, memo: ""}}
	if len(mgr.created) != len(wantCreated) {
		t.Fatalf("created = %+v, want %+v", mgr.created, wantCreated)
	}
	for i := range wantCreated {
		if mgr.created[i] != wantCreated[i] {
			t.Fatalf("created = %+v, want %+v in recorded order", mgr.created, wantCreated)
		}
	}
	wantSent := []string{"claude --continue\n", "codex resume --last\n", "claude --continue"}
	if strings.Join(mgr.sent, "|") != strings.Join(wantSent, "|") {
		t.Fatalf("sent = %q, want %q", mgr.sent, wantSent)
	}
	// Reading never rewrites the file; the recorder's first write moves it to
	// the current version.
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != body {
		t.Fatalf("restore.json changed on read:\n%s", after)
	}
}

func TestRunRestoreKeepsGoingWhenOneSessionFailsToStart(t *testing.T) {
	dir := t.TempDir()
	bad, good := filepath.Join(dir, "bad"), filepath.Join(dir, "good")
	for _, p := range []string{bad, good} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	path := writeSnapshot(t, dir,
		restore.Entry{Order: 0, Cwd: bad, Agent: "claude", SeenAt: time.Now()},
		restore.Entry{Order: 1, Cwd: good, Agent: "codex", SeenAt: time.Now()},
	)
	mgr := &fakeManager{failAt: map[string]error{bad: fmt.Errorf("no pty available")}}
	logger, logs := testLogger()

	if got := runRestore(mgr, restoreConfig(), path, logger); got != 1 {
		t.Fatalf("restored = %d, want the second session still created", got)
	}
	if len(mgr.created) != 1 || mgr.created[0].cwd != good {
		t.Fatalf("created = %+v, want only the good directory", mgr.created)
	}
	if !strings.Contains(logs.String(), "no pty available") {
		t.Fatalf("log = %q, want the create failure recorded", logs.String())
	}
}

// A restore pass followed by a recorder write and a second start must land on
// the same tab count, not double it.
func TestRestoreThenRestartDoesNotMultiplyTabs(t *testing.T) {
	dir := t.TempDir()
	dirs := makeDirs(t, dir, "a", "b", "s")
	projA, projB, shell := dirs[0], dirs[1], dirs[2]
	path := writeSnapshot(t, dir,
		restore.Entry{Order: 0, Cwd: projA, Agent: "claude", SeenAt: time.Now()},
		restore.Entry{Order: 1, Cwd: projB, Agent: "codex", SeenAt: time.Now()},
		restore.Entry{Order: 2, Cwd: shell, Kind: restore.KindShell, SeenAt: time.Now()},
	)
	cfg := restoreConfig()
	logger, _ := testLogger()

	first := &fakeManager{}
	if got := runRestore(first, cfg, path, logger); got != 3 {
		t.Fatalf("first start restored %d, want 3", got)
	}
	// Both resumed agents get detected, and the recorder persists the live set.
	first.setAgent(projA, "claude")
	first.setAgent(projB, "codex")
	recordOnce(t, path, first, cfg)

	second := &fakeManager{}
	if got := runRestore(second, cfg, path, logger); got != 3 {
		t.Fatalf("second start restored %d, want exactly 3", got)
	}
	want := []created{{cwd: projA}, {cwd: projB}, {cwd: shell}}
	if !sameCreated(second.created, want) {
		t.Fatalf("second start created %+v, want %+v", second.created, want)
	}
}

// A tab whose resume command left no agent running is still a tab: the next
// start reopens it as a plain shell and types nothing into it.
func TestFailedResumeComesBackAsAShell(t *testing.T) {
	dir := t.TempDir()
	projA, projB := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	for _, p := range []string{projA, projB} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	path := writeSnapshot(t, dir,
		restore.Entry{Order: 0, Cwd: projA, Agent: "claude", SeenAt: time.Now()},
		restore.Entry{Order: 1, Cwd: projB, Agent: "codex", SeenAt: time.Now()},
	)
	cfg := restoreConfig()
	logger, _ := testLogger()

	first := &fakeManager{}
	runRestore(first, cfg, path, logger)
	// Only projA's agent survived; projB fell back to a plain shell.
	first.setAgent(projA, "claude")
	recordOnce(t, path, first, cfg)

	second := &fakeManager{}
	if got := runRestore(second, cfg, path, logger); got != 2 {
		t.Fatalf("second start restored %d, want both tabs", got)
	}
	want := []created{{cwd: projA}, {cwd: projB}}
	if !sameCreated(second.created, want) {
		t.Fatalf("created = %+v, want %+v", second.created, want)
	}
	if len(second.sent) != 1 || second.sent[0] != "claude --continue\n" {
		t.Fatalf("sent = %q, want only the surviving claude tab resumed", second.sent)
	}
}

// recordOnce runs a single recorder cycle over the manager's live sessions,
// exactly as the daemon's recorder does on its interval.
func recordOnce(t *testing.T, path string, mgr restoreSessions, cfg config.RestoreConfig) {
	t.Helper()
	rec := restore.StartRecorder(restore.RecorderOpts{
		Path:      path,
		Observe:   func() []restore.Observed { return observedFrom(mgr.List(), mgr.ResumeRecord) },
		Overrides: func() map[string]string { return cfg.Commands },
		Ticks:     make(chan time.Time),
	})
	rec.Tick()
	rec.Stop()
}

func TestObservedFromCarriesTheRecorderFields(t *testing.T) {
	list := []session.Info{
		{ID: "a", Order: 0, Cwd: "/a", Memo: "memo", Agent: "claude", State: session.StateIdle, NotificationsMuted: true},
		{ID: "b", Order: 1, Cwd: "/b", Agent: "", State: session.StateRunning},
		{ID: "c", Order: 2, Cwd: "/c", State: session.StateExited},
		{ID: "d", Order: 3, Cwd: "/d", Agent: "claude", State: session.StateRunning},
	}
	argv := []string{"claude", "--resume", "0f1c2d3e-0000-4000-8000-000000000001"}
	flags := []string{"--model", "opus"}
	records := map[string]resume.Record{
		"a": {Argv: argv, Cwd: "/elsewhere", Source: "hook:claude", Flags: flags},
		"d": {Argv: argv, Cwd: "/d", Source: "hook:claude"},
	}
	lookup := func(id string) (resume.Record, bool) { r, ok := records[id]; return r, ok }

	got := observedFrom(list, lookup)

	want := []restore.Observed{
		{Order: 0, Cwd: "/a", Memo: "memo", Agent: "claude", NotificationsMuted: true, Argv: argv, ResumeSource: "hook:claude", Flags: flags},
		{Order: 1, Cwd: "/b"},
		{Order: 2, Cwd: "/c", Exited: true},
		{Order: 3, Cwd: "/d", Agent: "claude", Argv: argv, ResumeSource: "hook:claude"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("observed = %+v, want %+v", got, want)
	}
	// A nil lookup records no resume command.
	if got := observedFrom(list[:1], nil); got[0].Argv != nil {
		t.Fatalf("observed = %+v, want no argv without a lookup", got[0])
	}
}

// Tabghostty: restore-all-tabs — shell tabs come back alongside agent tabs.

// Shell and agent tabs come back in one recorded order; only the agent tab gets
// anything typed into it.
func TestRunRestoreReopensShellTabsBetweenAgentTabs(t *testing.T) {
	dir := t.TempDir()
	dirs := makeDirs(t, dir, "a", "b", "c")
	path := writeSnapshot(t, dir,
		restore.Entry{Order: 2, Cwd: dirs[2], Kind: restore.KindShell, SeenAt: time.Now()},
		restore.Entry{Order: 0, Cwd: dirs[0], Memo: "ビルド", Kind: restore.KindShell, SeenAt: time.Now()},
		restore.Entry{Order: 1, Cwd: dirs[1], Agent: "claude", Kind: restore.KindAgent, SeenAt: time.Now()},
	)
	mgr := &fakeManager{}
	logger, logs := testLogger()

	if got := runRestore(mgr, restoreConfig(), path, logger); got != 3 {
		t.Fatalf("restored = %d, want 3; log:\n%s", got, logs.String())
	}
	want := []created{{cwd: dirs[0], memo: "ビルド"}, {cwd: dirs[1]}, {cwd: dirs[2]}}
	if !sameCreated(mgr.created, want) {
		t.Fatalf("created = %+v, want %+v", mgr.created, want)
	}
	if len(mgr.sent) != 1 || mgr.sent[0] != "claude --continue\n" {
		t.Fatalf("sent = %q, want only the claude tab's resume command", mgr.sent)
	}
	out := logs.String()
	if strings.Count(out, "shell tab at") != 2 {
		t.Fatalf("log = %q, want a line for each reopened shell tab", out)
	}
	if !strings.Contains(out, "(1 agent, 2 shell)") {
		t.Fatalf("log = %q, want the summary split by kind", out)
	}
}

func TestRunRestoreRecreatesTheRecordedMute(t *testing.T) {
	dir := t.TempDir()
	dirs := makeDirs(t, dir, "a", "b", "c")
	path := writeSnapshot(t, dir,
		restore.Entry{Order: 0, Cwd: dirs[0], Kind: restore.KindShell, NotificationsMuted: true, SeenAt: time.Now()},
		restore.Entry{Order: 1, Cwd: dirs[1], Agent: "claude", Kind: restore.KindAgent, NotificationsMuted: true, SeenAt: time.Now()},
		restore.Entry{Order: 2, Cwd: dirs[2], Kind: restore.KindShell, SeenAt: time.Now()},
	)
	mgr := &fakeManager{}
	logger, _ := testLogger()

	runRestore(mgr, restoreConfig(), path, logger)

	want := []created{{cwd: dirs[0], muted: true}, {cwd: dirs[1], muted: true}, {cwd: dirs[2]}}
	if !sameCreated(mgr.created, want) {
		t.Fatalf("created = %+v, want %+v", mgr.created, want)
	}
}

func TestRunRestoreSkipsShellTabsWhenTurnedOff(t *testing.T) {
	dir := t.TempDir()
	dirs := makeDirs(t, dir, "a", "b")
	path := writeSnapshot(t, dir,
		restore.Entry{Order: 0, Cwd: dirs[0], Kind: restore.KindShell, SeenAt: time.Now()},
		restore.Entry{Order: 1, Cwd: dirs[1], Agent: "claude", Kind: restore.KindAgent, SeenAt: time.Now()},
	)
	cfg := restoreConfig()
	cfg.ShellTabs = false
	mgr := &fakeManager{}
	logger, logs := testLogger()

	if got := runRestore(mgr, cfg, path, logger); got != 1 {
		t.Fatalf("restored = %d, want only the claude tab", got)
	}
	if !sameCreated(mgr.created, []created{{cwd: dirs[1]}}) {
		t.Fatalf("created = %+v, want only %s", mgr.created, dirs[1])
	}
	out := logs.String()
	wantLine := "restore: skipped " + dirs[0] + " (shell): "
	if !strings.Contains(out, wantLine) || !strings.Contains(out, "restore.shell_tabs") {
		t.Fatalf("log = %q, want %q naming restore.shell_tabs", out, wantLine)
	}
}

// A version 1 file from an earlier daemon has agent tabs only. They come back
// in order and unmuted, even if a mute key was added to the file by hand.
func TestRunRestoreFromAVersion1SnapshotWithOnlyAgents(t *testing.T) {
	dir := t.TempDir()
	dirs := makeDirs(t, dir, "a", "b")
	quote := func(s string) string {
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	seen := quote(time.Now().UTC().Format(time.RFC3339Nano))
	body := fmt.Sprintf(`{
  "version": 1,
  "updated_at": %[3]s,
  "sessions": [
    {"order": 1, "cwd": %[2]s, "memo": "", "agent": "codex", "seen_at": %[3]s, "notifications_muted": true},
    {"order": 0, "cwd": %[1]s, "memo": "", "agent": "claude", "seen_at": %[3]s}
  ]
}
`, quote(dirs[0]), quote(dirs[1]), seen)
	path := filepath.Join(dir, "restore.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr := &fakeManager{}
	logger, logs := testLogger()

	if got := runRestore(mgr, restoreConfig(), path, logger); got != 2 {
		t.Fatalf("restored = %d, want 2; log:\n%s", got, logs.String())
	}
	want := []created{{cwd: dirs[0]}, {cwd: dirs[1]}}
	if !sameCreated(mgr.created, want) {
		t.Fatalf("created = %+v, want %+v unmuted", mgr.created, want)
	}
	wantSent := []string{"claude --continue\n", "codex resume --last\n"}
	if strings.Join(mgr.sent, "|") != strings.Join(wantSent, "|") {
		t.Fatalf("sent = %q, want %q", mgr.sent, wantSent)
	}
}

// The first start after updating from a daemon that recorded agent tabs only
// in version 2 brings those tabs back unmuted and creates nothing else. The
// file is written by hand in the shape that daemon writes: kind "agent" on
// every entry and no notifications_muted key.
func TestRunRestoreFromAnAgentOnlyVersion2Snapshot(t *testing.T) {
	dir := t.TempDir()
	dirs := makeDirs(t, dir, "a", "b")
	quote := func(s string) string {
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	seen := quote(time.Now().UTC().Format(time.RFC3339Nano))
	body := fmt.Sprintf(`{
  "version": 2,
  "updated_at": %[3]s,
  "sessions": [
    {"order": 0, "cwd": %[1]s, "memo": "", "agent": "claude", "seen_at": %[3]s, "kind": "agent"},
    {"order": 1, "cwd": %[2]s, "memo": "", "agent": "codex", "seen_at": %[3]s, "kind": "agent"}
  ]
}
`, quote(dirs[0]), quote(dirs[1]), seen)
	path := filepath.Join(dir, "restore.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr := &fakeManager{}
	logger, logs := testLogger()

	if got := runRestore(mgr, restoreConfig(), path, logger); got != 2 {
		t.Fatalf("restored = %d, want 2; log:\n%s", got, logs.String())
	}
	want := []created{{cwd: dirs[0]}, {cwd: dirs[1]}}
	if !sameCreated(mgr.created, want) {
		t.Fatalf("created = %+v, want %+v unmuted", mgr.created, want)
	}
	if strings.Contains(logs.String(), "shell tab at") {
		t.Fatalf("log = %q, want no shell tab reopened", logs.String())
	}
}

// Tabghostty: add-precise-agent-resume — session-restore「Restoring entries
// from recorded argv」(design D13, D16).

const (
	runUUID  = "0f1c2d3e-0000-4000-8000-000000000001"
	runUUID2 = "9e8d7c6b-0000-4000-8000-000000000003"
)

func claudeEntry(order int, cwd, id string) restore.Entry {
	return restore.Entry{Order: order, Cwd: cwd, Agent: "claude", SeenAt: time.Now(),
		Argv: []string{"claude", "--resume", id}, ResumeSource: "hook:claude"}
}

func TestRunRestoreResumesEachTabsOwnConversation(t *testing.T) {
	dir := t.TempDir()
	proj := makeDirs(t, dir, "proj")[0]
	path := writeSnapshot(t, dir, claudeEntry(0, proj, runUUID), claudeEntry(1, proj, runUUID2))
	mgr := &fakeManager{}
	logger, logs := testLogger()

	if got := runRestore(mgr, restoreConfig(), path, logger); got != 2 {
		t.Fatalf("restored = %d, want 2", got)
	}
	want := []string{
		"'claude' '--resume' '" + runUUID + "'\n",
		"'claude' '--resume' '" + runUUID2 + "'\n",
	}
	if strings.Join(mgr.sent, "|") != strings.Join(want, "|") {
		t.Fatalf("sent = %q, want %q", mgr.sent, want)
	}
	out := logs.String()
	if strings.Contains(out, runUUID) || strings.Contains(out, runUUID2) || strings.Contains(out, "--resume") {
		t.Fatalf("log shows the recorded command:\n%s", out)
	}
	if !strings.Contains(out, "claude at "+proj+" runs its recorded resume command") {
		t.Fatalf("log = %q, want the agent and directory named", out)
	}
}

func TestRunRestoreFallsBackWhenTheRecordedCommandIsNotTrusted(t *testing.T) {
	dir := t.TempDir()
	proj := makeDirs(t, dir, "proj")[0]
	path := writeSnapshot(t, dir, claudeEntry(0, proj, runUUID))
	cfg := restoreConfig()
	cfg.TrustDisabled = []string{"claude"}
	mgr := &fakeManager{}
	logger, logs := testLogger()

	runRestore(mgr, cfg, path, logger)

	if len(mgr.sent) != 1 || mgr.sent[0] != "claude --continue\n" {
		t.Fatalf("sent = %q, want claude --continue", mgr.sent)
	}
	out := logs.String()
	if !strings.Contains(out, "recorded resume command is not trusted") || strings.Contains(out, runUUID) {
		t.Fatalf("log = %q, want the reason without the command", out)
	}
}

func TestRunRestoreFromAVersion1SnapshotWithArgv(t *testing.T) {
	dir := t.TempDir()
	proj := makeDirs(t, dir, "proj")[0]
	path := filepath.Join(dir, "restore.json")
	raw := fmt.Sprintf(`{"version":1,"updated_at":%q,"sessions":[{"order":0,"cwd":%q,"memo":"","agent":"claude","seen_at":%q,"argv":["claude","--resume",%q]}]}`,
		time.Now().UTC().Format(time.RFC3339), proj, time.Now().UTC().Format(time.RFC3339), runUUID)
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr := &fakeManager{}
	logger, _ := testLogger()

	runRestore(mgr, restoreConfig(), path, logger)

	if len(mgr.sent) != 1 || mgr.sent[0] != "claude --continue\n" {
		t.Fatalf("sent = %q, want claude --continue", mgr.sent)
	}
}

// Without the SessionStart hook a claude tab holds no record: the snapshot
// has no argv and the tab comes back with claude --continue (D16, tasks 7.1).
func TestRunRestoreWithoutTheHookUsesTheBuiltin(t *testing.T) {
	dir := t.TempDir()
	proj := makeDirs(t, dir, "proj")[0]
	path := filepath.Join(dir, "restore.json")
	cfg := restoreConfig()

	first := &fakeManager{live: []session.Info{{ID: "s0", Order: 0, Cwd: proj, Agent: "claude", State: session.StateRunning}}}
	recordOnce(t, path, first, cfg)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"argv"`) {
		t.Fatalf("snapshot = %s, want no argv without a record", raw)
	}

	second := &fakeManager{}
	logger, _ := testLogger()
	runRestore(second, cfg, path, logger)
	if len(second.sent) != 1 || second.sent[0] != "claude --continue\n" {
		t.Fatalf("sent = %q, want claude --continue", second.sent)
	}
}

// A record taken by the recorder comes back as that tab's own conversation.
func TestRunRestoreRoundTripsARecordedConversation(t *testing.T) {
	dir := t.TempDir()
	proj := makeDirs(t, dir, "proj")[0]
	path := filepath.Join(dir, "restore.json")
	cfg := restoreConfig()

	first := &fakeManager{live: []session.Info{
		{ID: "s0", Order: 0, Cwd: proj, Agent: "claude", State: session.StateRunning},
		{ID: "s1", Order: 1, Cwd: proj, Agent: "claude", State: session.StateRunning},
	}}
	first.records = map[string]resume.Record{
		"s0": {Argv: []string{"claude", "--resume", runUUID}, Source: "hook:claude"},
		"s1": {Argv: []string{"claude", "--resume", runUUID2}, Source: "hook:claude"},
	}
	recordOnce(t, path, first, cfg)

	second := &fakeManager{}
	logger, _ := testLogger()
	runRestore(second, cfg, path, logger)
	want := "'claude' '--resume' '" + runUUID + "'\n|'claude' '--resume' '" + runUUID2 + "'\n"
	if got := strings.Join(second.sent, "|"); got != want {
		t.Fatalf("sent = %q, want %q", got, want)
	}
}

// Tabghostty: resume-keep-flags — session-restore「Restoring with kept resume
// flags」and the version skew of design D7.

func claudeFlagsEntry(order int, cwd, id string, flags ...string) restore.Entry {
	e := claudeEntry(order, cwd, id)
	e.ResumeFlags = flags
	return e
}

func keepFlagsConfig() config.RestoreConfig {
	cfg := restoreConfig()
	cfg.KeepFlags = config.DefaultKeepFlags()
	return cfg
}

func TestRunRestoreTypesKeptFlags(t *testing.T) {
	dir := t.TempDir()
	proj := makeDirs(t, dir, "proj")[0]
	path := writeSnapshot(t, dir, claudeFlagsEntry(0, proj, runUUID, "--model", "opus"))
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"version": 2`) || !strings.Contains(string(raw), `"resume_flags"`) {
		t.Fatalf("snapshot = %s, want a version 2 entry with resume_flags", raw)
	}
	mgr := &fakeManager{}
	logger, logs := testLogger()

	runRestore(mgr, keepFlagsConfig(), path, logger)

	if want := "'claude' '--resume' '" + runUUID + "' '--model' 'opus'\n"; len(mgr.sent) != 1 || mgr.sent[0] != want {
		t.Fatalf("sent = %q, want %q", mgr.sent, want)
	}
	out := logs.String()
	if strings.Contains(out, runUUID) || strings.Contains(out, "opus") {
		t.Fatalf("log shows the recorded command or a flag value:\n%s", out)
	}
	if !strings.Contains(out, "claude at "+proj+" runs its recorded resume command") || !strings.Contains(out, "--model") {
		t.Fatalf("log = %q, want the agent, the directory and the kept flag name", out)
	}
}

func TestRunRestoreLogsDroppedFlags(t *testing.T) {
	dir := t.TempDir()
	proj := makeDirs(t, dir, "proj")[0]
	path := writeSnapshot(t, dir, claudeFlagsEntry(0, proj, runUUID,
		"--dangerously-skip-permissions", "--model", "opus", "--resume", runUUID2, "/tmp/run.sh"))
	mgr := &fakeManager{}
	logger, logs := testLogger()

	runRestore(mgr, keepFlagsConfig(), path, logger)

	if want := "'claude' '--resume' '" + runUUID + "' '--model' 'opus'\n"; len(mgr.sent) != 1 || mgr.sent[0] != want {
		t.Fatalf("sent = %q, want %q", mgr.sent, want)
	}
	out := logs.String()
	if !strings.Contains(out, "dropped 4 recorded flag element(s)") || !strings.Contains(out, "--dangerously-skip-permissions") {
		t.Fatalf("log = %q, want the dropped count and the flag name", out)
	}
	for _, secret := range []string{runUUID, runUUID2, "opus", "run.sh"} {
		if strings.Contains(out, secret) {
			t.Fatalf("log holds %q:\n%s", secret, out)
		}
	}
}

// Version 1, and version 2 from before resume_flags, restore exactly as
// add-precise-agent-resume did (design D7, tasks 7.1).
func TestRunRestoreWithoutResumeFlagsIsUnchanged(t *testing.T) {
	dir := t.TempDir()
	proj := makeDirs(t, dir, "proj")[0]
	v1 := filepath.Join(dir, "v1.json")
	raw := fmt.Sprintf(`{"version":1,"updated_at":%q,"sessions":[{"order":0,"cwd":%q,"memo":"","agent":"claude","seen_at":%q,
	  "argv":["claude","--resume",%q],"resume_flags":["--model","opus"]}]}`,
		time.Now().UTC().Format(time.RFC3339), proj, time.Now().UTC().Format(time.RFC3339), runUUID)
	if err := os.WriteFile(v1, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	v2 := filepath.Join(dir, "v2.json")
	raw = fmt.Sprintf(`{"version":2,"updated_at":%q,"sessions":[{"order":0,"cwd":%q,"memo":"","agent":"claude","kind":"agent","seen_at":%q,
	  "argv":["claude","--resume",%q],"resume_source":"hook:claude"}]}`,
		time.Now().UTC().Format(time.RFC3339), proj, time.Now().UTC().Format(time.RFC3339), runUUID)
	if err := os.WriteFile(v2, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	for path, want := range map[string]string{
		v1: "claude --continue\n",
		v2: "'claude' '--resume' '" + runUUID + "'\n",
	} {
		mgr := &fakeManager{}
		logger, _ := testLogger()
		runRestore(mgr, keepFlagsConfig(), path, logger)
		if len(mgr.sent) != 1 || mgr.sent[0] != want {
			t.Fatalf("%s: sent = %q, want %q", filepath.Base(path), mgr.sent, want)
		}
	}
}

// A claude started without flags: the real manager, reading ["claude"] as
// the foreground arguments, keeps no flags, the recorded entry has no
// resume_flags key, and it comes back with the very line it did before this
// change (tasks 7.2).
func TestRunRestoreRecordWithoutFlagsRoundTrips(t *testing.T) {
	mgr, path := liveRestoreEnv(t, `{}`)
	mgr.SetForegroundArgvReader(func(*session.Session) ([]string, error) { return []string{"claude"}, nil })
	proj := t.TempDir()
	s, err := mgr.Create(proj)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.ReportHookResume(s.ID, session.HookResumeReport{
		Agent: "claude", Argv: []string{"claude", "--resume", runUUID}, Cwd: proj, Source: "hook:claude",
	}); err != nil {
		t.Fatal(err)
	}
	// The detector would name the agent; the listing here has no claude
	// running, so the test names it.
	list := mgr.List()
	list[0].Agent = "claude"
	if err := restore.Save(path, restore.Snapshot{Sessions: restore.Entries(observedFrom(list, mgr.ResumeRecord), nil, time.Now())}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "resume_flags") || !strings.Contains(string(raw), `"argv"`) {
		t.Fatalf("snapshot = %s, want argv and no resume_flags key", raw)
	}

	store, err := config.LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	second := &fakeManager{}
	logger, _ := testLogger()
	runRestore(second, store.Get().Restore, path, logger)
	if want := "'claude' '--resume' '" + runUUID + "'\n"; len(second.sent) != 1 || second.sent[0] != want {
		t.Fatalf("sent = %q, want %q", second.sent, want)
	}
}

// A record taken by the recorder comes back with its kept flags.
func TestRunRestoreRoundTripsKeptFlags(t *testing.T) {
	dir := t.TempDir()
	proj := makeDirs(t, dir, "proj")[0]
	path := filepath.Join(dir, "restore.json")
	cfg := keepFlagsConfig()

	first := &fakeManager{live: []session.Info{{ID: "s0", Order: 0, Cwd: proj, Agent: "claude", State: session.StateRunning}}}
	first.records = map[string]resume.Record{
		"s0": {Argv: []string{"claude", "--resume", runUUID}, Source: "hook:claude", Flags: []string{"--model", "sonnet", "--permission-mode", "plan"}},
	}
	recordOnce(t, path, first, cfg)

	second := &fakeManager{}
	logger, _ := testLogger()
	runRestore(second, cfg, path, logger)
	want := "'claude' '--resume' '" + runUUID + "' '--model' 'sonnet' '--permission-mode' 'plan'\n"
	if len(second.sent) != 1 || second.sent[0] != want {
		t.Fatalf("sent = %q, want %q", second.sent, want)
	}
}

// A config.json without restore.keep_flags gets the three default flags; an
// explicit [] types none (tasks 7.3).
func TestRunRestoreKeepFlagsFromConfigFile(t *testing.T) {
	for name, tc := range map[string]struct {
		config string
		want   string
	}{
		"key absent": {`{"auth_token":"test"}`,
			"'claude' '--resume' '" + runUUID + "' '--model' 'opus' '--permission-mode' 'plan' '--add-dir' '/Users/me/lib'\n"},
		"empty list": {`{"auth_token":"test","restore":{"keep_flags":[]}}`,
			"'claude' '--resume' '" + runUUID + "'\n"},
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			support := filepath.Join(home, "Library", "Application Support", "Tabghostty")
			if err := os.MkdirAll(support, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(support, "config.json"), []byte(tc.config), 0o600); err != nil {
				t.Fatal(err)
			}
			store, err := config.LoadOrCreate()
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			proj := makeDirs(t, dir, "proj")[0]
			path := writeSnapshot(t, dir, claudeFlagsEntry(0, proj, runUUID,
				"--model", "opus", "--permission-mode", "plan", "--add-dir", "/Users/me/lib"))
			mgr := &fakeManager{}
			logger, _ := testLogger()

			runRestore(mgr, store.Get().Restore, path, logger)

			if len(mgr.sent) != 1 || mgr.sent[0] != tc.want {
				t.Fatalf("sent = %q, want %q", mgr.sent, tc.want)
			}
		})
	}
}

func TestKeepFlagProblemsAreLogged(t *testing.T) {
	logger, logs := testLogger()
	logKeepFlagProblems([]string{"--model <value>", "--continue"}, logger)
	out := logs.String()
	if !strings.Contains(out, "restore.keep_flags") || !strings.Contains(out, "--continue") || strings.Contains(out, "--model") {
		t.Fatalf("log = %q, want only the invalid entry named", out)
	}
}
