// Tabghostty: tests for the automation APIs (openspec/changes/add-automation-cli design D4–D5,
// D9–D10; spec automation-cli「Session creation with a command」「Session input API」「Focus
// request API」「Automation setting」「Automation capability value」「Automation trust scope」).
// Not part of upstream webtabinal; see daemon/UPSTREAM.md.

package server

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/sudabon/webtabinal/internal/config"
	"github.com/sudabon/webtabinal/internal/session"
)

// recorderShell makes store start sessions with a shell that puts its terminal in raw mode,
// reports a prompt (OSC 133;A), and records every byte it then receives to input.bin in its
// working directory, so a test can see exactly what reached the PTY.
func recorderShell(t *testing.T, store *config.Store) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "recorder.sh")
	script := "#!/bin/sh\nstty raw -echo\nprintf '\\033]133;A\\007'\nexec cat > \"$PWD/input.bin\"\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Patch(map[string]any{"shell": path}); err != nil {
		t.Fatal(err)
	}
}

// exitingShell makes store start sessions with a shell that exits with status 3 at once; its tab
// stays, exited.
func exitingShell(t *testing.T, store *config.Store) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "exiting.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Patch(map[string]any{"shell": path}); err != nil {
		t.Fatal(err)
	}
}

// waitFor waits until cond holds (waitUntil is in a ghostty-only file).
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func recorded(dir string) string {
	data, _ := os.ReadFile(filepath.Join(dir, "input.bin"))
	return string(data)
}

// waitRecorded waits until the recorder in dir has started and holds want.
func waitRecorded(t *testing.T, dir, want string) {
	t.Helper()
	waitFor(t, "input "+strconvQuote(want), func() bool { return recorded(dir) == want })
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// recorderSession creates a session with the recorder shell and waits until it records.
func recorderSession(t *testing.T, mgr *session.Manager) (*session.Session, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := mgr.Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the recorder to start", func() bool {
		_, err := os.Stat(filepath.Join(dir, "input.bin"))
		return err == nil && s.Info().PromptSeen
	})
	return s, dir
}

func apiRequest(t *testing.T, httpSrv *httptest.Server, token, method, path, body string) (int, []byte) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, httpSrv.URL+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpSrv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, data
}

func sessionCount(mgr *session.Manager) int { return len(mgr.List()) }

// --- focus and activate (tasks 4.1) ---

func TestFocusSendsActivateToConnectedClients(t *testing.T) {
	httpSrv, store, mgr, _ := newCapabilitiesTestServer(t)
	s, err := mgr.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	conn := dialCapabilitiesWS(t, httpSrv, store.AuthToken())
	readUntil(t, conn, "sessions")

	status, body := apiRequest(t, httpSrv, store.AuthToken(), http.MethodPost, "/api/sessions/"+s.ID+"/focus", "")
	if status != http.StatusOK || strings.TrimSpace(string(body)) != `{"clients":1}` {
		t.Fatalf("focus = %d %s, want 200 {\"clients\":1}", status, body)
	}
	frame := nextFrameOfType(conn, "activate", 3*time.Second)
	if frame == nil || frame["sid"] != s.ID || len(frame) != 2 {
		t.Fatalf("activate frame = %#v, want {t, sid: %s}", frame, s.ID)
	}

	if status, _ := apiRequest(t, httpSrv, store.AuthToken(), http.MethodPost, "/api/sessions/nosuch/focus", ""); status != http.StatusNotFound {
		t.Fatalf("focus of an unknown session = %d, want 404", status)
	}
}

func TestFocusWithoutClientsAnswersZero(t *testing.T) {
	httpSrv, store, mgr, _ := newCapabilitiesTestServer(t)
	s, err := mgr.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	status, body := apiRequest(t, httpSrv, store.AuthToken(), http.MethodPost, "/api/sessions/"+s.ID+"/focus", "")
	if status != http.StatusOK || strings.TrimSpace(string(body)) != `{"clients":0}` {
		t.Fatalf("focus = %d %s, want 200 {\"clients\":0}", status, body)
	}
}

