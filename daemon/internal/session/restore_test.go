package session

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sudabon/webtabinal/internal/osc"
	"github.com/sudabon/webtabinal/internal/vtscreen"
)

// ptySink gives a Session a writable PTY whose contents the test can read.
func ptySink(t *testing.T) (*Session, func() string) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	s := &Session{ID: "s1", State: StateStarting, pty: writer}
	read := func() string {
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		return string(got)
	}
	return s, read
}

func TestSendWhenReadyWaitsForThePrompt(t *testing.T) {
	s, read := ptySink(t)

	done := make(chan struct{})
	go func() {
		defer close(done)
		sendWhenReady(s, "claude --continue\n", time.Millisecond, 5*time.Second, nil)
	}()

	// Nothing may be written while the shell is still starting.
	time.Sleep(20 * time.Millisecond)
	select {
	case <-done:
		t.Fatal("resume command was written before the prompt")
	default:
	}

	s.applyEvent(osc133A())
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("resume command was not written after the prompt")
	}

	if got := read(); got != "claude --continue\n" {
		t.Fatalf("PTY input = %q, want the resume command", got)
	}
}

func TestSendWhenReadyFallsBackWithoutIntegration(t *testing.T) {
	s, read := ptySink(t)

	start := time.Now()
	// PromptSeen never becomes true, as in a shell with no integration.
	sendWhenReady(s, "codex resume --last\n", time.Millisecond, 60*time.Millisecond, nil)
	elapsed := time.Since(start)

	if elapsed < 60*time.Millisecond {
		t.Fatalf("returned after %v, want it to wait out the fallback", elapsed)
	}
	if got := read(); got != "codex resume --last\n" {
		t.Fatalf("PTY input = %q, want the command sent after the fallback", got)
	}
}

func TestSendWhenReadyWritesOnlyOnce(t *testing.T) {
	s, read := ptySink(t)
	s.applyEvent(osc133A())

	sendWhenReady(s, "claude --continue\n", time.Millisecond, time.Second, nil)
	// A further prompt after the command was sent must not produce a second one.
	s.applyEvent(osc133A())
	time.Sleep(20 * time.Millisecond)

	if got := read(); got != "claude --continue\n" {
		t.Fatalf("PTY input = %q, want exactly one resume command", got)
	}
}

func TestSendWhenReadySkipsAnExitedSession(t *testing.T) {
	s, read := ptySink(t)
	s.mu.Lock()
	s.State = StateExited
	s.mu.Unlock()

	sendWhenReady(s, "claude --continue\n", time.Millisecond, time.Second, nil)

	if got := read(); got != "" {
		t.Fatalf("PTY input = %q, want nothing written to an exited session", got)
	}
}

func TestSendWhenReadyStopsWhenTheSessionExitsWhileWaiting(t *testing.T) {
	s, read := ptySink(t)

	done := make(chan struct{})
	go func() {
		defer close(done)
		sendWhenReady(s, "claude --continue\n", time.Millisecond, 5*time.Second, nil)
	}()
	time.Sleep(10 * time.Millisecond)
	s.mu.Lock()
	s.State = StateExited
	s.mu.Unlock()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("sendWhenReady kept waiting after the session exited")
	}
	if got := read(); got != "" {
		t.Fatalf("PTY input = %q, want nothing after the session exited", got)
	}
}

func TestSendWhenReadyStagedCommandHasNoNewline(t *testing.T) {
	s, read := ptySink(t)
	s.applyEvent(osc133A())

	sendWhenReady(s, "claude --continue", time.Millisecond, time.Second, nil)

	if got := read(); got != "claude --continue" {
		t.Fatalf("PTY input = %q, want the command staged without a newline", got)
	}
}

func TestSendWhenReadyIgnoresEmptyInput(t *testing.T) {
	m := &Manager{}
	s, read := ptySink(t)

	m.SendWhenReady(s, "")
	m.SendWhenReady(nil, "claude --continue\n")
	time.Sleep(20 * time.Millisecond)

	if got := read(); got != "" {
		t.Fatalf("PTY input = %q, want nothing written", got)
	}
}

func osc133A() osc.Event {
	return osc.Event{Kind: osc.EventPrompt}
}

// Tabghostty: restore-scrollback — a restored session's saved screen is fed in
// before any output of its new shell, and is not the shell's output (design D5,
// A12; spec session-restore「Restoring a saved screen」).

// scriptShell writes an executable stand-in for the shell: it runs body, then
// becomes an interactive /bin/sh. The arguments Create passes are ignored.
func scriptShell(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "shell")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\nexec /bin/sh -i\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// outputLog records every chunk passed to OnOutput.
type outputLog struct {
	mu     sync.Mutex
	chunks [][]byte
}

func (o *outputLog) onOutput(_ *Session, data []byte) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.chunks = append(o.chunks, bytes.Clone(data))
}

func (o *outputLog) all() []byte {
	o.mu.Lock()
	defer o.mu.Unlock()
	return bytes.Join(o.chunks, nil)
}

