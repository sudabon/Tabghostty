// Tabghostty: tests for undo-close-tab on the server side — the frames and
// notifications of a hidden session, and the reopen and closed-list routes
// (openspec/changes/add-undo-close-tab tasks 4.1, 4.2 and 6.1, design D2, D8).
// Not part of upstream webtabinal.
package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sudabon/webtabinal/internal/agentdetect"
	"github.com/sudabon/webtabinal/internal/config"
	"github.com/sudabon/webtabinal/internal/osc"
	"github.com/sudabon/webtabinal/internal/programstatus"
	"github.com/sudabon/webtabinal/internal/session"
)

type undoServer struct {
	srv   *Server
	hub   *Hub
	mgr   *session.Manager
	store *config.Store
	conn  *wsClient
	eng   *agentdetect.Engine
}

// newUndoServer wires a Server and Hub over a manager running /bin/sh, whose
// prompt carries no shell integration, so nothing but the test changes the
// agent detector. patch, when not nil, is applied to the configuration first.
func newUndoServer(t *testing.T, patch map[string]any) *undoServer {
	t.Helper()
	store := testConfigStore(t)
	base := map[string]any{"shell": "/bin/sh", "color_scheme": "dark"}
	if _, err := store.Patch(base); err != nil {
		t.Fatal(err)
	}
	if patch != nil {
		if _, err := store.Patch(patch); err != nil {
			t.Fatal(err)
		}
	}
	mgr := session.NewManager(store, log.New(io.Discard, "", 0))
	t.Cleanup(mgr.Close)
	clock := agentdetect.NewManualClock(time.Unix(1_700_000_000, 0))
	eng := agentdetect.New(agentdetect.Options{
		Registry:  agentdetect.Load(agentdetect.LoadOptions{DisableLocal: true}),
		Clock:     clock,
		Scheduler: clock,
	})
	mgr.SetEngine(eng)
	hub := NewHub(mgr, store, log.New(io.Discard, "", 0))
	srv := New(store, log.New(io.Discard, "", 0), hub, nil)
	c := &wsClient{
		attach:       map[string]bool{},
		replaying:    map[string]bool{},
		pending:      map[string][][]byte{},
		pendingBytes: map[string]int{},
		send:         make(chan []byte, 1024),
		quit:         make(chan struct{}),
	}
	hub.mu.Lock()
	hub.clients[c] = struct{}{}
	hub.mu.Unlock()
	return &undoServer{srv: srv, hub: hub, mgr: mgr, store: store, conn: c, eng: eng}
}

func (u *undoServer) create(t *testing.T) *session.Session {
	t.Helper()
	s, err := u.mgr.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// do sends an API request through the real security middleware.
func (u *undoServer) do(t *testing.T, method, path, body string, auth bool) *httptest.ResponseRecorder {
	t.Helper()
	host := "127.0.0.1:8643"
	req := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
	req.Host = host
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth {
		req.Header.Set("Authorization", "Bearer "+u.store.AuthToken())
	}
	rec := httptest.NewRecorder()
	u.srv.Handler().ServeHTTP(rec, req)
	return rec
}

func (u *undoServer) closeTab(t *testing.T, id string) {
	t.Helper()
	if rec := u.do(t, http.MethodDelete, "/api/sessions/"+id, "", true); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE = %d %s, want 204", rec.Code, rec.Body)
	}
}

// frames takes every frame queued for the test client.
func (u *undoServer) frames(t *testing.T) []map[string]any {
	t.Helper()
	var out []map[string]any
	for len(u.conn.send) > 0 {
		raw := <-u.conn.send
		if len(raw) > 0 && raw[0] != '{' {
			// A binary frame; the test client never asks for them.
			out = append(out, map[string]any{"t": "binary"})
			continue
		}
		var msg map[string]any
		if err := json.Unmarshal(raw, &msg); err != nil {
			t.Fatal(err)
		}
		out = append(out, msg)
	}
	return out
}

