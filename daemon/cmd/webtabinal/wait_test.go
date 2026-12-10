// Tabghostty: tests for tabghostty-daemon wait (openspec/changes/add-automation-cli tasks 7.6, spec
// automation-cli「Wait for a condition」). Not part of upstream webtabinal; see daemon/UPSTREAM.md.

package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func waitDaemon(t *testing.T, stream *fakeStream) *fakeDaemon {
	f := newFakeDaemon(t)
	f.setSessions(fakeSession(idA, "dev", "running"))
	f.handle("GET /api/events", stream.handler(t))
	return f
}

func TestWaitConditions(t *testing.T) {
	cases := []struct {
		name  string
		until string
		first map[string]any
		then  []string
		want  int
	}{
		{"command-exit after running", "command-exit", withState(fakeSession(idA, "dev", ""), "running", nil),
			[]string{stateLine(2, idA, "idle", 0)}, 0},
		{"command-exit passes the exit code", "command-exit", withState(fakeSession(idA, "dev", ""), "starting", nil),
			[]string{stateLine(2, idA, "running", nil), stateLine(3, idA, "idle", 2)}, 2},
		{"exit code larger than 255", "command-exit", withState(fakeSession(idA, "dev", ""), "running", nil),
			[]string{stateLine(2, idA, "idle", 257)}, 1},
		{"negative exit code", "command-exit", withState(fakeSession(idA, "dev", ""), "running", nil),
			[]string{stateLine(2, idA, "idle", -1)}, 255},
		{"no exit code", "command-exit", withState(fakeSession(idA, "dev", ""), "running", nil),
			[]string{stateLine(2, idA, "idle", nil)}, 1},
		{"command-exit on exited", "command-exit", withState(fakeSession(idA, "dev", ""), "running", nil),
			[]string{stateLine(2, idA, "exited", 3)}, 3},
		{"agent:blocked", "agent:blocked", withAgent(fakeSession(idA, "dev", "running"), "working"),
			[]string{agentLine(2, idA, "idle"), agentLine(3, idA, "blocked")}, 0},
		{"agent:idle", "agent:idle", withAgent(fakeSession(idA, "dev", "running"), "working"),
			[]string{agentLine(2, idA, "idle")}, 0},
		{"agent:done", "agent:done", withAgent(fakeSession(idA, "dev", "running"), "working"),
			[]string{agentLine(2, idA, "done")}, 0},
		{"agent:done gets error", "agent:done", withAgent(fakeSession(idA, "dev", "running"), "working"),
			[]string{agentLine(2, idA, "error")}, 1},
		{"agent wait and the tab exits", "agent:idle", withAgent(fakeSession(idA, "dev", "running"), "working"),
			[]string{stateLine(2, idA, "exited", 0)}, 1},
		{"exit on exited", "exit", fakeSession(idA, "dev", "running"),
			[]string{stateLine(2, idA, "idle", 0), stateLine(3, idA, "exited", 1)}, 0},
		{"exit on closed", "exit", fakeSession(idA, "dev", "running"),
			[]string{closedLine(2, idA)}, 0},
		{"agent wait and the tab is closed", "agent:idle", withAgent(fakeSession(idA, "dev", "running"), "working"),
			[]string{closedLine(2, idA)}, 1},
		{"command-exit and the tab is closed", "command-exit", fakeSession(idA, "dev", "running"),
			[]string{closedLine(2, idA)}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stream := &fakeStream{scripts: []streamScript{{lines: append([]string{firstLine(1, tc.first)}, tc.then...), hold: true}}}
			te := waitDaemon(t, stream).env()
			if code := te.run("wait", "dev", "--until", tc.until); code != tc.want {
				t.Fatalf("exit %d, want %d (stderr %q)", code, tc.want, te.stderr)
			}
			if q, _ := url.ParseQuery(stream.subscriptions()[0]); q.Get("session") != idA {
				t.Fatalf("subscription query %q, want session=%s", stream.subscriptions()[0], idA)
			}
		})
	}
}

// Scenario: Already finished. The first line settles it.
func TestWaitAlreadyMet(t *testing.T) {
	stream := &fakeStream{scripts: []streamScript{{lines: []string{firstLine(7, withState(fakeSession(idA, "dev", ""), "idle", 0))}, hold: true}}}
	te := waitDaemon(t, stream).env()
	start := time.Now()
	if code := te.run("wait", "dev"); code != exitOK {
		t.Fatalf("exit %d, stderr %q", code, te.stderr)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("wait did not end at once")
	}
}

// Scenario: Timeout.
func TestWaitTimeout(t *testing.T) {
	stream := &fakeStream{scripts: []streamScript{{lines: []string{firstLine(1, withAgent(fakeSession(idA, "dev", "running"), "working"))}, hold: true}}}
	te := waitDaemon(t, stream).env()
	start := time.Now()
	code := te.run("wait", "dev", "--until", "agent:idle", "--timeout", "200ms", "--json")
	if code != exitFailure {
		t.Fatalf("exit %d, want 1", code)
	}
	if elapsed := time.Since(start); elapsed < 200*time.Millisecond || elapsed > 3*time.Second {
		t.Fatalf("returned after %v", elapsed)
	}
	var out map[string]any
	if err := json.Unmarshal(te.stdout.Bytes(), &out); err != nil || out["result"] != "timeout" || out["exit"] != float64(1) {
		t.Fatalf("--json = %q (%v)", te.stdout, err)
	}
	if !strings.Contains(te.stderr.String(), "timed out") {
		t.Fatalf("stderr %q", te.stderr)
	}
}

