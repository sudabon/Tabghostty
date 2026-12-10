// Tabghostty: tests for tabghostty-daemon events (openspec/changes/add-automation-cli tasks 7.7, spec
// automation-cli「Stream events from the command line」). Not part of upstream webtabinal; see
// daemon/UPSTREAM.md.

package main

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Scenario: JSON lines. Each line is printed exactly as received.
func TestEventsJSONPrintsLinesUnchanged(t *testing.T) {
	lines := []string{
		`{"t":"sessions","list":[],"seq":0,"at":"2026-12-10T01:00:00.000Z"}`,
		`{"t":"state", "sid":"` + idA + `","state":"idle","exit":1,"seq":1,"at":"2026-12-10T01:00:01.000Z","future":{"x":[1,2]}}`,
		`{"reason":"disabled","t":"end"}`,
	}
	stream := &fakeStream{scripts: []streamScript{{lines: lines}}}
	f := newFakeDaemon(t)
	f.handle("GET /api/events", stream.handler(t))
	te := f.env()
	if code := te.run("events", "--json"); code != exitFailure {
		t.Fatalf("exit %d, want 1 after the end line", code)
	}
	if got := te.stdout.String(); got != strings.Join(lines, "\n")+"\n" {
		t.Fatalf("stdout %q", got)
	}
	if !strings.Contains(te.stderr.String(), "automation is turned off") {
		t.Fatalf("stderr %q", te.stderr)
	}
}

// Scenario: One session.
func TestEventsSessionFilter(t *testing.T) {
	stream := &fakeStream{scripts: []streamScript{{lines: []string{firstLine(1), endLine("shutdown")}}}}
	f := newFakeDaemon(t)
	f.setSessions(fakeSession(idA, "other", "idle"), fakeSession(idB, "dev", "idle"))
	f.handle("GET /api/events", stream.handler(t))
	te := f.env()
	if code := te.run("events", "--session", "dev", "--json"); code != exitFailure {
		t.Fatalf("exit %d", code)
	}
	if q, _ := url.ParseQuery(stream.subscriptions()[0]); q.Get("session") != idB {
		t.Fatalf("query %q, want session=%s", stream.subscriptions()[0], idB)
	}
	te = f.env()
	if code := te.run("events", "--session", "nosuch"); code != exitTarget {
		t.Fatalf("unknown --session: exit %d, want 3", code)
	}
}

func TestEventsHumanLinesAndLostConnection(t *testing.T) {
	created := fakeSession(idB, "dev", "starting")
	stream := &fakeStream{scripts: []streamScript{{lines: []string{
		firstLine(3, fakeSession(idA, "", "idle")),
		jsonLine(map[string]any{"t": "session_created", "sid": idB, "session": created, "seq": 4, "at": "2026-12-10T01:00:00.123Z"}),
		stateLine(5, idB, "idle", 2),
		agentLine(6, idB, "blocked"),
		jsonLine(map[string]any{"t": "notify", "sid": idB, "title": "Claude", "body": "Waiting", "seq": 7, "at": "2026-12-10T01:00:04.000Z"}),
		closedLine(8, idB),
	}}}}
	f := newFakeDaemon(t)
	f.handle("GET /api/events", stream.handler(t))
	te := f.env()
	if code := te.run("events"); code != exitUnreachable {
		t.Fatalf("exit %d, want 4 when the connection is lost", code)
	}
	out := strings.Split(strings.TrimRight(te.stdout.String(), "\n"), "\n")
	if len(out) != 6 {
		t.Fatalf("stdout %q, want 6 lines", te.stdout)
	}
	for i, want := range [][]string{
		{"--------", "sessions", "1 tab"},
		{idB[:8], "session_created", "dev"},
		{idB[:8], "state", "idle (exit 2)", "make"},
		{idB[:8], "agent_state", "claude:blocked"},
		{idB[:8], "notify", "Claude: Waiting"},
		{idB[:8], "session_closed"},
	} {
		for _, part := range want {
			if !strings.Contains(out[i], part) {
				t.Fatalf("line %d = %q, want %q", i+1, out[i], part)
			}
		}
		if len(out[i]) < 12 || out[i][2] != ':' || out[i][5] != ':' || out[i][8] != '.' {
			t.Fatalf("line %d = %q, want a time first", i+1, out[i])
		}
	}
	if !strings.Contains(te.stderr.String(), "connection to the daemon was lost") {
		t.Fatalf("stderr %q", te.stderr)
	}
}

func TestEventsForATabThatClosedMeanwhile(t *testing.T) {
	f := newFakeDaemon(t)
	f.setSessions(fakeSession(idA, "dev", "idle"))
	f.handle("GET /api/events", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "session not found", http.StatusNotFound) })
	te := f.env()
	if code := te.run("events", "--session", "dev"); code != exitTarget {
		t.Fatalf("exit %d, want 3", code)
	}
	if got := te.stderr.String(); got != "events: the tab no longer exists\n" {
		t.Fatalf("stderr %q", got)
	}
}
