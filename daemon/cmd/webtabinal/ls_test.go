// Tabghostty: tests for tabghostty-daemon ls (openspec/changes/add-automation-cli tasks 7.1, spec
// automation-cli「List tabs」). Not part of upstream webtabinal; see daemon/UPSTREAM.md.

package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func lsDaemon(t *testing.T) *fakeDaemon {
	f := newFakeDaemon(t)
	agent := fakeSession(idB, "", "running")
	agent["agent"], agent["agent_state"] = "claude", "blocked"
	agent["future_field"] = []any{1.0, 2.0}
	f.setSessions(fakeSession(idA, "dev", "idle"), agent, fakeSession(idC, "web", "exited"))
	return f
}

func TestLsLinesMarkSelf(t *testing.T) {
	f := lsDaemon(t)
	te := f.env()
	te.vars["TABGHOSTTY_SESSION_ID"] = idB
	if code := te.run("ls"); code != exitOK {
		t.Fatalf("exit %d, stderr %q", code, te.stderr)
	}
	lines := strings.Split(strings.TrimRight(te.stdout.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("ls printed %q, want 3 lines", te.stdout)
	}
	for i, want := range [][]string{
		{" 1", idA[:8], "idle", "dev", "/work/dev"},
		{"*2", idB[:8], "running claude:blocked", "-", "/work/"},
		{" 3", idC[:8], "exited", "web", "/work/web"},
	} {
		for _, part := range want {
			if !strings.Contains(lines[i], part) {
				t.Fatalf("line %d = %q, want %q in it", i+1, lines[i], part)
			}
		}
	}
	if strings.Contains(lines[0], "none") {
		t.Fatalf("line 1 = %q shows the agent state none", lines[0])
	}
	if strings.Contains(lines[0], idA) {
		t.Fatalf("line 1 = %q shows the full ID", lines[0])
	}
}

// Scenario: IDs only.
func TestLsQuietPrintsFullIDs(t *testing.T) {
	te := lsDaemon(t).env()
	if code := te.run("ls", "-q"); code != exitOK {
		t.Fatalf("exit %d", code)
	}
	if got := te.stdout.String(); got != idA+"\n"+idB+"\n"+idC+"\n" {
		t.Fatalf("ls -q = %q", got)
	}
}

// Scenario: JSON.
func TestLsJSONAddsPosition(t *testing.T) {
	te := lsDaemon(t).env()
	if code := te.run("ls", "--json"); code != exitOK {
		t.Fatalf("exit %d", code)
	}
	var list []map[string]any
	if err := json.Unmarshal(te.stdout.Bytes(), &list); err != nil {
		t.Fatalf("ls --json = %q: %v", te.stdout, err)
	}
	if len(list) != 3 || strings.Count(te.stdout.String(), "\n") != 1 {
		t.Fatalf("ls --json = %q, want one array of 3", te.stdout)
	}
	for i, item := range list {
		if item["position"] != float64(i+1) {
			t.Fatalf("entry %d position = %v", i, item["position"])
		}
		for _, key := range []string{"id", "memo", "state", "agent_state"} {
			if _, ok := item[key]; !ok {
				t.Fatalf("entry %d lacks %s: %#v", i, key, item)
			}
		}
	}
	if list[1]["future_field"] == nil {
		t.Fatalf("ls --json dropped a field the daemon sent: %#v", list[1])
	}
}

// Scenario: Listing works on an older daemon. ls never asks for the capabilities.
func TestLsWorksWithAnOlderDaemon(t *testing.T) {
	f := lsDaemon(t)
	f.caps = nil
	te := f.env()
	if code := te.run("ls"); code != exitOK {
		t.Fatalf("exit %d, stderr %q", code, te.stderr)
	}
	if got := f.requestsTo(http.MethodGet, "/api/capabilities"); len(got) != 0 {
		t.Fatalf("ls asked for the capabilities: %+v", got)
	}
}

func TestLsRejectsBadOptions(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"-q", "--json"}, {"extra"}} {
		te := lsDaemon(t).env()
		if code := te.run("ls", args...); code != exitUsage {
			t.Fatalf("ls %v: exit %d, want 2", args, code)
		}
	}
}
