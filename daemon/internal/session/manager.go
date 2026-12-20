package session

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/google/uuid"
	"github.com/sudabon/webtabinal/internal/agentdetect"
	"github.com/sudabon/webtabinal/internal/config"
	"github.com/sudabon/webtabinal/internal/osc"
	"github.com/sudabon/webtabinal/internal/tabgroup"
	"github.com/sudabon/webtabinal/internal/vtscreen"
)

var (
	ErrNotFound          = errors.New("session not found")
	ErrScreenUnavailable = errors.New("screen model is unavailable")
)

type Manager struct {
	mu         sync.RWMutex
	sessions   map[string]*Session
	order      []string
	groups     []tabgroup.Definition
	membership map[string]string
	revision   string
	cfg        *config.Store
	logger     *log.Logger
	onChange   func()
	onOutput   func(*Session, []byte)
	onEvent    func(*Session, osc.Event)
	onExit     func(*Session)
	onDrop     func(string)
	stopFB     chan struct{}
	engine     *agentdetect.Engine

	// resumeSched runs the resume record grace periods; nil means real
	// timers. resumeSub follows the engine's identity changes.
	// Tabghostty: add-precise-agent-resume.
	resumeSched agentdetect.Scheduler
	resumeSub   func()
	closeOnce   sync.Once
	// readForegroundArgv reads the argument list of a session's foreground
	// process when a Claude Code hook report is accepted; nil means the
	// operating system's record (resume_flags.go). Tabghostty:
	// resume-keep-flags design D4.
	readForegroundArgv func(*Session) ([]string, error)

	// hidden holds the sessions the user closed that are still in their grace
	// period: they stay in sessions (so polling, detection, and Close still
	// reach them) but not in order, and Get and List do not return them.
	// closed is the recently closed list and closeSeq numbers close requests.
	// onHide is told the ID of each session hidden. reopenSend types a
	// reopened tab's command; nil means SendWhenReady.
	// Tabghostty: add-undo-close-tab design D1, D3–D6 (undo.go).
	hidden     map[string]*hiddenSession
	closed     closedList
	closeSeq   uint64
	onHide     func(string)
	reopenSend func(*Session, string)
}

func NewManager(cfg *config.Store, logger *log.Logger) *Manager {
	m := &Manager{
		sessions: make(map[string]*Session),
		revision: uuid.NewString(),
		cfg:      cfg,
		logger:   logger,
		stopFB:   make(chan struct{}),
		engine:   newAgentEngine(cfg, logger),
	}
	m.resumeSub = m.subscribeResume(m.engine)
	go m.fallbackLoop()
	return m
}

func (m *Manager) SetHooks(onChange func(), onOutput func(*Session, []byte), onEvent func(*Session, osc.Event), onExit func(*Session)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onChange = onChange
	m.onOutput = onOutput
	m.onEvent = onEvent
	m.onExit = onExit
}

func (m *Manager) SetOnDrop(fn func(string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onDrop = fn
}

func (m *Manager) hooks() (func(), func(*Session, []byte), func(*Session, osc.Event), func(*Session)) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.onChange, m.onOutput, m.onEvent, m.onExit
}

// Close closes every session and stops the manager's background work.
// Calling it again does nothing, so a shutdown path and a deferred cleanup can
// both call it (Tabghostty: add-precise-agent-resume).
func (m *Manager) Close() {
	m.closeOnce.Do(m.close)
}

func (m *Manager) close() {
	close(m.stopFB)
	m.mu.Lock()
	// Tabghostty: add-undo-close-tab design D12. Hidden sessions are still in
	// sessions, so they end with the rest below; no grace period may move
	// one to the recently closed list once stopping has begun, and the list
	// goes with the daemon's memory.
	m.forgetClosedLocked()
	resumeSub := m.resumeSub
	m.resumeSub = nil
	list := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		list = append(list, s)
	}
	eng := m.engine
	m.mu.Unlock()
	if resumeSub != nil {
		resumeSub()
	}
	for _, s := range list {
		if eng != nil {
			eng.Close(s.ID)
		}
		_ = s.Close()
	}
}

