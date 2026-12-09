// Tabghostty: tests for agent-resume "Resume report API"
// (openspec/changes/add-precise-agent-resume design D9). Not part of upstream
// webtabinal.
package server

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sudabon/webtabinal/internal/session"
)

const resumeID = "0f1c2d3e-0000-4000-8000-000000000001"

type resumeServer struct {
	srv  *Server
	mgr  *session.Manager
	sess *session.Session
	logs *bytes.Buffer
}

func newResumeServer(t *testing.T) *resumeServer {
	t.Helper()
	store := testConfigStore(t)
	mgr := session.NewManager(store, log.New(io.Discard, "", 0))
	t.Cleanup(mgr.Close)
	logs := &bytes.Buffer{}
	hub := NewHub(mgr, store, log.New(io.Discard, "", 0))
	srv := New(store, log.New(logs, "", 0), hub, nil)
	sess, err := mgr.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &resumeServer{srv: srv, mgr: mgr, sess: sess, logs: logs}
}

func (h *resumeServer) put(t *testing.T, sessionID, body string, auth bool) *httptest.ResponseRecorder {
	t.Helper()
	host := "127.0.0.1:8643"
	req := httptest.NewRequest(http.MethodPut, "http://"+host+"/api/sessions/"+sessionID+"/resume", strings.NewReader(body))
	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	if auth {
		req.Header.Set("Authorization", "Bearer "+h.srv.cfg.AuthToken())
	}
	rec := httptest.NewRecorder()
	h.srv.Handler().ServeHTTP(rec, req)
	return rec
}

func (h *resumeServer) record(t *testing.T) string {
	t.Helper()
	r, ok := h.mgr.ResumeRecord(h.sess.ID)
	if !ok {
		return ""
	}
	return strings.Join(r.Argv, " ") + " @" + r.Cwd + " (" + r.Source + ")"
}

const acceptedBody = `{"agent":"claude","argv":["claude","--resume","` + resumeID + `"],"cwd":"/Users/me/proj","source":"hook:claude"}`

func TestResumeReportAccepted(t *testing.T) {
	h := newResumeServer(t)
	rec := h.put(t, h.sess.ID, acceptedBody, true)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d body = %s, want 204", rec.Code, rec.Body)
	}
	if got, want := h.record(t), "claude --resume "+resumeID+" @/Users/me/proj (hook:claude)"; got != want {
		t.Fatalf("record = %q, want %q", got, want)
	}
	if !h.mgr.SessionInfo(h.sess).Resumable {
		t.Fatal("resumable = false after an accepted report")
	}
}

func TestResumeReportRejected(t *testing.T) {
	for name, body := range map[string]string{
		"extra argument":        `{"agent":"claude","argv":["claude","--resume","` + resumeID + `","--dangerously-skip-permissions"],"cwd":"/p","source":"hook:claude"}`,
		"continue":              `{"agent":"claude","argv":["claude","--continue"],"cwd":"/p","source":"hook:claude"}`,
		"source not the agent":  `{"agent":"claude","argv":["claude","--resume","` + resumeID + `"],"cwd":"/p","source":"osc7577"}`,
		"source of other agent": `{"agent":"claude","argv":["claude","--resume","` + resumeID + `"],"cwd":"/p","source":"hook:codex"}`,
		"relative cwd":          `{"agent":"claude","argv":["claude","--resume","` + resumeID + `"],"cwd":"proj","source":"hook:claude"}`,
		"empty argv":            `{"agent":"claude","argv":[],"cwd":"/p","source":"hook:claude"}`,
		"no argv":               `{"agent":"claude","cwd":"/p","source":"hook:claude"}`,
		"no agent":              `{"argv":["claude","--resume","` + resumeID + `"],"cwd":"/p","source":"hook:"}`,
	} {
		t.Run(name, func(t *testing.T) {
			h := newResumeServer(t)
			if rec := h.put(t, h.sess.ID, acceptedBody, true); rec.Code != http.StatusNoContent {
				t.Fatalf("setup: status = %d", rec.Code)
			}
			before := h.record(t)
			rec := h.put(t, h.sess.ID, body, true)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d body = %s, want 422", rec.Code, rec.Body)
			}
			if got := h.record(t); got != before {
				t.Fatalf("record = %q, want it unchanged (%q)", got, before)
			}
			if strings.Contains(rec.Body.String(), resumeID) {
				t.Fatalf("response %q quotes argv", rec.Body)
			}
		})
	}
}

