package session

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/creack/pty"
	"github.com/google/uuid"
	"github.com/sudabon/webtabinal/internal/agentdetect"
	"github.com/sudabon/webtabinal/internal/integration"
	"github.com/sudabon/webtabinal/internal/osc"
	"github.com/sudabon/webtabinal/internal/paths"
	"github.com/sudabon/webtabinal/internal/programstatus"
	"github.com/sudabon/webtabinal/internal/resume"
	"github.com/sudabon/webtabinal/internal/vtscreen"
)

type State string

const (
	StateStarting State = "starting"
	StateIdle     State = "idle"
	StateRunning  State = "running"
	StateExited   State = "exited"
)

type Session struct {
	ID         string
	Order      int
	Cwd        string
	Command    string
	State      State
	ExitCode   *int
	RunStarted time.Time
	LastRunMs  int64
	Ring       *RingBuffer
	Integrated bool
	Memo       string
	// NotificationsMuted silences desktop banners for this session only; the
	// zero value keeps notifications on.
	NotificationsMuted bool
	Cols               uint16
	Rows               uint16
	// ShellExited records that the shell announced its own termination via the
	// private OSC exit signal. `exit` and Ctrl+D return the last command's
	// status, so the signal — not the status — tells us the user asked to quit.
	ShellExited bool
	// PromptSeen records that the shell reached its first prompt, i.e. it got
	// far enough to be interactive rather than dying inside its startup files.
	PromptSeen bool

	// feedMu serializes, for each PTY chunk, recording it (Ring, screen
	// model), detecting from it, and delivering it to clients (onOutput) with
	// BeginAttach, so that every chunk lands either in an attach's initial
	// content or in its live output, never both or neither. outputSeq numbers
	// the chunks and is guarded by feedMu. Tabghostty: snapshot-attach design D2.
	//
	// Lock order: feedMu before mu, the screen model's lock, and the hub's
	// client and hub locks. Never take feedMu while holding any of them.
	// Nothing done under feedMu may wait for a client: onOutput only appends
	// to bounded per-client buffers and queues, and disconnects a client whose
	// queue is full.
	feedMu    sync.Mutex
	outputSeq uint64

	mu         sync.Mutex
	pty        *os.File
	cmd        *exec.Cmd
	parser     osc.Parser
	onEvent    func(*Session, osc.Event)
	onExit     func(*Session)
	onOutput   func(*Session, []byte)
	logger     *log.Logger
	done       chan struct{}
	readDone   chan struct{}
	readClosed bool
	closed     bool
	screen     vtscreen.Screen

	// drainWait bounds how long waitLoop waits for readLoop to finish. Tests
	// shorten it; zero means drainTimeout.
	drainWait time.Duration

	colorQueries map[int]int
	palette      osc.Palette

	// programStatusEnabled reports whether Program Status (OSC 7501) is on;
	// nil means on. Tabghostty: add-program-status.
	programStatusEnabled func() bool
	// programs holds the session's program status records.
	programs *programstatus.Store

	// resumeToken is the session's OSC7577_TOKEN. It verifies the session's
	// OSC 7577 reports and is never logged or listed; empty means the
	// session accepts none. Tabghostty: add-precise-agent-resume.
	resumeToken string
	// resume holds the session's resume records (resume.go).
	resume *resume.Store
	// resumeQueue feeds OSC 7577 reports to the check goroutine, which
	// resumeStop ends.
	resumeQueue   chan osc.Event
	resumeStop    chan struct{}
	resumeStopped bool
	// hookPromptSeen is whether the prompt came back since the hook record
	// was accepted; hookExpiry cancels the running grace period (design D8).
	hookPromptSeen bool
	hookExpiry     func()
	// ownerGone cancels the pending removal of each exited reporting process.
	ownerGone map[int]func()
}

