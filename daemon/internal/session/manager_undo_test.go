// Tabghostty: tests for closing a tab the user can undo — hiding, the grace
// period, the recently closed list, and reopening (openspec/changes/add-undo-close-tab
// tasks 3.2–3.6 and 6.1, spec undo-close-tab).
package session

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/sudabon/webtabinal/internal/resume"
)

const testResumeUUID = "0f1c2d3e-0000-4000-8000-000000000001"

// undoManager is a manager on /bin/sh whose config.json also holds extra, a
// list of top-level members starting with a comma (or empty).
func undoManager(t *testing.T, extra string) *Manager {
	t.Helper()
	store := newManagerConfig(t, `{"shell":"/bin/sh","auth_token":"test","color_scheme":"dark"`+extra+`}`)
	m := NewManager(store, log.New(io.Discard, "", 0))
	t.Cleanup(m.Close)
	return m
}

func mustCreate(t *testing.T, m *Manager, cwd string) *Session {
	t.Helper()
	s, err := m.Create(cwd)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func listIDs(m *Manager) []string {
	var out []string
	for _, info := range m.List() {
		out = append(out, info.ID)
	}
	return out
}

func waitWithin(t *testing.T, what string, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s", timeout, what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitOutput waits until the session's ring holds want. Commands are typed as
// `echo wa""nt`, so the echo of the typed line never matches.
func waitOutput(t *testing.T, s *Session, want string) {
	t.Helper()
	waitWithin(t, fmt.Sprintf("%q in the output", want), shellTestTimeout, func() bool {
		return bytes.Contains(s.Ring.Bytes(), []byte(want))
	})
}

func processAlive(pid int) bool {
	return pid > 0 && syscall.Kill(pid, 0) == nil
}

func hiddenOf(t *testing.T, m *Manager, id string) *hiddenSession {
	t.Helper()
	m.mu.RLock()
	defer m.mu.RUnlock()
	h := m.hidden[id]
	if h == nil {
		t.Fatalf("session %s is not hidden", id)
	}
	return h
}

func closedTab(m *Manager, id string) (ClosedTab, bool) {
	for _, c := range m.ClosedTabs() {
		if c.ID == id {
			return c, true
		}
	}
	return ClosedTab{}, false
}

// trapHUP makes the session's shell write "hup" to a file when it gets SIGHUP,
// then exit, and returns the file.
func trapHUP(t *testing.T, s *Session) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "hup")
	mustWrite(t, s, fmt.Sprintf("trap 'echo hup > %s; exit 0' HUP; echo rea\"\"dy\n", f))
	waitOutput(t, s, "ready")
	return f
}

func gotHUP(f string) bool {
	b, err := os.ReadFile(f)
	return err == nil && strings.Contains(string(b), "hup")
}

// --- 3.2: hiding

func TestDeleteHidesARunningSession(t *testing.T) {
	m := undoManager(t, "")
	a, b, c := mustCreate(t, m, t.TempDir()), mustCreate(t, m, t.TempDir()), mustCreate(t, m, t.TempDir())
	pid := b.CmdProcessPID()

	if err := m.Delete(b.ID); err != nil {
		t.Fatal(err)
	}
	if got, want := listIDs(m), []string{a.ID, c.ID}; !slices.Equal(got, want) {
		t.Fatalf("List = %v, want %v", got, want)
	}
	if got := m.List(); got[0].Order != 0 || got[1].Order != 1 {
		t.Fatalf("orders = %d, %d; want 0, 1", got[0].Order, got[1].Order)
	}
	if _, ok := m.Get(b.ID); ok {
		t.Fatal("Get found the hidden session")
	}
	if !m.IsHidden(b.ID) {
		t.Fatal("IsHidden = false for the closed session")
	}
	if s, ok := m.lookup(b.ID); !ok || s != b {
		t.Fatal("lookup lost the hidden session")
	}
	if !processAlive(pid) || b.Info().State == StateExited {
		t.Fatalf("the hidden session's shell (pid %d) is not running", pid)
	}

	if err := m.Reorder([]string{a.ID, b.ID}); err == nil {
		t.Fatal("Reorder accepted the hidden session's ID")
	}
	if err := m.Reorder([]string{c.ID, a.ID}); err != nil {
		t.Fatalf("Reorder of the listed sessions: %v", err)
	}
	if err := m.Delete(b.ID); err == nil || err.Error() != "session not found" {
		t.Fatalf("second Delete = %v, want session not found", err)
	}
	if !m.IsHidden(b.ID) {
		t.Fatal("the second Delete changed the hidden session")
	}
	item, ok := closedTab(m, b.ID)
	if !ok || !item.Hidden {
		t.Fatalf("ClosedTabs item = %+v, %v; want hidden", item, ok)
	}
}

