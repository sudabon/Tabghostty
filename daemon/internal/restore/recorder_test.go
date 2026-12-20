package restore

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sudabon/webtabinal/internal/tabgroup"
)

// fakeClock is a deterministic clock the recorder tests advance by hand.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 8, 19, 9, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// recorderHarness wires a recorder to a mutable session list and a tick channel.
type recorderHarness struct {
	t        *testing.T
	path     string
	clock    *fakeClock
	ticks    chan time.Time
	recorder *Recorder

	mu        sync.Mutex
	observed  []Observed
	overrides map[string]string
}

func newRecorderHarness(t *testing.T, observed []Observed) *recorderHarness {
	t.Helper()
	return newRecorderHarnessWith(t, observed, nil)
}

// newRecorderHarnessWith lets a test adjust the options, such as the path or
// Final, before the recorder starts.
func newRecorderHarnessWith(t *testing.T, observed []Observed, adjust func(*RecorderOpts)) *recorderHarness {
	t.Helper()
	h := &recorderHarness{
		t:        t,
		path:     filepath.Join(t.TempDir(), "restore.json"),
		clock:    newFakeClock(),
		ticks:    make(chan time.Time),
		observed: observed,
	}
	opts := RecorderOpts{
		Path:      h.path,
		Observe:   h.observe,
		Overrides: h.overrideMap,
		Now:       h.clock.Now,
		Ticks:     h.ticks,
	}
	if adjust != nil {
		adjust(&opts)
		h.path = opts.Path
	}
	h.recorder = StartRecorder(opts)
	t.Cleanup(func() { h.recorder.Stop() })
	return h
}

func (h *recorderHarness) observe() []Observed {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]Observed(nil), h.observed...)
}

func (h *recorderHarness) overrideMap() map[string]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.overrides
}

func (h *recorderHarness) setObserved(observed []Observed) {
	h.mu.Lock()
	h.observed = observed
	h.mu.Unlock()
}

func (h *recorderHarness) setOverrides(overrides map[string]string) {
	h.mu.Lock()
	h.overrides = overrides
	h.mu.Unlock()
}

// tick drives one recorder cycle synchronously.
func (h *recorderHarness) tick() {
	h.t.Helper()
	h.recorder.Tick()
}

func (h *recorderHarness) load() Snapshot {
	h.t.Helper()
	snap, err := Load(h.path)
	if err != nil {
		h.t.Fatalf("Load: %v", err)
	}
	return snap
}

func (h *recorderHarness) modTime() time.Time {
	h.t.Helper()
	info, err := os.Stat(h.path)
	if err != nil {
		h.t.Fatalf("Stat: %v", err)
	}
	return info.ModTime()
}

func TestEntriesRecordsEveryTabWithADirectory(t *testing.T) {
	now := time.Date(2026, 8, 19, 9, 0, 0, 0, time.UTC)
	observed := []Observed{
		{Order: 0, Cwd: "/a", Memo: "one", Agent: "claude"},
		{Order: 1, Cwd: "/b", Agent: ""},        // plain shell
		{Order: 2, Cwd: "/c", Agent: "generic"}, // no resume command
		{Order: 3, Cwd: "/d", Agent: "codex"},
		{Order: 4, Cwd: "", Agent: "claude"}, // no usable directory
	}

	got := Entries(observed, nil, now)

	want := []Entry{
		{Order: 0, Cwd: "/a", Memo: "one", Agent: "claude", Kind: KindAgent},
		{Order: 1, Cwd: "/b", Kind: KindShell},
		{Order: 2, Cwd: "/c", Kind: KindShell},
		{Order: 3, Cwd: "/d", Agent: "codex", Kind: KindAgent},
	}
	if len(got) != len(want) {
		t.Fatalf("entries = %+v, want %d", got, len(want))
	}
	for i := range want {
		if !got[i].SeenAt.Equal(now) {
			t.Fatalf("entry %d seen_at = %v, want %v", i, got[i].SeenAt, now)
		}
		g := got[i]
		g.SeenAt = time.Time{}
		if !reflect.DeepEqual(g, want[i]) {
			t.Fatalf("entry %d = %+v, want %+v", i, g, want[i])
		}
	}
}

