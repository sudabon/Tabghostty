// Tabghostty: tests for the kept resume flags through the resume report API
// (openspec/changes/resume-keep-flags design D4, spec agent-resume "Kept
// resume flags", "Print runs are not resumed", "Resume flag configuration",
// "Kept resume flags stay private"). Not part of upstream webtabinal.
package server

import (
	"bytes"
	"encoding/binary"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/sudabon/webtabinal/internal/agentdetect"
	"github.com/sudabon/webtabinal/internal/session"
)

// flagsLogs collects log output from several goroutines.
type flagsLogs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *flagsLogs) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *flagsLogs) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// newFlagsServer is newResumeServer with the manager's log collected too, and
// the foreground arguments read from argv.
func newFlagsServer(t *testing.T, read func(*session.Session) ([]string, error)) (*resumeServer, *flagsLogs) {
	t.Helper()
	store := testConfigStore(t)
	logs := &flagsLogs{}
	mgr := session.NewManager(store, log.New(logs, "", 0))
	t.Cleanup(mgr.Close)
	mgr.SetForegroundArgvReader(read)
	hub := NewHub(mgr, store, log.New(logs, "", 0))
	srv := New(store, log.New(logs, "", 0), hub, nil)
	sess, err := mgr.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &resumeServer{srv: srv, mgr: mgr, sess: sess, logs: &bytes.Buffer{}}, logs
}

func foreground(argv ...string) func(*session.Session) ([]string, error) {
	return func(*session.Session) ([]string, error) { return slices.Clone(argv), nil }
}

func (h *resumeServer) request(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	host := "127.0.0.1:8643"
	req := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+h.srv.cfg.AuthToken())
	rec := httptest.NewRecorder()
	h.srv.Handler().ServeHTTP(rec, req)
	return rec
}

func (h *resumeServer) flags(t *testing.T) []string {
	t.Helper()
	r, _ := h.mgr.ResumeRecord(h.sess.ID)
	return r.Flags
}

func TestResumeReportKeepsFlags(t *testing.T) {
	h, _ := newFlagsServer(t, foreground("claude", "--model", "opus"))
	if rec := h.put(t, h.sess.ID, acceptedBody, true); rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d body = %s, want 204", rec.Code, rec.Body)
	}
	if got, want := h.record(t), "claude --resume "+resumeID+" @/Users/me/proj (hook:claude)"; got != want {
		t.Fatalf("record = %q, want %q", got, want)
	}
	if got := h.flags(t); !slices.Equal(got, []string{"--model", "opus"}) {
		t.Fatalf("flags = %q, want --model opus", got)
	}
}

func TestPrintRunReportGets422(t *testing.T) {
	for name, argv := range map[string][]string{
		"short form": {"claude", "-p", "x"},
		"long form":  {"claude", "--print"},
	} {
		t.Run(name, func(t *testing.T) {
			read := foreground("claude", "--model", "sonnet")
			h, logs := newFlagsServer(t, func(s *session.Session) ([]string, error) { return read(s) })
			if rec := h.put(t, h.sess.ID, acceptedBody, true); rec.Code != http.StatusNoContent {
				t.Fatalf("setup: status = %d", rec.Code)
			}
			before, beforeFlags := h.record(t), h.flags(t)

			read = foreground(argv...)
			other := strings.Replace(acceptedBody, resumeID, "9e8d7c6b-0000-4000-8000-000000000003", 1)
			rec := h.put(t, h.sess.ID, other, true)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d body = %s, want 422", rec.Code, rec.Body)
			}
			if got := h.record(t); got != before || !slices.Equal(h.flags(t), beforeFlags) {
				t.Fatalf("record = %q %q, want it unchanged (%q %q)", got, h.flags(t), before, beforeFlags)
			}
			if !h.mgr.SessionInfo(h.sess).Resumable {
				t.Fatal("resumable changed")
			}
			out := logs.String()
			if !strings.Contains(out, "print run") || !strings.Contains(out, h.sess.ID) {
				t.Fatalf("log %q, want the print run logged with the session", out)
			}
			if strings.Contains(out, "9e8d7c6b") || strings.Contains(rec.Body.String(), "9e8d7c6b") {
				t.Fatal("the log or the response quotes the report")
			}
		})
	}
}

