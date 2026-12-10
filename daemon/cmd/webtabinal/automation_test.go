// Tabghostty: tests for the automation subcommands' shared parts (openspec/changes/add-automation-cli
// design D1–D3, D15; spec automation-cli「Automation command connection」「Automation command exit
// codes」「Target resolution」). Not part of upstream webtabinal; see daemon/UPSTREAM.md.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
)

const fakeToken = "secret-token-c0ffee-1234"

type fakeRequest struct {
	method, path, query, auth string
	body                      []byte
}

// fakeDaemon answers like a daemon: GET /api/capabilities, /api/config, and /api/sessions from its
// fields, and anything else from the handlers a test registers. It records every request.
type fakeDaemon struct {
	t   *testing.T
	srv *httptest.Server

	mu       sync.Mutex
	caps     []string // nil: answer /api/capabilities with an HTML page (an older daemon)
	config   string   // the body of GET /api/config
	sessions []map[string]any
	routes   map[string]http.HandlerFunc // "METHOD /path"
	requests []fakeRequest
}

func newFakeDaemon(t *testing.T) *fakeDaemon {
	t.Helper()
	f := &fakeDaemon{
		t:      t,
		caps:   []string{"automation", "program_status"},
		config: `{"port":8643,"automation":{"enabled":true}}`,
		routes: map[string]http.HandlerFunc{},
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeDaemon) handle(pattern string, h http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[pattern] = h
}

func (f *fakeDaemon) setSessions(list ...map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sessions = list
}

func (f *fakeDaemon) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.requests = append(f.requests, fakeRequest{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), body})
	route := f.routes[r.Method+" "+r.URL.Path]
	caps, config, sessions := f.caps, f.config, f.sessions
	f.mu.Unlock()
	r.Body = io.NopCloser(bytes.NewReader(body))
	if route != nil {
		route(w, r)
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /api/capabilities":
		if caps == nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, "<!doctype html><title>Tabghostty</title>")
			return
		}
		writeTestJSON(w, http.StatusOK, map[string]any{"caps": caps})
	case "GET /api/config":
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, config)
	case "GET /api/sessions":
		if sessions == nil {
			sessions = []map[string]any{}
		}
		writeTestJSON(w, http.StatusOK, map[string]any{"sessions": sessions})
	default:
		http.Error(w, "not found", http.StatusNotFound)
	}
}

func writeTestJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// requestsTo returns the recorded requests to METHOD /path.
func (f *fakeDaemon) requestsTo(method, path string) []fakeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []fakeRequest
	for _, r := range f.requests {
		if r.method == method && r.path == path {
			out = append(out, r)
		}
	}
	return out
}

// mutating reports the requests that could change something (anything but GET).
func (f *fakeDaemon) mutating() []fakeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []fakeRequest
	for _, r := range f.requests {
		if r.method != http.MethodGet {
			out = append(out, r)
		}
	}
	return out
}

type testEnv struct {
	autoEnv
	stdout, stderr *bytes.Buffer
	vars           map[string]string
}

func (f *fakeDaemon) env() *testEnv {
	te := &testEnv{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}, vars: map[string]string{}}
	c := daemonClient{baseURL: f.srv.URL, token: fakeToken, client: f.srv.Client()}
	te.autoEnv = autoEnv{
		out:    te.stdout,
		errw:   te.stderr,
		in:     strings.NewReader(""),
		api:    c,
		stream: c,
		getenv: func(key string) string { return te.vars[key] },
		wd:     f.t.TempDir(),
	}
	return te
}

func (te *testEnv) run(name string, args ...string) int {
	return runAutomationCommand(context.Background(), te.autoEnv, name, args)
}

func fakeSession(id, memo, state string) map[string]any {
	return map[string]any{
		"id": id, "order": 0, "cwd": "/work/" + memo, "command": "zsh", "state": state, "exit": nil,
		"integrated": true, "memo": memo, "agent": "", "agent_state": "none", "resumable": false,
	}
}

const (
	idA = "2a3b4c5d-0000-4000-8000-00000000000a"
	idB = "3f2a1111-0000-4000-8000-00000000000b"
	idC = "3f2a2222-0000-4000-8000-00000000000c"
)

// --- connection, capabilities, exit codes (tasks 6.1) ---

func closedDaemonEnv(t *testing.T) *testEnv {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "http://" + listener.Addr().String()
	_ = listener.Close()
	f := newFakeDaemon(t)
	te := f.env()
	c := daemonClient{baseURL: url, token: fakeToken, client: &http.Client{}}
	te.api, te.stream = c, c
	return te
}