// A plain shell, a tab running a program that is not an agent, an agent with
// no resume command and an agent whose command was turned off are all reopened
// as plain shells, so each is recorded as one with no agent named. Agent and
// shell entries share one list in tab order.
func TestEntriesRecordsTabsWithoutAResumeCommandAsShells(t *testing.T) {
	observed := []Observed{
		{Order: 0, Cwd: "/plain", Memo: "ビルド"},
		{Order: 1, Cwd: "/agent", Agent: "claude"},
		{Order: 2, Cwd: "/generic", Agent: "generic"},
		{Order: 3, Cwd: "/off", Agent: "cursor-agent"},
	}

	got := Entries(observed, map[string]string{"cursor-agent": ""}, time.Now())

	wantKind := []string{KindShell, KindAgent, KindShell, KindShell}
	wantAgent := []string{"", "claude", "", ""}
	if len(got) != len(wantKind) {
		t.Fatalf("entries = %+v, want %d", got, len(wantKind))
	}
	for i := range wantKind {
		if got[i].Order != i || got[i].Cwd != observed[i].Cwd {
			t.Fatalf("entry %d = %+v, want order %d at %s", i, got[i], i, observed[i].Cwd)
		}
		if got[i].Kind != wantKind[i] || got[i].Agent != wantAgent[i] {
			t.Fatalf("entry %d kind/agent = %q/%q, want %q/%q", i, got[i].Kind, got[i].Agent, wantKind[i], wantAgent[i])
		}
		if got[i].Argv != nil || got[i].ResumeSource != "" {
			t.Fatalf("entry %d = %+v, want no argv or resume_source", i, got[i])
		}
	}
	if got[0].Memo != "ビルド" {
		t.Fatalf("shell memo = %q, want it recorded", got[0].Memo)
	}
}

// An exited tab is not reopened, whatever it was running, and a shell with no
// working directory has nowhere to reopen.
func TestEntriesSkipsExitedTabsAndShellsWithoutADirectory(t *testing.T) {
	observed := []Observed{
		{Order: 0, Cwd: "/a", Exited: true},
		{Order: 1, Cwd: "/b", Agent: "claude", Exited: true},
		{Order: 2, Cwd: ""},
		{Order: 3, Cwd: "/live"},
	}

	got := Entries(observed, nil, time.Now())

	if len(got) != 1 || got[0].Cwd != "/live" || got[0].Kind != KindShell {
		t.Fatalf("entries = %+v, want only the live shell at /live", got)
	}
}

func TestEntriesRecordsNotificationMuteForEitherKind(t *testing.T) {
	observed := []Observed{
		{Order: 0, Cwd: "/a", NotificationsMuted: true},
		{Order: 1, Cwd: "/b", Agent: "claude", NotificationsMuted: true},
		{Order: 2, Cwd: "/c"},
	}

	got := Entries(observed, nil, time.Now())

	if len(got) != 3 {
		t.Fatalf("entries = %+v, want 3", got)
	}
	want := []bool{true, true, false}
	for i := range want {
		if got[i].NotificationsMuted != want[i] {
			t.Fatalf("entry %d (%s) muted = %v, want %v", i, got[i].Kind, got[i].NotificationsMuted, want[i])
		}
	}
}

// Every recorded entry names its kind, so a reader can tell an agent tab from
// any other kind of tab from the file alone.
func TestEntriesMarksRecordedTabsAsAgents(t *testing.T) {
	observed := []Observed{
		{Order: 0, Cwd: "/a", Agent: "claude"},
		{Order: 1, Cwd: "/b", Agent: "codex"},
	}

	got := Entries(observed, nil, time.Now())

	if len(got) != 2 {
		t.Fatalf("entries = %+v, want 2", got)
	}
	for i, e := range got {
		if e.Kind != KindAgent {
			t.Fatalf("entry %d kind = %q, want %q", i, e.Kind, KindAgent)
		}
	}
}

func TestEntriesRecordsADisabledAgentAsAShell(t *testing.T) {
	observed := []Observed{{Cwd: "/a", Agent: "cursor-agent"}}

	got := Entries(observed, map[string]string{"cursor-agent": ""}, time.Now())

	if len(got) != 1 || got[0].Kind != KindShell || got[0].Agent != "" {
		t.Fatalf("entries = %+v, want one shell entry for the disabled agent", got)
	}
}

func TestRecorderWritesOnFirstTick(t *testing.T) {
	h := newRecorderHarness(t, []Observed{{Order: 0, Cwd: "/a", Agent: "claude"}})

	h.tick()

	snap := h.load()
	if len(snap.Sessions) != 1 || snap.Sessions[0].Cwd != "/a" {
		t.Fatalf("snapshot = %+v, want one entry for /a", snap.Sessions)
	}
}