func TestResumeReportMalformedBody(t *testing.T) {
	h := newResumeServer(t)
	if rec := h.put(t, h.sess.ID, acceptedBody, true); rec.Code != http.StatusNoContent {
		t.Fatalf("setup: status = %d", rec.Code)
	}
	before := h.record(t)
	for _, body := range []string{
		`{"agent":`,
		`not json`,
		`{"agent":"claude","argv":"claude --resume x","source":"hook:claude"}`,
		`[]`,
		`{"agent":"claude","argv":["` + strings.Repeat("a", 70<<10) + `"],"source":"hook:claude"}`,
	} {
		rec := h.put(t, h.sess.ID, body, true)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %.40q: status = %d, want 400", body, rec.Code)
		}
	}
	if got := h.record(t); got != before {
		t.Fatalf("record = %q, want it unchanged", got)
	}
}

func TestResumeReportUnknownOrExitedSession(t *testing.T) {
	h := newResumeServer(t)
	if rec := h.put(t, "no-such-session", acceptedBody, true); rec.Code != http.StatusNoContent {
		t.Fatalf("unknown session: status = %d, want 204", rec.Code)
	}

	// A non-zero exit keeps the tab, as an exited session.
	if err := h.sess.Write([]byte("exit 3\n")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for h.sess.Info().State != session.StateExited && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if h.sess.Info().State != session.StateExited {
		t.Fatal("the session did not exit")
	}
	if rec := h.put(t, h.sess.ID, acceptedBody, true); rec.Code != http.StatusNoContent {
		t.Fatalf("exited session: status = %d, want 204", rec.Code)
	}
	if got := h.record(t); got != "" {
		t.Fatalf("record = %q, want none for an exited session", got)
	}
}

// An empty cwd is the session's, and a trust rule's dir is checked against it.
func TestResumeReportEmptyCwdUsesTheSession(t *testing.T) {
	h := newResumeServer(t)
	cwd := h.sess.Info().Cwd
	if _, err := h.srv.cfg.Patch(map[string]any{"restore": map[string]any{"trust": map[string]any{
		"claude": map[string]any{"command": []any{"claude", "--resume", "<uuid>"}, "dir": cwd},
	}}}); err != nil {
		t.Fatal(err)
	}
	body := `{"agent":"claude","argv":["claude","--resume","` + resumeID + `"],"cwd":"","source":"hook:claude"}`
	if rec := h.put(t, h.sess.ID, body, true); rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d body = %s, want 204", rec.Code, rec.Body)
	}
	if got, want := h.record(t), "claude --resume "+resumeID+" @"+cwd+" (hook:claude)"; got != want {
		t.Fatalf("record = %q, want %q", got, want)
	}
	absent := `{"agent":"claude","argv":["claude","--resume","` + resumeID + `"],"source":"hook:claude"}`
	if rec := h.put(t, h.sess.ID, absent, true); rec.Code != http.StatusNoContent {
		t.Fatalf("absent cwd: status = %d, want 204", rec.Code)
	}
	if rec := h.put(t, h.sess.ID, acceptedBody, true); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("cwd outside the rule's dir: status = %d, want 422", rec.Code)
	}
}

func TestResumeReportNeedsAuth(t *testing.T) {
	h := newResumeServer(t)
	if rec := h.put(t, h.sess.ID, acceptedBody, false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if got := h.record(t); got != "" {
		t.Fatalf("record = %q, want none", got)
	}
}