// A client still in its initial sync gets activate after the sessions frame.
func TestActivateDuringInitialSyncFollowsSessions(t *testing.T) {
	_, _, _, hub := newCapabilitiesTestServer(t)
	c := &wsClient{send: make(chan []byte, 4), quit: make(chan struct{}), syncing: true}
	hub.mu.Lock()
	hub.clients[c] = struct{}{}
	hub.mu.Unlock()
	t.Cleanup(func() {
		hub.mu.Lock()
		delete(hub.clients, c)
		hub.mu.Unlock()
	})
	if n := hub.activate("s1"); n != 1 {
		t.Fatalf("activate queued for %d clients, want 1", n)
	}
	if len(c.send) != 0 {
		t.Fatal("activate was sent before the initial sync completed")
	}
	hub.sendNow(c, map[string]any{"t": "hello", "caps": []string{}})
	hub.sendNow(c, map[string]any{"t": "sessions", "list": []any{}})
	hub.finishClientSync(c)
	for _, want := range []string{"hello", "sessions", "activate"} {
		if got := recvJSON(t, c); got["t"] != want {
			t.Fatalf("frame = %#v, want %s", got, want)
		}
	}
}

// --- input (tasks 4.2) ---

func TestSessionInputWritesTextDataAndSubmit(t *testing.T) {
	httpSrv, store, mgr, _ := newCapabilitiesTestServer(t)
	recorderShell(t, store)
	s, dir := recorderSession(t, mgr)
	token := store.AuthToken()
	path := "/api/sessions/" + s.ID + "/input"

	if status, body := apiRequest(t, httpSrv, token, http.MethodPost, path, `{"text":"ls","submit":true}`); status != http.StatusNoContent {
		t.Fatalf("text+submit = %d %s", status, body)
	}
	waitRecorded(t, dir, "ls\r")

	data := base64.StdEncoding.EncodeToString([]byte("a\nb\x03\x1b[A"))
	if status, body := apiRequest(t, httpSrv, token, http.MethodPost, path, `{"data":"`+data+`"}`); status != http.StatusNoContent {
		t.Fatalf("data = %d %s", status, body)
	}
	waitRecorded(t, dir, "ls\ra\nb\x03\x1b[A")

	// Every refusal writes nothing.
	big := base64.StdEncoding.EncodeToString(make([]byte, 65537))
	for _, tc := range []struct {
		name, body string
		want       int
	}{
		{"both", `{"data":"eA==","text":"x"}`, http.StatusBadRequest},
		{"neither", `{"submit":true}`, http.StatusBadRequest},
		{"bad base64", `{"data":"not base64!"}`, http.StatusBadRequest},
		{"not json", `text`, http.StatusBadRequest},
		{"65537 bytes", `{"data":"` + big + `"}`, http.StatusRequestEntityTooLarge},
		{"65536 bytes and submit", `{"text":"` + strings.Repeat("y", 65536) + `","submit":true}`, http.StatusRequestEntityTooLarge},
	} {
		if status, body := apiRequest(t, httpSrv, token, http.MethodPost, path, tc.body); status != tc.want {
			t.Fatalf("%s = %d %s, want %d", tc.name, status, body, tc.want)
		}
	}
	if status, _ := apiRequest(t, httpSrv, token, http.MethodPost, "/api/sessions/nosuch/input", `{"text":"x"}`); status != http.StatusNotFound {
		t.Fatalf("unknown session = %d, want 404", status)
	}
	// 65536 bytes are accepted.
	if status, body := apiRequest(t, httpSrv, token, http.MethodPost, path, `{"text":"`+strings.Repeat("z", 65536)+`"}`); status != http.StatusNoContent {
		t.Fatalf("65536 bytes = %d %s", status, body)
	}
	waitRecorded(t, dir, "ls\ra\nb\x03\x1b[A"+strings.Repeat("z", 65536))
}

func TestSessionInputToAnExitedSessionIsAConflict(t *testing.T) {
	httpSrv, store, mgr, _ := newCapabilitiesTestServer(t)
	exitingShell(t, store)
	s, err := mgr.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the session to exit", func() bool { return s.Info().State == session.StateExited })
	status, body := apiRequest(t, httpSrv, store.AuthToken(), http.MethodPost, "/api/sessions/"+s.ID+"/input", `{"text":"hello"}`)
	if status != http.StatusConflict || !strings.Contains(string(body), "session_exited") {
		t.Fatalf("input to an exited session = %d %s, want 409 session_exited", status, body)
	}
}

// --- creation (tasks 4.3) ---

func TestCreateWithCommandTypesItOnceAfterThePrompt(t *testing.T) {
	httpSrv, store, mgr, _ := newCapabilitiesTestServer(t)
	recorderShell(t, store)
	dir := t.TempDir()
	status, body := apiRequest(t, httpSrv, store.AuthToken(), http.MethodPost, "/api/sessions",
		`{"cwd":`+strconvQuote(dir)+`,"command":"npm run dev","memo":"  dev  "}`)
	if status != http.StatusCreated {
		t.Fatalf("create = %d %s", status, body)
	}
	var info session.Info
	if err := json.Unmarshal(body, &info); err != nil {
		t.Fatal(err)
	}
	if info.Memo != "dev" || info.Cwd != dir {
		t.Fatalf("created session = %+v, want memo dev in %s", info, dir)
	}
	waitRecorded(t, dir, "npm run dev\r")
	time.Sleep(300 * time.Millisecond)
	if got := recorded(dir); got != "npm run dev\r" {
		t.Fatalf("PTY input = %q, want the command once", got)
	}
	s, _ := mgr.Get(info.ID)
	if !s.Info().PromptSeen {
		t.Fatal("the command was typed but the prompt was never seen")
	}
}

