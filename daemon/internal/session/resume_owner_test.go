// Tabghostty: tests for agent-resume "Program resume report ownership"
// (openspec/changes/add-precise-agent-resume design D6). Not part of upstream
// webtabinal.
package session

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

// startProcessTree starts "shell" -> sh -> sleep and returns the three pids.
func startProcessTree(t *testing.T) (shell, child, grandchild int) {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", `/bin/sh -c 'echo $$; sleep 30 & echo $!; wait'; :`)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	r := bufio.NewReader(out)
	read := func() int {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		pid, err := strconv.Atoi(strings.TrimSpace(line))
		if err != nil {
			t.Fatal(err)
		}
		return pid
	}
	child = read()
	grandchild = read()
	t.Cleanup(func() {
		if p, err := os.FindProcess(grandchild); err == nil {
			_ = p.Kill()
		}
	})
	return cmd.Process.Pid, child, grandchild
}

func TestDescendantWithRealProcesses(t *testing.T) {
	shell, child, grandchild := startProcessTree(t)

	if !isDescendant(shell, child) {
		t.Fatal("the shell's child is not a descendant")
	}
	if !isDescendant(shell, grandchild) {
		t.Fatal("the shell's grandchild is not a descendant")
	}
	if isDescendant(shell, shell) {
		t.Fatal("the shell itself counted as a descendant")
	}
	if isDescendant(shell, os.Getpid()) || isDescendant(shell, os.Getppid()) {
		t.Fatal("a process outside the shell's tree counted as a descendant")
	}
	if isDescendant(shell, 2147483646) {
		t.Fatal("a missing process counted as a descendant")
	}
	if isDescendant(0, grandchild) {
		t.Fatal("a session without a shell has descendants")
	}
}

func TestDescendantStopsAfter64Steps(t *testing.T) {
	// A chain 1000 -> 999 -> ... where the shell is n steps above 1000.
	chain := func(pid int) (int, error) {
		if pid <= 1 {
			return 0, errors.New("no parent")
		}
		return pid - 1, nil
	}
	if !descends(1000-64, 1000, chain) {
		t.Fatal("a shell 64 steps up was not found")
	}
	if descends(1000-65, 1000, chain) {
		t.Fatal("a shell 65 steps up was found")
	}
	loop := func(pid int) (int, error) { return pid, nil }
	if descends(1, 5, loop) {
		t.Fatal("a parent loop counted as a descendant")
	}
}
