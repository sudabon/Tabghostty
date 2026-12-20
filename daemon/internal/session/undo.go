// Tabghostty: closing a tab the user can undo — hiding a closed session for a
// grace period, moving it to the recently closed list, and reopening the most
// recently closed tab (openspec/changes/add-undo-close-tab design D1, D3, D4,
// D6, D7, D12; spec undo-close-tab). Not part of upstream webtabinal.
package session

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/sudabon/webtabinal/internal/restore"
	"github.com/sudabon/webtabinal/internal/resume"
)

// ErrNothingToReopen is returned by ReopenClosed when no session is hidden and
// the recently closed list is empty.
var ErrNothingToReopen = errors.New("no closed tab to reopen")

// hiddenSession is a session the user closed whose grace period is running.
type hiddenSession struct {
	s        *Session
	seq      uint64
	closedAt time.Time
	// order is the tab's position when it was closed.
	order   int
	groupID string
	// timer ends the grace period. It is set while m.mu is held, before
	// anyone else can see the hiddenSession.
	timer *time.Timer
}

func (h *hiddenSession) stopTimer() {
	if h.timer != nil {
		h.timer.Stop()
	}
}

// ClosedTab is one item of GET /api/sessions/closed. It never carries the
// content of a resume record.
type ClosedTab struct {
	ID        string `json:"id"`
	Cwd       string `json:"cwd"`
	Memo      string `json:"memo"`
	Agent     string `json:"agent"`
	ClosedAt  string `json:"closed_at"`
	Hidden    bool   `json:"hidden"`
	Resumable bool   `json:"resumable"`

	seq uint64
}