func TestAutoClosedTabIsNotRemembered(t *testing.T) {
	store := newManagerConfig(t, `{"close_tab_on_clean_exit":true,"shell":"/bin/zsh","auth_token":"test"}`)
	code := 0
	s := &Session{ID: "s1", State: StateExited, ExitCode: &code}
	m := &Manager{sessions: map[string]*Session{s.ID: s}, order: []string{s.ID}, cfg: store}

	m.handleExit(s)

	if len(m.List()) != 0 {
		t.Fatal("the cleanly exited tab was not closed")
	}
	if got := m.ClosedTabs(); len(got) != 0 {
		t.Fatalf("ClosedTabs = %+v, want none", got)
	}
	if _, err := m.ReopenClosed(); !errors.Is(err, ErrNothingToReopen) {
		t.Fatalf("ReopenClosed = %v, want ErrNothingToReopen", err)
	}
}

func TestRestartedTabIsNotRemembered(t *testing.T) {
	m := undoManager(t, "")
	s := mustCreate(t, m, t.TempDir())
	s.mu.Lock()
	s.State = StateExited
	s.mu.Unlock()

	if _, err := m.Restart(s.ID); err != nil {
		t.Fatal(err)
	}
	if got := m.ClosedTabs(); len(got) != 0 {
		t.Fatalf("ClosedTabs = %+v, want none", got)
	}
}

// --- 3.3: end of the grace period

func TestGracePeriodEndSendsSIGHUPAndRemembers(t *testing.T) {
	m := undoManager(t, `,"undo_close":{"grace_seconds":1}`)
	s := mustCreate(t, m, t.TempDir())
	f := trapHUP(t, s)
	pid := s.CmdProcessPID()

	if err := m.Delete(s.ID); err != nil {
		t.Fatal(err)
	}
	if gotHUP(f) {
		t.Fatal("the shell got SIGHUP before the grace period ended")
	}
	waitWithin(t, "SIGHUP and the shell's exit", 2*time.Second, func() bool {
		return gotHUP(f) && !processAlive(pid)
	})
	waitWithin(t, "the recently closed entry", time.Second, func() bool {
		item, ok := closedTab(m, s.ID)
		return ok && !item.Hidden
	})
	if m.IsHidden(s.ID) {
		t.Fatal("the session is still hidden")
	}
	if slices.Contains(listIDs(m), s.ID) {
		t.Fatal("the expired session is listed")
	}
}

func TestShellExitWhileHiddenMovesToTheListAtOnce(t *testing.T) {
	m := undoManager(t, "") // the default ten seconds
	s := mustCreate(t, m, t.TempDir())
	mustWrite(t, s, "echo rea\"\"dy\n")
	waitOutput(t, s, "ready")

	if err := m.Delete(s.ID); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, s, "exit\n")
	waitWithin(t, "the entry for the exited shell", 3*time.Second, func() bool {
		item, ok := closedTab(m, s.ID)
		return ok && !item.Hidden
	})
	if m.IsHidden(s.ID) {
		t.Fatal("the exited session is still hidden")
	}
	if _, ok := m.lookup(s.ID); ok {
		t.Fatal("the exited session is still kept")
	}
	if slices.Contains(listIDs(m), s.ID) {
		t.Fatal("the exited session is listed")
	}
}