func TestResumeReportFlagsInsideArgvRejected(t *testing.T) {
	h, _ := newFlagsServer(t, foreground("claude", "--model", "opus"))
	body := `{"agent":"claude","argv":["claude","--resume","` + resumeID + `","--model","opus"],"cwd":"/p","source":"hook:claude"}`
	if rec := h.put(t, h.sess.ID, body, true); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d body = %s, want 422", rec.Code, rec.Body)
	}
	if got := h.record(t); got != "" {
		t.Fatalf("record = %q, want none", got)
	}
}

func TestResumeReportFlagsFollowConfigPatch(t *testing.T) {
	h, _ := newFlagsServer(t, foreground("claude", "--model", "opus", "--add-dir", "/a"))

	rec := h.request(t, http.MethodPatch, "/api/config", `{"restore":{"keep_flags":["--add-dir <value>"]}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d body = %s, want 200", rec.Code, rec.Body)
	}
	if rec := h.put(t, h.sess.ID, acceptedBody, true); rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	if got := h.flags(t); !slices.Equal(got, []string{"--add-dir", "/a"}) {
		t.Fatalf("flags = %q, want the patched allow list in effect", got)
	}

	for _, bad := range []string{`["--resume <value>"]`, `["-m <value>"]`, `["--model <id>"]`, `["--model <value>","--model"]`} {
		rec := h.request(t, http.MethodPatch, "/api/config", `{"restore":{"keep_flags":`+bad+`}}`)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("PATCH %s: status = %d, want 400", bad, rec.Code)
		}
	}
	if got := h.srv.cfg.Get().Restore.KeepFlags; !slices.Equal(got, []string{"--add-dir <value>"}) {
		t.Fatalf("keep_flags = %q, want the rejected patches to change nothing", got)
	}
}

// procArgsRecord lays out a KERN_PROCARGS2 record: argc, the executable path,
// padding, the arguments, then the environment.
func procArgsRecord(args, env []string) []byte {
	buf := binary.LittleEndian.AppendUint32(nil, uint32(len(args)))
	buf = append(buf, "/Users/me/.local/bin/claude"...)
	buf = append(buf, 0, 0, 0, 0)
	for _, s := range append(slices.Clone(args), env...) {
		buf = append(buf, s...)
		buf = append(buf, 0)
	}
	return buf
}

// agent-resume「Kept resume flags stay private」and「Environment is never
// kept」: the environment rides in the record the daemon reads, and neither it
// nor a kept value reaches a listing, a response, or a log.
func TestResumeFlagsStayPrivate(t *testing.T) {
	record := procArgsRecord(
		[]string{"claude", "--model", "opus", "--add-dir", "/Users/me/secret-project"},
		[]string{"ANTHROPIC_API_KEY=sk-test-123", "OSC7577_TOKEN=tok-test-456"},
	)
	h, logs := newFlagsServer(t, func(*session.Session) ([]string, error) {
		return agentdetect.ParseProcArgs(record)
	})
	if rec := h.put(t, h.sess.ID, acceptedBody, true); rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d body = %s, want 204", rec.Code, rec.Body)
	}
	r, _ := h.mgr.ResumeRecord(h.sess.ID)
	if !slices.Equal(r.Flags, []string{"--model", "opus", "--add-dir", "/Users/me/secret-project"}) {
		t.Fatalf("flags = %q, want the kept flags", r.Flags)
	}
	held := strings.Join(append(append(slices.Clone(r.Argv), r.Flags...), r.Cwd, r.Source), "\x00")
	if strings.Contains(held, "sk-test-123") || strings.Contains(held, "tok-test-456") {
		t.Fatalf("the record holds the environment: %q", held)
	}

	list := h.request(t, http.MethodGet, "/api/sessions", "")
	if list.Code != http.StatusOK {
		t.Fatalf("GET /api/sessions status = %d", list.Code)
	}
	closed := h.request(t, http.MethodGet, "/api/sessions/closed", "")
	cfg := h.request(t, http.MethodGet, "/api/config", "")
	for where, text := range map[string]string{
		"GET /api/sessions":        list.Body.String(),
		"GET /api/sessions/closed": closed.Body.String(),
		"GET /api/config":          cfg.Body.String(),
		"log":                      logs.String(),
	} {
		for _, secret := range []string{"/Users/me/secret-project", "secret-project", "sk-test-123", "tok-test-456", "opus"} {
			if strings.Contains(text, secret) {
				t.Errorf("%s holds %q:\n%s", where, secret, text)
			}
		}
	}
	if !strings.Contains(list.Body.String(), `"resumable":true`) {
		t.Fatalf("GET /api/sessions = %s, want the session listed as resumable", list.Body)
	}
}