type Info struct {
	ID                 string `json:"id"`
	Order              int    `json:"order"`
	Cwd                string `json:"cwd"`
	Command            string `json:"command"`
	State              State  `json:"state"`
	ExitCode           *int   `json:"exit"`
	Integrated         bool   `json:"integrated"`
	ShellExited        bool   `json:"shell_exited"`
	PromptSeen         bool   `json:"prompt_seen"`
	Memo               string `json:"memo"`
	NotificationsMuted bool   `json:"notifications_muted"`
	RunMs              int64  `json:"run_ms,omitempty"`
	Agent              string `json:"agent"`
	AgentState         string `json:"agent_state"`
	AgentStateSince    string `json:"agent_state_since"`
	AgentStateSignal   string `json:"agent_state_signal"`
	AgentStateDetail   string `json:"agent_state_detail,omitempty"`
	// AgentStateMessage and AgentStateProgress carry the program status's
	// msg and progress. Tabghostty: add-program-status.
	AgentStateMessage  string `json:"agent_state_message,omitempty"`
	AgentStateProgress *int   `json:"agent_state_progress,omitempty"`
	// Resumable is whether the session holds a resume record. The record
	// itself is never listed. Tabghostty: add-precise-agent-resume.
	Resumable bool `json:"resumable"`
	// Cols and Rows are the session's terminal size, for the restore
	// recorder. They are not in the JSON, so the session list sent to
	// clients and `ls --json` stay as they were. Tabghostty: restore-tab-size
	// design D2.
	Cols uint16 `json:"-"`
	Rows uint16 `json:"-"`
}

const MaxMemoRunes = 30

// drainTimeout bounds the wait for readLoop to drain the PTY after the shell
// process is reaped. The shell-exit signal arrives as the very last bytes
// before termination, so onExit must not run before it is parsed. A child
// process still holding the PTY slave keeps readLoop alive indefinitely, hence
// the ceiling; exceeding it only costs us the signal, falling back to the
// exit-status rule.
const drainTimeout = 300 * time.Millisecond

func (s *Session) Info() Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	info := Info{
		ID:                 s.ID,
		Order:              s.Order,
		Cwd:                s.Cwd,
		Command:            s.Command,
		State:              s.State,
		ExitCode:           s.ExitCode,
		Integrated:         s.Integrated,
		ShellExited:        s.ShellExited,
		PromptSeen:         s.PromptSeen,
		Memo:               s.Memo,
		NotificationsMuted: s.NotificationsMuted,
		RunMs:              s.LastRunMs,
		AgentState:         string(agentdetect.StateNone),
		Resumable:          s.resume != nil && s.resume.Has(),
		// Tabghostty: restore-tab-size design D2.
		Cols: s.Cols,
		Rows: s.Rows,
	}
	if s.State == StateRunning && !s.RunStarted.IsZero() {
		info.RunMs = time.Since(s.RunStarted).Milliseconds()
	}
	return info
}

// SetMemo trims and stores memo. Values longer than MaxMemoRunes Unicode code points are rejected.
func (s *Session) SetMemo(memo string) error {
	return s.Patch(&memo, nil)
}

// Patch updates the provided fields together. The memo is validated first, so
// a rejected memo leaves every field unchanged.
func (s *Session) Patch(memo *string, notificationsMuted *bool) error {
	var trimmed string
	if memo != nil {
		var err error
		if trimmed, err = ValidateMemo(*memo); err != nil {
			return err
		}
	}
	s.mu.Lock()
	if memo != nil {
		s.Memo = trimmed
	}
	if notificationsMuted != nil {
		s.NotificationsMuted = *notificationsMuted
	}
	s.mu.Unlock()
	return nil
}

// ValidateMemo applies the memo rules of PATCH /api/sessions/{id} (the trimmed
// memo is at most MaxMemoRunes code points) and returns the memo to store. It
// lets a caller check a memo before it creates a session. Tabghostty:
// add-automation-cli design D4 (split out of Patch).
func ValidateMemo(memo string) (string, error) {
	trimmed := strings.TrimSpace(memo)
	if utf8.RuneCountInString(trimmed) > MaxMemoRunes {
		return "", fmt.Errorf("memo exceeds %d characters", MaxMemoRunes)
	}
	return trimmed, nil
}