func TestCreateRejectsAnInvalidCommandOrMemoWithoutCreating(t *testing.T) {
	httpSrv, store, mgr, _ := newCapabilitiesTestServer(t)
	for _, tc := range []struct{ name, body string }{
		{"line feed", `{"command":"echo a\nrm -rf x"}`},
		{"carriage return", `{"command":"echo a\rb"}`},
		{"tab", `{"command":"echo\ta"}`},
		{"nul", `{"command":"echo \u0000"}`},
		{"del", `{"command":"echo \u007f"}`},
		{"4097 bytes", `{"command":"` + strings.Repeat("e", 4097) + `"}`},
		{"31 character memo", `{"memo":"` + strings.Repeat("m", 31) + `"}`},
	} {
		status, body := apiRequest(t, httpSrv, store.AuthToken(), http.MethodPost, "/api/sessions", tc.body)
		if status != http.StatusBadRequest {
			t.Fatalf("%s: create = %d %s, want 400", tc.name, status, body)
		}
		if n := sessionCount(mgr); n != 0 {
			t.Fatalf("%s: %d sessions after a refused creation, want 0", tc.name, n)
		}
	}
	if err := validateSessionCommand(strings.Repeat("e", 4096)); err != nil {
		t.Fatalf("a 4096-byte command was refused: %v", err)
	}
	if err := validateSessionCommand("npm run dev 2>&1 | tee 日本語.log"); err != nil {
		t.Fatalf("an ordinary command was refused: %v", err)
	}
}

func TestCreateWithFocusSendsActivateAfterTheSessionsFrame(t *testing.T) {
	httpSrv, store, _, _ := newCapabilitiesTestServer(t)
	conn := dialCapabilitiesWS(t, httpSrv, store.AuthToken())
	readUntil(t, conn, "sessions")
	status, body := apiRequest(t, httpSrv, store.AuthToken(), http.MethodPost, "/api/sessions", `{"cwd":`+strconvQuote(t.TempDir())+`,"focus":true}`)
	if status != http.StatusCreated {
		t.Fatalf("create = %d %s", status, body)
	}
	var info session.Info
	if err := json.Unmarshal(body, &info); err != nil {
		t.Fatal(err)
	}
	listed := false
	deadline := time.Now().Add(5 * time.Second)
	for {
		_ = conn.SetReadDeadline(deadline)
		_, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("no activate frame: %v", err)
		}
		var frame map[string]any
		if json.Unmarshal(data, &frame) != nil {
			continue
		}
		if frame["t"] == "sessions" {
			for _, item := range frame["list"].([]any) {
				if item.(map[string]any)["id"] == info.ID {
					listed = true
				}
			}
		}
		if frame["t"] == "activate" {
			if frame["sid"] != info.ID || !listed {
				t.Fatalf("activate %#v arrived (listed before it: %v)", frame, listed)
			}
			return
		}
	}
}

// Scenario: Plain creation is unchanged.
func TestCreateWithOnlyCwdTypesNothingAndActivatesNothing(t *testing.T) {
	httpSrv, store, mgr, _ := newCapabilitiesTestServer(t)
	recorderShell(t, store)
	conn := dialCapabilitiesWS(t, httpSrv, store.AuthToken())
	readUntil(t, conn, "sessions")
	dir := t.TempDir()
	status, body := apiRequest(t, httpSrv, store.AuthToken(), http.MethodPost, "/api/sessions", `{"cwd":`+strconvQuote(dir)+`}`)
	if status != http.StatusCreated {
		t.Fatalf("create = %d %s", status, body)
	}
	var info session.Info
	_ = json.Unmarshal(body, &info)
	s, _ := mgr.Get(info.ID)
	waitFor(t, "the recorder to start", func() bool {
		_, err := os.Stat(filepath.Join(dir, "input.bin"))
		return err == nil && s.Info().PromptSeen
	})
	time.Sleep(300 * time.Millisecond)
	if got := recorded(dir); got != "" {
		t.Fatalf("PTY input = %q, want nothing typed", got)
	}
	if frame := nextFrameOfType(conn, "activate", 300*time.Millisecond); frame != nil {
		t.Fatalf("activate %#v sent for a plain creation", frame)
	}
}