// framesFor returns the frames of type typ about session id.
func framesFor(frames []map[string]any, typ, id string) []map[string]any {
	var out []map[string]any
	for _, f := range frames {
		if f["t"] == typ && f["sid"] == id {
			out = append(out, f)
		}
	}
	return out
}

func waitRing(t *testing.T, s *session.Session, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !bytes.Contains(s.Ring.Bytes(), []byte(want)) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %q in the output:\n%s", want, s.Ring.Bytes())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// --- 4.1: frames and notifications of a hidden session

func TestHiddenSessionOutputStopsReachingAttachedClients(t *testing.T) {
	u := newUndoServer(t, nil)
	s := u.create(t)
	u.hub.handleClient(u.conn, clientMsg{T: "attach", SID: s.ID})
	u.frames(t)

	u.closeTab(t, s.ID)
	u.conn.mu.Lock()
	attached := u.conn.attach[s.ID]
	u.conn.mu.Unlock()
	if attached {
		t.Fatal("the client is still attached to the hidden session")
	}
	if err := s.Write([]byte("echo hid\"\"den\n")); err != nil {
		t.Fatal(err)
	}
	waitRing(t, s, "hidden")
	u.hub.broadcastOutput(s, []byte("more"))
	if got := framesFor(u.frames(t), "output", s.ID); len(got) != 0 {
		t.Fatalf("output frames for the hidden session: %v", got)
	}
}

func TestHiddenSessionIgnoresAttachInputAndResize(t *testing.T) {
	u := newUndoServer(t, nil)
	s := u.create(t)
	if err := s.Write([]byte("echo rea\"\"dy\n")); err != nil {
		t.Fatal(err)
	}
	waitRing(t, s, "ready")
	u.closeTab(t, s.ID)
	u.frames(t)
	cols := s.Cols

	u.hub.handleClient(u.conn, clientMsg{T: "attach", SID: s.ID})
	u.hub.handleClient(u.conn, clientMsg{T: "input", SID: s.ID, Data: base64.StdEncoding.EncodeToString([]byte("echo in\"\"put\n"))})
	u.hub.handleClient(u.conn, clientMsg{T: "resize", SID: s.ID, Cols: 77, Rows: 22})

	u.conn.mu.Lock()
	attached := u.conn.attach[s.ID]
	u.conn.mu.Unlock()
	if attached {
		t.Fatal("attach to the hidden session was accepted")
	}
	for _, f := range u.frames(t) {
		if f["sid"] == s.ID {
			t.Fatalf("frame for the hidden session after attach: %v", f)
		}
	}
	time.Sleep(300 * time.Millisecond)
	if bytes.Contains(s.Ring.Bytes(), []byte("in\"\"put")) || bytes.Contains(s.Ring.Bytes(), []byte("input")) {
		t.Fatalf("input reached the hidden session:\n%s", s.Ring.Bytes())
	}
	if s.Cols != cols {
		t.Fatalf("cols = %d after resize, want %d unchanged", s.Cols, cols)
	}
}

func TestHiddenSessionSendsNoStateOrTerminalNotification(t *testing.T) {
	u := newUndoServer(t, nil)
	s := u.create(t)
	u.closeTab(t, s.ID)
	u.frames(t)

	u.hub.broadcastStateFromEvent(s, osc.Event{Kind: osc.EventNotify, Title: "make", Body: "build finished", OSC: 9})
	u.hub.broadcastStateFromEvent(s, osc.Event{})
	if got := u.frames(t); len(got) != 0 {
		t.Fatalf("frames for the hidden session: %v", got)
	}
}

func TestHookNotifyForHiddenSessionIsDropped(t *testing.T) {
	u := newUndoServer(t, nil)
	s := u.create(t)
	u.closeTab(t, s.ID)
	u.frames(t)

	rec := u.do(t, http.MethodPost, "/api/sessions/"+s.ID+"/notify", `{"title":"Claude Code","body":"Turn finished"}`, true)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	if got := framesFor(u.frames(t), "notify", s.ID); len(got) != 0 {
		t.Fatalf("notify frames: %v", got)
	}
}

func TestNoLateBlockedNotificationAfterReopen(t *testing.T) {
	u := newUndoServer(t, nil)
	s := u.create(t)
	u.eng.OnCommandStart(s.ID, "claude")
	u.eng.OnProgramStatus(s.ID, &programstatus.Aggregate{State: "working"})
	if snap, _ := u.eng.Snapshot(s.ID); snap.State != agentdetect.StateWorking {
		t.Fatalf("agent state = %s, want working before the close", snap.State)
	}
	u.closeTab(t, s.ID)
	u.frames(t)

	u.eng.OnProgramStatus(s.ID, &programstatus.Aggregate{State: "blocked"})
	if snap, _ := u.eng.Snapshot(s.ID); snap.State != agentdetect.StateBlocked {
		t.Fatalf("agent state = %s, want blocked while hidden", snap.State)
	}
	if got := u.frames(t); len(got) != 0 {
		t.Fatalf("frames while hidden: %v", got)
	}

	rec := u.do(t, http.MethodPost, "/api/sessions/reopen-closed", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("reopen = %d %s", rec.Code, rec.Body)
	}
	// Still blocked: a repeated report must not notify either.
	u.eng.OnProgramStatus(s.ID, &programstatus.Aggregate{State: "blocked"})

	frames := u.frames(t)
	if got := framesFor(frames, "notify", s.ID); len(got) != 0 {
		t.Fatalf("late notify frames after reopening: %v", got)
	}
	var listed map[string]any
	for _, f := range frames {
		if f["t"] != "sessions" {
			continue
		}
		for _, item := range f["list"].([]any) {
			if info := item.(map[string]any); info["id"] == s.ID {
				listed = info
			}
		}
	}
	if listed == nil || listed["agent_state"] != "blocked" {
		t.Fatalf("reopened session in the sessions frame = %v, want agent_state blocked", listed)
	}
}

// --- 4.2: the routes

func TestDeleteAndReopenRoutes(t *testing.T) {
	u := newUndoServer(t, nil)
	a, b := u.create(t), u.create(t)
	u.closeTab(t, a.ID)
	if ids := sessionIDs(u.mgr.List()); !slices.Equal(ids, []string{b.ID}) {
		t.Fatalf("List = %v, want only B", ids)
	}
	if rec := u.do(t, http.MethodDelete, "/api/sessions/"+a.ID, "", true); rec.Code != http.StatusBadRequest {
		t.Fatalf("DELETE of a hidden session = %d, want the unknown-session 400", rec.Code)
	}

	rec := u.do(t, http.MethodPost, "/api/sessions/reopen-closed", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("reopen = %d %s, want 200", rec.Code, rec.Body)
	}
	var info session.Info
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.ID != a.ID || info.Order != 0 {
		t.Fatalf("reopened %+v, want A back at position 0", info)
	}
	if ids := sessionIDs(u.mgr.List()); !slices.Equal(ids, []string{a.ID, b.ID}) {
		t.Fatalf("List = %v, want A, B", ids)
	}

	if rec := u.do(t, http.MethodPost, "/api/sessions/reopen-closed", "", true); rec.Code != http.StatusNotFound {
		t.Fatalf("reopen with nothing closed = %d, want 404", rec.Code)
	}
}

func sessionIDs(list []session.Info) []string {
	var out []string
	for _, info := range list {
		out = append(out, info.ID)
	}
	return out
}

func TestListClosedRoute(t *testing.T) {
	u := newUndoServer(t, map[string]any{"close_tab_on_clean_exit": false})
	if rec := u.do(t, http.MethodGet, "/api/sessions/closed", "", true); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"closed":[]}` {
		t.Fatalf("nothing closed = %d %q, want 200 {\"closed\":[]}", rec.Code, rec.Body)
	}

	exited, running := u.create(t), u.create(t)
	if err := exited.Write([]byte("exit 3\n")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for exited.Info().State != session.StateExited {
		if time.Now().After(deadline) {
			t.Fatal("the shell did not exit")
		}
		time.Sleep(10 * time.Millisecond)
	}
	before := time.Now().UTC().Truncate(time.Second)
	u.closeTab(t, exited.ID)
	u.closeTab(t, running.ID)
	// 6.1: a hidden session still takes resume reports.
	report := `{"agent":"claude","argv":["claude","--resume","` + resumeID + `"],"cwd":"` + running.Info().Cwd + `","source":"hook:claude"}`
	if rec := u.do(t, http.MethodPut, "/api/sessions/"+running.ID+"/resume", report, true); rec.Code != http.StatusNoContent {
		t.Fatalf("resume report for the hidden session = %d %s", rec.Code, rec.Body)
	}
	if r, ok := running.Resume().Current(); !ok || !slices.Equal(r.Argv, []string{"claude", "--resume", resumeID}) {
		t.Fatalf("hidden session's record = %+v, %v; want the reported argv", r, ok)
	}

	rec := u.do(t, http.MethodGet, "/api/sessions/closed", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), resumeID) || strings.Contains(rec.Body.String(), "--resume") {
		t.Fatalf("the closed list carries the resume record: %s", rec.Body)
	}
	var body struct {
		Closed []map[string]any `json:"closed"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Closed) != 2 {
		t.Fatalf("closed = %v, want two items", body.Closed)
	}
	first, second := body.Closed[0], body.Closed[1]
	if first["id"] != running.ID || first["hidden"] != true || first["resumable"] != true {
		t.Fatalf("first item = %v, want the running tab, hidden and resumable", first)
	}
	if second["id"] != exited.ID || second["hidden"] != false || second["resumable"] != false || second["agent"] != "" {
		t.Fatalf("second item = %v, want the exited tab, not hidden", second)
	}
	for _, item := range body.Closed {
		for _, key := range []string{"id", "cwd", "memo", "agent", "closed_at", "hidden", "resumable"} {
			if _, ok := item[key]; !ok {
				t.Fatalf("item %v lacks %q", item, key)
			}
		}
		at, err := time.Parse(time.RFC3339, item["closed_at"].(string))
		if err != nil || at.Before(before) || at.Location() != time.UTC {
			t.Fatalf("closed_at = %v (%v), want RFC 3339 UTC at the close", item["closed_at"], err)
		}
	}
	if first["cwd"] != running.Info().Cwd || second["cwd"] != exited.Info().Cwd {
		t.Fatalf("cwd = %v, %v", first["cwd"], second["cwd"])
	}
}