type CreateOpts struct {
	Shell           string
	Cwd             string
	RingBufferBytes int
	Cols            uint16
	Rows            uint16
	OnEvent         func(*Session, osc.Event)
	OnExit          func(*Session)
	OnOutput        func(*Session, []byte)
	Logger          *log.Logger
	Palette         osc.Palette
	ScreenFactory   vtscreen.Factory
	// ScrollbackLines is the scrollback the default screen model keeps for
	// terminal snapshots (scrollback_lines when the session is created).
	// Tabghostty: snapshot-attach design D1.
	ScrollbackLines int
	// ProgramStatusEnabled reports whether the session answers OSC 7501
	// support queries and passes reports on; nil means always.
	ProgramStatusEnabled func() bool
	// OnProgramResume checks one OSC 7577 report. It runs on the session's
	// own check goroutine, in the order the reports were read; nil means
	// reports are not checked. Tabghostty: add-precise-agent-resume.
	OnProgramResume func(*Session, osc.Event)
	// Preamble is recorded as the start of the session's output, before
	// anything its shell writes: in the ring buffer and the screen model, so
	// both a replay and a terminal snapshot attach show it. It is not the
	// shell's output: it is not parsed for OSC events, not passed to
	// OnOutput (agent detection, clients), and not numbered as a chunk.
	// Restore uses it for the tab's saved screen. Tabghostty:
	// restore-scrollback design D5.
	Preamble []byte
}

func Create(opts CreateOpts) (*Session, error) {
	if opts.Shell == "" {
		opts.Shell = "/bin/zsh"
	}
	if opts.Cwd == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		opts.Cwd = home
	}
	if opts.Cols == 0 {
		opts.Cols = 120
	}
	if opts.Rows == 0 {
		opts.Rows = 40
	}

	if opts.Palette.Name == "" {
		opts.Palette = osc.DarkPalette()
	}

	id := uuid.NewString()
	token := sessionResumeToken()
	env := shellEnv(id, opts.Palette, token)
	injected, err := integration.ApplyZshInjection(env, opts.Shell)
	if err != nil {
		if opts.Logger != nil {
			opts.Logger.Printf("zsh integration inject: %v", err)
		}
	} else {
		env = injected
	}
	injected, err = integration.ApplyBashInjection(env, opts.Shell)
	if err != nil {
		if opts.Logger != nil {
			opts.Logger.Printf("bash integration inject: %v", err)
		}
	} else {
		env = injected
	}
	cmd := exec.Command(opts.Shell, shellArgs(opts.Shell)...)
	cmd.Dir = opts.Cwd
	cmd.Env = env

	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: opts.Cols, Rows: opts.Rows})
	if err != nil {
		return nil, err
	}

	s := &Session{
		ID:       id,
		Cwd:      opts.Cwd,
		Command:  filepath.Base(opts.Shell),
		State:    StateStarting,
		Ring:     NewRingBuffer(opts.RingBufferBytes),
		Cols:     opts.Cols,
		Rows:     opts.Rows,
		pty:      ptmx,
		cmd:      cmd,
		onEvent:  opts.OnEvent,
		onExit:   opts.OnExit,
		onOutput: opts.OnOutput,
		logger:   opts.Logger,
		done:     make(chan struct{}),
		readDone: make(chan struct{}),
		palette:  opts.Palette,
		screen:   openScreen(opts.ScreenFactory, int(opts.Cols), int(opts.Rows), opts.ScrollbackLines, opts.Logger, id),

		programStatusEnabled: opts.ProgramStatusEnabled,
		programs:             programstatus.NewStore(),
		resumeToken:          token,
		resume:               resume.NewStore(),
	}

	if len(opts.Preamble) > 0 {
		// readLoop has not started, so this lands before any shell output
		// (which waits in the PTY) and needs no feedMu. Tabghostty:
		// restore-scrollback design D5.
		s.Ring.Write(opts.Preamble)
		s.feedScreen(opts.Preamble)
	}
	s.startResumeWorker(opts.OnProgramResume)
	go s.readLoop()
	go s.waitLoop()
	return s, nil
}

func openScreen(factory vtscreen.Factory, cols, rows, scrollback int, logger *log.Logger, id string) vtscreen.Screen {
	defer func() {
		if rec := recover(); rec != nil && logger != nil {
			logger.Printf("session %s screen model: panic: %v", id, rec)
		}
	}()
	if factory == nil {
		factory = func(c, r int) (vtscreen.Screen, error) {
			return vtscreen.Open(vtscreen.Options{Cols: c, Rows: r, Logger: logger, Name: id, ScrollbackLines: scrollback})
		}
	}
	scr, err := factory(cols, rows)
	if err != nil {
		if logger != nil {
			logger.Printf("session %s screen model: %v", id, err)
		}
		return nil
	}
	return scr
}