func TestRecorderSkipsWriteWhenNothingChanged(t *testing.T) {
	h := newRecorderHarness(t, []Observed{{Order: 0, Cwd: "/a", Agent: "claude"}})
	h.tick()
	before := h.modTime()

	// Time moves on, but the session set has not, so SeenAt drift alone must
	// not trigger a write.
	h.clock.Advance(time.Minute)
	h.tick()
	h.clock.Advance(time.Minute)
	h.tick()

	if got := h.modTime(); !got.Equal(before) {
		t.Fatalf("snapshot was rewritten at %v (was %v) with no change", got, before)
	}
}

func TestRecorderWritesWhenCwdChanges(t *testing.T) {
	h := newRecorderHarness(t, []Observed{{Order: 0, Cwd: "/a", Agent: "claude"}})
	h.tick()

	h.setObserved([]Observed{{Order: 0, Cwd: "/moved", Agent: "claude"}})
	h.clock.Advance(time.Second)
	h.tick()

	snap := h.load()
	if len(snap.Sessions) != 1 || snap.Sessions[0].Cwd != "/moved" {
		t.Fatalf("snapshot = %+v, want the new cwd", snap.Sessions)
	}
}

func TestRecorderWritesWhenMemoChanges(t *testing.T) {
	h := newRecorderHarness(t, []Observed{{Order: 0, Cwd: "/a", Agent: "claude"}})
	h.tick()

	h.setObserved([]Observed{{Order: 0, Cwd: "/a", Memo: "レビュー中", Agent: "claude"}})
	h.tick()

	snap := h.load()
	if len(snap.Sessions) != 1 || snap.Sessions[0].Memo != "レビュー中" {
		t.Fatalf("snapshot = %+v, want the new memo", snap.Sessions)
	}
}

// Toggling only a tab's mute changes what would be restored, so it must reach
// the file; unmuting leaves the key out again.
func TestRecorderWritesWhenMuteChanges(t *testing.T) {
	h := newRecorderHarness(t, []Observed{{Order: 0, Cwd: "/a", Agent: "claude"}})
	h.tick()

	h.setObserved([]Observed{{Order: 0, Cwd: "/a", Agent: "claude", NotificationsMuted: true}})
	h.tick()

	if snap := h.load(); len(snap.Sessions) != 1 || !snap.Sessions[0].NotificationsMuted {
		t.Fatalf("snapshot = %+v, want the entry muted", snap.Sessions)
	}

	h.setObserved([]Observed{{Order: 0, Cwd: "/a", Agent: "claude"}})
	h.tick()

	if snap := h.load(); len(snap.Sessions) != 1 || snap.Sessions[0].NotificationsMuted {
		t.Fatalf("snapshot = %+v, want the entry unmuted", snap.Sessions)
	}
	raw, err := os.ReadFile(h.path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "notifications_muted") {
		t.Fatalf("restore.json = %s, want no notifications_muted key once unmuted", raw)
	}
}

func TestRecorderKeepsATabAsAShellWhenItsAgentExits(t *testing.T) {
	h := newRecorderHarness(t, []Observed{
		{Order: 0, Cwd: "/a", Agent: "claude"},
		{Order: 1, Cwd: "/b", Agent: "codex"},
	})
	h.tick()

	// The agent in /a exits and the tab falls back to a plain shell.
	h.setObserved([]Observed{
		{Order: 0, Cwd: "/a", Agent: ""},
		{Order: 1, Cwd: "/b", Agent: "codex"},
	})
	h.tick()

	snap := h.load()
	if len(snap.Sessions) != 2 {
		t.Fatalf("snapshot = %+v, want both tabs", snap.Sessions)
	}
	if got := snap.Sessions[0]; got.Cwd != "/a" || got.Kind != KindShell || got.Agent != "" {
		t.Fatalf("entry 0 = %+v, want /a recorded as a shell", got)
	}
	if got := snap.Sessions[1]; got.Cwd != "/b" || got.Kind != KindAgent || got.Agent != "codex" {
		t.Fatalf("entry 1 = %+v, want the codex entry unchanged", got)
	}
}

func TestRecorderDropsATabOnceItExits(t *testing.T) {
	h := newRecorderHarness(t, []Observed{
		{Order: 0, Cwd: "/a"},
		{Order: 1, Cwd: "/b", Agent: "codex"},
	})
	h.tick()

	h.setObserved([]Observed{
		{Order: 0, Cwd: "/a", Exited: true},
		{Order: 1, Cwd: "/b", Agent: "codex"},
	})
	h.tick()

	snap := h.load()
	if len(snap.Sessions) != 1 || snap.Sessions[0].Cwd != "/b" {
		t.Fatalf("snapshot = %+v, want only the codex entry", snap.Sessions)
	}
}

