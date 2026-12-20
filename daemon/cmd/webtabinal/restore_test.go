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
	"github.com/sudabon/webtabinal/internal/tabgroup"
	"github.com/sudabon/webtabinal/internal/vtscreen"
)

// fakeManager stands in for session.Manager. CreateRestored records the request
// and returns a new session ID.
type fakeManager struct {
	layout  session.Layout
	live    []session.Info
	created []created
	sent    []string
	failAt  map[string]error
	// records are the resume records by session ID.
	records map[string]resume.Record
	// preambles are the saved screens fed into each created session, in the
	// order of created. Tabghostty: restore-scrollback.
	preambles [][]byte
	// sizes are the sizes each created session was asked for, in the order
	// of created. Tabghostty: restore-tab-size.
	sizes []session.Size
}

type created struct {
	cwd   string
	memo  string
	muted bool
}

func (f *fakeManager) List() []session.Info { return f.live }

func (f *fakeManager) ListWithLayout() ([]session.Info, session.Layout) { return f.live, f.layout }

func (f *fakeManager) RestoreGroups(defs []tabgroup.Definition, members map[string]string) {
	for _, d := range defs {
		g := session.TabGroup{Definition: d, Members: []string{}}
		for _, s := range f.live {
			if members[s.ID] == d.ID {
				g.Members = append(g.Members, s.ID)
			}
		}
		f.layout.Groups = append(f.layout.Groups, g)
	}
}

