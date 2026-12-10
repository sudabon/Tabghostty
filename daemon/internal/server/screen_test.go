//go:build ghostty

// Tabghostty: tests for GET /api/sessions/{id}/screen (openspec/changes/add-automation-cli design D6,
// spec automation-cli「Session screen API」「Capture a tab's screen」). Not part of upstream
// webtabinal; see daemon/UPSTREAM.md.

package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sudabon/webtabinal/internal/session"
	"github.com/sudabon/webtabinal/internal/vtscreen"
)

type screenResponse struct {
	SID       string `json:"sid"`
	Format    string `json:"format"`
	Cols      int    `json:"cols"`
	Rows      int    `json:"rows"`
	Alternate bool   `json:"alternate"`
	Source    string `json:"source"`
	Text      string `json:"text"`
}

func getScreen(t *testing.T, httpSrv *httptest.Server, token, id, query string) screenResponse {
	t.Helper()
	status, body := apiRequest(t, httpSrv, token, http.MethodGet, "/api/sessions/"+id+"/screen"+query, "")
	if status != http.StatusOK {
		t.Fatalf("GET screen%s = %d %s", query, status, body)
	}
	var got screenResponse
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

// Scenario: Same text from both sources (spec F5.8). The session's own terminal (with scrollback)
// and a replay of its ring buffer give the same text.
func TestScreenFromTheTerminalAndTheRingBufferIsTheSame(t *testing.T) {
	httpSrv, store, mgr, _ := newCapabilitiesTestServer(t)
	if _, err := store.Patch(map[string]any{"shell": "/bin/sh"}); err != nil {
		t.Fatal(err)
	}
	s := createQuietSession(t, mgr)
	runScript(t, s, `i=1; while [ $i -le 100 ]; do echo "numbered line $i"; i=$((i+1)); done`)
	token := store.AuthToken()

	queries := []string{"", "?scrollback=true", "?lines=80", "?lines=30&trim=true", "?scrollback=true&format=vt"}
	fromTerminal := map[string]screenResponse{}
	for _, q := range queries {
		got := getScreen(t, httpSrv, token, s.ID, q)
		if got.Source != session.CaptureSourceTerminal || got.SID != s.ID || got.Cols != 120 || got.Rows != 40 || got.Alternate {
			t.Fatalf("screen%s = %+v, want source terminal for %s at 120x40", q, got, s.ID)
		}
		fromTerminal[q] = got
	}
	all := fromTerminal["?scrollback=true"].Text
	for i := 1; i <= 100; i++ {
		if !strings.Contains(all, fmt.Sprintf("numbered line %d\n", i)) {
			t.Fatalf("scrollback capture lacks line %d:\n%s", i, all)
		}
	}
	if rows := strings.Split(fromTerminal["?lines=80"].Text, "\n"); len(rows) != 80 {
		t.Fatalf("?lines=80 gave %d rows", len(rows))
	}
	if rows := strings.Split(fromTerminal[""].Text, "\n"); len(rows) != 40 {
		t.Fatalf("visible capture gave %d rows, want 40", len(rows))
	}
	if format := fromTerminal["?scrollback=true&format=vt"].Format; format != "vt" {
		t.Fatalf("format = %q", format)
	}

	// Without the session's terminal, the ring buffer is replayed.
	s.MarkScreenUnavailable()
	for _, q := range queries {
		got := getScreen(t, httpSrv, token, s.ID, q)
		if got.Source != session.CaptureSourceRing {
			t.Fatalf("screen%s source = %q, want ring", q, got.Source)
		}
		if got.Text != fromTerminal[q].Text {
			t.Fatalf("screen%s differs between the sources:\nterminal: %q\nring:     %q", q, fromTerminal[q].Text, got.Text)
		}
	}
}

// Scenario: Exited session.
func TestScreenOfAnExitedSession(t *testing.T) {
	httpSrv, store, mgr, _ := newCapabilitiesTestServer(t)
	path := filepath.Join(t.TempDir(), "last-words.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho last words\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Patch(map[string]any{"shell": path}); err != nil {
		t.Fatal(err)
	}
	s, err := mgr.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the session to exit", func() bool { return s.Info().State == session.StateExited })
	got := getScreen(t, httpSrv, store.AuthToken(), s.ID, "?trim=true")
	if got.Text != "last words" {
		t.Fatalf("screen of an exited session = %q, want its last screen", got.Text)
	}
}

// Reading the screen writes nothing to the session and changes neither its terminal nor its state.
func TestScreenReadChangesNothing(t *testing.T) {
	httpSrv, store, mgr, _ := newCapabilitiesTestServer(t)
	recorderShell(t, store)
	s, dir := recorderSession(t, mgr)
	before := s.ScreenSnapshot(vtscreen.SnapshotOptions{Buffer: vtscreen.BufferActive})
	infoBefore := mgr.SessionInfo(s)
	for _, q := range []string{"", "?scrollback=true&format=vt", "?lines=5"} {
		getScreen(t, httpSrv, store.AuthToken(), s.ID, q)
	}
	time.Sleep(100 * time.Millisecond)
	if got := recorded(dir); got != "" {
		t.Fatalf("PTY input = %q after reading the screen", got)
	}
	if after := s.ScreenSnapshot(vtscreen.SnapshotOptions{Buffer: vtscreen.BufferActive}); !reflect.DeepEqual(before, after) {
		t.Fatalf("the session's screen changed: %+v -> %+v", before, after)
	}
	infoAfter := mgr.SessionInfo(s)
	if infoBefore.State != infoAfter.State || infoBefore.AgentState != infoAfter.AgentState || infoBefore.ExitCode != infoAfter.ExitCode {
		t.Fatalf("the session's state changed: %+v -> %+v", infoBefore, infoAfter)
	}
}