func TestRecorderClearsSnapshotWhenTheLastTabCloses(t *testing.T) {
	h := newRecorderHarness(t, []Observed{{Order: 0, Cwd: "/a", Agent: "claude"}})
	h.tick()

	h.setObserved(nil)
	h.tick()

	if snap := h.load(); len(snap.Sessions) != 0 {
		t.Fatalf("snapshot = %+v, want it emptied", snap.Sessions)
	}
}

// A recorder that has never written must still clear a stale file from a
// previous run when the daemon starts with no agent sessions.
func TestRecorderClearsAStaleSnapshotOnFirstTick(t *testing.T) {
	h := newRecorderHarness(t, nil)
	stale := Snapshot{Sessions: []Entry{{Cwd: "/gone", Agent: "claude"}}}
	if err := Save(h.path, stale); err != nil {
		t.Fatal(err)
	}

	h.tick()

	if snap := h.load(); len(snap.Sessions) != 0 {
		t.Fatalf("snapshot = %+v, want the stale entry cleared", snap.Sessions)
	}
}

func TestRecorderFollowsLiveOverrides(t *testing.T) {
	h := newRecorderHarness(t, []Observed{{Order: 0, Cwd: "/a", Agent: "cursor-agent"}})
	h.tick()
	if snap := h.load(); len(snap.Sessions) != 1 || snap.Sessions[0].Kind != KindAgent {
		t.Fatalf("snapshot = %+v, want the cursor-agent entry", snap.Sessions)
	}

	h.setOverrides(map[string]string{"cursor-agent": ""})
	h.tick()

	snap := h.load()
	if len(snap.Sessions) != 1 || snap.Sessions[0].Kind != KindShell || snap.Sessions[0].Agent != "" {
		t.Fatalf("snapshot = %+v, want the newly disabled agent recorded as a shell", snap.Sessions)
	}
}

func TestRecorderStopWritesAFinalSnapshot(t *testing.T) {
	h := newRecorderHarness(t, []Observed{{Order: 0, Cwd: "/a", Agent: "claude"}})
	h.tick()

	// A change that no tick observes must still reach disk on shutdown.
	h.setObserved([]Observed{
		{Order: 0, Cwd: "/a", Agent: "claude"},
		{Order: 1, Cwd: "/late", Agent: "codex"},
	})
	h.recorder.Stop()

	snap := h.load()
	if len(snap.Sessions) != 2 || snap.Sessions[1].Cwd != "/late" {
		t.Fatalf("snapshot = %+v, want the final write to include /late", snap.Sessions)
	}
}

func TestRecorderStopIsIdempotent(t *testing.T) {
	h := newRecorderHarness(t, []Observed{{Order: 0, Cwd: "/a", Agent: "claude"}})

	h.recorder.Stop()
	h.recorder.Stop()

	if snap := h.load(); len(snap.Sessions) != 1 {
		t.Fatalf("snapshot = %+v, want one entry", snap.Sessions)
	}
}

func TestRecorderTicksOnItsInterval(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restore.json")
	ticks := make(chan time.Time)
	r := StartRecorder(RecorderOpts{
		Path:      path,
		Observe:   func() []Observed { return []Observed{{Cwd: "/a", Agent: "claude"}} },
		Overrides: func() map[string]string { return nil },
		Ticks:     ticks,
	})
	t.Cleanup(r.Stop)

	ticks <- time.Now()
	// The next send only proceeds once the loop is back at its select, which
	// means the previous tick has completed.
	ticks <- time.Now()

	snap, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(snap.Sessions) != 1 {
		t.Fatalf("snapshot = %+v, want the ticked write", snap.Sessions)
	}
}

// Tabghostty: add-precise-agent-resume — session-restore「Recording resume
// commands」(design D13, assumptions A13, A14).

const (
	recUUID  = "0f1c2d3e-0000-4000-8000-000000000001"
	recUUID2 = "9e8d7c6b-0000-4000-8000-000000000003"
)

func claudeArgv(id string) []string { return []string{"claude", "--resume", id} }

func TestEntriesCarriesTheResumeRecordOfAgentTabs(t *testing.T) {
	now := time.Date(2026, 8, 19, 9, 0, 0, 0, time.UTC)
	got := Entries([]Observed{
		{Order: 0, Cwd: "/Users/me/proj", Agent: "claude", Argv: claudeArgv(recUUID), ResumeSource: "hook:claude"},
		{Order: 1, Cwd: "/Users/me/proj", Agent: "claude"},
	}, nil, now)

	if len(got) != 2 {
		t.Fatalf("entries = %+v", got)
	}
	if got[0].Kind != KindAgent || got[0].Cwd != "/Users/me/proj" ||
		!reflect.DeepEqual(got[0].Argv, claudeArgv(recUUID)) || got[0].ResumeSource != "hook:claude" {
		t.Fatalf("entry = %+v, want the record's argv and source at the tab's cwd", got[0])
	}
	if got[1].Argv != nil || got[1].ResumeSource != "" {
		t.Fatalf("entry = %+v, want no argv or resume_source without a record", got[1])
	}
}