// --- automation.enabled and the automation capability (tasks 4.4) ---

func TestAutomationCapabilityFollowsTheSetting(t *testing.T) {
	httpSrv, store, _, hub := newCapabilitiesTestServer(t)
	if !slices.Contains(hub.capabilities(), "automation") {
		t.Fatalf("caps = %v, want automation by default", hub.capabilities())
	}
	conn := dialCapabilitiesWS(t, httpSrv, store.AuthToken())
	readUntil(t, conn, "sessions")

	// A change that leaves the list alone sends no hello (checked by order, as in
	// TestHelloIsSentAgainWhenCapabilitiesChange).
	patchConfig(t, httpSrv, store.AuthToken(), `{"font_size":15}`)
	patchConfig(t, httpSrv, store.AuthToken(), `{"automation":{"enabled":false}}`)
	frame := nextFrameOfType(conn, "hello", 3*time.Second)
	if frame == nil || slices.Contains(anyStrings(frame["caps"]), "automation") || !slices.Contains(anyStrings(frame["caps"]), "program_status") {
		t.Fatalf("hello after disabling = %#v, want the list without automation", frame)
	}
	status, body := apiRequest(t, httpSrv, store.AuthToken(), http.MethodGet, "/api/capabilities", "")
	if status != http.StatusOK || strings.Contains(string(body), `"automation"`) {
		t.Fatalf("GET /api/capabilities = %d %s, want no automation", status, body)
	}
	patchConfig(t, httpSrv, store.AuthToken(), `{"automation":{"enabled":true}}`)
	if frame := nextFrameOfType(conn, "hello", 3*time.Second); frame == nil || !slices.Contains(anyStrings(frame["caps"]), "automation") {
		t.Fatalf("hello after enabling = %#v, want automation back", frame)
	}
}

// Scenario: Turned off while streaming. (No session exists here: PATCH /api/config reconfigures
// the agent engine, which races with a session's output in agentdetect, a known issue apart from
// this change.)
func TestTurningAutomationOffEndsEventStreams(t *testing.T) {
	httpSrv, store, _, hub := newCapabilitiesTestServer(t)
	token := store.AuthToken()
	stream := openEventStream(t, httpSrv, token, "")
	stream.next(t)
	patchConfig(t, httpSrv, token, `{"automation":{"enabled":false}}`)
	end := stream.next(t)
	for end["t"] != "end" {
		end = stream.next(t)
	}
	if end["reason"] != "disabled" || len(end) != 2 {
		t.Fatalf("stream line after disabling = %#v, want {t: end, reason: disabled}", end)
	}
	if status, body := apiRequest(t, httpSrv, token, http.MethodGet, "/api/events", ""); status != http.StatusForbidden {
		t.Fatalf("GET /api/events while disabled = %d %s, want 403", status, body)
	}
	if n := hub.events.subscribers(); n != 0 {
		t.Fatalf("subscribers = %d, want none", n)
	}
	// Turning it back on accepts streams again.
	patchConfig(t, httpSrv, token, `{"automation":{"enabled":true}}`)
	openEventStream(t, httpSrv, token, "").next(t)
}

