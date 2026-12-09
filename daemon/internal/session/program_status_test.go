// Tabghostty: add-program-status — tests for program-status「Program status
// support query」「Program status settings」 and the session/Manager wiring of
// design D2 and D5.
package session

import (
	"bytes"
	"io"
	"log"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/creack/pty"
	"github.com/sudabon/webtabinal/internal/agentdetect"
	"github.com/sudabon/webtabinal/internal/config"
	"github.com/sudabon/webtabinal/internal/osc"
)

const programReply = "\x1b]7501;?:states=idle,working,done,blocked,error:kinds=permission,question,auth\x1b\\"

func ptyInput(t *testing.T, feed func(s *Session)) (string, *Session) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	s := &Session{ID: "s1", pty: writer}
	feed(s)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	return string(got), s
}

func TestProgramStatusQueryWritesReplyToPTY(t *testing.T) {
	for _, term := range []string{"\x07", "\x1b\\"} {
		got, _ := ptyInput(t, func(s *Session) {
			s.handleEvents(s.parser.Feed([]byte("\x1b]7501;?" + term)))
		})
		if got != programReply {
			t.Fatalf("PTY input = %q, want %q", got, programReply)
		}
	}
}

func TestProgramStatusAnswersEachQueryOnce(t *testing.T) {
	got, _ := ptyInput(t, func(s *Session) {
		s.handleEvents(s.parser.Feed([]byte("\x1b]7501;?\x07\x1b]7501;?\x1b\\")))
	})
	if got != programReply+programReply {
		t.Fatalf("PTY input = %q, want two replies", got)
	}
}

func TestProgramStatusQueryAndReportsDoNotWriteAnythingElse(t *testing.T) {
	got, _ := ptyInput(t, func(s *Session) {
		s.handleEvents(s.parser.Feed([]byte("\x1b]7501;state=working\x07\x1b]7501;state=bogus\x07\x1bc")))
	})
	if got != "" {
		t.Fatalf("PTY input = %q, want nothing written for reports or resets", got)
	}
}

func TestProgramStatusQueryDoesNotEmitOnEvent(t *testing.T) {
	var kinds []osc.EventKind
	s := &Session{onEvent: func(_ *Session, ev osc.Event) { kinds = append(kinds, ev.Kind) }}
	s.handleEvents(s.parser.Feed([]byte("\x1b]7501;?\x07\x1b]7501;state=bogus\x07\x1b]7501;state=done\x07\x1bc")))
	want := []osc.EventKind{osc.EventProgramStatus, osc.EventTerminalReset}
	if len(kinds) != len(want) || kinds[0] != want[0] || kinds[1] != want[1] {
		t.Fatalf("onEvent kinds = %v, want %v (no query, no ignored report)", kinds, want)
	}
}

func TestProgramStatusDisabledNeitherAnswersNorPassesReports(t *testing.T) {
	var kinds []osc.EventKind
	got, _ := ptyInput(t, func(s *Session) {
		s.programStatusEnabled = func() bool { return false }
		s.onEvent = func(_ *Session, ev osc.Event) { kinds = append(kinds, ev.Kind) }
		s.handleEvents(s.parser.Feed([]byte("\x1b]7501;?\x07\x1b]7501;state=working\x07")))
	})
	if got != "" {
		t.Fatalf("PTY input = %q, want no reply while disabled", got)
	}
	if len(kinds) != 0 {
		t.Fatalf("onEvent kinds = %v, want reports dropped while disabled", kinds)
	}
}

func TestProgramStatusLogCarriesNoText(t *testing.T) {
	var logs bytes.Buffer
	s := &Session{ID: "s1", logger: log.New(&logs, "", 0)}
	secret := "c2VjcmV0IHRleHQ" // "secret text"
	s.handleEvents(s.parser.Feed([]byte("\x1b]7501;state=done:app=cargo:msg=" + secret + ":title=" + secret + "\x07\x1b]7501;state=nope\x07")))
	out := logs.String()
	for _, want := range []string{"state=done", `app="cargo"`, "msg_len=11", "title_len=11", "report ignored: unknown state"} {
		if !strings.Contains(out, want) {
			t.Fatalf("log = %q, want %q", out, want)
		}
	}
	if strings.Contains(out, "secret") || strings.Contains(out, secret) {
		t.Fatalf("log = %q, leaked message or title text", out)
	}
}

// rawTTY turns off canonical input and echo on the PTY's slave side, so a
// test reads exactly the bytes written to the master.
func rawTTY(t *testing.T, tty *os.File) {
	t.Helper()
	var tio syscall.Termios
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, tty.Fd(), uintptr(syscall.TIOCGETA), uintptr(unsafe.Pointer(&tio))); errno != 0 {
		t.Fatal(errno)
	}
	tio.Lflag &^= syscall.ICANON | syscall.ECHO
	tio.Cc[syscall.VMIN] = 0
	tio.Cc[syscall.VTIME] = 1
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, tty.Fd(), uintptr(syscall.TIOCSETA), uintptr(unsafe.Pointer(&tio))); errno != 0 {
		t.Fatal(errno)
	}
}

