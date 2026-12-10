// Tabghostty: the automation APIs behind tabghostty-daemon's new, send, capture, wait, events, and
// focus (openspec/changes/add-automation-cli design D4–D6, D9–D10; spec automation-cli「Session
// input API」「Session screen API」「Focus request API」「Automation setting」). Not part of upstream
// webtabinal; see daemon/UPSTREAM.md for the matching changes in api.go (creation with a command,
// memo, and focus; ending the event streams when automation is turned off) and server.go (routes).

package server

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"github.com/sudabon/webtabinal/internal/session"
	"github.com/sudabon/webtabinal/internal/vtscreen"
)

// automationEnabled reports whether automation.enabled is on. Without a configuration (tests
// that build a bare Server) it is on, like the default.
func (s *Server) automationEnabled() bool {
	if s == nil || s.cfg == nil {
		return true
	}
	return s.cfg.Get().Automation.Enabled
}

// automationAllowed writes 403 {"error":"automation_disabled"} and returns false when
// automation.enabled is off; the caller must then do nothing else.
func (s *Server) automationAllowed(w http.ResponseWriter) bool {
	if s.automationEnabled() {
		return true
	}
	writeAutomationDisabled(w)
	return false
}

func writeAutomationDisabled(w http.ResponseWriter) {
	writeJSON(w, http.StatusForbidden, map[string]any{
		"error":   "automation_disabled",
		"message": "automation is turned off in Tabghostty's settings",
	})
}

// activate asks every connected client to select sid with {"t":"activate","sid":sid} and returns
// the number of clients the frame was queued for. A client still in its initial sync gets it after
// the sessions frame, like any broadcast; so does every client after a creation's sessions frame,
// which is sent before Create returns. Nothing else sends activate (design D9).
func (h *Hub) activate(sid string) int {
	if h == nil {
		return 0
	}
	payload := map[string]any{"t": "activate", "sid": sid}
	clients := h.clientSnapshot()
	for _, c := range clients {
		h.send(c, payload)
	}
	return len(clients)
}

// handleFocusSession serves POST /api/sessions/{id}/focus (「Focus request API」).
func (s *Server) handleFocusSession(w http.ResponseWriter, r *http.Request) {
	if !s.automationAllowed(w) {
		return
	}
	id := r.PathValue("id")
	if s.hub == nil || s.hub.manager == nil {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	if _, ok := s.hub.manager.Get(id); !ok {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"clients": s.hub.activate(id)})
}

const (
	// maxSessionInputBytes bounds the bytes one input request writes (「Session input API」).
	maxSessionInputBytes = 64 << 10
	// maxSessionInputBody bounds the request body: the base64 of maxSessionInputBytes, or that
	// many bytes of text escaped by JSON, with room to spare.
	maxSessionInputBody = 1 << 20
	// maxSessionCommandBytes bounds the command typed into a new session (「Session creation with
	// a command」).
	maxSessionCommandBytes = 4096
)

