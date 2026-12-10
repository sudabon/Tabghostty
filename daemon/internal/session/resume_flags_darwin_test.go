//go:build darwin

// Tabghostty: reading a real foreground process's arguments when a hook
// report is accepted (openspec/changes/resume-keep-flags design D2, D4, task
// 5.4). Not part of upstream webtabinal.
package session

import (
	"log"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sudabon/webtabinal/internal/agentdetect"
)

// A bash session runs a program named claude (bash itself, through a
// symbolic link) as `claude -c 'sleep 30; true' --model opus`. Once it is in
// the foreground, a hook report keeps --model opus from its real arguments;
// -c and the command string are dropped. The trailing `; true` keeps bash
// from replacing itself with sleep, so the foreground stays "claude".
func TestResumeHookForegroundArgvOfARealProcess(t *testing.T) {
	dir := t.TempDir()
	claude := filepath.Join(dir, "claude")
	if err := os.Symlink("/bin/bash", claude); err != nil {
		t.Fatal(err)
	}
	store := newManagerConfig(t, `{"shell":"/bin/bash","auth_token":"test"}`)
	logs := &lockedBuffer{}
	m := NewManager(store, log.New(logs, "", 0))
	t.Cleanup(m.Close)
	s, err := m.Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Write([]byte("'" + claude + "' -c 'sleep 30; true' --model opus\n")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Write([]byte{0x03}) })
	waitUntil(t, "claude in the foreground", func() bool {
		fg, err := agentdetect.ForegroundPID(s.PTY())
		if err != nil || fg <= 0 || fg == s.CmdProcessPID() {
			return false
		}
		argv, err := agentdetect.ProcessArgv(fg)
		return err == nil && len(argv) > 0 && filepath.Base(argv[0]) == "claude"
	})

	if err := m.ReportHookResume(s.ID, claudeHookReport(resumeUUID2)); err != nil {
		t.Fatalf("ReportHookResume: %v", err)
	}
	r, ok := m.ResumeRecord(s.ID)
	if !ok || !slices.Equal(r.Flags, []string{"--model", "opus"}) {
		t.Fatalf("record = %+v, want the kept flags --model opus", r)
	}
}

// With the shell itself in the foreground, the report is accepted with no
// kept flags.
func TestResumeHookForegroundArgvOfTheShell(t *testing.T) {
	store := newManagerConfig(t, `{"shell":"/bin/bash","auth_token":"test"}`)
	logs := &lockedBuffer{}
	m := NewManager(store, log.New(logs, "", 0))
	t.Cleanup(m.Close)
	s, err := m.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the shell in the foreground", func() bool {
		fg, err := agentdetect.ForegroundPID(s.PTY())
		return err == nil && fg == s.CmdProcessPID()
	})
	if err := m.ReportHookResume(s.ID, claudeHookReport(resumeUUID2)); err != nil {
		t.Fatalf("ReportHookResume: %v", err)
	}
	if r, ok := m.ResumeRecord(s.ID); !ok || r.Flags != nil {
		t.Fatalf("record = %+v, want a record with no flags", r)
	}
}