func readAvailable(t *testing.T, tty *os.File, want int) string {
	t.Helper()
	var out []byte
	buf := make([]byte, 4096)
	deadline := time.Now().Add(2 * time.Second)
	for len(out) < want && time.Now().Before(deadline) {
		n, _ := tty.Read(buf)
		out = append(out, buf[:n]...)
	}
	return string(out)
}

func TestProgramStatusReplyIsWrittenBeforeOutputReachesClients(t *testing.T) {
	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer ptmx.Close()
	defer tty.Close()
	rawTTY(t, tty)

	const deviceAttributes = "\x1b[?62;22c"
	var mu sync.Mutex
	var atOutput string
	outputSeen := make(chan struct{})
	s := &Session{ID: "s1", pty: ptmx, Ring: NewRingBuffer(1 << 16), readDone: make(chan struct{})}
	s.onOutput = func(sess *Session, data []byte) {
		if !strings.Contains(string(data), "\x1b[c") {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if atOutput != "" {
			return
		}
		// What the program can already read when the client first sees the
		// chunk, before the client answers the device attributes query.
		atOutput = readAvailable(t, tty, len(programReply))
		_ = sess.Write([]byte(deviceAttributes))
		close(outputSeen)
	}
	go s.readLoop()

	if _, err := tty.Write([]byte("\x1b]7501;?\x1b\\\x1b[c")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-outputSeen:
	case <-time.After(5 * time.Second):
		t.Fatal("output never reached the client callback")
	}
	rest := readAvailable(t, tty, len(deviceAttributes))
	mu.Lock()
	defer mu.Unlock()
	if atOutput != programReply {
		t.Fatalf("readable when the client saw the chunk = %q, want the reply already written", atOutput)
	}
	if rest != deviceAttributes {
		t.Fatalf("after the reply = %q, want the client's device attributes", rest)
	}
}

// programManager is a Manager with a manual-clock engine and the given state
// settings, holding one live session.
func programManager(t *testing.T, st config.StateConfig) (*Manager, *Session, *agentdetect.ManualClock) {
	t.Helper()
	clock := agentdetect.NewManualClock(time.Unix(1_700_000_000, 0))
	enabled := st.Enabled
	eng := agentdetect.New(agentdetect.Options{
		Registry:  agentdetect.Load(agentdetect.LoadOptions{DisableLocal: true}),
		Clock:     clock,
		Scheduler: clock,
		Enabled:   &enabled,
	})
	s := &Session{ID: "s1", State: StateRunning, screen: &countingScreen{available: true}}
	m := &Manager{engine: eng, sessions: map[string]*Session{s.ID: s}, order: []string{s.ID}}
	m.openDetector(s)
	return m, s, clock
}

func reportEvent(r osc.ProgramReport) osc.Event {
	return osc.Event{Kind: osc.EventProgramStatus, Program: &r}
}

func TestObserveEventAppliesProgramStatus(t *testing.T) {
	m, s, _ := programManager(t, config.Defaults().State)
	m.observeEvent(s, osc.Event{Kind: osc.EventCmdStart, Command: "claude"})
	progress := 40
	m.observeEvent(s, reportEvent(osc.ProgramReport{State: "working", Progress: &progress, Msg: "Running tests"}))

	snap, _ := m.AgentSnapshot(s.ID)
	if snap.State != agentdetect.StateWorking || snap.Signal != agentdetect.SignalProgram {
		t.Fatalf("snapshot = %+v, want working from program", snap)
	}
	info := m.List()[0]
	if info.AgentStateMessage != "Running tests" || info.AgentStateProgress == nil || *info.AgentStateProgress != 40 {
		t.Fatalf("info = %+v, want message and progress", info)
	}
	if info.AgentStateSignal != "program" {
		t.Fatalf("signal = %q, want program", info.AgentStateSignal)
	}
}

func TestObserveEventLifetimes(t *testing.T) {
	m, s, _ := programManager(t, config.Defaults().State)
	m.observeEvent(s, osc.Event{Kind: osc.EventCmdStart, Command: "./deploy.sh"})
	m.observeEvent(s, reportEvent(osc.ProgramReport{State: "working", App: "terraform"}))
	if snap, _ := m.AgentSnapshot(s.ID); snap.AgentID != "terraform" || snap.State != agentdetect.StateWorking {
		t.Fatalf("snapshot = %+v, want terraform working", snap)
	}

	// The script exits and the prompt returns: the working record goes.
	m.observeEvent(s, osc.Event{Kind: osc.EventPrompt})
	if snap, _ := m.AgentSnapshot(s.ID); snap.State != agentdetect.StateNone || snap.AgentID != "" {
		t.Fatalf("snapshot = %+v, want none after the prompt", snap)
	}

	// done survives the prompt and goes away with the next command.
	m.observeEvent(s, reportEvent(osc.ProgramReport{State: "done", App: "cargo"}))
	m.observeEvent(s, osc.Event{Kind: osc.EventCmdEnd})
	m.observeEvent(s, osc.Event{Kind: osc.EventPrompt})
	if snap, _ := m.AgentSnapshot(s.ID); snap.State != agentdetect.StateDone {
		t.Fatalf("snapshot = %+v, want done after the prompt", snap)
	}
	m.observeEvent(s, osc.Event{Kind: osc.EventCmdStart, Command: "ls"})
	if snap, _ := m.AgentSnapshot(s.ID); snap.State != agentdetect.StateNone {
		t.Fatalf("snapshot = %+v, want none after the next command", snap)
	}

	// A full reset removes everything.
	m.observeEvent(s, reportEvent(osc.ProgramReport{State: "error", App: "cargo"}))
	m.observeEvent(s, osc.Event{Kind: osc.EventTerminalReset})
	if snap, _ := m.AgentSnapshot(s.ID); snap.State != agentdetect.StateNone {
		t.Fatalf("snapshot = %+v, want none after RIS", snap)
	}
	if n := s.ProgramStatus().Len(); n != 0 {
		t.Fatalf("records = %d, want 0 after RIS", n)
	}
}

func TestPromptAfterReportedWorkSendsOneTransition(t *testing.T) {
	m, s, _ := programManager(t, config.Defaults().State)
	m.observeEvent(s, osc.Event{Kind: osc.EventCmdStart, Command: "claude"})
	m.observeEvent(s, reportEvent(osc.ProgramReport{State: "working"}))
	var snaps []agentdetect.Snapshot
	m.SubscribeAgent(func(snap agentdetect.Snapshot) { snaps = append(snaps, snap) })

	m.observeEvent(s, osc.Event{Kind: osc.EventPrompt})

	if len(snaps) != 1 || snaps[0].State != agentdetect.StateNone {
		t.Fatalf("transitions = %+v, want only working -> none", snaps)
	}
}

func TestApplyStateConfigTurningProgramStatusOffClearsRecords(t *testing.T) {
	for name, mutate := range map[string]func(*config.StateConfig){
		"program_status": func(st *config.StateConfig) { st.ProgramStatus = false },
		"enabled":        func(st *config.StateConfig) { st.Enabled = false },
	} {
		t.Run(name, func(t *testing.T) {
			m, s, clock := programManager(t, config.Defaults().State)
			m.observeEvent(s, osc.Event{Kind: osc.EventCmdStart, Command: "codex"})
			m.observeEvent(s, reportEvent(osc.ProgramReport{State: "working"}))

			st := config.Defaults().State
			mutate(&st)
			m.ApplyStateConfig(st)
			clock.Advance(2 * time.Second)

			if n := s.ProgramStatus().Len(); n != 0 {
				t.Fatalf("records = %d, want 0", n)
			}
			snap, _ := m.AgentSnapshot(s.ID)
			if snap.Signal == agentdetect.SignalProgram {
				t.Fatalf("snapshot = %+v, want screen inference again", snap)
			}
			if name == "program_status" && snap.AgentID != agentdetect.IDCodex {
				t.Fatalf("snapshot = %+v, want codex judged from the screen", snap)
			}
		})
	}
}

func TestApplyStateConfigKeepsRecordsWhileOn(t *testing.T) {
	m, s, _ := programManager(t, config.Defaults().State)
	m.observeEvent(s, reportEvent(osc.ProgramReport{State: "done"}))
	m.ApplyStateConfig(config.Defaults().State)
	if n := s.ProgramStatus().Len(); n != 1 {
		t.Fatalf("records = %d, want the record kept", n)
	}
}

func TestHandleExitDropsUnfinishedRecords(t *testing.T) {
	cfg := newManagerConfig(t, `{"close_tab_on_clean_exit":false}`)
	m, s, _ := programManager(t, config.Defaults().State)
	m.cfg = cfg
	m.observeEvent(s, reportEvent(osc.ProgramReport{ID: "a", State: "working"}))
	m.observeEvent(s, reportEvent(osc.ProgramReport{ID: "b", State: "done"}))

	m.handleExit(s)

	if n := s.ProgramStatus().Len(); n != 1 {
		t.Fatalf("records = %d, want only the done record left", n)
	}
	if _, ok := m.AgentSnapshot(s.ID); ok {
		t.Fatal("agent state still present for an exited session")
	}
}

func TestCreatedSessionFollowsProgramStatusSetting(t *testing.T) {
	m := testManager(t)
	defer m.Close()
	s, err := m.Create("")
	if err != nil {
		t.Fatal(err)
	}
	if !s.programStatusOn() {
		t.Fatal("program status off with the default settings")
	}
	if _, err := m.cfg.Patch(map[string]any{"state": map[string]any{"program_status": false}}); err != nil {
		t.Fatal(err)
	}
	if s.programStatusOn() {
		t.Fatal("program status still on after state.program_status=false")
	}
	if _, err := m.cfg.Patch(map[string]any{"state": map[string]any{"program_status": true, "enabled": false}}); err != nil {
		t.Fatal(err)
	}
	if s.programStatusOn() {
		t.Fatal("program status still on after state.enabled=false")
	}
}
