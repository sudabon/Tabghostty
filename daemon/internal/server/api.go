package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/sudabon/webtabinal/internal/imagedrop"
	"github.com/sudabon/webtabinal/internal/session"
	"github.com/sudabon/webtabinal/internal/vtscreen"
)

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"sessions": s.hub.manager.List()})
}

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Cwd string `json:"cwd"`
		// Tabghostty: add-automation-cli design D4 (automation-cli「Session
		// creation with a command」).
		Command string  `json:"command"`
		Memo    *string `json:"memo"`
		Focus   bool    `json:"focus"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// Tabghostty: add-automation-cli. Everything is checked before the
	// session exists, so a refused request creates nothing.
	if body.Command != "" || body.Focus {
		if !s.automationAllowed(w) {
			return
		}
	}
	if err := validateSessionCommand(body.Command); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	memo := ""
	if body.Memo != nil {
		var err error
		if memo, err = session.ValidateMemo(*body.Memo); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	sess, err := s.hub.manager.CreateWithMemo(body.Cwd, memo)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if body.Command != "" {
		// Enter, as a key press; it is typed after the first prompt.
		s.hub.manager.SendWhenReady(sess, body.Command+"\r")
	}
	if body.Focus {
		// Create has already sent the sessions frame that lists the session.
		s.hub.activate(sess.ID)
	}
	writeJSON(w, http.StatusCreated, s.hub.manager.SessionInfo(sess))
}

func (s *Server) handleDuplicateSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sess, err := s.hub.manager.Duplicate(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusCreated, s.hub.manager.SessionInfo(sess))
}

func (s *Server) handleRestartSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sess, err := s.hub.manager.Restart(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, s.hub.manager.SessionInfo(sess))
}

func (s *Server) handlePatchSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Memo               *string `json:"memo"`
		NotificationsMuted *bool   `json:"notifications_muted"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if body.Memo == nil && body.NotificationsMuted == nil {
		http.Error(w, "memo or notifications_muted is required", http.StatusBadRequest)
		return
	}
	sess, err := s.hub.manager.PatchSession(id, body.Memo, body.NotificationsMuted)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, s.hub.manager.SessionInfo(sess))
}

// handleDeleteSession closes a session for the user. Since add-undo-close-tab
// the daemon may keep it hidden and reopenable for a while; the response is
// the same either way.
func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.hub.manager.Delete(id); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleReopenClosed reopens the most recently closed tab: the same session
// when it is still hidden, a new one from the recently closed list otherwise.
// Tabghostty: add-undo-close-tab design D8 (undo-close-tab「Reopen the most
// recently closed tab」).
func (s *Server) handleReopenClosed(w http.ResponseWriter, r *http.Request) {
	sess, err := s.hub.manager.ReopenClosed()
	if errors.Is(err, session.ErrNothingToReopen) {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, s.hub.manager.SessionInfo(sess))
}

// handleListClosed lists the hidden sessions and the recently closed tabs,
// most recently closed first, without the content of any resume record.
// Tabghostty: add-undo-close-tab design D8 (undo-close-tab「List closed tabs」).
func (s *Server) handleListClosed(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"closed": s.hub.manager.ClosedTabs()})
}

func (s *Server) handleTabGroups(w http.ResponseWriter, r *http.Request) {
	var body struct {
		session.Layout
		IDs []string `json:"ids"`
	}
	decoder := json.NewDecoder(r.Body)
	if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid layout", http.StatusBadRequest)
		return
	}
	if err := s.hub.manager.UpdateLayout(body.Revision, body.IDs, body.Groups); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, session.ErrStaleLayout) {
			status = http.StatusConflict
		}
		http.Error(w, err.Error(), status)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleReorderSessions(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.hub.manager.Reorder(body.IDs); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": s.hub.manager.List()})
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.cfg.Public())
}