// List returns the visible sessions in tab order. The tabs, their order, and
// each session's own fields are read under one hold of m.mu, so a listing is
// never half old and half new; the agent state is added after m.mu is
// released, because enrich takes m.mu again (currentEngine) and a second read
// lock waits behind any writer waiting for the first one.
// Tabghostty: fix-manager-list-deadlock design D1.
func (m *Manager) List() []Info {
	list, _ := m.ListWithLayout()
	return list
}

// ListWithLayout takes one snapshot of the listed sessions and their groups.
func (m *Manager) ListWithLayout() ([]Info, Layout) {
	m.mu.RLock()
	out := make([]Info, 0, len(m.order))
	for _, id := range m.order {
		if s, ok := m.sessions[id]; ok {
			out = append(out, s.Info())
		}
	}
	layout := m.layoutLocked()
	m.mu.RUnlock()
	for i := range out {
		out[i] = m.enrich(out[i])
	}
	return out, layout
}

// SessionInfo returns the public snapshot including agent state.
func (m *Manager) SessionInfo(s *Session) Info {
	if s == nil {
		return Info{AgentState: string(agentdetect.StateNone)}
	}
	return m.enrich(s.Info())
}

func (m *Manager) enrich(info Info) Info {
	info.AgentState = string(agentdetect.StateNone)
	info.Agent = ""
	info.AgentStateSignal = ""
	info.AgentStateDetail = ""
	info.AgentStateSince = ""
	info.AgentStateMessage = ""
	info.AgentStateProgress = nil
	snap, ok := m.AgentSnapshot(info.ID)
	if !ok {
		return info
	}
	info.Agent = snap.AgentID
	if snap.State != "" {
		info.AgentState = string(snap.State)
	}
	if !snap.Since.IsZero() {
		info.AgentStateSince = snap.Since.UTC().Format(time.RFC3339)
	}
	info.AgentStateSignal = string(snap.Signal)
	info.AgentStateDetail = snap.Detail
	info.AgentStateMessage = snap.Message
	info.AgentStateProgress = snap.Progress
	return info
}

// Get returns a session clients can see. A hidden session (add-undo-close-tab)
// is not returned, so every client-facing route treats it as unknown.
func (m *Manager) Get(id string) (*Session, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if _, hidden := m.hidden[id]; hidden {
		return nil, false
	}
	s, ok := m.sessions[id]
	return s, ok
}

// lookup returns a session whether or not it is hidden. Only the manager's
// own bookkeeping uses it: what keeps running while a session is hidden
// (resume records) must still find it. Tabghostty: add-undo-close-tab D1.
func (m *Manager) lookup(id string) (*Session, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.sessions[id]
	return s, ok
}

// StateSnapshot returns a read-only diagnostic of the visible buffer and agent matches.
// It does not write to the PTY or change detector state.
func (m *Manager) StateSnapshot(id string, lines int, buffer vtscreen.BufferKind) (agentdetect.Diagnostic, error) {
	s, ok := m.Get(id)
	if !ok {
		return agentdetect.Diagnostic{}, ErrNotFound
	}
	screen := s.ScreenSnapshot(vtscreen.SnapshotOptions{Buffer: buffer, Lines: lines})
	if !screen.Available {
		return agentdetect.Diagnostic{}, ErrScreenUnavailable
	}
	eng := m.currentEngine()
	var agent agentdetect.Snapshot
	detectorOK := false
	var reg *agentdetect.Registry
	if eng != nil {
		reg = eng.Registry()
		agent, detectorOK = eng.Snapshot(id)
	}
	return agentdetect.BuildDiagnostic(id, screen, agent, detectorOK, reg), nil
}

func (m *Manager) Create(cwd string) (*Session, error) {
	return m.create(cwd, "", nil, Size{}, placement{})
}

