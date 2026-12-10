// Tabghostty: reading a session's screen for GET /api/sessions/{id}/screen
// (openspec/changes/add-automation-cli design D6, spec automation-cli「Session screen API」).
// Not part of upstream webtabinal; see daemon/UPSTREAM.md.

package session

import (
	"errors"

	"github.com/sudabon/webtabinal/internal/vtscreen"
)

// Screen capture sources.
const (
	CaptureSourceTerminal = "terminal"
	CaptureSourceRing     = "ring"
)

// ScreenCapture is a session's screen written out, and where it was read from.
type ScreenCapture struct {
	vtscreen.Capture
	Source string
}

// CaptureScreen writes out the session's screen. When the session's screen model can capture and
// keeps scrollback, it is read under feedMu, so it reflects exactly the output recorded so far
// (source terminal). Otherwise the ring buffer is replayed into a temporary model of the session's
// current size with scrollback lines of scrollback, which is closed afterwards (source ring). The
// session's own model, its PTY, and its state are not changed. ErrScreenUnavailable means this
// build has no model that can capture.
func (s *Session) CaptureScreen(opts vtscreen.CaptureOptions, scrollback int) (ScreenCapture, error) {
	s.feedMu.Lock()
	s.mu.Lock()
	scr := s.screen
	cols, rows := int(s.Cols), int(s.Rows)
	s.mu.Unlock()
	if c, ok := scr.(vtscreen.Capturer); ok && c.KeepsScrollback() {
		got, err := c.Capture(opts)
		if err == nil {
			s.feedMu.Unlock()
			return ScreenCapture{Capture: got, Source: CaptureSourceTerminal}, nil
		}
		if s.logger != nil {
			s.logger.Printf("session %s screen capture: %v; replaying the ring buffer", s.ID, err)
		}
	}
	replay := s.Ring.Bytes()
	s.feedMu.Unlock()

	if !vtscreen.CaptureSupported() {
		return ScreenCapture{}, ErrScreenUnavailable
	}
	tmp, err := vtscreen.Open(vtscreen.Options{Cols: cols, Rows: rows, ScrollbackLines: scrollback, Name: s.ID + " capture"})
	if err != nil {
		return ScreenCapture{}, ErrScreenUnavailable
	}
	defer tmp.Close()
	c, ok := tmp.(vtscreen.Capturer)
	if !ok {
		return ScreenCapture{}, ErrScreenUnavailable
	}
	if err := tmp.Feed(replay); err != nil {
		return ScreenCapture{}, err
	}
	got, err := c.Capture(opts)
	if err != nil {
		if errors.Is(err, vtscreen.ErrUnavailable) {
			return ScreenCapture{}, ErrScreenUnavailable
		}
		return ScreenCapture{}, err
	}
	return ScreenCapture{Capture: got, Source: CaptureSourceRing}, nil
}

// CaptureScreen writes out a session's screen (Session.CaptureScreen) with the configured
// scrollback for the ring buffer path.
func (m *Manager) CaptureScreen(id string, opts vtscreen.CaptureOptions) (ScreenCapture, error) {
	s, ok := m.Get(id)
	if !ok {
		return ScreenCapture{}, ErrNotFound
	}
	return s.CaptureScreen(opts, m.cfg.Get().ScrollbackLines)
}