func TestGracePeriodEndAndReopenRace(t *testing.T) {
	// A shell that cannot start makes reopening an entry fail, so each round
	// ends in exactly one of two states without spawning anything.
	store := newManagerConfig(t, `{"shell":"/definitely/missing","auth_token":"test","color_scheme":"dark"}`)
	m := &Manager{sessions: map[string]*Session{}, cfg: store}
	reopened, expired := 0, 0
	for i := range 100 {
		s := &Session{ID: fmt.Sprintf("s%d", i), State: StateIdle}
		m.mu.Lock()
		m.sessions[s.ID] = s
		m.order = []string{s.ID}
		m.mu.Unlock()
		if err := m.Delete(s.ID); err != nil {
			t.Fatal(err)
		}
		h := hiddenOf(t, m, s.ID)

		var wg sync.WaitGroup
		var got *Session
		var reopenErr error
		wg.Add(2)
		go func() { defer wg.Done(); m.expire(h) }()
		go func() { defer wg.Done(); got, reopenErr = m.ReopenClosed() }()
		wg.Wait()

		s.mu.Lock()
		closed := s.closed
		s.mu.Unlock()
		_, visible := m.Get(s.ID)
		m.mu.Lock()
		entries := m.closed.list()
		m.mu.Unlock()
		switch {
		case reopenErr == nil:
			reopened++
			if got != s || !visible || closed || len(entries) != 0 || m.IsHidden(s.ID) {
				t.Fatalf("round %d reopened: got=%v visible=%v closed=%v entries=%d", i, got == s, visible, closed, len(entries))
			}
		default:
			expired++
			if errors.Is(reopenErr, ErrNothingToReopen) || visible || !closed || len(entries) != 1 || entries[0].ID != s.ID {
				t.Fatalf("round %d expired: err=%v visible=%v closed=%v entries=%d", i, reopenErr, visible, closed, len(entries))
			}
			if _, kept := m.lookup(s.ID); kept {
				t.Fatalf("round %d: the expired session is still kept", i)
			}
		}

		m.mu.Lock()
		m.forgetClosedLocked()
		delete(m.sessions, s.ID)
		m.order = nil
		m.mu.Unlock()
	}
	t.Logf("reopened %d, expired first %d", reopened, expired)
}

// --- 3.4: ending at once

func TestDeleteWithoutGracePeriodEndsAtOnce(t *testing.T) {
	m := undoManager(t, `,"undo_close":{"grace_seconds":0}`)
	s := mustCreate(t, m, t.TempDir())
	f := trapHUP(t, s)
	pid := s.CmdProcessPID()

	if err := m.Delete(s.ID); err != nil {
		t.Fatal(err)
	}
	if !gotHUP(f) || processAlive(pid) {
		t.Fatalf("after Delete returned: hup=%v alive=%v, want SIGHUP delivered and the shell gone", gotHUP(f), processAlive(pid))
	}
	if m.IsHidden(s.ID) || slices.Contains(listIDs(m), s.ID) {
		t.Fatal("the session is hidden or listed")
	}
	item, ok := closedTab(m, s.ID)
	if !ok || item.Hidden {
		t.Fatalf("ClosedTabs item = %+v, %v; want not hidden", item, ok)
	}
}

func TestDeleteExitedTabGoesStraightToTheList(t *testing.T) {
	m := undoManager(t, `,"close_tab_on_clean_exit":false`)
	s := mustCreate(t, m, t.TempDir())
	mustWrite(t, s, "exit 3\n")
	waitWithin(t, "the shell's exit", shellTestTimeout, func() bool { return s.Info().State == StateExited })

	if err := m.Delete(s.ID); err != nil {
		t.Fatal(err)
	}
	if m.IsHidden(s.ID) {
		t.Fatal("an exited session was hidden")
	}
	item, ok := closedTab(m, s.ID)
	if !ok || item.Hidden || item.Agent != "" {
		t.Fatalf("ClosedTabs item = %+v, %v; want not hidden with no agent", item, ok)
	}
}

// --- 3.5: reopening

func TestReopenWithinTheGracePeriod(t *testing.T) {
	m := undoManager(t, "")
	a, b, c := mustCreate(t, m, t.TempDir()), mustCreate(t, m, t.TempDir()), mustCreate(t, m, t.TempDir())
	mustWrite(t, b, "echo be\"\"fore\n")
	waitOutput(t, b, "before")
	pid := b.CmdProcessPID()

	if err := m.Delete(b.ID); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, b, "echo dur\"\"ing\n")
	waitOutput(t, b, "during")

	got, err := m.ReopenClosed()
	if err != nil {
		t.Fatal(err)
	}
	if got != b || got.ID != b.ID || got.CmdProcessPID() != pid || !processAlive(pid) {
		t.Fatalf("reopened %s (pid %d), want the same session %s (pid %d) still running", got.ID, got.CmdProcessPID(), b.ID, pid)
	}
	if want := []string{a.ID, b.ID, c.ID}; !slices.Equal(listIDs(m), want) {
		t.Fatalf("List = %v, want %v", listIDs(m), want)
	}
	if m.IsHidden(b.ID) || len(m.ClosedTabs()) != 0 {
		t.Fatal("the reopened session is still among the closed tabs")
	}
	ring := b.Ring.Bytes()
	if !bytes.Contains(ring, []byte("before")) || !bytes.Contains(ring, []byte("during")) {
		t.Fatalf("ring lacks the output from before and during the close:\n%s", ring)
	}
}