// Only agent entries carry a recorded command; holding one does not make a
// tab an agent tab.
func TestEntriesLeavesTheRecordOffShellEntries(t *testing.T) {
	now := time.Date(2026, 8, 19, 9, 0, 0, 0, time.UTC)
	pi := []string{"pi", "--session", recUUID}
	got := Entries([]Observed{
		{Order: 0, Cwd: "/a", Agent: "", Argv: pi, ResumeSource: "osc7577"},
		{Order: 1, Cwd: "/b", Agent: "pi", Argv: pi, ResumeSource: "osc7577"},
		{Order: 2, Cwd: "/c", Agent: "claude", Argv: claudeArgv(recUUID), ResumeSource: "hook:claude"},
	}, map[string]string{"claude": ""}, now)

	for _, e := range got {
		if e.Kind != KindShell || e.Argv != nil || e.ResumeSource != "" || e.Agent != "" {
			t.Fatalf("entry = %+v, want a shell entry without argv", e)
		}
	}
}

func TestEntriesNormalizesAnEmptyArgv(t *testing.T) {
	now := time.Date(2026, 8, 19, 9, 0, 0, 0, time.UTC)
	got := Entries([]Observed{{Order: 0, Cwd: "/a", Agent: "claude", Argv: []string{}, ResumeSource: "hook:claude"}}, nil, now)
	if got[0].Argv != nil || got[0].ResumeSource != "" {
		t.Fatalf("entry = %+v, want an empty argv recorded as none", got[0])
	}
}

func TestEntriesCopiesArgv(t *testing.T) {
	now := time.Date(2026, 8, 19, 9, 0, 0, 0, time.UTC)
	argv := claudeArgv(recUUID)
	got := Entries([]Observed{{Order: 0, Cwd: "/a", Agent: "claude", Argv: argv, ResumeSource: "hook:claude"}}, nil, now)
	argv[2] = "tampered"
	if got[0].Argv[2] != recUUID {
		t.Fatal("the entry shares the observed argv")
	}
}