func TestUndoCloseRoutesNeedAuth(t *testing.T) {
	u := newUndoServer(t, nil)
	for _, r := range []struct{ method, path string }{
		{http.MethodPost, "/api/sessions/reopen-closed"},
		{http.MethodGet, "/api/sessions/closed"},
	} {
		if rec := u.do(t, r.method, r.path, "", false); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without a token = %d, want 401", r.method, r.path, rec.Code)
		}
	}
}

func TestUndoCloseCapabilityIsAlwaysAnnounced(t *testing.T) {
	httpSrv, store, _, hub := newCapabilitiesTestServer(t)
	for _, grace := range []int{10, 0} {
		if _, err := store.Patch(map[string]any{"undo_close": map[string]any{"grace_seconds": grace}}); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(hub.capabilities(), "undo_close") {
			t.Fatalf("grace_seconds %d: capabilities = %v, want undo_close", grace, hub.capabilities())
		}
		conn := dialCapabilitiesWS(t, httpSrv, store.AuthToken())
		raw, hello := readTextJSONFrame(t, conn)
		if hello["t"] != "hello" || !slices.Contains(anyStrings(hello["caps"]), "undo_close") {
			t.Fatalf("grace_seconds %d: hello = %s, want undo_close", grace, raw)
		}
		req, err := http.NewRequest(http.MethodGet, httpSrv.URL+"/api/capabilities", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+store.AuthToken())
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var payload struct {
			Caps []string `json:"caps"`
		}
		err = json.NewDecoder(resp.Body).Decode(&payload)
		_ = resp.Body.Close()
		if err != nil || !slices.Contains(payload.Caps, "undo_close") {
			t.Fatalf("grace_seconds %d: GET /api/capabilities = %v (%v), want undo_close", grace, payload.Caps, err)
		}
	}
}