// SetOnHide registers fn to be told the ID of every session that becomes
// hidden, after it has left the list and before the list is announced.
func (m *Manager) SetOnHide(fn func(string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onHide = fn
}

// IsHidden reports whether id names a session in its grace period.
func (m *Manager) IsHidden(id string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.hidden[id]
	return ok
}

func (m *Manager) undoGrace() time.Duration {
	if m.cfg == nil {
		return 0
	}
	return time.Duration(m.cfg.Get().UndoClose.GraceSeconds) * time.Second
}

// Delete closes a session for the user (DELETE /api/sessions/{id}). A running
// session is hidden for undo_close.grace_seconds and can be reopened as it is;
// a session whose shell has exited, or any session when the grace period is 0,
// ends at once. Either way the tab can be reopened later from the recently
// closed list. A hidden or unknown id is not found.
func (m *Manager) Delete(id string) error {
	closedAt := time.Now()
	s, ok := m.Get(id)
	if !ok {
		return fmt.Errorf("session not found")
	}
	// The grace period is the one in force at the close request; changing
	// the setting later does not move this session's deadline.
	if grace := m.undoGrace(); grace > 0 && s.Info().State != StateExited {
		return m.hide(s, grace, closedAt)
	}

	// The entry is taken while the detector still knows the agent.
	e := m.entryFor(s, closedAt)
	m.mu.Lock()
	if m.sessions[id] != s || m.hidden[id] != nil {
		m.mu.Unlock()
		return fmt.Errorf("session not found")
	}
	e.Order = m.removeFromOrderLocked(id)
	e.GroupID = m.takeGroupLocked(id)
	delete(m.sessions, id)
	m.reindexLocked()
	m.closeSeq++
	e.seq = m.closeSeq
	m.closed.add(e)
	onChange := m.onChange
	m.mu.Unlock()

	// As before add-undo-close-tab: the shell gets SIGHUP and has ended by
	// the time Delete returns.
	_ = s.Close()
	m.dropDetector(id)
	if onChange != nil {
		onChange()
	}
	return nil
}

func (m *Manager) hide(s *Session, grace time.Duration, closedAt time.Time) error {
	m.mu.Lock()
	if m.sessions[s.ID] != s || m.hidden[s.ID] != nil {
		m.mu.Unlock()
		return fmt.Errorf("session not found")
	}
	pos := m.removeFromOrderLocked(s.ID)
	m.reindexLocked()
	m.closeSeq++
	h := &hiddenSession{s: s, seq: m.closeSeq, closedAt: closedAt, order: pos, groupID: m.takeGroupLocked(s.ID)}
	if m.hidden == nil {
		m.hidden = map[string]*hiddenSession{}
	}
	m.hidden[s.ID] = h
	h.timer = time.AfterFunc(grace, func() { m.expire(h) })
	onChange, onHide := m.onChange, m.onHide
	m.mu.Unlock()

	if onHide != nil {
		onHide(s.ID)
	}
	if onChange != nil {
		onChange()
	}
	return nil
}

// expire ends a hidden session's grace period: the session moves to the
// recently closed list and its shell gets SIGHUP. Whoever takes the session
// out of hidden first (this, a reopen, the shell exiting, or Close) is the
// only one to act; the others find it gone and do nothing.
func (m *Manager) expire(h *hiddenSession) {
	s := h.s
	e := m.entryFor(s, h.closedAt)
	e.Order = h.order
	m.mu.Lock()
	if m.hidden[s.ID] != h {
		m.mu.Unlock()
		return
	}
	h.stopTimer() // when called other than by the timer
	delete(m.hidden, s.ID)
	delete(m.sessions, s.ID)
	e.seq, e.GroupID = h.seq, h.groupID
	m.closed.add(e)
	m.mu.Unlock()

	m.dropDetector(s.ID)
	// Waits for the shell for up to three seconds: on the timer's goroutine,
	// never under m.mu.
	_ = s.Close()
}

// retireHidden moves a hidden session whose shell has exited to the recently
// closed list without waiting for the grace period, and reports whether s was
// hidden.
func (m *Manager) retireHidden(s *Session) bool {
	m.mu.RLock()
	h := m.hidden[s.ID]
	m.mu.RUnlock()
	if h == nil || h.s != s {
		return false
	}
	e := m.entryFor(s, h.closedAt)
	e.Order = h.order
	m.mu.Lock()
	if m.hidden[s.ID] != h {
		// Reopened (or expired) in the meantime: an ordinary exit.
		m.mu.Unlock()
		return false
	}
	h.stopTimer()
	delete(m.hidden, s.ID)
	delete(m.sessions, s.ID)
	e.seq, e.GroupID = h.seq, h.groupID
	m.closed.add(e)
	m.mu.Unlock()

	m.dropDetector(s.ID)
	// The shell is gone; this releases the PTY, which nothing else would.
	_ = s.Close()
	return true
}

// entryFor builds the recently closed entry for s. It must run before the
// session's detector is dropped (the agent goes with it) and without m.mu
// held. Order and seq are the caller's to fill.
func (m *Manager) entryFor(s *Session, closedAt time.Time) closedEntry {
	info := s.Info()
	e := closedEntry{
		ID:       s.ID,
		Cwd:      info.Cwd,
		Memo:     info.Memo,
		Muted:    info.NotificationsMuted,
		ClosedAt: closedAt,
		// Tabghostty: restore-tab-size design D3.
		Cols: info.Cols,
		Rows: info.Rows,
	}
	if snap, ok := m.AgentSnapshot(s.ID); ok {
		e.Agent = snap.AgentID
	}
	// Tabghostty: add-precise-agent-resume (design D7). The record is copied,
	// so it outlives the session.
	if r, ok := s.Resume().Current(); ok {
		e.Resume = &r
	}
	return e
}

// forgetClosedLocked stops every grace period and empties the hidden set and
// the recently closed list. m.mu must be held.
func (m *Manager) forgetClosedLocked() {
	for id, h := range m.hidden {
		h.stopTimer()
		delete(m.hidden, id)
	}
	m.closed.clear()
}

// ClosedTabs lists every hidden session and every recently closed entry, most
// recently closed first.
func (m *Manager) ClosedTabs() []ClosedTab {
	m.mu.RLock()
	hidden := make([]*hiddenSession, 0, len(m.hidden))
	for _, h := range m.hidden {
		hidden = append(hidden, h)
	}
	entries := m.closed.list()
	m.mu.RUnlock()

	out := make([]ClosedTab, 0, len(hidden)+len(entries))
	for _, h := range hidden {
		// The latest values: a hidden session keeps running.
		info := h.s.Info()
		item := ClosedTab{
			ID:        h.s.ID,
			Cwd:       info.Cwd,
			Memo:      info.Memo,
			ClosedAt:  h.closedAt.UTC().Format(time.RFC3339),
			Hidden:    true,
			Resumable: info.Resumable,
			seq:       h.seq,
		}
		if snap, ok := m.AgentSnapshot(h.s.ID); ok {
			item.Agent = snap.AgentID
		}
		out = append(out, item)
	}
	for _, e := range entries {
		out = append(out, ClosedTab{
			ID:        e.ID,
			Cwd:       e.Cwd,
			Memo:      e.Memo,
			Agent:     e.Agent,
			ClosedAt:  e.ClosedAt.UTC().Format(time.RFC3339),
			Resumable: e.Resume != nil,
			seq:       e.seq,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].seq > out[j].seq })
	return out
}

// ReopenClosed reopens the hidden session or recently closed entry whose close
// request is the most recent. A hidden session comes back as itself, at the
// position it had; an entry becomes a new session at its position (design D6).
// It returns ErrNothingToReopen, changing nothing, when there is none.
func (m *Manager) ReopenClosed() (*Session, error) {
	m.mu.Lock()
	var h *hiddenSession
	for _, c := range m.hidden {
		if h == nil || c.seq > h.seq {
			h = c
		}
	}
	e, haveEntry := m.closed.newest()
	switch {
	case h != nil && (!haveEntry || h.seq > e.seq):
		h.stopTimer()
		delete(m.hidden, h.s.ID)
		pos := max(0, min(h.order, len(m.order)))
		m.order = append(m.order[:pos], append([]string{h.s.ID}, m.order[pos:]...)...)
		m.restoreGroupLocked(h.s.ID, h.groupID)
		m.reindexLocked()
		onChange := m.onChange
		m.mu.Unlock()
		if onChange != nil {
			onChange()
		}
		return h.s, nil
	case haveEntry:
		m.closed.take(e.ID)
		m.mu.Unlock()
		s, err := m.reopenEntry(e)
		if err != nil {
			// Nothing was reopened, so the entry stays reopenable.
			m.mu.Lock()
			m.closed.add(e)
			m.mu.Unlock()
			return nil, err
		}
		return s, nil
	default:
		m.mu.Unlock()
		return nil, ErrNothingToReopen
	}
}

// reopenEntry creates a new session for a recently closed entry: in its
// directory (the home directory when that is gone), with its memo and mute,
// at its size and its position, and gives it the entry's command once the
// shell is ready. Tabghostty: restore-tab-size design D3 (the size).
func (m *Manager) reopenEntry(e closedEntry) (*Session, error) {
	cwd := e.Cwd
	dirOK := cwd != "" && isDir(cwd)
	if !dirOK {
		cwd = ""
	}
	s, err := m.create(cwd, e.Memo, nil, RestoreSize(int(e.Cols), int(e.Rows)), placement{reopen: &e, muted: e.Muted})
	if err != nil {
		return nil, err
	}
	// A resume command picks its conversation by directory, so in another
	// directory it would open a different one: nothing is typed there.
	if !dirOK {
		m.logReopen(e, "its directory is gone; reopened in the home directory with nothing typed")
		return s, nil
	}
	input, what := m.reopenInput(e)
	if input != "" {
		send := m.reopenSend
		if send == nil {
			send = m.SendWhenReady
		}
		send(s, input)
	}
	m.logReopen(e, what)
	return s, nil
}

// reopenInput decides what a reopened entry is given, as restore does for a
// recorded tab (session-restore), without depending on restore.enabled:
//
//  1. a resume record that passes today's trust rules at the entry's
//     directory runs (quoted, with a newline);
//  2. otherwise the agent's resolved resume command is only placed on the
//     input line (no newline), because without a record it may open another
//     conversation in the same directory;
//  3. otherwise nothing.
//
// what describes the choice for the log and never quotes the record.
func (m *Manager) reopenInput(e closedEntry) (input, what string) {
	cfg := m.restoreConfig()
	if e.Resume != nil && len(e.Resume.Argv) > 0 {
		rules, _ := resume.BuildRules(cfg)
		_, err := rules.Match(e.Resume.Argv, e.Cwd, resume.Env{})
		if err == nil {
			return resume.Join(e.Resume.Argv) + "\n", "runs its recorded resume command"
		}
		what = fmt.Sprintf("recorded resume command is not trusted (%v); ", err)
	}
	res := restore.ResolveCommand(e.Agent, cfg.Commands)
	if !res.OK {
		return "", what + "nothing typed: " + res.Reason
	}
	return res.Command, what + fmt.Sprintf("staged %q without running it", res.Command)
}

func (m *Manager) logReopen(e closedEntry, what string) {
	if m.logger == nil {
		return
	}
	m.logger.Printf("reopen closed tab %s at %s: %s", e.ID, e.Cwd, what)
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
