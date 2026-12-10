// Tabghostty: tests for tabghostty-daemon focus (openspec/changes/add-automation-cli tasks 7.8, spec
// automation-cli「Focus a tab from the command line」). Not part of upstream webtabinal; see
// daemon/UPSTREAM.md.

package main

import (
	"net/http"
	"testing"
)

func TestFocusSendsTheRequest(t *testing.T) {
	f := newFakeDaemon(t)
	f.setSessions(fakeSession(idA, "dev", "idle"), fakeSession(idB, "api", "idle"))
	f.handle("POST /api/sessions/"+idB+"/focus", func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(w, http.StatusOK, map[string]any{"clients": 1})
	})
	te := f.env()
	if code := te.run("focus", "api"); code != exitOK || te.stderr.Len() != 0 || te.stdout.Len() != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, te.stdout, te.stderr)
	}
	if got := f.requestsTo(http.MethodPost, "/api/sessions/"+idB+"/focus"); len(got) != 1 {
		t.Fatalf("focus requests = %+v", got)
	}
}

func TestFocusWithoutAppSaysSoAndSucceeds(t *testing.T) {
	f := newFakeDaemon(t)
	f.setSessions(fakeSession(idA, "dev", "idle"))
	f.handle("POST /api/sessions/"+idA+"/focus", func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(w, http.StatusOK, map[string]any{"clients": 0})
	})
	te := f.env()
	if code := te.run("focus", "1"); code != exitOK {
		t.Fatalf("exit %d", code)
	}
	if got := te.stderr.String(); got != "focus: no Tabghostty app is connected, so no window shows the tab\n" {
		t.Fatalf("stderr %q", got)
	}
}

func TestFocusOfAVanishedTabExitsThree(t *testing.T) {
	f := newFakeDaemon(t)
	f.setSessions(fakeSession(idA, "dev", "idle"))
	te := f.env()
	if code := te.run("focus", "dev"); code != exitTarget {
		t.Fatalf("exit %d, want 3 (the fake answers 404)", code)
	}
	if code := f.env().run("focus", "dev", "extra"); code != exitUsage {
		t.Fatalf("extra argument: exit %d, want 2", code)
	}
}