func shellArgs(shell string) []string {
	if filepath.Base(shell) == "bash" {
		if rc, err := paths.BashRcfile(); err == nil {
			// bash 3.2 requires GNU long options before short options.
			return []string{"--rcfile", rc, "-i"}
		}
	}
	return []string{"-il"}
}

func (s *Session) readLoop() {
	defer s.closeReadDone()
	buf := make([]byte, 32*1024)
	for {
		n, err := s.pty.Read(buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			// Events first and outside feedMu: answering a color or program
			// status query writes to the PTY.
			events := s.parser.Feed(chunk)
			s.handleEvents(events)
			s.recordOutput(chunk)
		}
		if err != nil {
			if !errors.Is(err, io.EOF) && s.logger != nil {
				s.logger.Printf("session %s pty read: %v", s.ID, err)
			}
			return
		}
	}
}

// recordOutput records one PTY chunk and delivers it, as one step that
// BeginAttach cannot interleave with (snapshot-attach design D2).
// Checked (tasks 4.3): onOutput's Engine.OnOutput (detector, agent-state subscribers) and Hub.broadcastOutput take only short locks and never wait on a channel or a client.
func (s *Session) recordOutput(chunk []byte) {
	s.feedMu.Lock()
	defer s.feedMu.Unlock()
	s.outputSeq++
	s.Ring.Write(chunk)
	s.feedScreen(chunk)
	if s.onOutput != nil {
		s.onOutput(s, chunk)
	}
}

// AttachStart is the initial content of an attach: either the terminal
// snapshot or the replay (the ring buffer's contents), and Seq, the number of
// the last output chunk it reflects. Live output after the attach starts with
// chunk Seq+1. Tabghostty: snapshot-attach design D2.
type AttachStart struct {
	Snapshot []byte
	Replay   []byte
	Seq      uint64
}

// BeginAttach captures an attach's initial content and calls mark, which
// starts buffering the session's live output for the attaching client, as one
// step that no output chunk can interleave with. With wantSnapshot it encodes
// the screen model's terminal snapshot; when that is not possible it logs why
// and returns the replay instead. The caller sends the content after
// BeginAttach returns, so waiting for room in its send queue never holds back
// the session's output. mark must not take feedMu or wait for a client.
func (s *Session) BeginAttach(wantSnapshot bool, mark func()) AttachStart {
	s.feedMu.Lock()
	defer s.feedMu.Unlock()
	var start AttachStart
	if wantSnapshot {
		snap, err := s.encodeTerminalSnapshot()
		if err != nil {
			if s.logger != nil {
				s.logger.Printf("session %s terminal snapshot: %v; attaching with the replay", s.ID, err)
			}
		} else {
			start.Snapshot = snap
		}
	}
	if start.Snapshot == nil {
		start.Replay = s.Ring.Bytes()
	}
	if mark != nil {
		mark()
	}
	start.Seq = s.outputSeq
	return start
}

// encodeTerminalSnapshot encodes the screen model's terminal snapshot. feedMu
// must be held, so the snapshot reflects exactly the chunks counted so far.
func (s *Session) encodeTerminalSnapshot() ([]byte, error) {
	s.mu.Lock()
	scr := s.screen
	s.mu.Unlock()
	if scr == nil {
		return nil, vtscreen.ErrUnavailable
	}
	enc, ok := scr.(vtscreen.TerminalEncoder)
	if !ok {
		return nil, fmt.Errorf("the %s screen model has no terminal snapshot", vtscreen.ModelName)
	}
	return enc.EncodeTerminalSnapshot()
}

func (s *Session) waitLoop() {
	err := s.cmd.Wait()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			code = 1
		}
	}
	// Close done first so Close() stays responsive, then let readLoop finish
	// parsing the shell's final output. applyEvent ignores events once the
	// state is exited, so the state must be settled only after the drain.
	close(s.done)
	s.drainReads()
	s.mu.Lock()
	s.State = StateExited
	s.ExitCode = &code
	s.mu.Unlock()
	if s.onExit != nil {
		s.onExit(s)
	}
}

// drainReads waits, up to a bound, for readLoop to consume the output the
// shell produced just before it died.
func (s *Session) drainReads() {
	s.mu.Lock()
	readDone := s.readDone
	wait := s.drainWait
	s.mu.Unlock()
	if readDone == nil {
		return
	}
	if wait <= 0 {
		wait = drainTimeout
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-readDone:
	case <-timer.C:
	}
}