// CreateWithMemo creates a session at cwd whose memo is already set when the
// session list first announces it. memo must have passed ValidateMemo.
// Tabghostty: add-automation-cli design D4 (POST /api/sessions with a memo).
func (m *Manager) CreateWithMemo(cwd, memo string) (*Session, error) {
	return m.create(cwd, memo, nil, Size{}, placement{})
}

// placement is applied before the first announcement, even when a closed
// tab is recreated with a new session ID.
type placement struct {
	replace *Session
	reopen  *closedEntry
	muted   bool
}

// create starts a session at cwd. preamble is recorded as the start of its
// output (CreateOpts.Preamble); nil for none. Tabghostty: restore-scrollback
// design D5. size is the size to create it at; the zero Size leaves Create's
// default. Tabghostty: restore-tab-size design D3.
func (m *Manager) create(cwd, memo string, preamble []byte, size Size, place placement) (*Session, error) {
	cfg := m.cfg.Get()
	if cwd == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		cwd = home
	}
	s, err := Create(CreateOpts{
		Shell:           cfg.Shell,
		Cwd:             cwd,
		RingBufferBytes: cfg.RingBufferBytes,
		Palette:         osc.PaletteFor(cfg.ResolvedTheme()),
		Logger:          m.logger,
		// Tabghostty: snapshot-attach design D1. Fixed for the session's
		// lifetime; a later settings change applies to new sessions.
		ScrollbackLines: cfg.ScrollbackLines,
		ProgramStatusEnabled: func() bool {
			st := m.cfg.Get().State
			return st.Enabled && st.ProgramStatus
		},
		OnProgramResume: m.checkProgramResume,
		OnEvent: func(sess *Session, ev osc.Event) {
			m.observeEvent(sess, ev)
			if ev.Kind == osc.EventProgramResume {
				// The body carries the report's MAC; it goes no further.
				return
			}
			_, _, onEvent, _ := m.hooks()
			if onEvent != nil {
				onEvent(sess, ev)
			}
		},
		OnExit: func(sess *Session) {
			m.handleExit(sess)
		},
		OnOutput: func(sess *Session, data []byte) {
			m.observeOutput(sess, len(data))
			_, onOutput, _, _ := m.hooks()
			if onOutput != nil {
				onOutput(sess, data)
			}
		},
		Preamble: preamble,
		// Tabghostty: restore-tab-size design D3.
		Cols: size.Cols,
		Rows: size.Rows,
	})
	if err != nil {
		return nil, err
	}

	if memo != "" {
		// Tabghostty: add-automation-cli. Before the session is listed.
		if err := s.SetMemo(memo); err != nil && m.logger != nil {
			m.logger.Printf("session %s memo: %v", s.ID, err)
		}
	}

	// A rejected memo must not discard the mute on a restored tab.
	if place.muted {
		_ = s.Patch(nil, &place.muted)
	}
	m.openDetector(s)

	m.mu.Lock()
	pos := len(m.order)
	var group string
	if old := place.replace; old != nil {
		// The user may have moved or closed the old tab while the shell started.
		if m.sessions[old.ID] != old || m.hidden[old.ID] != nil {
			m.mu.Unlock()
			m.dropDetector(s.ID)
			_ = s.Close()
			return nil, ErrNotFound
		}
		pos = m.removeFromOrderLocked(old.ID)
		group = m.takeGroupLocked(old.ID)
		delete(m.sessions, old.ID)
	} else if e := place.reopen; e != nil {
		pos, group = e.Order, e.GroupID
	}
	m.sessions[s.ID] = s
	m.order = slices.Insert(m.order, max(0, min(pos, len(m.order))), s.ID)
	m.restoreGroupLocked(s.ID, group)
	m.reindexLocked()
	onChange := m.onChange
	m.mu.Unlock()
	if onChange != nil {
		onChange()
	}
	return s, nil
}

// ExportFinalScreen writes the session's screen and scrollback out for restore
// (Session.ExportFinalScreen). It leaves the session's screen model unusable,
// so the daemon calls it only while stopping. Tabghostty: restore-scrollback
// design D2.
func (m *Manager) ExportFinalScreen(id string) ([]byte, error) {
	s, ok := m.Get(id)
	if !ok {
		return nil, ErrNotFound
	}
	return s.ExportFinalScreen()
}

