// Tabghostty: tests for the shutdown order runServe relies on
// (openspec/changes/add-precise-agent-resume design D14, spec session-restore
// "Recording resume commands" — "Shutdown keeps the record"). Not part of
// upstream webtabinal.
package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sudabon/webtabinal/internal/restore"
	"github.com/sudabon/webtabinal/internal/session"
)

type callRecorder struct{ calls *[]string }

func (c callRecorder) Stop()  { *c.calls = append(*c.calls, "recorder.Stop") }
func (c callRecorder) Close() { *c.calls = append(*c.calls, "manager.Close") }

func TestShutdownStopsTheRecorderBeforeTheSessions(t *testing.T) {
	var calls []string
	stopRestoreAndSessions(callRecorder{&calls}, callRecorder{&calls})
	if want := []string{"recorder.Stop", "manager.Close"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}

// runServe can return before the recorder exists; the sessions still close.
func TestShutdownWithoutARecorderStillClosesTheSessions(t *testing.T) {
	var calls []string
	stopRestoreAndSessions(nil, callRecorder{&calls})
	var notStarted *restore.Recorder
	stopRestoreAndSessions(notStarted, callRecorder{&calls})
	if want := []string{"manager.Close", "manager.Close"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}

// fakeClaude builds a program named claude that only sleeps, so a session
// running it is detected as Claude Code without starting the real thing. (A
// copied system binary will not run, and a script shows as its interpreter.)
func fakeClaude(t *testing.T) string {
	t.Helper()
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skipf("go is not available: %v", err)
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	prog := "package main\n\nimport \"time\"\n\nfunc main() { time.Sleep(30 * time.Second) }\n"
	if err := os.WriteFile(src, []byte(prog), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "claude")
	cmd := exec.Command(goTool, "build", "-o", path, src)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOFLAGS=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return path
}

// With a real manager and recorder: a hook record taken after the last
// periodic comparison is still in the snapshot written at shutdown, because
// the final comparison runs while the sessions are alive.
func TestShutdownKeepsTheResumeRecord(t *testing.T) {
	mgr, snapshotPath := liveRestoreEnv(t, `{"enabled":true}`)
	claude := fakeClaude(t)
	s, err := mgr.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Write([]byte("'" + claude + "' 30\n")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for mgr.SessionInfo(s).Agent != "claude" && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if mgr.SessionInfo(s).Agent != "claude" {
		t.Fatalf("agent = %q, want claude detected", mgr.SessionInfo(s).Agent)
	}
	if err := mgr.ReportHookResume(s.ID, session.HookResumeReport{
		Agent: "claude", Argv: []string{"claude", "--resume", runUUID}, Source: "hook:claude",
	}); err != nil {
		t.Fatal(err)
	}
	// No tick ever fires: only the final comparison at Stop writes.
	recorder := restore.StartRecorder(restore.RecorderOpts{
		Path:      snapshotPath,
		Observe:   func() []restore.Observed { return observedFrom(mgr.List(), mgr.ResumeRecord) },
		Overrides: func() map[string]string { return nil },
		Ticks:     make(chan time.Time),
	})

	stopRestoreAndSessions(recorder, mgr)

	snap, err := restore.Load(snapshotPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Sessions) != 1 {
		t.Fatalf("snapshot = %+v, want the claude tab", snap.Sessions)
	}
	e := snap.Sessions[0]
	if e.Kind != restore.KindAgent || strings.Join(e.Argv, " ") != "claude --resume "+runUUID || e.ResumeSource != "hook:claude" {
		t.Fatalf("entry = %+v, want the hook record", e)
	}
}