// Scenario: Daemon not running.
func TestAutomationCommandsCannotReachTheDaemon(t *testing.T) {
	for _, args := range [][]string{
		{"ls"}, {"new", "--", "true"}, {"send", "dev", "hello"}, {"capture", "dev"},
		{"wait", "dev"}, {"events"}, {"focus", "dev"},
	} {
		te := closedDaemonEnv(t)
		if code := te.run(args[0], args[1:]...); code != exitUnreachable {
			t.Fatalf("%v: exit %d, want 4 (stderr %q)", args, code, te.stderr)
		}
		if msg := te.stderr.String(); !strings.Contains(msg, "cannot reach the Tabghostty daemon") || !strings.Contains(msg, "does not start the daemon") {
			t.Fatalf("%v: stderr %q", args, msg)
		}
	}
}

// Scenario: Older daemon. GET /api/capabilities answers with the web page.
func TestAutomationCommandsStopOnAnOlderDaemon(t *testing.T) {
	f := newFakeDaemon(t)
	f.caps = nil
	f.config = `{"port":8643}`
	f.setSessions(fakeSession(idA, "dev", "idle"))
	for _, args := range [][]string{
		{"new", "--", "npm", "run", "dev"}, {"send", "dev", "hello"}, {"capture", "dev"},
		{"wait", "dev"}, {"events"}, {"focus", "dev"},
	} {
		te := f.env()
		if code := te.run(args[0], args[1:]...); code != exitFailure {
			t.Fatalf("%v: exit %d, want 1", args, code)
		}
		if !strings.Contains(te.stderr.String(), "must be restarted after updating") {
			t.Fatalf("%v: stderr %q, want the restart message", args, te.stderr)
		}
	}
	if got := f.mutating(); len(got) != 0 {
		t.Fatalf("requests that change something: %+v", got)
	}
	// A daemon that has capabilities but no automation value and no setting is older too.
	f.caps = []string{"program_status"}
	te := f.env()
	if code := te.run("capture", "dev"); code != exitFailure || !strings.Contains(te.stderr.String(), "must be restarted") {
		t.Fatalf("caps without automation: exit %d, stderr %q", code, te.stderr)
	}
}

// Scenario: Automation turned off.
func TestAutomationCommandsStopWhenTurnedOff(t *testing.T) {
	f := newFakeDaemon(t)
	f.caps = []string{"program_status"}
	f.config = `{"port":8643,"automation":{"enabled":false}}`
	f.setSessions(fakeSession(idA, "dev", "idle"))
	te := f.env()
	if code := te.run("capture", "dev"); code != exitFailure {
		t.Fatalf("exit %d, want 1", code)
	}
	if !strings.Contains(te.stderr.String(), "automation is turned off in Tabghostty's settings") {
		t.Fatalf("stderr %q", te.stderr)
	}
	// ls does not need automation (Scenario: Listing works on an older daemon).
	te = f.env()
	if code := te.run("ls", "-q"); code != exitOK || te.stdout.String() != idA+"\n" {
		t.Fatalf("ls: exit %d stdout %q stderr %q", code, te.stdout, te.stderr)
	}
}

// Scenario: Token is never printed.
func TestAutomationCommandsNeverPrintTheToken(t *testing.T) {
	f := newFakeDaemon(t)
	f.setSessions(fakeSession(idA, "dev", "idle"))
	unauthorized := func(w http.ResponseWriter, r *http.Request) { http.Error(w, "unauthorized", http.StatusUnauthorized) }
	for _, args := range [][]string{
		{"ls"}, {"send", "dev", "x"}, {"capture", "dev"}, {"focus", "dev"}, {"new"}, {"wait", "dev"}, {"events"},
	} {
		te := f.env()
		f.handle("GET /api/sessions", unauthorized)
		f.handle("GET /api/capabilities", unauthorized)
		code := te.run(args[0], args[1:]...)
		if code != exitFailure {
			t.Fatalf("%v: exit %d, want 1", args, code)
		}
		if strings.Contains(te.stdout.String()+te.stderr.String(), fakeToken) {
			t.Fatalf("%v printed the token: %q %q", args, te.stdout, te.stderr)
		}
		if !strings.Contains(te.stderr.String(), "401") {
			t.Fatalf("%v: stderr %q, want the 401 explained", args, te.stderr)
		}
	}
	for _, r := range f.requestsTo(http.MethodGet, "/api/capabilities") {
		if r.auth != "Bearer "+fakeToken {
			t.Fatalf("Authorization = %q", r.auth)
		}
	}
}

func TestCommandExitCodeIsReducedModulo256(t *testing.T) {
	for in, want := range map[int]int{0: 0, 2: 2, 255: 255, 256: 0, 257: 1, -1: 255, -256: 0, 513: 1} {
		if got := commandExitCode(in); got != want {
			t.Fatalf("commandExitCode(%d) = %d, want %d", in, got, want)
		}
	}
}

// --- TARGET (tasks 6.2) ---

