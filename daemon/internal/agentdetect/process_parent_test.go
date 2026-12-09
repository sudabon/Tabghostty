//go:build unix

// Tabghostty: tests for ParentPID (openspec/changes/add-precise-agent-resume
// design D6). Not part of upstream webtabinal.
package agentdetect

import (
	"os"
	"testing"
)

func TestParentPIDOfThisProcess(t *testing.T) {
	got, err := ParentPID(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if got != os.Getppid() {
		t.Fatalf("ParentPID = %d, want %d", got, os.Getppid())
	}
}

func TestParentPIDOfMissingProcess(t *testing.T) {
	if _, err := ParentPID(2147483646); err == nil {
		t.Fatal("ParentPID of a missing process returned no error")
	}
	if _, err := ParentPID(0); err == nil {
		t.Fatal("ParentPID(0) returned no error")
	}
}