func (f *fakeManager) CreateRestored(cwd, memo string, muted bool, preamble []byte, size session.Size) (*session.Session, error) {
	if err := f.failAt[cwd]; err != nil {
		return nil, err
	}
	f.created = append(f.created, created{cwd: cwd, memo: memo, muted: muted})
	f.preambles = append(f.preambles, preamble)
	f.sizes = append(f.sizes, size)
	// Mirror the real manager: a created session joins the live listing.
	f.live = append(f.live, session.Info{
		ID:                 fmt.Sprintf("s%d", len(f.live)),
		Order:              len(f.live),
		Cwd:                cwd,
		Memo:               memo,
		NotificationsMuted: muted,
		State:              session.StateStarting,
	})
	return &session.Session{ID: f.live[len(f.live)-1].ID}, nil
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

	got := runRestore(mgr, restoreConfig(), path, "", logger)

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

	got := runRestore(mgr, cfg, path, "", logger)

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

	if got := runRestore(mgr, restoreConfig(), path, "", logger); got != 0 {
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

	got := runRestore(mgr, restoreConfig(), path, "", logger)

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

	if got := runRestore(mgr, restoreConfig(), path, "", logger); got != 0 {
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

	if got := runRestore(mgr, restoreConfig(), path, "", logger); got != 0 {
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

	if got := runRestore(mgr, cfg, path, "", logger); got != 0 {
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

	if got := runRestore(mgr, restoreConfig(), path, "", logger); got != 2 {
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

	got := runRestore(mgr, restoreConfig(), path, "", logger)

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

	if got := runRestore(mgr, restoreConfig(), path, "", logger); got != 1 {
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
	if got := runRestore(first, cfg, path, "", logger); got != 3 {
		t.Fatalf("first start restored %d, want 3", got)
	}
	// Both resumed agents get detected, and the recorder persists the live set.
	first.setAgent(projA, "claude")
	first.setAgent(projB, "codex")
	recordOnce(t, path, first, cfg)

	second := &fakeManager{}
	if got := runRestore(second, cfg, path, "", logger); got != 3 {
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
	runRestore(first, cfg, path, "", logger)
	// Only projA's agent survived; projB fell back to a plain shell.
	first.setAgent(projA, "claude")
	recordOnce(t, path, first, cfg)

	second := &fakeManager{}
	if got := runRestore(second, cfg, path, "", logger); got != 2 {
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
		Path:          path,
		ObserveLayout: func() restore.Observation { return observeLayout(mgr) },
		Overrides:     func() map[string]string { return cfg.Commands },
		Ticks:         make(chan time.Time),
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

	// The session ID ties each entry to its session for saving screens at
	// shutdown (Tabghostty: restore-scrollback design D1).
	want := []restore.Observed{
		{ID: "a", Order: 0, Cwd: "/a", Memo: "memo", Agent: "claude", NotificationsMuted: true, Argv: argv, ResumeSource: "hook:claude", Flags: flags},
		{ID: "b", Order: 1, Cwd: "/b"},
		{ID: "c", Order: 2, Cwd: "/c", Exited: true},
		{ID: "d", Order: 3, Cwd: "/d", Agent: "claude", Argv: argv, ResumeSource: "hook:claude"},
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

	if got := runRestore(mgr, restoreConfig(), path, "", logger); got != 3 {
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

	runRestore(mgr, restoreConfig(), path, "", logger)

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

	if got := runRestore(mgr, cfg, path, "", logger); got != 1 {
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

	if got := runRestore(mgr, restoreConfig(), path, "", logger); got != 2 {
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

	if got := runRestore(mgr, restoreConfig(), path, "", logger); got != 2 {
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

	if got := runRestore(mgr, restoreConfig(), path, "", logger); got != 2 {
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

	runRestore(mgr, cfg, path, "", logger)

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

	runRestore(mgr, restoreConfig(), path, "", logger)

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
	runRestore(second, cfg, path, "", logger)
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
	runRestore(second, cfg, path, "", logger)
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

	runRestore(mgr, keepFlagsConfig(), path, "", logger)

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

	runRestore(mgr, keepFlagsConfig(), path, "", logger)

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
		runRestore(mgr, keepFlagsConfig(), path, "", logger)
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
	runRestore(second, store.Get().Restore, path, "", logger)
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
	runRestore(second, cfg, path, "", logger)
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

			runRestore(mgr, store.Get().Restore, path, "", logger)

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

// Tabghostty: restore-scrollback — feeding saved screens into restored tabs and
// removing them afterwards (design D6), and saving them at shutdown (design
// D4). Spec session-restore「Restoring a saved screen」「Saved screens are
// removed after use」「Saving tab screens at shutdown」「Scrollback restore is
// off by default」「Builds without the libghostty terminal save no screens」.

func scrollbackConfig() config.RestoreConfig {
	cfg := restoreConfig()
	cfg.Scrollback = true
	return cfg
}

// writeScreens saves each screen by order, as the previous daemon's shutdown
// would, with the given modification time, and returns the directory.
func writeScreens(t *testing.T, parent string, at time.Time, screens map[int]string) string {
	t.Helper()
	dir := filepath.Join(parent, "restore-screens")
	if err := restore.PrepareScreens(dir); err != nil {
		t.Fatal(err)
	}
	for order, content := range screens {
		if err := restore.WriteScreen(dir, order, []byte(content)); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, fmt.Sprintf("%d.vt", order))
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func requireNoDir(t *testing.T, dir string) {
	t.Helper()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		entries, _ := os.ReadDir(dir)
		t.Fatalf("%s still exists (%v), holding %d file(s)", dir, err, len(entries))
	}
}

func TestRunRestoreFeedsSavedScreensIntoRestoredTabs(t *testing.T) {
	dir := t.TempDir()
	dirs := makeDirs(t, dir, "a", "b", "c")
	path := writeSnapshot(t, dir,
		restore.Entry{Order: 0, Cwd: dirs[0], Kind: restore.KindShell, SeenAt: time.Now()},
		restore.Entry{Order: 1, Cwd: dirs[1], Agent: "claude", Kind: restore.KindAgent, SeenAt: time.Now()},
		restore.Entry{Order: 2, Cwd: dirs[2], Kind: restore.KindShell, SeenAt: time.Now()},
	)
	savedAt := time.Date(2026, 12, 8, 10, 0, 0, 0, time.Local)
	screens := writeScreens(t, dir, savedAt, map[int]string{
		0: "$ make\r\n\x1b[32mBUILD OK\x1b[0m\r\n\r\n",
		1: "> hello\r\n⏺ Hi!",
	})
	mgr := &fakeManager{}
	logger, logs := testLogger()

	if got := runRestore(mgr, scrollbackConfig(), path, screens, logger); got != 3 {
		t.Fatalf("restored = %d, want 3; log:\n%s", got, logs.String())
	}

	sep := string(restore.Separator(savedAt))
	want := []string{"$ make\r\n\x1b[32mBUILD OK\x1b[0m" + sep, "> hello\r\n⏺ Hi!" + sep}
	if len(mgr.preambles) != 3 {
		t.Fatalf("preambles = %q, want one per created tab", mgr.preambles)
	}
	for i, w := range want {
		if string(mgr.preambles[i]) != w {
			t.Fatalf("preamble %d = %q, want %q", i, mgr.preambles[i], w)
		}
	}
	if !strings.Contains(sep, "12/08 10:00") {
		t.Fatalf("separator = %q, want the screen's save time", sep)
	}
	if mgr.preambles[2] != nil {
		t.Fatalf("preamble 2 = %q, want none for a tab without a saved screen", mgr.preambles[2])
	}
	if len(mgr.sent) != 1 || mgr.sent[0] != "claude --continue\n" {
		t.Fatalf("sent = %q, want the claude tab's resume command once", mgr.sent)
	}
	out := logs.String()
	if strings.Count(out, "bytes of saved screen") != 2 {
		t.Fatalf("log = %q, want a line for each tab given its saved screen", out)
	}
	requireNoDir(t, screens)
}

// Files that were not used, because their entry was skipped or there was no
// entry, and a write interrupted by SIGKILL, are removed with the rest.
func TestRunRestoreRemovesUnusedSavedScreens(t *testing.T) {
	dir := t.TempDir()
	dirs := makeDirs(t, dir, "a")
	path := writeSnapshot(t, dir,
		restore.Entry{Order: 0, Cwd: dirs[0], Kind: restore.KindShell, SeenAt: time.Now()},
		restore.Entry{Order: 1, Cwd: filepath.Join(dir, "gone"), Kind: restore.KindShell, SeenAt: time.Now()},
	)
	screens := writeScreens(t, dir, time.Now(), map[int]string{0: "zero", 1: "gone", 7: "seven"})
	if err := os.WriteFile(filepath.Join(screens, ".screen-123.vt"), []byte("part"), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr := &fakeManager{}
	logger, logs := testLogger()

	if got := runRestore(mgr, scrollbackConfig(), path, screens, logger); got != 1 {
		t.Fatalf("restored = %d, want 1; log:\n%s", got, logs.String())
	}
	if len(mgr.preambles) != 1 || !strings.HasPrefix(string(mgr.preambles[0]), "zero") {
		t.Fatalf("preambles = %q, want only the tab at order 0 fed", mgr.preambles)
	}
	for _, p := range mgr.preambles {
		if strings.Contains(string(p), "gone") || strings.Contains(string(p), "seven") {
			t.Fatalf("preamble = %q, want no unused screen fed", p)
		}
	}
	requireNoDir(t, screens)
}

func TestRunRestoreDiscardsSavedScreensWhenScrollbackIsOff(t *testing.T) {
	dir := t.TempDir()
	dirs := makeDirs(t, dir, "a")
	path := writeSnapshot(t, dir, restore.Entry{Order: 0, Cwd: dirs[0], Kind: restore.KindShell, SeenAt: time.Now()})
	screens := writeScreens(t, dir, time.Now(), map[int]string{0: "saved"})
	mgr := &fakeManager{}
	logger, logs := testLogger()

	if got := runRestore(mgr, restoreConfig(), path, screens, logger); got != 1 {
		t.Fatalf("restored = %d, want 1", got)
	}
	if len(mgr.preambles) != 1 || mgr.preambles[0] != nil {
		t.Fatalf("preambles = %q, want none with restore.scrollback off", mgr.preambles)
	}
	if !strings.Contains(logs.String(), "restore.scrollback is false, discarding saved screens") {
		t.Fatalf("log = %q, want the reason the screens were discarded", logs.String())
	}
	requireNoDir(t, screens)
}

func TestRunRestoreRemovesSavedScreensOnTheEarlyReturns(t *testing.T) {
	t.Run("restore disabled", func(t *testing.T) {
		dir := t.TempDir()
		dirs := makeDirs(t, dir, "a")
		path := writeSnapshot(t, dir, restore.Entry{Order: 0, Cwd: dirs[0], Kind: restore.KindShell, SeenAt: time.Now()})
		screens := writeScreens(t, dir, time.Now(), map[int]string{0: "saved"})
		cfg := scrollbackConfig()
		cfg.Enabled = false
		mgr := &fakeManager{}

		if got := runRestore(mgr, cfg, path, screens, nil); got != 0 || len(mgr.created) != 0 {
			t.Fatalf("restored = %d (%+v), want none", got, mgr.created)
		}
		requireNoDir(t, screens)
	})
	t.Run("sessions already exist", func(t *testing.T) {
		dir := t.TempDir()
		dirs := makeDirs(t, dir, "a")
		path := writeSnapshot(t, dir, restore.Entry{Order: 0, Cwd: dirs[0], Kind: restore.KindShell, SeenAt: time.Now()})
		screens := writeScreens(t, dir, time.Now(), map[int]string{0: "saved"})
		mgr := &fakeManager{live: []session.Info{{ID: "x", Cwd: dirs[0]}}}

		if got := runRestore(mgr, scrollbackConfig(), path, screens, nil); got != 0 || len(mgr.created) != 0 {
			t.Fatalf("restored = %d (%+v), want none", got, mgr.created)
		}
		requireNoDir(t, screens)
	})
}

// A file larger than the limit, which only a hand could have put there, is
// trimmed like a saved screen before it is fed.
func TestRunRestoreTrimsAnOversizedSavedScreen(t *testing.T) {
	dir := t.TempDir()
	dirs := makeDirs(t, dir, "a")
	path := writeSnapshot(t, dir, restore.Entry{Order: 0, Cwd: dirs[0], Kind: restore.KindShell, SeenAt: time.Now()})
	var big strings.Builder
	for i := 0; big.Len() < 3<<20; i++ {
		fmt.Fprintf(&big, "\x1b[0m\x1b[31mline %07d\x1b[0m %s\r\n", i, strings.Repeat("x", 80))
	}
	savedAt := time.Now()
	screens := writeScreens(t, dir, savedAt, map[int]string{0: big.String()})
	mgr := &fakeManager{}

	runRestore(mgr, scrollbackConfig(), path, screens, nil)

	if len(mgr.preambles) != 1 {
		t.Fatalf("preambles = %d, want 1", len(mgr.preambles))
	}
	sep := restore.Separator(savedAt)
	got := mgr.preambles[0]
	if len(got) > restore.MaxScreenBytes+len(sep) {
		t.Fatalf("preamble is %d bytes, want the screen trimmed to %d plus the separator", len(got), restore.MaxScreenBytes)
	}
	want := append(bytes.TrimRight(restore.TrimScreen([]byte(big.String()), restore.MaxScreenBytes), "\r\n"), sep...)
	if !bytes.Equal(got, want) {
		t.Fatalf("preamble starts %q, want the trimmed screen %q", got[:30], want[:30])
	}
}

// fakeExporter stands in for session.Manager's final screen export.
type fakeExporter struct {
	screens  map[string]string
	errs     map[string]error
	exported []string
	// onExport runs after each export, e.g. to move a fake clock on.
	onExport func()
}

func (f *fakeExporter) ExportFinalScreen(id string) ([]byte, error) {
	f.exported = append(f.exported, id)
	if f.onExport != nil {
		defer f.onExport()
	}
	if err := f.errs[id]; err != nil {
		return nil, err
	}
	content, ok := f.screens[id]
	if !ok {
		return nil, session.ErrNotFound
	}
	return []byte(content), nil
}

func recorded(order int, kind, cwd, id string) restore.Recorded {
	e := restore.Entry{Order: order, Cwd: cwd, Kind: kind}
	if kind == restore.KindAgent {
		e.Agent = "claude"
	}
	return restore.Recorded{Entry: e, SessionID: id}
}

// screenFiles lists the files in dir with their contents.
func screenFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = string(b)
	}
	return out
}

func TestSaveScreensWritesEachRecordedTab(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "restore-screens")
	// What an earlier shutdown left, which this one replaces.
	writeScreens(t, filepath.Dir(dir), time.Now(), map[int]string{5: "stale"})
	exp := &fakeExporter{screens: map[string]string{"s1": "shell screen", "s2": "claude screen"}}
	logger, logs := testLogger()

	saveScreens(screenSave{Dir: dir, Restore: scrollbackConfig(), Exporter: exp, Logger: logger}, []restore.Recorded{
		recorded(0, restore.KindShell, "/a", "s1"),
		recorded(1, restore.KindAgent, "/b", "s2"),
	})

	want := map[string]string{"0.vt": "shell screen", "1.vt": "claude screen"}
	if got := screenFiles(t, dir); !reflect.DeepEqual(got, want) {
		t.Fatalf("files = %v, want %v; log:\n%s", got, want, logs.String())
	}
	if got := mode(t, dir); got != 0o700 {
		t.Fatalf("directory mode = %o, want 700", got)
	}
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestSaveScreensWritesNothingUnlessTurnedOn(t *testing.T) {
	for name, cfg := range map[string]config.RestoreConfig{
		"scrollback off": restoreConfig(),
		"restore off": func() config.RestoreConfig {
			c := scrollbackConfig()
			c.Enabled = false
			return c
		}(),
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "restore-screens")
			writeScreens(t, filepath.Dir(dir), time.Now(), map[int]string{0: "stale"})
			exp := &fakeExporter{screens: map[string]string{"s1": "screen"}}

			saveScreens(screenSave{Dir: dir, Restore: cfg, Exporter: exp}, []restore.Recorded{recorded(0, restore.KindShell, "/a", "s1")})

			requireNoDir(t, dir)
			if len(exp.exported) != 0 {
				t.Fatalf("exported %v, want nothing", exp.exported)
			}
		})
	}
}

// A configuration written before restore.scrollback existed saves nothing.
func TestSaveScreensWithAnOlderConfigFileWritesNothing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	support := filepath.Join(home, "Library", "Application Support", "Tabghostty")
	if err := os.MkdirAll(support, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(support, "config.json"), []byte(`{"auth_token":"test","restore":{"enabled":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.LoadOrCreate()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(support, "restore-screens")
	exp := &fakeExporter{screens: map[string]string{"s1": "screen"}}

	saveScreens(screenSave{Dir: dir, Restore: store.Get().Restore, Exporter: exp}, []restore.Recorded{recorded(0, restore.KindShell, "/a", "s1")})

	requireNoDir(t, dir)
}

func TestSaveScreensSkipsShellTabsWhenTheyAreNotRestored(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "restore-screens")
	cfg := scrollbackConfig()
	cfg.ShellTabs = false
	exp := &fakeExporter{screens: map[string]string{"s1": "shell", "s2": "claude"}}

	saveScreens(screenSave{Dir: dir, Restore: cfg, Exporter: exp}, []restore.Recorded{
		recorded(0, restore.KindShell, "/a", "s1"),
		recorded(1, restore.KindAgent, "/b", "s2"),
	})

	if got := screenFiles(t, dir); !reflect.DeepEqual(got, map[string]string{"1.vt": "claude"}) {
		t.Fatalf("files = %v, want only the claude tab's", got)
	}
}

func TestSaveScreensInABuildThatCannotExport(t *testing.T) {
	t.Run("no exporter", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "restore-screens")
		logger, logs := testLogger()

		saveScreens(screenSave{Dir: dir, Restore: scrollbackConfig(), Logger: logger}, []restore.Recorded{
			recorded(0, restore.KindShell, "/a", "s1"),
			recorded(1, restore.KindShell, "/b", "s2"),
		})

		requireNoDir(t, dir)
		if lines := strings.Count(logs.String(), "\n"); lines != 1 || !strings.Contains(logs.String(), "cannot save") {
			t.Fatalf("log = %q, want one line saying this build cannot save screens", logs.String())
		}
	})
	t.Run("model unavailable", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "restore-screens")
		exp := &fakeExporter{errs: map[string]error{"s1": vtscreen.ErrUnavailable}}
		logger, logs := testLogger()

		saveScreens(screenSave{Dir: dir, Restore: scrollbackConfig(), Exporter: exp, Logger: logger}, []restore.Recorded{
			recorded(0, restore.KindShell, "/a", "s1"),
		})

		if got := screenFiles(t, dir); len(got) != 0 {
			t.Fatalf("files = %v, want none", got)
		}
		if !strings.Contains(logs.String(), "/a") || !strings.Contains(logs.String(), vtscreen.ErrUnavailable.Error()) {
			t.Fatalf("log = %q, want the tab that was not saved and why", logs.String())
		}
	})
}

func TestSaveScreensStopsAtTheTimeLimit(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "restore-screens")
	clock := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	exp := &fakeExporter{
		screens:  map[string]string{"s1": "one", "s2": "two", "s3": "three", "s4": "four", "s5": "five"},
		onExport: func() { clock = clock.Add(2 * time.Second) },
	}
	logger, logs := testLogger()

	saveScreens(screenSave{
		Dir: dir, Restore: scrollbackConfig(), Exporter: exp, Logger: logger,
		Timeout: 3 * time.Second, Now: func() time.Time { return clock },
	}, []restore.Recorded{
		recorded(0, restore.KindShell, "/a", "s1"),
		recorded(1, restore.KindShell, "/b", "s2"),
		recorded(2, restore.KindShell, "/c", "s3"),
		recorded(3, restore.KindAgent, "/d", "s4"),
		recorded(4, restore.KindShell, "/e", "s5"),
	})

	if got := screenFiles(t, dir); !reflect.DeepEqual(got, map[string]string{"0.vt": "one", "1.vt": "two"}) {
		t.Fatalf("files = %v, want the two tabs saved before the limit", got)
	}
	out := logs.String()
	for _, want := range []string{"2 (/c)", "3 (/d)", "4 (/e)"} {
		if !strings.Contains(out, want) {
			t.Fatalf("log = %q, want the tab %s named as not saved", out, want)
		}
	}
	if strings.Contains(out, "0 (/a)") || strings.Contains(out, "1 (/b)") {
		t.Fatalf("log = %q, want only the tabs not saved named", out)
	}
}

// The screen comes from the session the entry was made from, not from the tab
// now at the entry's order: a tab closed after the final comparison closes the
// gap in the orders.
func TestSaveScreensPicksTheSessionByID(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "restore-screens")
	exp := &fakeExporter{screens: map[string]string{"a": "A", "b": "B", "c": "C"}}

	saveScreens(screenSave{Dir: dir, Restore: scrollbackConfig(), Exporter: exp}, []restore.Recorded{
		recorded(0, restore.KindShell, "/b", "b"),
		recorded(1, restore.KindShell, "/c", "c"),
	})

	if got := screenFiles(t, dir); !reflect.DeepEqual(got, map[string]string{"0.vt": "B", "1.vt": "C"}) {
		t.Fatalf("files = %v, want each entry's own session's screen", got)
	}
}

func TestSaveScreensTrimsALargeScreen(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "restore-screens")
	var big strings.Builder
	for i := 0; big.Len() < 3<<20; i++ {
		if i > 0 {
			big.WriteString("\r\n")
		}
		fmt.Fprintf(&big, "line %07d %s", i, strings.Repeat("x", 80))
	}
	exp := &fakeExporter{screens: map[string]string{"s1": big.String()}}

	saveScreens(screenSave{Dir: dir, Restore: scrollbackConfig(), Exporter: exp}, []restore.Recorded{recorded(0, restore.KindShell, "/a", "s1")})

	got := screenFiles(t, dir)["0.vt"]
	if len(got) == 0 || len(got) > restore.MaxScreenBytes {
		t.Fatalf("file is %d bytes, want 1 to %d", len(got), restore.MaxScreenBytes)
	}
	if !strings.HasSuffix(big.String(), strings.TrimPrefix(got, "\x1b[0m")) {
		t.Fatal("file is not the end of the screen")
	}
}

// Tabghostty: restore-tab-size — restored tabs are created at their recorded
// size (design D2, D3; spec session-restore「Recording tab size」「Restoring at
// the recorded size」).

func TestObservedFromCarriesTheTabSize(t *testing.T) {
	list := []session.Info{
		{ID: "a", Order: 0, Cwd: "/a", Agent: "claude", State: session.StateRunning, Cols: 176, Rows: 63},
		{ID: "b", Order: 1, Cwd: "/b", State: session.StateIdle, Cols: 150, Rows: 50},
	}

	got := observedFrom(list, nil)

	if len(got) != 2 || got[0].Cols != 176 || got[0].Rows != 63 || got[1].Cols != 150 || got[1].Rows != 50 {
		t.Fatalf("observed = %+v, want 176x63 and 150x50", got)
	}
}

// The size decides only how big each tab is created: the order, and which tab
// runs its command and which has it staged, stay as they were.
func TestRunRestoreCreatesTabsAtTheRecordedSize(t *testing.T) {
	dir := t.TempDir()
	dirs := makeDirs(t, dir, "a", "b")
	sized := restore.Entry{Order: 0, Cwd: dirs[0], Agent: "claude", Kind: restore.KindAgent, SeenAt: time.Now(), Cols: 176, Rows: 63}
	unsized := restore.Entry{Order: 1, Cwd: dirs[1], Kind: restore.KindShell, SeenAt: time.Now()}
	outOfRange := restore.Entry{Order: 2, Cwd: dirs[0], Agent: "claude", Kind: restore.KindAgent, SeenAt: time.Now(), Cols: 20000, Rows: 63}
	path := writeSnapshot(t, dir, outOfRange, unsized, sized)
	mgr := &fakeManager{}
	logger, logs := testLogger()

	if got := runRestore(mgr, restoreConfig(), path, "", logger); got != 3 {
		t.Fatalf("restored = %d, want 3; log:\n%s", got, logs.String())
	}
	if want := []created{{cwd: dirs[0]}, {cwd: dirs[1]}, {cwd: dirs[0]}}; !sameCreated(mgr.created, want) {
		t.Fatalf("created = %+v, want %+v", mgr.created, want)
	}
	if want := []session.Size{{Cols: 176, Rows: 63}, {}, {}}; !reflect.DeepEqual(mgr.sizes, want) {
		t.Fatalf("sizes = %+v, want %+v", mgr.sizes, want)
	}
	if want := []string{"claude --continue\n", "claude --continue"}; !reflect.DeepEqual(mgr.sent, want) {
		t.Fatalf("sent = %q, want %q", mgr.sent, want)
	}
}

func TestRestoreGroupsByEntry(t *testing.T) {
	dir := t.TempDir()
	bad := t.TempDir()
	const a = "556359ef-8d51-4bfb-8d6a-17b2eb01cfb1"
	const b = "556359ef-8d51-4bfb-8d6a-17b2eb01cfb2"
	path := filepath.Join(dir, "restore.json")
	snap := restore.Snapshot{TabGroups: []tabgroup.Definition{{ID: a, Name: "A"}, {ID: b, Name: "B"}}, Sessions: []restore.Entry{
		{Order: 0, Kind: restore.KindShell, Cwd: bad, TabGroupID: b},
		{Order: 1, Kind: restore.KindShell, Cwd: dir, Memo: "same", TabGroupID: a},
		{Order: 2, Kind: restore.KindShell, Cwd: dir, Memo: "same", TabGroupID: a},
		{Order: 3, Agent: "claude", Cwd: dir, Memo: "same", TabGroupID: b},
	}}
	for i := range snap.Sessions {
		snap.Sessions[i].SeenAt = time.Now()
	}
	if err := restore.Save(path, snap); err != nil {
		t.Fatal(err)
	}
	m := &fakeManager{failAt: map[string]error{bad: fmt.Errorf("failed")}}
	cfg := scrollbackConfig()
	cfg.Enabled = false
	if runRestore(m, cfg, path, "", nil) != 0 || len(m.layout.Groups) > 0 {
		t.Fatal(m)
	}
	cfg.Enabled = true
	cfg.MaxShellTabs = 2
	screens := writeScreens(t, dir, time.Now(), map[int]string{0: "failed", 1: "shell-screen", 2: "skip", 3: "agent-screen"})
	if runRestore(m, cfg, path, screens, nil) != 2 {
		t.Fatal(m)
	}
	view := observeLayout(m)
	if !reflect.DeepEqual(view.Groups, snap.TabGroups) || view.Sessions[0].TabGroupID != a || view.Sessions[1].TabGroupID != b || !reflect.DeepEqual(m.sent, []string{"claude --continue\n"}) ||
		!bytes.Contains(m.preambles[0], []byte("shell-screen")) || !bytes.Contains(m.preambles[1], []byte("agent-screen")) {
		t.Fatal(view, m)
	}
}