func waitForRing(t *testing.T, s *Session, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(string(s.Ring.Bytes()), want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("ring never held %q:\n%q", want, s.Ring.Bytes())
}

func TestPreambleComesBeforeTheShellsFirstOutput(t *testing.T) {
	out := &outputLog{}
	preamble := []byte("saved\r\n")
	s, err := Create(CreateOpts{
		Shell:    scriptShell(t, "printf first"),
		Cwd:      t.TempDir(),
		Cols:     80,
		Rows:     24,
		OnOutput: out.onOutput,
		Preamble: preamble,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	waitForRing(t, s, "first")

	ring := s.Ring.Bytes()
	if !bytes.HasPrefix(ring, preamble) {
		t.Fatalf("ring starts %q, want the preamble first", ring)
	}
	if !bytes.Equal(ring[len(preamble):], out.all()) {
		t.Fatalf("ring after the preamble = %q, want exactly the shell's output %q", ring[len(preamble):], out.all())
	}
	lines := s.ScreenSnapshot(vtscreen.SnapshotOptions{}).Lines
	saved, first := -1, -1
	for i, line := range lines {
		if line == "saved" && saved < 0 {
			saved = i
		}
		if strings.HasPrefix(line, "first") && first < 0 {
			first = i
		}
	}
	if saved < 0 || first <= saved {
		t.Fatalf("screen = %q, want saved on a line above the shell's output", lines)
	}
}

// Sequences in the saved screen are not the new shell's: they do not move the
// session's directory, prompt or state.
func TestPreambleDoesNotChangeTheSession(t *testing.T) {
	dir := t.TempDir()
	preamble := []byte("\x1b]7;file://host/tmp/other\x07\x1b]133;A\x07$ make\r\n\x1b]133;C\x07building\r\n\x1b]133;D;0\x07\x1b]133;A\x07$ \r\n")
	s, err := Create(CreateOpts{
		Shell:    scriptShell(t, "printf ready"),
		Cwd:      dir,
		Cols:     80,
		Rows:     24,
		Preamble: preamble,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	waitForRing(t, s, "ready")

	info := s.Info()
	if info.Cwd != dir {
		t.Fatalf("cwd = %q, want the directory the session was created in %q", info.Cwd, dir)
	}
	// The stand-in shell has no integration, so only the preamble could have
	// reported a prompt or a command.
	if info.PromptSeen || info.State != StateStarting || info.Integrated {
		t.Fatalf("info = %+v, want the state of a shell that reported nothing", info)
	}
}

// The preamble is recorded but not delivered as output: no OnOutput call and no
// chunk number, yet the first attach sees it, with the replay and the screen.
func TestPreambleIsNotOutputButIsSeenByTheFirstAttach(t *testing.T) {
	out := &outputLog{}
	preamble := []byte("\x1b[31msaved\x1b[0m\r\n")
	// read waits for input, so the shell writes nothing until the test types.
	s, err := Create(CreateOpts{
		Shell:    scriptShell(t, "read x"),
		Cwd:      t.TempDir(),
		Cols:     80,
		Rows:     24,
		OnOutput: out.onOutput,
		Preamble: preamble,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	start := s.BeginAttach(false, nil)
	if start.Seq != 0 {
		t.Fatalf("seq = %d, want no output chunk counted for the preamble", start.Seq)
	}
	if !bytes.Equal(start.Replay, preamble) {
		t.Fatalf("replay = %q, want the preamble %q", start.Replay, preamble)
	}
	if got := out.all(); len(got) != 0 {
		t.Fatalf("OnOutput got %q, want nothing for the preamble", got)
	}
	if lines := s.ScreenSnapshot(vtscreen.SnapshotOptions{}).Lines; len(lines) == 0 || lines[0] != "saved" {
		t.Fatalf("screen = %q, want the preamble on the first line", lines)
	}
	if vtscreen.TerminalSnapshotSupported() {
		if snap := s.BeginAttach(true, nil); len(snap.Snapshot) == 0 || snap.Seq != 0 {
			t.Fatalf("snapshot attach = %d bytes at seq %d, want a terminal snapshot at seq 0", len(snap.Snapshot), snap.Seq)
		}
	}

	if err := s.Write([]byte("go\n")); err != nil {
		t.Fatal(err)
	}
	waitForRing(t, s, "go")
	if got := out.all(); bytes.Contains(got, []byte("saved")) {
		t.Fatalf("OnOutput got %q, want only the shell's output", got)
	}
}

func TestCreateRestoredPassesThePreamble(t *testing.T) {
	m := testManager(t)
	defer m.Close()

	preamble := []byte("saved screen\r\n")
	s, err := m.CreateRestored(t.TempDir(), "memo", true, preamble, Size{})
	if err != nil {
		t.Fatal(err)
	}
	if ring := s.Ring.Bytes(); !bytes.HasPrefix(ring, preamble) {
		t.Fatalf("ring starts %q, want the preamble", ring)
	}
	if info := s.Info(); info.Memo != "memo" || !info.NotificationsMuted {
		t.Fatalf("info = %+v, want the memo and the mute", info)
	}

	plain, err := m.CreateRestored(t.TempDir(), "", false, nil, Size{})
	if err != nil {
		t.Fatal(err)
	}
	if ring := plain.Ring.Bytes(); bytes.Contains(ring, []byte("saved screen")) {
		t.Fatalf("ring = %q, want no preamble", ring)
	}
}

// Manager.ExportFinalScreen writes out a session's screen where the build can,
// and says it cannot otherwise (design D2).
func TestManagerExportFinalScreen(t *testing.T) {
	m := testManager(t)
	defer m.Close()

	if _, err := m.ExportFinalScreen("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("export of an unknown session = %v, want ErrNotFound", err)
	}
	s, err := m.CreateRestored(t.TempDir(), "", false, []byte("\x1b[31mFAIL\x1b[0m\r\n"), Size{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := m.ExportFinalScreen(s.ID)
	if !vtscreen.FinalExportSupported() {
		if err == nil {
			t.Fatalf("export = %q in a build without it, want an error", got)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(got, []byte("FAIL")) || !bytes.Contains(got, []byte("\x1b[")) {
		t.Fatalf("export = %q, want the styled FAIL line", got)
	}
	if snap := s.ScreenSnapshot(vtscreen.SnapshotOptions{}); snap.Available {
		t.Fatal("the screen model is still available after the final export")
	}
}