func (s *Session) closeReadDone() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readDone == nil || s.readClosed {
		return
	}
	s.readClosed = true
	close(s.readDone)
}

func (s *Session) handleEvents(events []osc.Event) {
	for _, ev := range events {
		switch ev.Kind {
		case osc.EventColorQuery:
			s.replyColorQueries(ev.ColorIndexes)
			continue
		case osc.EventProgramStatusQuery:
			// Answered before the chunk reaches any client, so the reply
			// beats the client's answer to a later `CSI c`.
			if s.programStatusOn() {
				s.logProgramStatus("query answered")
				s.writePTY(osc.ProgramStatusReply)
			}
			continue
		case osc.EventProgramStatusRejected:
			if s.programStatusOn() {
				s.logProgramStatus("report ignored: " + ev.Reject)
			}
			continue
		case osc.EventProgramStatus:
			if !s.programStatusOn() {
				continue
			}
			s.logProgramStatus(describeProgramReport(ev.Program))
		case osc.EventProgramResume:
			// The freshness check measures from here, not from when the
			// report is checked. Tabghostty: add-precise-agent-resume.
			if ev.ReceivedAt.IsZero() {
				ev.ReceivedAt = time.Now()
			}
		}
		s.applyEvent(ev)
		if s.onEvent != nil {
			s.onEvent(s, ev)
		}
	}
}

func (s *Session) replyColorQueries(ids []int) {
	report := s.palette.Reports(ids)
	if len(report) == 0 {
		return
	}
	s.writePTY(report)
}

// writePTY writes a terminal reply from the daemon itself.
func (s *Session) writePTY(data []byte) {
	s.mu.Lock()
	ptmx := s.pty
	closed := s.closed
	s.mu.Unlock()
	if closed || ptmx == nil {
		return
	}
	_, _ = ptmx.Write(data)
}

// ProgramStatus returns the session's program status records.
func (s *Session) ProgramStatus() *programstatus.Store {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.programs == nil {
		s.programs = programstatus.NewStore()
	}
	return s.programs
}

func (s *Session) programStatusOn() bool {
	return s.programStatusEnabled == nil || s.programStatusEnabled()
}

// logProgramStatus records Program Status traffic (design D10). Callers pass
// only metadata: message and title text never reach the log.
func (s *Session) logProgramStatus(what string) {
	if s.logger != nil {
		s.logger.Printf("session %s program status: %s", s.ID, what)
	}
}

func describeProgramReport(r *osc.ProgramReport) string {
	if r == nil {
		return "report"
	}
	progress := "-"
	if r.Progress != nil {
		progress = fmt.Sprint(*r.Progress)
	}
	return fmt.Sprintf("report state=%s id=%q app=%q kind=%q progress=%s msg_len=%d title_len=%d",
		r.State, r.ID, r.App, r.Kind, progress, len(r.Msg), len(r.Title))
}

// shellEnv builds a session shell's environment. A non-empty resumeToken is
// exported as OSC7577_TOKEN; any OSC7577_TOKEN inherited from the environment
// that started the daemon is dropped either way.
func shellEnv(id string, p osc.Palette, resumeToken string) []string {
	env := append(dropForeignShellHooks(os.Environ()),
		fmt.Sprintf("TABGHOSTTY_SESSION_ID=%s", id),
		"TERM=xterm-256color",
	)
	if resumeToken != "" {
		env = append(env, resumeTokenEnvVar+"="+resumeToken)
	}
	return withLocaleEnv(mergeThemeEnv(env, p), detectUTF8Locale())
}

// resumeTokenEnvVar carries a session's OSC 7577 token (Rex Program Resume
// Protocol). A program detects support by its presence alone.
const resumeTokenEnvVar = "OSC7577_TOKEN"

// geteuid is os.Geteuid; tests replace it to act as root.
var geteuid = os.Geteuid

// sessionResumeToken returns a new session's OSC 7577 token, or "" when the
// daemon runs as root (it then accepts no report, and exporting no token is
// how a program learns that) or no token can be generated.
func sessionResumeToken() string {
	if geteuid() == 0 {
		return ""
	}
	return newResumeToken()
}