func TestReopenMostRecentFirst(t *testing.T) {
	m := undoManager(t, "")
	a, b, c := mustCreate(t, m, t.TempDir()), mustCreate(t, m, t.TempDir()), mustCreate(t, m, t.TempDir())
	if err := m.Delete(b.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(c.ID); err != nil {
		t.Fatal(err)
	}

	first, err := m.ReopenClosed()
	if err != nil || first != c {
		t.Fatalf("first reopen = %v, %v; want C", first, err)
	}
	second, err := m.ReopenClosed()
	if err != nil || second != b {
		t.Fatalf("second reopen = %v, %v; want B", second, err)
	}
	want := []string{a.ID, b.ID, c.ID}
	if !slices.Equal(listIDs(m), want) {
		t.Fatalf("List = %v, want %v", listIDs(m), want)
	}
	if _, err := m.ReopenClosed(); !errors.Is(err, ErrNothingToReopen) {
		t.Fatalf("third reopen = %v, want ErrNothingToReopen", err)
	}
	if !slices.Equal(listIDs(m), want) {
		t.Fatalf("List after a failed reopen = %v, want %v", listIDs(m), want)
	}
}

// addClosedEntry puts e on the recently closed list as the latest close.
func addClosedEntry(m *Manager, e closedEntry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closeSeq++
	e.seq = m.closeSeq
	if e.ClosedAt.IsZero() {
		e.ClosedAt = time.Now()
	}
	m.closed.add(e)
}

// captureReopen replaces what a reopened tab is typed with and returns what
// it received.
func captureReopen(m *Manager) func() []string {
	var mu sync.Mutex
	var sent []string
	m.reopenSend = func(_ *Session, input string) {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, input)
	}
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(sent)
	}
}

func TestReopenFromTheRecentlyClosedList(t *testing.T) {
	m := undoManager(t, "")
	sent := captureReopen(m)
	a, b := mustCreate(t, m, t.TempDir()), mustCreate(t, m, t.TempDir())
	dir := t.TempDir()
	addClosedEntry(m, closedEntry{ID: "former", Cwd: dir, Memo: "CI watch", Muted: true, Order: 1})

	ns, err := m.ReopenClosed()
	if err != nil {
		t.Fatal(err)
	}
	info := ns.Info()
	if ns.ID == "former" || info.Cwd != dir || info.Memo != "CI watch" || !info.NotificationsMuted {
		t.Fatalf("reopened %+v, want a new session at %s with the memo and the mute", info, dir)
	}
	if want := []string{a.ID, ns.ID, b.ID}; !slices.Equal(listIDs(m), want) {
		t.Fatalf("List = %v, want %v", listIDs(m), want)
	}
	if got := m.ClosedTabs(); len(got) != 0 {
		t.Fatalf("ClosedTabs = %+v, want the entry gone", got)
	}
	if got := sent(); len(got) != 0 {
		t.Fatalf("a tab with no agent received %q", got)
	}
}

