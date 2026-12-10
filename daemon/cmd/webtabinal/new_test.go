// Tabghostty: tests for tabghostty-daemon new (openspec/changes/add-automation-cli tasks 7.2–7.3,
// spec automation-cli「Create a tab from the command line」). Not part of upstream webtabinal; see
// daemon/UPSTREAM.md.

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const idNew = "9e9e9e9e-0000-4000-8000-0000000000ee"

func createdSession(memo string) map[string]any {
	s := fakeSession(idNew, memo, "starting")
	s["cwd"] = "/created"
	return s
}

func newDaemon(t *testing.T) *fakeDaemon {
	f := newFakeDaemon(t)
	f.handle("POST /api/sessions", func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(w, http.StatusCreated, createdSession("dev"))
	})
	return f
}

func createBody(t *testing.T, f *fakeDaemon) map[string]any {
	t.Helper()
	reqs := f.requestsTo(http.MethodPost, "/api/sessions")
	if len(reqs) != 1 {
		t.Fatalf("creation requests = %d, want 1", len(reqs))
	}
	var body map[string]any
	if err := json.Unmarshal(reqs[0].body, &body); err != nil {
		t.Fatal(err)
	}
	return body
}

// Scenario: Start a dev server in another tab.
func TestNewSendsTheBodyAndPrintsTheID(t *testing.T) {
	f := newDaemon(t)
	te := f.env()
	if code := te.run("new", "--memo", "dev", "--", "npm", "run", "dev"); code != exitOK {
		t.Fatalf("exit %d, stderr %q", code, te.stderr)
	}
	if te.stdout.String() != idNew+"\n" {
		t.Fatalf("stdout %q, want the ID", te.stdout)
	}
	body := createBody(t, f)
	if body["cwd"] != te.wd || body["command"] != "npm run dev" || body["memo"] != "dev" || body["focus"] != nil || len(body) != 3 {
		t.Fatalf("body = %#v", body)
	}
}