// newResumeToken returns 32 random bytes as unpadded base64url (43
// characters), or "" if the random source fails.
func newResumeToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// dropForeignShellHooks removes shell-integration hooks inherited from the
// terminal that started the daemon, stripping all WEBTABINAL_* and TABGHOSTTY_*
// variables (the current session's TABGHOSTTY_* variables are re-added
// afterward) so nested or cross-app launches never route hooks or shell
// integration to the wrong app. Non-integration TABGHOSTTY_* variables (such as
// TABGHOSTTY_INSTALL_DIR) are also stripped from session shells. PROMPT_COMMAND
// is not normally exported,
// so an environment entry means some other terminal's integration exported it;
// the function it names is never defined inside a Tabghostty session, and our
// bash integration would faithfully invoke it on every prompt. A PROMPT_COMMAND
// the user's own startup files set is unaffected, because it is established
// after the session shell starts. An inherited OSC7577_TOKEN belongs to the
// terminal (or Tabghostty tab) that started the daemon; a session gets its own
// or none (Tabghostty: add-precise-agent-resume).
func dropForeignShellHooks(env []string) []string {
	out := make([]string, 0, len(env))
	for _, e := range env {
		key, _, _ := strings.Cut(e, "=")
		if key == "PROMPT_COMMAND" || key == resumeTokenEnvVar ||
			strings.HasPrefix(key, "WEBTABINAL_") ||
			strings.HasPrefix(key, "TABGHOSTTY_") {
			continue
		}
		out = append(out, e)
	}
	return out
}

func mergeThemeEnv(env []string, p osc.Palette) []string {
	skip := map[string]bool{
		"TERM_THEME": true,
		"ANSI_LIGHT": true,
		"COLORFGBG":  true,
	}
	out := make([]string, 0, len(env)+3)
	for _, e := range env {
		key, _, _ := strings.Cut(e, "=")
		if skip[key] {
			continue
		}
		out = append(out, e)
	}
	return append(out, p.Env()...)
}

func (s *Session) applyEvent(ev osc.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.State == StateExited {
		return
	}
	switch ev.Kind {
	case osc.EventCWD:
		s.Cwd = ev.CWD
		s.Integrated = true
		if s.State == StateStarting {
			s.State = StateIdle
		}
	case osc.EventCmdStart:
		if ev.Command != "" {
			s.Command = ev.Command
		}
		if isUserShellExitCommand(ev.Command) {
			s.ShellExited = true
		}
		s.State = StateRunning
		s.RunStarted = time.Now()
		s.ExitCode = nil
	case osc.EventCmdEnd:
		if s.State == StateRunning && !s.RunStarted.IsZero() {
			s.LastRunMs = time.Since(s.RunStarted).Milliseconds()
		}
		s.State = StateIdle
		s.ExitCode = ev.ExitCode
	case osc.EventPrompt:
		s.PromptSeen = true
		if s.State == StateStarting {
			s.State = StateIdle
		}
		if s.State == StateRunning {
			if !s.RunStarted.IsZero() {
				s.LastRunMs = time.Since(s.RunStarted).Milliseconds()
			}
			s.State = StateIdle
		}
	case osc.EventShellExit:
		// Deliberately touches nothing else: the shell is on its way out, and
		// the tab-close decision is the only consumer of this flag.
		s.ShellExited = true
	}
}

// isUserShellExitCommand reports whether cmd is the shell terminating itself
// (`exit`, `logout`, optionally via `builtin`). The DEBUG/preexec OSC carries
// this before the process is reaped, so it is available even when the later
// EXIT/zshexit signal never arrives.
func isUserShellExitCommand(cmd string) bool {
	cmd = strings.TrimSpace(cmd)
	switch cmd {
	case "exit", "logout", "builtin exit", "builtin logout":
		return true
	}
	for _, prefix := range []string{"exit ", "logout ", "builtin exit ", "builtin logout "} {
		if strings.HasPrefix(cmd, prefix) {
			return true
		}
	}
	return false
}

func (s *Session) Write(data []byte) error {
	filtered := osc.FilterColorReports(data, s.consumeColorQuery)
	if len(filtered) == 0 {
		return nil
	}
	s.mu.Lock()
	ptmx := s.pty
	closed := s.closed
	s.mu.Unlock()
	if closed || ptmx == nil {
		return io.ErrClosedPipe
	}
	_, err := ptmx.Write(filtered)
	return err
}