// The daemon ends the stream because the subscriber fell behind: subscribe again and continue.
func TestWaitResubscribesAfterOverflow(t *testing.T) {
	stream := &fakeStream{scripts: []streamScript{
		{lines: []string{firstLine(1, fakeSession(idA, "dev", "running")), endLine("overflow")}},
		{lines: []string{firstLine(400, withState(fakeSession(idA, "dev", ""), "idle", 4))}, hold: true},
	}}
	te := waitDaemon(t, stream).env()
	if code := te.run("wait", "dev"); code != 4 {
		t.Fatalf("exit %d, want the command's 4 (stderr %q)", code, te.stderr)
	}
	if n := len(stream.subscriptions()); n != 2 {
		t.Fatalf("subscriptions = %d, want 2", n)
	}
}

func TestWaitStreamEndedOrLost(t *testing.T) {
	disabled := &fakeStream{scripts: []streamScript{{lines: []string{firstLine(1, fakeSession(idA, "dev", "running")), endLine("disabled")}}}}
	te := waitDaemon(t, disabled).env()
	if code := te.run("wait", "dev"); code != exitFailure || !strings.Contains(te.stderr.String(), "automation is turned off") {
		t.Fatalf("disabled: exit %d, stderr %q", code, te.stderr)
	}
	lost := &fakeStream{scripts: []streamScript{{lines: []string{firstLine(1, fakeSession(idA, "dev", "running"))}}}}
	te = waitDaemon(t, lost).env()
	if code := te.run("wait", "dev"); code != exitUnreachable || !strings.Contains(te.stderr.String(), "connection to the daemon was lost") {
		t.Fatalf("lost: exit %d, stderr %q", code, te.stderr)
	}
}

func TestWaitJSONResult(t *testing.T) {
	stream := &fakeStream{scripts: []streamScript{{lines: []string{
		firstLine(1, fakeSession(idA, "dev", "running")), stateLine(2, idA, "idle", 2),
	}, hold: true}}}
	te := waitDaemon(t, stream).env()
	if code := te.run("wait", "dev", "--json"); code != 2 {
		t.Fatalf("exit %d", code)
	}
	var out map[string]any
	if err := json.Unmarshal(te.stdout.Bytes(), &out); err != nil {
		t.Fatalf("--json = %q: %v", te.stdout, err)
	}
	session, _ := out["session"].(map[string]any)
	if out["sid"] != idA || out["until"] != "command-exit" || out["result"] != "met" || out["exit"] != float64(2) ||
		session["state"] != "idle" || session["exit"] != float64(2) || session["memo"] != "dev" || session["command"] != "make" {
		t.Fatalf("--json = %#v", out)
	}
	closed := &fakeStream{scripts: []streamScript{{lines: []string{firstLine(1, fakeSession(idA, "dev", "running")), closedLine(2, idA)}, hold: true}}}
	te = waitDaemon(t, closed).env()
	te.run("wait", "dev", "--until", "agent:idle", "--json")
	if !strings.Contains(te.stdout.String(), `"result":"closed"`) {
		t.Fatalf("--json = %q, want result closed", te.stdout)
	}
	errored := &fakeStream{scripts: []streamScript{{lines: []string{firstLine(1, fakeSession(idA, "dev", "running")), agentLine(2, idA, "error")}, hold: true}}}
	te = waitDaemon(t, errored).env()
	te.run("wait", "dev", "--until", "agent:done", "--json")
	if !strings.Contains(te.stdout.String(), `"result":"error"`) {
		t.Fatalf("--json = %q, want result error", te.stdout)
	}
}

func TestWaitAgentDoneWithoutProgramStatusWarns(t *testing.T) {
	stream := &fakeStream{scripts: []streamScript{{lines: []string{firstLine(1, withAgent(fakeSession(idA, "dev", "running"), "done"))}, hold: true}}}
	f := waitDaemon(t, stream)
	f.caps = []string{"automation"}
	te := f.env()
	if code := te.run("wait", "dev", "--until", "agent:done"); code != exitOK {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(te.stderr.String(), "program_status") {
		t.Fatalf("stderr %q, want the note", te.stderr)
	}
}

func TestWaitRejectsBadOptions(t *testing.T) {
	for _, args := range [][]string{
		{"dev", "--until", "agent:working"}, {"dev", "--until", "done"}, {"dev", "--until"},
		{"dev", "--timeout", "soon"}, {"dev", "--timeout", "-1s"}, {"dev", "--timeout", "0s"}, {}, {"dev", "extra"},
	} {
		f := newFakeDaemon(t)
		if code := f.env().run("wait", args...); code != exitUsage {
			t.Fatalf("wait %v: exit %d, want 2", args, code)
		}
		if len(f.requests) != 0 {
			t.Fatalf("wait %v sent requests", args)
		}
	}
}

// A tab that closes between resolving TARGET and subscribing answers the subscription with 404:
// that is the tab closing, so --until exit is met without an error message.
func TestWaitTreatsAVanishedTabAsClosed(t *testing.T) {
	for until, want := range map[string]int{"exit": exitOK, "command-exit": exitFailure, "agent:idle": exitFailure} {
		f := newFakeDaemon(t)
		f.setSessions(fakeSession(idA, "dev", "running"))
		f.handle("GET /api/events", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "session not found", http.StatusNotFound) })
		te := f.env()
		if code := te.run("wait", "dev", "--until", until); code != want {
			t.Fatalf("--until %s: exit %d, want %d", until, code, want)
		}
		if strings.Contains(te.stderr.String(), "events") || strings.Contains(te.stderr.String(), "404") {
			t.Fatalf("--until %s: stderr %q, want no subscription error", until, te.stderr)
		}
	}
}