func TestNewOptions(t *testing.T) {
	f := newDaemon(t)
	te := f.env()
	if err := os.Mkdir(filepath.Join(te.wd, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code := te.run("new", "-c", "sub", "--focus", "--json", "--", "echo", "'a b'"); code != exitOK {
		t.Fatalf("exit %d, stderr %q", code, te.stderr)
	}
	body := createBody(t, f)
	if body["cwd"] != filepath.Join(te.wd, "sub") || body["focus"] != true || body["command"] != "echo 'a b'" {
		t.Fatalf("body = %#v", body)
	}
	var printed map[string]any
	if err := json.Unmarshal(te.stdout.Bytes(), &printed); err != nil || printed["id"] != idNew || printed["memo"] != "dev" {
		t.Fatalf("--json stdout %q (%v)", te.stdout, err)
	}

	// Without CMD nothing is typed; without -c the subcommand's own directory is used.
	f = newDaemon(t)
	te = f.env()
	if code := te.run("new"); code != exitOK {
		t.Fatalf("exit %d", code)
	}
	if body := createBody(t, f); body["cwd"] != te.wd || len(body) != 1 {
		t.Fatalf("plain body = %#v", body)
	}
}

func TestNewUsageErrorsSendNothing(t *testing.T) {
	cases := [][]string{
		{"--wait"},                          // --wait needs CMD
		{"--wait", "--"},                    // still none
		{"-c", "no-such-dir", "--", "true"}, // not a directory
		{"npm", "run", "dev"},               // CMD without --
		{"--memo", strings.Repeat("m", 31)}, // memo too long
		{"--", "echo", "a\nb"},              // line break in the command
		{"--", strings.Repeat("x", 4097)},   // command too long
		{"--nope"}, {"--memo"}, {"-c"},
	}
	for _, args := range cases {
		f := newDaemon(t)
		te := f.env()
		if code := te.run("new", args...); code != exitUsage {
			t.Fatalf("new %q: exit %d, want 2", args, code)
		}
		if len(f.requests) != 0 {
			t.Fatalf("new %q sent requests: %+v", args, f.requests)
		}
	}
	// A file is not a directory.
	f := newDaemon(t)
	te := f.env()
	file := filepath.Join(te.wd, "file")
	_ = os.WriteFile(file, nil, 0o600)
	if code := te.run("new", "-c", file); code != exitUsage {
		t.Fatalf("-c FILE: exit %d", code)
	}
}

func TestNewDoesNotCreateWithoutAutomation(t *testing.T) {
	f := newDaemon(t)
	f.caps = nil
	te := f.env()
	if code := te.run("new", "--", "npm", "run", "dev"); code != exitFailure {
		t.Fatalf("exit %d, want 1", code)
	}
	if got := f.requestsTo(http.MethodPost, "/api/sessions"); len(got) != 0 {
		t.Fatalf("created anyway: %+v", got)
	}
}

// waitNewDaemon is a daemon whose creation request first pushes lines into the open event stream
// (as a fast command's events reach a subscriber before the creation response does).
func waitNewDaemon(t *testing.T, beforeResponse ...string) (*fakeDaemon, *fakeStream) {
	stream := &fakeStream{scripts: []streamScript{{lines: []string{firstLine(10)}, hold: true}}, live: make(chan string, 16)}
	f := newFakeDaemon(t)
	f.handle("GET /api/events", stream.handler(t))
	f.handle("POST /api/sessions", func(w http.ResponseWriter, r *http.Request) {
		for _, line := range beforeResponse {
			stream.live <- line
		}
		time.Sleep(50 * time.Millisecond) // let them reach the client first
		writeTestJSON(w, http.StatusCreated, createdSession(""))
	})
	return f, stream
}

// Scenario: Wait for a command's exit code / Fast command.
func TestNewWaitPassesTheExitCodeOfAFastCommand(t *testing.T) {
	f, stream := waitNewDaemon(t,
		jsonLine(map[string]any{"t": "session_created", "sid": idNew, "session": createdSession(""), "seq": 11}),
		stateLine(12, idNew, "idle", nil),  // the first prompt
		stateLine(13, idA, "running", nil), // another tab
		stateLine(14, idNew, "running", nil),
		stateLine(15, idNew, "idle", 2),
	)
	te := f.env()
	if code := te.run("new", "--wait", "--", "make", "test"); code != 2 {
		t.Fatalf("exit %d, want 2 (stderr %q)", code, te.stderr)
	}
	if te.stdout.String() != idNew+"\n" {
		t.Fatalf("stdout %q, want the ID", te.stdout)
	}
	if subs := stream.subscriptions(); len(subs) != 1 || subs[0] != "" {
		t.Fatalf("subscriptions = %q, want one without a filter", subs)
	}
	// The stream was open before the creation request.
	f.mu.Lock()
	order := []string{}
	for _, r := range f.requests {
		order = append(order, r.method+" "+r.path)
	}
	f.mu.Unlock()
	if strings.Index(strings.Join(order, ","), "GET /api/events") > strings.Index(strings.Join(order, ","), "POST /api/sessions") {
		t.Fatalf("request order %v, want the events subscription first", order)
	}

	f, _ = waitNewDaemon(t, stateLine(12, idNew, "running", nil), stateLine(13, idNew, "idle", 0))
	if code := f.env().run("new", "--wait", "--", "true"); code != exitOK {
		t.Fatalf("exit %d, want 0", code)
	}
}

func TestNewWaitFailures(t *testing.T) {
	cases := []struct {
		name  string
		lines []string
		want  string
	}{
		{"closed before running", []string{stateLine(12, idNew, "idle", nil), closedLine(13, idNew)}, "closed before the command finished"},
		{"exited before running", []string{stateLine(12, idNew, "exited", 1)}, "exited before the command finished"},
		{"no exit code", []string{stateLine(12, idNew, "running", nil), stateLine(13, idNew, "idle", nil)}, "no exit code"},
		{"disabled", []string{endLine("disabled")}, "automation is turned off"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, _ := waitNewDaemon(t, tc.lines...)
			te := f.env()
			if code := te.run("new", "--wait", "--", "make"); code != exitFailure {
				t.Fatalf("exit %d, want 1", code)
			}
			if !strings.Contains(te.stderr.String(), tc.want) {
				t.Fatalf("stderr %q, want %q", te.stderr, tc.want)
			}
		})
	}
}