func (s *Session) consumeColorQuery(code int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.colorQueries[code]
	if n <= 0 {
		return false
	}
	if n == 1 {
		delete(s.colorQueries, code)
	} else {
		s.colorQueries[code] = n - 1
	}
	return true
}

func (s *Session) feedScreen(chunk []byte) {
	s.mu.Lock()
	scr := s.screen
	s.mu.Unlock()
	if scr == nil {
		return
	}
	_ = scr.Feed(bytes.Clone(chunk))
}

// ExportFinalScreen writes the session's screen and scrollback out as VT text
// for restore (vtscreen.FinalExporter), under feedMu so it reflects exactly the
// output recorded so far. Exporting leaves the session's screen model
// unusable, so it is only for a daemon that is stopping. ErrScreenUnavailable
// means the session has no model that can export. Tabghostty:
// restore-scrollback design D2.
func (s *Session) ExportFinalScreen() ([]byte, error) {
	s.feedMu.Lock()
	defer s.feedMu.Unlock()
	s.mu.Lock()
	scr := s.screen
	s.mu.Unlock()
	exp, ok := scr.(vtscreen.FinalExporter)
	if !ok {
		return nil, ErrScreenUnavailable
	}
	return exp.ExportFinalVT()
}

func (s *Session) ScreenSnapshot(opts vtscreen.SnapshotOptions) vtscreen.Snapshot {
	s.mu.Lock()
	scr := s.screen
	s.mu.Unlock()
	if scr == nil {
		return vtscreen.Snapshot{Available: false}
	}
	return scr.Snapshot(opts)
}

// MarkScreenUnavailable closes the VT model so diagnostics return a structured 409.
func (s *Session) MarkScreenUnavailable() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.screen != nil {
		_ = s.screen.Close()
		s.screen = nil
	}
}

func (s *Session) Resize(cols, rows uint16) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return io.ErrClosedPipe
	}
	if s.pty != nil {
		if err := pty.Setsize(s.pty, &pty.Winsize{Cols: cols, Rows: rows}); err != nil {
			return err
		}
	}
	s.Cols, s.Rows = cols, rows
	if s.screen != nil {
		_ = s.screen.Resize(int(cols), int(rows))
	}
	return nil
}

func (s *Session) SetFallbackState(running bool, cmdName string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Integrated || s.State == StateExited || s.State == StateStarting {
		return
	}
	if running {
		if s.State != StateRunning {
			s.RunStarted = time.Now()
		}
		s.State = StateRunning
		if cmdName != "" {
			s.Command = cmdName
		}
	} else {
		if s.State == StateRunning && !s.RunStarted.IsZero() {
			s.LastRunMs = time.Since(s.RunStarted).Milliseconds()
		}
		s.State = StateIdle
	}
}

// SetRemoteState applies the screen-derived verdict for a session whose
// foreground is a login client. Unlike SetFallbackState it also runs on
// integrated sessions, because the local integration is precisely what
// reported `running` when `ssh` started and it cannot see the far side; its
// verdict is the one being corrected here.
func (s *Session) SetRemoteState(running bool, cmdName string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.State == StateExited || s.State == StateStarting {
		return
	}
	if running {
		if s.State != StateRunning {
			s.RunStarted = time.Now()
		}
		s.State = StateRunning
	} else {
		if s.State == StateRunning && !s.RunStarted.IsZero() {
			s.LastRunMs = time.Since(s.RunStarted).Milliseconds()
		}
		s.State = StateIdle
	}
	// An integrated session already holds the full command line ("ssh host"),
	// which beats the bare executable name; only a non-integrated one needs
	// this filled in.
	if cmdName != "" && s.Command == "" {
		s.Command = cmdName
	}
}

func (s *Session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	cmd := s.cmd
	ptmx := s.pty
	scr := s.screen
	s.mu.Unlock()
	s.stopResume()

	if scr != nil {
		_ = scr.Close()
	}

	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Signal(syscall.SIGHUP)
		select {
		case <-s.done:
		case <-time.After(3 * time.Second):
			_ = cmd.Process.Kill()
		}
	}
	if ptmx != nil {
		_ = ptmx.Close()
	}
	return nil
}

func (s *Session) PTY() *os.File {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pty
}

func (s *Session) CmdProcessPID() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cmd == nil || s.cmd.Process == nil {
		return 0
	}
	return s.cmd.Process.Pid
}