func (s *Server) handlePatchConfig(w http.ResponseWriter, r *http.Request) {
	var patch map[string]any
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var capsBefore []string
	if s.hub != nil {
		capsBefore = s.hub.capabilities()
	}
	automationBefore := s.automationEnabled() // Tabghostty: add-automation-cli
	cfg, err := s.cfg.Patch(patch)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if s.hub != nil && s.hub.manager != nil {
		s.hub.manager.ApplyStateConfig(cfg.State)
	}
	// Tabghostty: add-program-status. A setting that adds or removes a
	// capability value is announced again to connected clients.
	if s.hub != nil {
		if capsAfter := s.hub.capabilities(); !slices.Equal(capsBefore, capsAfter) {
			s.hub.broadcastHello(capsAfter)
		}
		// Tabghostty: add-automation-cli design D10. Turning automation off
		// ends every event stream.
		if automationBefore && !cfg.Automation.Enabled {
			s.hub.events.closeAll(eventEndDisabled)
		}
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleStateSnapshot(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	lines, buf, err := parseSnapshotQuery(r)
	if err != nil {
		s.logSnapshot(id, http.StatusBadRequest)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if s.hub == nil || s.hub.manager == nil {
		s.logSnapshot(id, http.StatusNotFound)
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	diag, err := s.hub.manager.StateSnapshot(id, lines, buf)
	if err != nil {
		if errors.Is(err, session.ErrNotFound) {
			s.logSnapshot(id, http.StatusNotFound)
			http.Error(w, "session not found", http.StatusNotFound)
			return
		}
		if errors.Is(err, session.ErrScreenUnavailable) {
			s.logSnapshot(id, http.StatusConflict)
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":   "screen_unavailable",
				"message": "screen model is unavailable",
			})
			return
		}
		s.logSnapshot(id, http.StatusInternalServerError)
		http.Error(w, "snapshot failed", http.StatusInternalServerError)
		return
	}
	s.logSnapshot(id, http.StatusOK)
	writeJSON(w, http.StatusOK, diag)
}

func parseSnapshotQuery(r *http.Request) (int, vtscreen.BufferKind, error) {
	lines := 15
	if raw := strings.TrimSpace(r.URL.Query().Get("lines")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 200 {
			return 0, "", errors.New("lines must be an integer from 1 to 200")
		}
		lines = n
	}
	buf := vtscreen.BufferActive
	if raw := strings.TrimSpace(r.URL.Query().Get("buffer")); raw != "" {
		switch vtscreen.BufferKind(raw) {
		case vtscreen.BufferActive, vtscreen.BufferPrimary, vtscreen.BufferAlternate:
			buf = vtscreen.BufferKind(raw)
		default:
			return 0, "", errors.New("buffer must be active, primary, or alternate")
		}
	}
	return lines, buf, nil
}

func (s *Server) logSnapshot(sessionID string, status int) {
	if s == nil || s.logger == nil {
		return
	}
	s.logger.Printf("state-snapshot session=%s status=%d", sessionID, status)
}

// handleSessionNotify accepts a turn-completion report from a coding agent's
// stop hook. A hook cannot reach the terminal, so this is the only path by
// which an agent's own account of its turn ending gets into the session.
func (s *Server) handleSessionNotify(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Title string `json:"title"`
		Body  string `json:"body"`
		Kind  string `json:"kind"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(body.Title) == "" && strings.TrimSpace(body.Body) == "" {
		http.Error(w, "title or body is required", http.StatusBadRequest)
		return
	}
	kind := strings.TrimSpace(body.Kind)
	if kind == "" {
		kind = notifyKindAgentIdle
	}
	if s.hub != nil {
		s.hub.notifyFromHook(id, body.Title, body.Body, kind)
	}
	w.WriteHeader(http.StatusNoContent)
}

// maxResumeReportBytes bounds a resume report body.
const maxResumeReportBytes = 64 << 10

// handleSessionResume accepts a resume command reported by an agent hook
// (tabghostty-daemon resume-report). A report for a session that is gone or
// exited is accepted and dropped, like a notify; one that has the wrong shape
// or fails the trust rules gets 422 and changes nothing. Tabghostty:
// add-precise-agent-resume design D9.
func (s *Server) handleSessionResume(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Agent  string   `json:"agent"`
		Argv   []string `json:"argv"`
		Cwd    string   `json:"cwd"`
		Source string   `json:"source"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxResumeReportBytes)).Decode(&body); err != nil {
		http.Error(w, "invalid resume report", http.StatusBadRequest)
		return
	}
	if s.hub == nil || s.hub.manager == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	err := s.hub.manager.ReportHookResume(id, session.HookResumeReport{
		Agent: body.Agent, Argv: body.Argv, Cwd: body.Cwd, Source: body.Source,
	})
	var rejected *session.ResumeRejectedError
	if errors.As(err, &rejected) {
		http.Error(w, rejected.Reason, http.StatusUnprocessableEntity)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleSessionImage stores an image the browser pasted or dropped and returns
// its path. The path is what actually reaches the agent: Claude Code, Codex,
// and cursor-agent all read an image from disk, so the client types this path
// into the PTY the way a native terminal inserts a dropped file's path.
func (s *Server) handleSessionImage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.images == nil {
		http.Error(w, "image store unavailable", http.StatusServiceUnavailable)
		return
	}
	if s.hub == nil || s.hub.manager == nil {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	if _, ok := s.hub.manager.Get(id); !ok {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	// One byte over the cap is enough to reject without buffering the rest.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, imagedrop.MaxBytes+1))
	if err != nil {
		http.Error(w, "image exceeds size limit", http.StatusRequestEntityTooLarge)
		return
	}
	saved, err := s.images.Save(body)
	switch {
	case errors.Is(err, imagedrop.ErrTooLarge):
		http.Error(w, "image exceeds size limit", http.StatusRequestEntityTooLarge)
		return
	case errors.Is(err, imagedrop.ErrUnsupportedType):
		http.Error(w, "unsupported image type", http.StatusUnsupportedMediaType)
		return
	case err != nil:
		s.logger.Printf("session %s image save: %v", id, err)
		http.Error(w, "image save failed", http.StatusInternalServerError)
		return
	}
	s.logger.Printf("session-image session=%s name=%s bytes=%d", id, saved.Name, saved.Bytes)
	writeJSON(w, http.StatusCreated, saved)
}
