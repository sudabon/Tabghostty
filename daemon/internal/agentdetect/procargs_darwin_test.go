//go:build darwin

// Tabghostty: tests for reading a live process's arguments with
// KERN_PROCARGS2 (openspec/changes/resume-keep-flags design D2). Not part of
// upstream webtabinal.
package agentdetect

import (
	"os/exec"
	"slices"
	"testing"
)

func TestProcessArgvOfChild(t *testing.T) {
	cmd := exec.Command("/bin/sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	got, err := ProcessArgv(cmd.Process.Pid)
	if err != nil {
		t.Fatalf("ProcessArgv: %v", err)
	}
	if want := []string{"/bin/sleep", "30"}; !slices.Equal(got, want) {
		t.Fatalf("ProcessArgv = %q, want %q", got, want)
	}
}

func TestProcessArgvOfExitedProcess(t *testing.T) {
	cmd := exec.Command("/usr/bin/true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if got, err := ProcessArgv(cmd.Process.Pid); err == nil {
		t.Fatalf("ProcessArgv of an exited process = %q, want an error", got)
	}
	if got, err := ProcessArgv(0); err == nil {
		t.Fatalf("ProcessArgv(0) = %q, want an error", got)
	}
}