func TestRecorderWritesWhenTheResumeRecordChanges(t *testing.T) {
	h := newRecorderHarness(t, []Observed{{Order: 0, Cwd: "/a", Agent: "claude", Argv: claudeArgv(recUUID), ResumeSource: "hook:claude"}})
	h.tick()
	if snap := h.load(); !reflect.DeepEqual(snap.Sessions[0].Argv, claudeArgv(recUUID)) {
		t.Fatalf("snapshot = %+v, want the first conversation", snap.Sessions)
	}

	h.setObserved([]Observed{{Order: 0, Cwd: "/a", Agent: "claude", Argv: claudeArgv(recUUID2), ResumeSource: "hook:claude"}})
	h.tick()
	if snap := h.load(); !reflect.DeepEqual(snap.Sessions[0].Argv, claudeArgv(recUUID2)) {
		t.Fatalf("snapshot = %+v, want the conversation after /clear", snap.Sessions)
	}

	h.setObserved([]Observed{{Order: 0, Cwd: "/a", Agent: "claude"}})
	h.tick()
	snap := h.load()
	if snap.Sessions[0].Argv != nil || snap.Sessions[0].ResumeSource != "" {
		t.Fatalf("snapshot = %+v, want the removed record gone", snap.Sessions)
	}
	raw, err := os.ReadFile(h.path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"argv"`) || strings.Contains(string(raw), `"resume_source"`) {
		t.Fatalf("file = %s, want no argv or resume_source key", raw)
	}
}

func TestRecorderDoesNotRewriteForAnEmptyArgv(t *testing.T) {
	h := newRecorderHarness(t, []Observed{{Order: 0, Cwd: "/a", Agent: "claude"}})
	h.tick()
	before := h.modTime()

	h.setObserved([]Observed{{Order: 0, Cwd: "/a", Agent: "claude", Argv: []string{}}})
	h.clock.Advance(time.Minute)
	h.tick()

	if got := h.modTime(); !got.Equal(before) {
		t.Fatalf("snapshot was rewritten at %v (was %v) for an empty argv", got, before)
	}
}

// Tabghostty: resume-keep-flags — session-restore「Recording kept resume
// flags」(design D6).

func TestEntriesCarriesKeptResumeFlags(t *testing.T) {
	now := time.Date(2026, 8, 19, 9, 0, 0, 0, time.UTC)
	flags := []string{"--model", "opus"}
	got := Entries([]Observed{
		{Order: 0, Cwd: "/a", Agent: "claude", Argv: claudeArgv(recUUID), ResumeSource: "hook:claude", Flags: flags},
	}, nil, now)

	if !reflect.DeepEqual(got[0].ResumeFlags, []string{"--model", "opus"}) {
		t.Fatalf("entry = %+v, want resume_flags --model opus", got[0])
	}
	flags[1] = "tampered"
	if got[0].ResumeFlags[1] != "opus" {
		t.Fatal("the entry shares the observed flags")
	}
}

func TestEntriesLeavesResumeFlagsOffOtherEntries(t *testing.T) {
	now := time.Date(2026, 8, 19, 9, 0, 0, 0, time.UTC)
	flags := []string{"--model", "opus"}
	pi := []string{"pi", "--session", recUUID}
	got := Entries([]Observed{
		{Order: 0, Cwd: "/a", Agent: "pi", Argv: pi, ResumeSource: "osc7577", Flags: flags},
		{Order: 1, Cwd: "/b", Agent: "claude", ResumeSource: "hook:claude", Flags: flags},
		{Order: 2, Cwd: "/c", Agent: "", Argv: claudeArgv(recUUID), ResumeSource: "hook:claude", Flags: flags},
		{Order: 3, Cwd: "/d", Agent: "codex", Argv: []string{"codex", "resume", recUUID}, ResumeSource: "hook:codex", Flags: flags},
		{Order: 4, Cwd: "/e", Agent: "claude", Argv: claudeArgv(recUUID), ResumeSource: "hook:claude", Flags: []string{}},
		{Order: 5, Cwd: "/f", Agent: "claude", Argv: claudeArgv(recUUID), ResumeSource: "hook:claude"},
	}, nil, now)

	for _, e := range got {
		if e.ResumeFlags != nil {
			t.Fatalf("entry %d = %+v, want no resume_flags", e.Order, e)
		}
	}
}

func TestRecorderWritesWhenResumeFlagsChange(t *testing.T) {
	observed := func(flags []string) []Observed {
		return []Observed{{Order: 0, Cwd: "/a", Agent: "claude", Argv: claudeArgv(recUUID), ResumeSource: "hook:claude", Flags: flags}}
	}
	h := newRecorderHarness(t, observed([]string{"--model", "opus"}))
	h.tick()
	if snap := h.load(); !reflect.DeepEqual(snap.Sessions[0].ResumeFlags, []string{"--model", "opus"}) {
		t.Fatalf("snapshot = %+v, want resume_flags --model opus", snap.Sessions)
	}

	h.setObserved(observed([]string{"--model", "sonnet"}))
	h.tick()
	if snap := h.load(); !reflect.DeepEqual(snap.Sessions[0].ResumeFlags, []string{"--model", "sonnet"}) {
		t.Fatalf("snapshot = %+v, want the changed flags written", snap.Sessions)
	}

	h.setObserved(observed(nil))
	h.tick()
	raw, err := os.ReadFile(h.path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "resume_flags") || !strings.Contains(string(raw), `"argv"`) {
		t.Fatalf("file = %s, want argv kept and no resume_flags key", raw)
	}
}

func TestRecorderDoesNotRewriteForEmptyResumeFlags(t *testing.T) {
	observed := func(flags []string) []Observed {
		return []Observed{{Order: 0, Cwd: "/a", Agent: "claude", Argv: claudeArgv(recUUID), ResumeSource: "hook:claude", Flags: flags}}
	}
	h := newRecorderHarness(t, observed(nil))
	h.tick()
	before := h.modTime()

	h.setObserved(observed([]string{}))
	h.clock.Advance(time.Minute)
	h.tick()

	if got := h.modTime(); !got.Equal(before) {
		t.Fatalf("snapshot was rewritten at %v (was %v) for empty flags", got, before)
	}
}

// Tabghostty: restore-scrollback — Final, called once by Stop with the final
// snapshot's entries and the sessions they were made from (design D1, A3, A4).

// finalRecorder records every Final call.
type finalRecorder struct {
	mu    sync.Mutex
	calls [][]Recorded
}

func (f *finalRecorder) final(recorded []Recorded) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, recorded)
}

func (f *finalRecorder) get() [][]Recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]Recorded(nil), f.calls...)
}

func withFinal(f *finalRecorder) func(*RecorderOpts) {
	return func(o *RecorderOpts) { o.Final = f.final }
}

// checkFinal checks that Final was called once, with the entries of the
// snapshot on disk paired with the sessions they were made from.
func checkFinal(t *testing.T, h *recorderHarness, f *finalRecorder, wantIDs []string) {
	t.Helper()
	calls := f.get()
	if len(calls) != 1 {
		t.Fatalf("Final called %d times, want once", len(calls))
	}
	got := calls[0]
	disk := h.load().Sessions
	if len(got) != len(wantIDs) || len(disk) != len(wantIDs) {
		t.Fatalf("Final got %+v with snapshot %+v, want %d entries", got, disk, len(wantIDs))
	}
	entries := make([]Entry, len(got))
	for i, r := range got {
		if r.SessionID != wantIDs[i] {
			t.Fatalf("entry %d session = %q, want %q", i, r.SessionID, wantIDs[i])
		}
		entries[i] = r.Entry
	}
	if !entriesEqual(entries, disk) {
		t.Fatalf("Final entries = %+v, want the snapshot on disk %+v", entries, disk)
	}
}

func TestRecorderStopCallsFinalWithTheWrittenEntries(t *testing.T) {
	f := &finalRecorder{}
	h := newRecorderHarnessWith(t, []Observed{{ID: "s1", Order: 0, Cwd: "/a", Agent: "claude"}}, withFinal(f))
	h.tick()

	// The final comparison writes a changed set: an exited tab and a tab with
	// no directory are left out, and the IDs follow the entries.
	h.setObserved([]Observed{
		{ID: "s1", Order: 0, Cwd: "/a", Agent: "claude"},
		{ID: "s2", Order: 1, Cwd: "/b", Exited: true},
		{ID: "s3", Order: 2, Cwd: ""},
		{ID: "s4", Order: 3, Cwd: "/d", Memo: "ビルド"},
	})
	h.recorder.Stop()

	checkFinal(t, h, f, []string{"s1", "s4"})
	if got := f.get()[0]; got[1].Order != 3 || got[1].Kind != KindShell || got[1].Memo != "ビルド" {
		t.Fatalf("second entry = %+v, want the shell tab at order 3", got[1])
	}
}

func TestRecorderStopCallsFinalWhenNothingChanged(t *testing.T) {
	f := &finalRecorder{}
	h := newRecorderHarnessWith(t, []Observed{
		{ID: "s1", Order: 0, Cwd: "/a"},
		{ID: "s2", Order: 1, Cwd: "/b", Agent: "codex"},
	}, withFinal(f))
	h.tick()
	before := h.modTime()

	h.clock.Advance(time.Minute)
	h.recorder.Stop()

	if got := h.modTime(); !got.Equal(before) {
		t.Fatal("the final comparison rewrote an unchanged snapshot")
	}
	checkFinal(t, h, f, []string{"s1", "s2"})
}

// When the final snapshot cannot be written, the snapshot on disk does not
// list what Final would save screens for, so Final is not called.
func TestRecorderStopSkipsFinalWhenTheWriteFails(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f := &finalRecorder{}
	h := newRecorderHarnessWith(t, []Observed{{ID: "s1", Order: 0, Cwd: "/a"}}, func(o *RecorderOpts) {
		o.Path = filepath.Join(blocker, "restore.json")
		o.Final = f.final
	})

	h.recorder.Stop()

	if calls := f.get(); len(calls) != 0 {
		t.Fatalf("Final called %d times after a failed write, want never", len(calls))
	}
}

func TestRecorderTicksDoNotCallFinal(t *testing.T) {
	f := &finalRecorder{}
	h := newRecorderHarnessWith(t, []Observed{{ID: "s1", Order: 0, Cwd: "/a"}}, withFinal(f))

	h.ticks <- time.Now()
	h.setObserved([]Observed{{ID: "s1", Order: 0, Cwd: "/moved"}})
	h.ticks <- time.Now()
	// A send proceeds only once the loop is back at its select, so the ticks
	// before it have completed.
	h.ticks <- time.Now()

	if calls := f.get(); len(calls) != 0 {
		t.Fatalf("Final called %d times by ticks, want never", len(calls))
	}
	h.recorder.Stop()
	h.recorder.Stop()
	checkFinal(t, h, f, []string{"s1"})
}

func TestRecorderStopWithoutFinal(t *testing.T) {
	h := newRecorderHarness(t, []Observed{{ID: "s1", Order: 0, Cwd: "/a"}})

	h.recorder.Stop()

	if snap := h.load(); len(snap.Sessions) != 1 || snap.Sessions[0].Cwd != "/a" {
		t.Fatalf("snapshot = %+v, want the final write without Final", snap.Sessions)
	}
}

// Tabghostty: restore-tab-size — session-restore「Recording tab size」(design
// D1).

func TestRecorderEntriesCarryTheTabSize(t *testing.T) {
	now := time.Date(2026, 8, 19, 9, 0, 0, 0, time.UTC)
	observed := []Observed{
		{Order: 0, Cwd: "/a", Agent: "claude", Cols: 176, Rows: 63},
		{Order: 1, Cwd: "/b", Cols: 150, Rows: 50},
	}

	got := Entries(observed, nil, now)

	if len(got) != 2 {
		t.Fatalf("entries = %+v, want 2", got)
	}
	if got[0].Kind != KindAgent || got[0].Cols != 176 || got[0].Rows != 63 {
		t.Fatalf("agent entry = %+v, want kind agent at 176x63", got[0])
	}
	if got[1].Kind != KindShell || got[1].Cols != 150 || got[1].Rows != 50 {
		t.Fatalf("shell entry = %+v, want kind shell at 150x50", got[1])
	}
}

func TestRecorderWritesWhenOnlyTheTabSizeChanges(t *testing.T) {
	h := newRecorderHarness(t, []Observed{{Order: 0, Cwd: "/a", Agent: "claude", Cols: 176, Rows: 63}})
	h.tick()

	h.setObserved([]Observed{{Order: 0, Cwd: "/a", Agent: "claude", Cols: 150, Rows: 50}})
	h.tick()

	snap := h.load()
	if len(snap.Sessions) != 1 || snap.Sessions[0].Cols != 150 || snap.Sessions[0].Rows != 50 {
		t.Fatalf("snapshot = %+v, want the entry at 150x50", snap.Sessions)
	}
}

func TestRecorderSkipsWriteWhenTheTabSizeIsUnchanged(t *testing.T) {
	observed := []Observed{{Order: 0, Cwd: "/a", Agent: "claude", Cols: 176, Rows: 63}}
	h := newRecorderHarness(t, observed)
	h.tick()
	before := h.modTime()

	h.setObserved([]Observed{{Order: 0, Cwd: "/a", Agent: "claude", Cols: 176, Rows: 63}})
	h.clock.Advance(time.Minute)
	h.tick()

	if got := h.modTime(); !got.Equal(before) {
		t.Fatalf("snapshot was rewritten at %v (was %v) with the same size", got, before)
	}
	if snap := h.load(); len(snap.Sessions) != 1 || snap.Sessions[0].Cols != 176 || snap.Sessions[0].Rows != 63 {
		t.Fatalf("snapshot = %+v, want the entry at 176x63", snap.Sessions)
	}
}

func TestRecordGroupChanges(t *testing.T) {
	clock := newFakeClock()
	dir := t.TempDir()
	path := filepath.Join(dir, "tabs", "restore.json")
	view := Observation{Sessions: []Observed{{Cwd: dir, Memo: "same"}, {Cwd: dir, Memo: "same", Order: 1, Agent: "claude"}}, Groups: []tabgroup.Definition{{ID: groupA, Name: "A"}, {ID: groupB, Name: "Empty"}}}
	r := StartRecorder(RecorderOpts{Path: path, ObserveLayout: func() Observation { return view }, Now: clock.Now, Ticks: make(chan time.Time)})
	defer r.Stop()
	r.Tick()
	first := clock.Now()
	clock.Advance(time.Minute)
	if _, ok := r.tick(); !ok {
		t.Fatal("compare failed")
	}
	if s, err := Load(path); err != nil || !s.UpdatedAt.Equal(first) {
		t.Fatal("unnecessary write", s, err)
	}
	view.Sessions[1].TabGroupID = groupA
	r.Tick()
	if s, err := Load(path); err != nil || s.Sessions[0].TabGroupID != "" || s.Sessions[1].TabGroupID != groupA {
		t.Fatal(s, err)
	}
	view.Groups[1].Name = "Renamed"
	parent := filepath.Dir(path)
	if err := os.Rename(parent, parent+".bak"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(parent, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.tick(); ok {
		t.Fatal("failed write marked successful")
	}
	if err := os.Remove(parent); err != nil {
		t.Fatal(err)
	}
	r.Tick()
	if s, err := Load(path); err != nil || s.TabGroups[1].Name != "Renamed" {
		t.Fatal("retry", s, err)
	}
	view.Sessions = nil
	r.Tick()
	view.Groups[1].Name = "Final"
	r.Stop()
	if s, err := Load(path); err != nil || len(s.Sessions) != 0 || !reflect.DeepEqual(s.TabGroups, view.Groups) {
		t.Fatal(s, err)
	}
}