func TestTargetResolution(t *testing.T) {
	list := []sessionItem{
		{ID: idA, Memo: "Dev", State: "idle"},
		{ID: idB, Memo: "api", State: "exited"},
		{ID: idC, Memo: "3f2a", State: "running"},
	}
	dupMemo := []sessionItem{{ID: idA, Memo: "dev"}, {ID: idB, Memo: " DEV "}}
	cases := []struct {
		name   string
		list   []sessionItem
		target string
		env    map[string]string
		want   string // ID, or "" for exit code 3
		inErr  string
	}{
		{"self", list, "self", map[string]string{"TABGHOSTTY_SESSION_ID": idB}, idB, ""},
		{"self without the variable", list, "self", nil, "", "TABGHOSTTY_SESSION_ID is not set"},
		{"self inside webtabinal", list, "self", map[string]string{"TABGHOSTTY_SESSION_ID": idB, "WEBTABINAL_SESSION_ID": "w"}, "", "not running in a Tabghostty tab"},
		{"self unknown", list, "self", map[string]string{"TABGHOSTTY_SESSION_ID": "gone"}, "", "not in the daemon's list"},
		{"full ID", list, idC, nil, idC, ""},
		{"unique prefix", list, "3f2a1", nil, idB, ""},
		{"ambiguous prefix stops before the memo step", list, "3f2a", nil, "", "matches 2 tabs by ID prefix"},
		{"short number is a position, not a prefix", list, "2", nil, idB, ""},
		{"three characters are not a prefix", list, "2a3", nil, "", "no tab matches"},
		{"memo ignores case", list, "dev", nil, idA, ""},
		{"memo ignores surrounding space", list, "  DEV  ", nil, idA, ""},
		{"duplicate memo", dupMemo, "dev", nil, "", "matches 2 tabs by memo"},
		{"position", list, "3", nil, idC, ""},
		{"position zero", list, "0", nil, "", "no tab matches"},
		{"position out of range", list, "4", nil, "", "no tab matches"},
		{"exited session", list, "api", nil, idB, ""},
		{"unknown", list, "nosuch", nil, "", "no tab matches"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveTarget(tc.list, tc.target, sessionFromEnv(func(k string) string { return tc.env[k] }))
			if tc.want != "" {
				if err != nil || got.ID != tc.want {
					t.Fatalf("resolveTarget(%q) = %s, %v; want %s", tc.target, got.ID, err, tc.want)
				}
				return
			}
			var te targetError
			if !errors.As(err, &te) || !strings.Contains(err.Error(), tc.inErr) {
				t.Fatalf("resolveTarget(%q) err = %v, want a target error containing %q", tc.target, err, tc.inErr)
			}
		})
	}
}

// Scenario: Ambiguous prefix. The subcommand exits 3, lists both tabs, and sends nothing.
func TestAmbiguousTargetExitsThreeAndListsCandidates(t *testing.T) {
	f := newFakeDaemon(t)
	f.setSessions(fakeSession(idA, "dev", "idle"), fakeSession(idB, "", "idle"), fakeSession(idC, "web", "idle"))
	te := f.env()
	if code := te.run("send", "3f2a", "hello"); code != exitTarget {
		t.Fatalf("exit %d, want 3", code)
	}
	msg := te.stderr.String()
	if !strings.Contains(msg, idB[:8]) || !strings.Contains(msg, idC[:8]) || !strings.Contains(msg, "web") || !strings.Contains(msg, "(no memo)") {
		t.Fatalf("stderr %q, want both candidates", msg)
	}
	if got := f.mutating(); len(got) != 0 {
		t.Fatalf("requests that change something: %+v", got)
	}
}

// --- main (tasks 7.9) ---

// runMainChild runs the real main() with args in a child process.
func runMainChild(t *testing.T, args string) (int, string) {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), childEnvVar+"=1", childEnvVar+"_ARGS="+args, "HOME="+t.TempDir())
	var stderr strings.Builder
	cmd.Stderr = &stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), stderr.String()
	}
	if err != nil {
		t.Fatal(err)
	}
	return 0, stderr.String()
}

func TestMainUsageErrorsExitTwo(t *testing.T) {
	for _, args := range []string{"", "nosuch", "ls --help", "send", "capture dev --lines 0", "wait dev --until later", "skill", "skill nosuch"} {
		code, stderr := runMainChild(t, args)
		if code != exitUsage {
			t.Fatalf("%q: exit %d, want 2 (stderr %q)", args, code, stderr)
		}
		if !strings.Contains(stderr, "usage:") {
			t.Fatalf("%q: stderr %q, want usage", args, stderr)
		}
	}
	_, stderr := runMainChild(t, "")
	for _, name := range append(automationCommands, "skill") {
		if !strings.Contains(stderr, "tabghostty-daemon "+name) {
			t.Fatalf("usage lacks %s:\n%s", name, stderr)
		}
	}
}

func TestEveryAutomationCommandHasUsage(t *testing.T) {
	for _, name := range automationCommands {
		te := newFakeDaemon(t).env()
		if code := te.run(name, "--no-such-option"); code != exitUsage {
			t.Fatalf("%s --no-such-option: exit %d, want 2", name, code)
		}
		if !strings.Contains(te.stderr.String(), "usage: tabghostty-daemon "+name) {
			t.Fatalf("%s: stderr %q", name, te.stderr)
		}
	}
}