func (m *Manager) Duplicate(id string) (*Session, error) {
	s, ok := m.Get(id)
	if !ok {
		return nil, fmt.Errorf("session not found")
	}
	info := s.Info()
	// Memo and notification mute are intentionally not copied: duplicate is a
	// separate session.
	return m.Create(info.Cwd)
}

func (m *Manager) Restart(id string) (*Session, error) {
	s, ok := m.Get(id)
	if !ok {
		return nil, fmt.Errorf("session not found")
	}
	info := s.Info()
	if info.State != StateExited {
		return nil, fmt.Errorf("session is not exited")
	}
	ns, err := m.create(info.Cwd, info.Memo, nil, Size{}, placement{replace: s, muted: info.NotificationsMuted})
	if err != nil {
		return nil, err
	}
	m.dropDetector(id)
	_ = s.Close()
	return ns, nil
}

func (m *Manager) SetMemo(id, memo string) (*Session, error) {
	return m.PatchSession(id, &memo, nil)
}

// PatchSession applies the provided fields atomically and broadcasts once.
func (m *Manager) PatchSession(id string, memo *string, notificationsMuted *bool) (*Session, error) {
	s, ok := m.Get(id)
	if !ok {
		return nil, fmt.Errorf("session not found")
	}
	if err := s.Patch(memo, notificationsMuted); err != nil {
		return nil, err
	}
	m.mu.RLock()
	onChange := m.onChange
	m.mu.RUnlock()
	if onChange != nil {
		onChange()
	}
	return s, nil
}

// remove ends a visible session and forgets it: nothing is hidden or
// remembered. It is what Delete did before add-undo-close-tab, and the path a
// tab that closes on its own (close_tab_on_clean_exit) takes.
func (m *Manager) remove(id string) error {
	s, ok := m.Get(id)
	if !ok {
		return fmt.Errorf("session not found")
	}
	_ = s.Close()
	m.dropDetector(id)
	m.mu.Lock()
	delete(m.sessions, id)
	m.takeGroupLocked(id)
	m.removeFromOrderLocked(id)
	m.reindexLocked()
	onChange := m.onChange
	m.mu.Unlock()
	if onChange != nil {
		onChange()
	}
	return nil
}

func (m *Manager) Reorder(ids []string) error {
	m.mu.Lock()
	if _, err := m.validateOrderLocked(ids); err != nil {
		m.mu.Unlock()
		return err
	}
	if !slices.Equal(ids, m.order) {
		m.order = slices.Clone(ids)
		m.reindexLocked()
	}
	onChange := m.onChange
	m.mu.Unlock()
	if onChange != nil {
		onChange()
	}
	return nil
}

// Both reorder routes must name each visible session once. Membership must
// follow the proposed order, so also return the new positions.
func (m *Manager) validateOrderLocked(ids []string) (map[string]int, error) {
	if len(ids) != len(m.order) {
		return nil, fmt.Errorf("id count mismatch")
	}
	positions := make(map[string]int, len(ids))
	for _, id := range m.order {
		positions[id] = -1
	}
	for i, id := range ids {
		pos, visible := positions[id]
		if !visible || m.sessions[id] == nil {
			return nil, fmt.Errorf("unknown session %s", id)
		}
		if pos != -1 {
			return nil, fmt.Errorf("duplicate id")
		}
		positions[id] = i
	}
	return positions, nil
}

func (m *Manager) reindexLocked() {
	m.revision = uuid.NewString()
	for i, id := range m.order {
		if s, ok := m.sessions[id]; ok {
			s.mu.Lock()
			s.Order = i
			s.mu.Unlock()
		}
	}
}

// removeFromOrderLocked takes id out of the tab order and returns the position
// it had, or -1 when it was not listed.
func (m *Manager) removeFromOrderLocked(id string) int {
	for i, oid := range m.order {
		if oid == id {
			m.order = append(m.order[:i], m.order[i+1:]...)
			return i
		}
	}
	return -1
}