func TestReopenedEntryCommand(t *testing.T) {
	record := &resume.Record{Argv: []string{"claude", "--resume", testResumeUUID}, Source: "hook:claude"}
	quoted := "'claude' '--resume' '" + testResumeUUID + "'\n"
	for _, tt := range []struct {
		name      string
		config    string
		agent     string
		record    *resume.Record
		removeDir bool
		want      []string
	}{
		{name: "agent without a record is only placed", agent: "claude", want: []string{"claude --continue"}},
		{name: "resume command turned off", config: `,"restore":{"commands":{"claude":""}}`, agent: "claude"},
		{name: "no agent"},
		{name: "directory removed", agent: "claude", record: record, removeDir: true},
		{name: "restore disabled", config: `,"restore":{"enabled":false}`, agent: "claude", want: []string{"claude --continue"}},
		// 6.1: the record of add-precise-agent-resume.
		{name: "trusted record runs", agent: "claude", record: record, want: []string{quoted}},
		{name: "record no longer trusted", config: `,"restore":{"trust_disabled":["claude"]}`, agent: "claude", record: record, want: []string{"claude --continue"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := undoManager(t, tt.config)
			sent := captureReopen(m)
			dir := t.TempDir()
			if tt.removeDir {
				if err := os.Remove(dir); err != nil {
					t.Fatal(err)
				}
			}
			addClosedEntry(m, closedEntry{ID: "former", Cwd: dir, Agent: tt.agent, Resume: tt.record})

			ns, err := m.ReopenClosed()
			if err != nil {
				t.Fatal(err)
			}
			if got := sent(); !slices.Equal(got, tt.want) {
				t.Fatalf("typed %q, want %q", got, tt.want)
			}
			wantCwd := dir
			if tt.removeDir {
				wantCwd = os.Getenv("HOME")
			}
			if got := ns.Info().Cwd; got != wantCwd {
				t.Fatalf("cwd = %q, want %q", got, wantCwd)
			}
		})
	}
}

// --- 6.1: resume records of hidden sessions

func TestHiddenSessionResumeReportIsUsedAfterTheGracePeriod(t *testing.T) {
	m := undoManager(t, "")
	sent := captureReopen(m)
	dir := t.TempDir()
	s := mustCreate(t, m, dir)
	if err := m.Delete(s.ID); err != nil {
		t.Fatal(err)
	}

	argv := []string{"claude", "--resume", "9e8d7c6b-0000-4000-8000-000000000003"}
	err := m.ReportHookResume(s.ID, HookResumeReport{Agent: "claude", Argv: argv, Cwd: dir, Source: "hook:claude"})
	if err != nil {
		t.Fatalf("report for the hidden session: %v", err)
	}
	if r, ok := s.Resume().Current(); !ok || !slices.Equal(r.Argv, argv) {
		t.Fatalf("hidden session's record = %+v, %v; want the reported argv", r, ok)
	}
	if item, ok := closedTab(m, s.ID); !ok || !item.Hidden || !item.Resumable {
		t.Fatalf("ClosedTabs item = %+v, %v; want hidden and resumable", item, ok)
	}

	m.expire(hiddenOf(t, m, s.ID))
	if item, ok := closedTab(m, s.ID); !ok || item.Hidden || !item.Resumable {
		t.Fatalf("ClosedTabs item after the grace period = %+v, %v; want resumable", item, ok)
	}
	if _, err := m.ReopenClosed(); err != nil {
		t.Fatal(err)
	}
	if got, want := sent(), []string{resume.Join(argv) + "\n"}; !slices.Equal(got, want) {
		t.Fatalf("typed %q, want %q", got, want)
	}
}

// --- 3.6: stopping the daemon

func TestCloseEndsHiddenSessions(t *testing.T) {
	m := undoManager(t, `,"undo_close":{"grace_seconds":1}`)
	s := mustCreate(t, m, t.TempDir())
	mustWrite(t, s, "echo rea\"\"dy\n")
	waitOutput(t, s, "ready")
	pid := s.CmdProcessPID()
	if err := m.Delete(s.ID); err != nil {
		t.Fatal(err)
	}

	m.Close()

	if processAlive(pid) {
		t.Fatalf("the hidden session's shell (pid %d) survived Close", pid)
	}
	if m.IsHidden(s.ID) || len(m.ClosedTabs()) != 0 {
		t.Fatal("Close left closed tabs behind")
	}
	// Past the grace period: its end must not run any more.
	time.Sleep(1500 * time.Millisecond)
	if got := m.ClosedTabs(); len(got) != 0 {
		t.Fatalf("the grace period ended after Close: %+v", got)
	}
}

// Tabghostty: restore-tab-size — a reopened tab keeps the size it was closed
// at (design D3; spec undo-close-tab「Reopened tabs keep their size」).

