package session

import (
	"log"
	"time"
)

const (
	// readyPollInterval is how often a restored session is checked for its
	// prompt. Short enough that the command lands the moment the shell is
	// ready, cheap enough to run per restored tab.
	readyPollInterval = 25 * time.Millisecond
	// readyPollTimeout bounds the wait. A shell without Tabghostty integration
	// never reports a prompt, so the command goes in once this elapses.
	readyPollTimeout = 2000 * time.Millisecond
)

// Size is a terminal size to create a session at. The zero Size means the
// default size of a new session. Tabghostty: restore-tab-size design D3.
type Size struct {
	Cols, Rows uint16
}

// maxRestoreDim is the largest dimension RestoreSize accepts, the same bound a
// client's resize is held to.
const maxRestoreDim = 10000

// RestoreSize returns the Size for a recorded size: cols by rows when both are
// from 1 to maxRestoreDim, and otherwise the zero Size, so a tab with a size
// that is missing or out of range in either dimension is created at the
// default in both. Tabghostty: restore-tab-size design D3.
func RestoreSize(cols, rows int) Size {
	if cols < 1 || cols > maxRestoreDim || rows < 1 || rows > maxRestoreDim {
		return Size{}
	}
	return Size{Cols: uint16(cols), Rows: uint16(rows)}
}

// CreateRestored creates a session at cwd carrying memo and the recorded
// notification mute. It exists so restore can reproduce a recorded tab, agent
// or shell, in one step; everything else about the session is identical to a
// user-created one. preamble, the tab's saved screen, is recorded as the start
// of its output, before anything its new shell writes (CreateOpts.Preamble);
// nil for none. Tabghostty: restore-scrollback design D5.
//
// size is the size the session's terminal is created at, so its shell and any
// command typed into it see that size from the start; the zero Size means the
// default. Tabghostty: restore-tab-size design D3.
//
// The mute is in place when this returns, so it is set before any resume
// command is typed into the tab. No change is announced: restore runs before
// any client can connect, and a client that connects later reads the mute from
// the session list.
func (m *Manager) CreateRestored(cwd, memo string, notificationsMuted bool, preamble []byte, size Size) (*Session, error) {
	s, err := m.create(cwd, "", preamble, size)
	if err != nil {
		return nil, err
	}
	if memo != "" {
		// A memo that was valid when it was stored stays valid; a rejected one
		// must not cost us the restored tab.
		if err := s.SetMemo(memo); err != nil && m.logger != nil {
			m.logger.Printf("restore: session %s memo: %v", s.ID, err)
		}
	}
	if notificationsMuted {
		// Applied apart from the memo: Patch drops every field when the memo
		// is rejected, and the mute must survive a rejected memo.
		// Tabghostty: restore-all-tabs.
		muted := true
		if err := s.Patch(nil, &muted); err != nil && m.logger != nil {
			m.logger.Printf("restore: session %s mute: %v", s.ID, err)
		}
	}
	return s, nil
}

// SendWhenReady schedules input to be written to s exactly once, after its
// shell reports a prompt or after a bounded fallback wait. It returns
// immediately; the wait happens on its own goroutine.
func (m *Manager) SendWhenReady(s *Session, input string) {
	if s == nil || input == "" {
		return
	}
	go sendWhenReady(s, input, readyPollInterval, readyPollTimeout, m.logger)
}

// sendWhenReady polls until the shell is ready, then writes input once.
//
// Readiness is PromptSeen — OSC 133;A, i.e. the shell actually printed a
// prompt — rather than merely leaving the `starting` state. The integration
// emits OSC 7 while the startup files are still running, which clears
// `starting` before the shell is at a prompt; waiting for the prompt keeps the
// command out of a half-initialised shell. A shell with no integration reports
// neither, and the timeout covers it.
func sendWhenReady(s *Session, input string, poll, timeout time.Duration, logger *log.Logger) {
	deadline := time.Now().Add(timeout)
	for {
		info := s.Info()
		if info.State == StateExited {
			// Nothing to type into, and no tab the user would expect it in.
			return
		}
		if info.PromptSeen || !time.Now().Before(deadline) {
			break
		}
		time.Sleep(poll)
	}
	if err := s.Write([]byte(input)); err != nil && logger != nil {
		logger.Printf("restore: session %s write resume command: %v", s.ID, err)
	}
}