// handleSessionInput serves POST /api/sessions/{id}/input: it writes data (base64) or text, and a
// carriage return with submit, through the same path as a client's input frame (design D5).
func (s *Server) handleSessionInput(w http.ResponseWriter, r *http.Request) {
	if !s.automationAllowed(w) {
		return
	}
	id := r.PathValue("id")
	if s.hub == nil || s.hub.manager == nil {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	sess, ok := s.hub.manager.Get(id)
	if !ok {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	var body struct {
		Data   *string `json:"data"`
		Text   *string `json:"text"`
		Submit bool    `json:"submit"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSessionInputBody)).Decode(&body); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "input exceeds 65536 bytes", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "invalid input request", http.StatusBadRequest)
		return
	}
	if (body.Data == nil) == (body.Text == nil) {
		http.Error(w, "exactly one of data and text is required", http.StatusBadRequest)
		return
	}
	var input []byte
	if body.Data != nil {
		decoded, err := base64.StdEncoding.DecodeString(*body.Data)
		if err != nil {
			http.Error(w, "data is not valid base64", http.StatusBadRequest)
			return
		}
		input = decoded
	} else {
		input = []byte(*body.Text)
	}
	if body.Submit {
		input = append(input, '\r')
	}
	if len(input) > maxSessionInputBytes {
		http.Error(w, "input exceeds 65536 bytes", http.StatusRequestEntityTooLarge)
		return
	}
	if sess.Info().State == session.StateExited {
		writeSessionExited(w)
		return
	}
	if len(input) > 0 {
		if err := sess.Write(input); err != nil {
			if errors.Is(err, io.ErrClosedPipe) {
				writeSessionExited(w)
				return
			}
			s.logger.Printf("session %s input: %v", id, err)
			http.Error(w, "input failed", http.StatusInternalServerError)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeSessionExited(w http.ResponseWriter) {
	writeJSON(w, http.StatusConflict, map[string]any{
		"error":   "session_exited",
		"message": "the session has exited",
	})
}

// validateSessionCommand applies the rules for a new session's command: at most 4096 bytes and no
// control characters, so that a line break cannot start a second command.
func validateSessionCommand(command string) error {
	if len(command) > maxSessionCommandBytes {
		return fmt.Errorf("command exceeds %d bytes", maxSessionCommandBytes)
	}
	for _, r := range command {
		if r < 0x20 || r == 0x7f {
			return errors.New("command must not contain control characters")
		}
	}
	return nil
}

// handleSessionScreen serves GET /api/sessions/{id}/screen (「Session screen API」, design D6).
func (s *Server) handleSessionScreen(w http.ResponseWriter, r *http.Request) {
	if !s.automationAllowed(w) {
		return
	}
	id := r.PathValue("id")
	opts, err := parseScreenQuery(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if s.hub == nil || s.hub.manager == nil {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	got, err := s.hub.manager.CaptureScreen(id, opts)
	switch {
	case errors.Is(err, session.ErrNotFound):
		http.Error(w, "session not found", http.StatusNotFound)
		return
	case errors.Is(err, session.ErrScreenUnavailable):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   "screen_unavailable",
			"message": "this build of the daemon has no screen model that can capture",
		})
		return
	case err != nil:
		s.logger.Printf("session %s screen: %v", id, err)
		http.Error(w, "screen capture failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sid":       id,
		"format":    opts.Format,
		"cols":      got.Cols,
		"rows":      got.Rows,
		"alternate": got.Alternate,
		"source":    got.Source,
		"text":      got.Text,
	})
}

func parseScreenQuery(r *http.Request) (vtscreen.CaptureOptions, error) {
	q := r.URL.Query()
	opts := vtscreen.CaptureOptions{Format: vtscreen.CaptureText}
	if raw, ok := q["lines"]; ok {
		n, err := strconv.Atoi(raw[0])
		if err != nil || n < 1 || n > vtscreen.MaxCaptureLines {
			return opts, fmt.Errorf("lines must be an integer from 1 to %d", vtscreen.MaxCaptureLines)
		}
		opts.Lines = n
	}
	var err error
	if opts.Scrollback, err = parseQueryBool(q, "scrollback"); err != nil {
		return opts, err
	}
	if opts.Trim, err = parseQueryBool(q, "trim"); err != nil {
		return opts, err
	}
	if raw, ok := q["format"]; ok {
		switch vtscreen.CaptureFormat(raw[0]) {
		case vtscreen.CaptureText, vtscreen.CaptureVT:
			opts.Format = vtscreen.CaptureFormat(raw[0])
		default:
			return opts, errors.New("format must be text or vt")
		}
	}
	return opts, nil
}

func parseQueryBool(q url.Values, name string) (bool, error) {
	raw, ok := q[name]
	if !ok {
		return false, nil
	}
	switch raw[0] {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, fmt.Errorf("%s must be true or false", name)
}