func TestReopenedEntryKeepsTheClosedTabSize(t *testing.T) {
	m := undoManager(t, `,"undo_close":{"grace_seconds":1}`)
	s := mustCreate(t, m, t.TempDir())
	if err := s.Resize(150, 50); err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(s.ID); err != nil {
		t.Fatal(err)
	}
	waitWithin(t, "the recently closed entry", 5*time.Second, func() bool {
		item, ok := closedTab(m, s.ID)
		return ok && !item.Hidden
	})

	ns, err := m.ReopenClosed()
	if err != nil {
		t.Fatal(err)
	}
	if ns.ID == s.ID {
		t.Fatalf("reopened the same session %s, want a new one", ns.ID)
	}
	if info := ns.Info(); info.Cols != 150 || info.Rows != 50 {
		t.Fatalf("info size = %dx%d, want 150x50", info.Cols, info.Rows)
	}
	if rows, cols := ptySize(t, ns); cols != 150 || rows != 50 {
		t.Fatalf("PTY = %d cols x %d rows, want 150x50", cols, rows)
	}
	// No resize has been sent: the new shell sees the closed tab's size.
	mustWrite(t, ns, "stty size\n")
	waitOutput(t, ns, "50 150")
}

func TestReopenedEntryWithoutASizeUsesTheDefault(t *testing.T) {
	m := undoManager(t, "")
	addClosedEntry(m, closedEntry{ID: "former", Cwd: t.TempDir()})

	ns, err := m.ReopenClosed()
	if err != nil {
		t.Fatal(err)
	}
	if info := ns.Info(); info.Cols != 120 || info.Rows != 40 {
		t.Fatalf("info size = %dx%d, want the default 120x40", info.Cols, info.Rows)
	}
	if rows, cols := ptySize(t, ns); cols != 120 || rows != 40 {
		t.Fatalf("PTY = %d cols x %d rows, want 120x40", cols, rows)
	}
}

func TestReopenWithinTheGracePeriodKeepsTheSize(t *testing.T) {
	m := undoManager(t, "") // the default ten seconds
	s := mustCreate(t, m, t.TempDir())
	if err := s.Resize(176, 63); err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(s.ID); err != nil {
		t.Fatal(err)
	}

	got, err := m.ReopenClosed()
	if err != nil {
		t.Fatal(err)
	}
	if got != s {
		t.Fatalf("reopened %s, want the same session %s", got.ID, s.ID)
	}
	if info := got.Info(); info.Cols != 176 || info.Rows != 63 {
		t.Fatalf("info size = %dx%d, want 176x63", info.Cols, info.Rows)
	}
	if rows, cols := ptySize(t, got); cols != 176 || rows != 63 {
		t.Fatalf("PTY = %d cols x %d rows, want 176x63", cols, rows)
	}
}

func TestReopenGroupMembership(t *testing.T) {
	for _, mode := range []string{"hidden", "expired", "immediate"} {
		for _, dissolve := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/dissolve=%v", mode, dissolve), func(t *testing.T) {
				extra := ""
				if mode == "immediate" {
					extra = `,"undo_close":{"grace_seconds":0}`
				}
				m := undoManager(t, extra)
				s, other := mustCreate(t, m, t.TempDir()), mustCreate(t, m, t.TempDir())
				g := testGroup("Project", s.ID)
				setGroups(t, m, g)
				if err := m.Delete(s.ID); err != nil {
					t.Fatal(err)
				}
				if mode == "expired" {
					m.expire(hiddenOf(t, m, s.ID))
				}
				if !slices.Equal(listIDs(m), []string{other.ID}) || len(layoutOf(m).Groups[0].Members) != 0 {
					t.Fatal("closed tab still listed")
				}
				if dissolve {
					setGroups(t, m)
					g = testGroup(g.Name)
				} else {
					g.Name = "Renamed"
					g.Members = []string{}
				}
				setGroups(t, m, g)
				got, err := m.ReopenClosed()
				if err != nil {
					t.Fatal(err)
				}
				if (got == s) != (mode == "hidden") || !slices.Equal(listIDs(m), []string{got.ID, other.ID}) {
					t.Fatal(listIDs(m))
				}
				var want []string
				if !dissolve {
					want = []string{got.ID}
				}
				if x := layoutOf(m).Groups[0]; x.ID != g.ID || !slices.Equal(x.Members, want) {
					t.Fatal(x)
				}
			})
		}
	}
}
