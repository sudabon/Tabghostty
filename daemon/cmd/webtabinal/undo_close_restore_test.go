// Tabghostty: tests that a hidden session is not recorded for restore
// (openspec/changes/add-undo-close-tab task 5.1, design D1 and D12, spec
// undo-close-tab "Hidden sessions are not recorded for restore"). restore.go
// is unchanged: the recorder observes Manager.List, which leaves hidden
// sessions out. Not part of upstream webtabinal.
package main

import (
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sudabon/webtabinal/internal/restore"
	"github.com/sudabon/webtabinal/internal/session"
)

func observeLive(mgr *session.Manager) func() []restore.Observed {
	return func() []restore.Observed { return observedFrom(mgr.List(), mgr.ResumeRecord) }
}

func TestHiddenSessionIsNotObserved(t *testing.T) {
	mgr, _ := liveRestoreEnv(t, `{"enabled":true}`)
	keep, err := mgr.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	closed, err := mgr.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.Delete(closed.ID); err != nil {
		t.Fatal(err)
	}
	if !mgr.IsHidden(closed.ID) {
		t.Fatal("the closed session is not hidden")
	}

	observed := observeLive(mgr)()
	if len(observed) != 1 || observed[0].Cwd != keep.Info().Cwd {
		t.Fatalf("observed = %+v, want only the open tab", observed)
	}
}

func TestHiddenSessionLeavesTheSnapshotAtTheNextComparison(t *testing.T) {
	mgr, snapshotPath := liveRestoreEnv(t, `{"enabled":true}`)
	keep, err := mgr.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	closed, err := mgr.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rec := restore.StartRecorder(restore.RecorderOpts{
		Path:    snapshotPath,
		Observe: observeLive(mgr),
		Ticks:   make(chan time.Time),
	})
	defer rec.Stop()
	rec.Tick()
	if snap, err := restore.Load(snapshotPath); err != nil || len(snap.Sessions) != 2 {
		t.Fatalf("snapshot before the close = %+v (%v), want both tabs", snap.Sessions, err)
	}

	if err := mgr.Delete(closed.ID); err != nil {
		t.Fatal(err)
	}
	rec.Tick()

	snap, err := restore.Load(snapshotPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Sessions) != 1 || snap.Sessions[0].Cwd != keep.Info().Cwd {
		t.Fatalf("snapshot after the close = %+v, want only the open tab", snap.Sessions)
	}
}

// childPIDs lists the direct children of pid.
func childPIDs(t *testing.T, pid int) []int {
	t.Helper()
	out, _ := exec.Command("pgrep", "-P", strconv.Itoa(pid)).Output()
	var pids []int
	for _, field := range strings.Fields(string(out)) {
		if n, err := strconv.Atoi(field); err == nil {
			pids = append(pids, n)
		}
	}
	return pids
}

func processGone(pid int) bool {
	return syscall.Kill(pid, 0) == syscall.ESRCH
}

func TestDaemonStopDuringTheGracePeriod(t *testing.T) {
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
	shell := s.CmdProcessPID()
	agents := childPIDs(t, shell)
	if len(agents) == 0 {
		t.Fatal("found no claude process under the shell")
	}
	recorder := restore.StartRecorder(restore.RecorderOpts{
		Path:    snapshotPath,
		Observe: observeLive(mgr),
		Ticks:   make(chan time.Time),
	})
	recorder.Tick()
	if snap, err := restore.Load(snapshotPath); err != nil || len(snap.Sessions) != 1 || snap.Sessions[0].Agent != "claude" {
		t.Fatalf("snapshot before the close = %+v (%v), want the claude tab", snap.Sessions, err)
	}

	if err := mgr.Delete(s.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // well inside the grace period
	stopRestoreAndSessions(recorder, mgr)

	snap, err := restore.Load(snapshotPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Sessions) != 0 {
		t.Fatalf("snapshot written at shutdown = %+v, want no entry for the hidden tab", snap.Sessions)
	}
	if !processGone(shell) {
		t.Fatalf("the hidden session's shell (pid %d) survived the stop", shell)
	}
	deadline = time.Now().Add(5 * time.Second)
	for _, pid := range agents {
		for !processGone(pid) && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		if !processGone(pid) {
			t.Fatalf("the claude process (pid %d) survived the stop", pid)
		}
	}

	next := &fakeManager{}
	if got := runRestore(next, restoreConfig(), snapshotPath, "", nil); got != 0 || len(next.created) != 0 {
		t.Fatalf("next start restored %d tab(s) %+v, want none", got, next.created)
	}
}