func TestAutomationDisabledRefusesTheAutomationAPIs(t *testing.T) {
	httpSrv, store, mgr, hub := newCapabilitiesTestServer(t)
	recorderShell(t, store)
	if _, err := store.Patch(map[string]any{"automation": map[string]any{"enabled": false}}); err != nil {
		t.Fatal(err)
	}
	s, dir := recorderSession(t, mgr)
	token := store.AuthToken()
	conn := dialCapabilitiesWS(t, httpSrv, token)
	readUntil(t, conn, "sessions")

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/sessions/" + s.ID + "/input", `{"text":"x","submit":true}`},
		{http.MethodGet, "/api/sessions/" + s.ID + "/screen", ""},
		{http.MethodGet, "/api/sessions/" + s.ID + "/screen?lines=bad", ""},
		{http.MethodGet, "/api/events", ""},
		{http.MethodGet, "/api/events?session=" + s.ID, ""},
		{http.MethodPost, "/api/sessions/" + s.ID + "/focus", ""},
		{http.MethodPost, "/api/sessions", `{"command":"npm run dev"}`},
		{http.MethodPost, "/api/sessions", `{"focus":true}`},
		{http.MethodPost, "/api/sessions", `{"command":"bad\ncommand"}`},
	} {
		status, body := apiRequest(t, httpSrv, token, tc.method, tc.path, tc.body)
		if status != http.StatusForbidden || !strings.Contains(string(body), `"error":"automation_disabled"`) {
			t.Fatalf("%s %s %s = %d %s, want 403 automation_disabled", tc.method, tc.path, tc.body, status, body)
		}
	}
	if n := sessionCount(mgr); n != 1 {
		t.Fatalf("%d sessions, want no session created by a refused request", n)
	}
	if frame := nextFrameOfType(conn, "activate", 200*time.Millisecond); frame != nil {
		t.Fatalf("activate %#v sent while automation is off", frame)
	}
	if hub.events.subscribers() != 0 {
		t.Fatal("an event stream started while automation is off")
	}
	time.Sleep(100 * time.Millisecond)
	if got := recorded(dir); got != "" {
		t.Fatalf("PTY input = %q, want nothing from a refused request", got)
	}
	if slices.Contains(hub.capabilities(), "automation") {
		t.Fatalf("caps = %v while automation is off", hub.capabilities())
	}

	// Everything else works as before.
	if status, body := apiRequest(t, httpSrv, token, http.MethodGet, "/api/sessions", ""); status != http.StatusOK {
		t.Fatalf("list = %d %s", status, body)
	}
	for _, body := range []string{`{"cwd":` + strconvQuote(t.TempDir()) + `}`, `{"memo":"dev"}`} {
		if status, resp := apiRequest(t, httpSrv, token, http.MethodPost, "/api/sessions", body); status != http.StatusCreated {
			t.Fatalf("create %s = %d %s, want 201", body, status, resp)
		}
	}
	if n := sessionCount(mgr); n != 3 {
		t.Fatalf("%d sessions, want 3", n)
	}
	conn = dialCapabilitiesWS(t, httpSrv, token)
	readUntil(t, conn, "sessions")
	input, _ := json.Marshal(map[string]any{"t": "input", "sid": s.ID, "data": base64.StdEncoding.EncodeToString([]byte("ws"))})
	if err := conn.WriteMessage(websocket.TextMessage, input); err != nil {
		t.Fatal(err)
	}
	waitRecorded(t, dir, "ws")
}

// Scenario: Request from a web page.
func TestAutomationAPIsRejectAForeignOrigin(t *testing.T) {
	httpSrv, store, mgr, _ := newCapabilitiesTestServer(t)
	recorderShell(t, store)
	s, dir := recorderSession(t, mgr)
	req, _ := http.NewRequest(http.MethodPost, httpSrv.URL+"/api/sessions/"+s.ID+"/input", strings.NewReader(`{"text":"x"}`))
	req.Header.Set("Authorization", "Bearer "+store.AuthToken())
	req.Header.Set("Origin", "https://example.com")
	resp, err := httpSrv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign origin = %d, want 403", resp.StatusCode)
	}
	for _, path := range []string{"/input", "/focus"} {
		if status, _ := apiRequest(t, httpSrv, "", http.MethodPost, "/api/sessions/"+s.ID+path, `{"text":"x"}`); status != http.StatusUnauthorized {
			t.Fatalf("%s without a token = %d, want 401", path, status)
		}
	}
	time.Sleep(100 * time.Millisecond)
	if got := recorded(dir); got != "" {
		t.Fatalf("PTY input = %q, want nothing", got)
	}
}

// --- screen parameters (tasks 5.2) ---

func TestScreenRejectsInvalidParameters(t *testing.T) {
	httpSrv, store, mgr, _ := newCapabilitiesTestServer(t)
	s, err := mgr.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"?lines=0", "?lines=100001", "?lines=abc", "?lines=", "?lines=1.5",
		"?scrollback=yes", "?scrollback=1", "?scrollback=",
		"?trim=TRUE", "?trim=0",
		"?format=html", "?format=",
	} {
		status, body := apiRequest(t, httpSrv, store.AuthToken(), http.MethodGet, "/api/sessions/"+s.ID+"/screen"+q, "")
		if status != http.StatusBadRequest {
			t.Fatalf("screen%s = %d %s, want 400", q, status, body)
		}
	}
	if status, _ := apiRequest(t, httpSrv, store.AuthToken(), http.MethodGet, "/api/sessions/nosuch/screen", ""); status != http.StatusNotFound {
		t.Fatalf("screen of an unknown session = %d, want 404", status)
	}
	if status, _ := apiRequest(t, httpSrv, "", http.MethodGet, "/api/sessions/"+s.ID+"/screen", ""); status != http.StatusUnauthorized {
		t.Fatalf("screen without a token = %d, want 401", status)
	}
}