// shouldCloseTab decides whether an exited session's tab goes away. The rules
// are evaluated in order; the first match wins.
//
//  1. auto-close disabled            -> keep
//  2. integrated but never prompted  -> keep, so startup failures stay readable
//  3. shell-exit signal recorded     -> close, whatever the status
//  4. exit status 0                  -> close (also covers unintegrated shells,
//     which never report a signal and so keep today's behaviour)
//  5. otherwise                      -> keep
//
// Rule 3 exists because `exit` and Ctrl+D return the last command's status, so
// a user-initiated exit is often non-zero.
func shouldCloseTab(info Info, closeOnCleanExit bool) bool {
	if !closeOnCleanExit {
		return false
	}
	if info.Integrated && !info.PromptSeen {
		return false
	}
	if info.ShellExited {
		return true
	}
	return info.ExitCode != nil && *info.ExitCode == 0
}

func (m *Manager) handleExit(s *Session) {
	// Tabghostty: add-program-status. dropDetector below removes the agent
	// state with it, so an old done is not shown on an exited tab.
	s.ProgramStatus().OnExit()
	// Tabghostty: add-precise-agent-resume. No report can arrive any more.
	s.stopResume()
	// Tabghostty: add-undo-close-tab design D3. A hidden session goes to the
	// recently closed list at once; the session list does not change, so
	// no state or sessions frame goes out.
	if m.retireHidden(s) {
		return
	}
	cfg := m.cfg.Get()
	if shouldCloseTab(s.Info(), cfg.CloseTabOnCleanExit) {
		// Closed on its own: neither hidden nor remembered.
		_ = m.remove(s.ID)
		return
	}
	m.dropDetector(s.ID)
	onChange, _, _, onExit := m.hooks()
	if onExit != nil {
		onExit(s)
	}
	if onChange != nil {
		onChange()
	}
}

func (m *Manager) fallbackLoop() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-m.stopFB:
			return
		case <-t.C:
			m.pollFallback()
		}
	}
}

func (m *Manager) pollFallback() {
	m.mu.RLock()
	list := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		list = append(list, s)
	}
	m.mu.RUnlock()
	onChange, _, onEvent, _ := m.hooks()

	changed := false
	for _, s := range list {
		info := s.Info()
		if info.State == StateExited {
			continue
		}
		m.observeForeground(s)
		// Tabghostty: add-precise-agent-resume design D7.
		m.checkResumeOwners(s)

		running, name := foregroundInfo(s)
		before := info.State
		switch {
		case running && isRemoteClient(name):
			// A login client hides the far side from both detectors, so the
			// screen is the only signal left. This runs for integrated
			// sessions too — see SetRemoteState.
			s.SetRemoteState(remoteRunning(s.ScreenSnapshot(vtscreen.SnapshotOptions{Buffer: vtscreen.BufferActive})), name)
		case info.Integrated:
			// OSC events carry the state; there is nothing to approximate.
		default:
			s.SetFallbackState(running, name)
		}
		after := s.Info().State
		if before != after {
			changed = true
			if onEvent != nil {
				onEvent(s, osc.Event{})
			}
		}
	}
	if changed && onChange != nil {
		onChange()
	}
}

func foregroundInfo(s *Session) (bool, string) {
	ptmx := s.PTY()
	if ptmx == nil {
		return false, ""
	}
	rc, err := ptmx.SyscallConn()
	if err != nil {
		return false, ""
	}
	var fg int32
	var errno syscall.Errno
	if err := rc.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(syscall.TIOCGPGRP), uintptr(unsafe.Pointer(&fg)))
	}); err != nil || errno != 0 || fg <= 0 {
		return false, ""
	}
	shellPID := s.CmdProcessPID()
	if shellPID == 0 || int(fg) == shellPID {
		return false, ""
	}
	out, err := exec.Command("ps", "-o", "comm=", "-p", strconv.Itoa(int(fg))).Output()
	if err != nil {
		return true, ""
	}
	return true, strings.TrimSpace(string(out))
}
