// Tabghostty: tests for reading the foreground Claude Code arguments when a
// hook report is accepted (openspec/changes/resume-keep-flags design D4, spec
// agent-resume "Reading the foreground Claude Code arguments", "Kept resume
// flags", "Print runs are not resumed"). Not part of upstream webtabinal.
package session

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sudabon/webtabinal/internal/osc"
)

// fakeForegroundArgv makes the manager read argv (or err) as the session's
// foreground process arguments, and counts the reads.
func fakeForegroundArgv(m *Manager, argv []string, err error) *atomic.Int32 {
	calls := &atomic.Int32{}
	m.SetForegroundArgvReader(func(*Session) ([]string, error) {
		calls.Add(1)
		return slices.Clone(argv), err
	})
	return calls
}

func claudeHookReport(id string) HookResumeReport {
	return HookResumeReport{
		Agent: "claude", Argv: []string{"claude", "--resume", id}, Cwd: "/Users/me/proj", Source: "hook:claude",
	}
}

func flagsManager(t *testing.T) (*Manager, *Session, *lockedBuffer) {
	t.Helper()
	m, logs := resumeManager(t)
	s, err := m.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return m, s, logs
}

func TestResumeHookKeepsFlags(t *testing.T) {
	tests := []struct {
		name string
		argv []string
		want []string
	}{
		{"model", []string{"claude", "--model", "opus"}, []string{"--model", "opus"}},
		{"default allow list", []string{"/Users/me/.local/bin/claude", "--model", "opus", "--permission-mode", "plan", "--add-dir", "/Users/me/lib"},
			[]string{"--model", "opus", "--permission-mode", "plan", "--add-dir", "/Users/me/lib"}},
		{"through node", []string{"node", "/opt/homebrew/bin/claude", "--model", "opus"}, []string{"--model", "opus"}},
		{"continue dropped", []string{"claude", "--continue", "--model", "opus"}, []string{"--model", "opus"}},
		{"resume of another conversation dropped", []string{"claude", "--resume", "9e8d7c6b-0000-4000-8000-000000000003", "--model", "opus"}, []string{"--model", "opus"}},
		{"prompt dropped", []string{"claude", "--model", "opus", "fix the login bug"}, []string{"--model", "opus"}},
		{"skip permissions not kept by default", []string{"claude", "--dangerously-skip-permissions", "--model", "opus"}, []string{"--model", "opus"}},
		{"after the separator", []string{"claude", "--", "--model", "opus"}, nil},
		{"print flag after the separator", []string{"claude", "--", "-p"}, nil},
		{"no flags", []string{"claude"}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, s, logs := flagsManager(t)
			calls := fakeForegroundArgv(m, tc.argv, nil)
			if err := m.ReportHookResume(s.ID, claudeHookReport(resumeUUID2)); err != nil {
				t.Fatalf("ReportHookResume: %v", err)
			}
			if calls.Load() != 1 {
				t.Fatalf("arguments read %d times, want once", calls.Load())
			}
			r, ok := m.ResumeRecord(s.ID)
			if !ok || strings.Join(r.Argv, " ") != "claude --resume "+resumeUUID2 {
				t.Fatalf("record = %+v, want claude --resume %s", r, resumeUUID2)
			}
			if !slices.Equal(r.Flags, tc.want) {
				t.Fatalf("record flags = %q, want %q", r.Flags, tc.want)
			}
			out := logs.String()
			if !strings.Contains(out, `hook "claude"): accepted`) {
				t.Fatalf("log %q, want the acceptance logged", out)
			}
			for _, secret := range []string{"opus", "plan", "/Users/me/lib", "fix the login", "9e8d7c6b", resumeUUID2} {
				if strings.Contains(out, secret) {
					t.Fatalf("log holds %q:\n%s", secret, out)
				}
			}
		})
	}
}

func TestResumeHookFlagsNamesAreLogged(t *testing.T) {
	m, s, logs := flagsManager(t)
	fakeForegroundArgv(m, []string{"claude", "--model", "opus", "--add-dir", "/Users/me/secret-project"}, nil)
	if err := m.ReportHookResume(s.ID, claudeHookReport(resumeUUID2)); err != nil {
		t.Fatal(err)
	}
	out := logs.String()
	if !strings.Contains(out, "--model") || !strings.Contains(out, "--add-dir") {
		t.Fatalf("log %q, want the kept flag names", out)
	}
	if strings.Contains(out, "secret-project") || strings.Contains(out, "opus") {
		t.Fatalf("log holds a flag value:\n%s", out)
	}
}

func TestPrintRunIsRejected(t *testing.T) {
	for name, argv := range map[string][]string{
		"short form": {"claude", "-p", "summarize the diff"},
		"long form":  {"claude", "--print", "--model", "opus"},
		"cluster":    {"claude", "-dp", "summarize the diff"},
	} {
		t.Run(name, func(t *testing.T) {
			m, s, logs := flagsManager(t)

			// No record yet: none is created and resumable stays false.
			fakeForegroundArgv(m, argv, nil)
			err := m.ReportHookResume(s.ID, claudeHookReport(resumeUUID2))
			var rejected *ResumeRejectedError
			if !errors.As(err, &rejected) {
				t.Fatalf("ReportHookResume = %v, want a rejection", err)
			}
			if _, ok := m.ResumeRecord(s.ID); ok || m.SessionInfo(s).Resumable {
				t.Fatal("a print run left a record")
			}

			// An earlier record, flags included, stays.
			fakeForegroundArgv(m, []string{"claude", "--model", "sonnet"}, nil)
			if err := m.ReportHookResume(s.ID, claudeHookReport(resumeUUID2)); err != nil {
				t.Fatal(err)
			}
			fakeForegroundArgv(m, argv, nil)
			if err := m.ReportHookResume(s.ID, claudeHookReport(resumeUUID)); !errors.As(err, &rejected) {
				t.Fatalf("ReportHookResume = %v, want a rejection", err)
			}
			r, ok := m.ResumeRecord(s.ID)
			if !ok || r.Argv[2] != resumeUUID2 || !slices.Equal(r.Flags, []string{"--model", "sonnet"}) {
				t.Fatalf("record = %+v, want the earlier record kept", r)
			}
			if !m.SessionInfo(s).Resumable {
				t.Fatal("resumable changed")
			}

			out := logs.String()
			if !strings.Contains(out, "session "+s.ID) || !strings.Contains(out, "print run") {
				t.Fatalf("log %q, want the print run logged with the session", out)
			}
			if strings.Contains(rejected.Reason, "summarize") || strings.Contains(rejected.Reason, resumeUUID) {
				t.Fatalf("rejection reason %q quotes the arguments", rejected.Reason)
			}
			for _, secret := range []string{"summarize", "opus", "sonnet", resumeUUID, resumeUUID2} {
				if strings.Contains(out, secret) {
					t.Fatalf("log holds %q:\n%s", secret, out)
				}
			}
		})
	}
}

func TestResumeHookFlagsEmptyWhenNotReadable(t *testing.T) {
	tests := []struct {
		name string
		argv []string
		err  error
		why  string
	}{
		{"read failed", nil, errors.New("no such process"), "could not be read"},
		{"foreground is the shell", nil, errForegroundIsShell, "the foreground is the shell"},
		{"npx", []string{"npx", "claude", "--model", "opus"}, nil, "the foreground is not claude"},
		{"sudo", []string{"sudo", "claude", "-p", "x"}, nil, "the foreground is not claude"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, s, logs := flagsManager(t)
			fakeForegroundArgv(m, tc.argv, tc.err)
			if err := m.ReportHookResume(s.ID, claudeHookReport(resumeUUID2)); err != nil {
				t.Fatalf("ReportHookResume = %v, want the report accepted", err)
			}
			r, ok := m.ResumeRecord(s.ID)
			if !ok || r.Flags != nil {
				t.Fatalf("record = %+v, %v; want a record with no flags", r, ok)
			}
			if out := logs.String(); !strings.Contains(out, tc.why) || strings.Contains(out, "no such process") {
				t.Fatalf("log %q, want only the reason %q", out, tc.why)
			}
		})
	}
}

func TestResumeHookFlagsNotReadForOtherAgents(t *testing.T) {
	m, s, _ := flagsManager(t)
	calls := fakeForegroundArgv(m, []string{"claude", "--model", "opus"}, nil)
	if err := m.ReportHookResume(s.ID, HookResumeReport{
		Agent: "codex", Argv: []string{"codex", "resume", resumeUUID2}, Cwd: "/Users/me/proj", Source: "hook:codex",
	}); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Fatalf("arguments read %d times for a codex report, want none", calls.Load())
	}
	if r, _ := m.ResumeRecord(s.ID); r.Flags != nil {
		t.Fatalf("codex record flags = %q, want none", r.Flags)
	}
}

func TestResumeHookFlagsInsideArgvStillRejected(t *testing.T) {
	m, s, _ := flagsManager(t)
	calls := fakeForegroundArgv(m, []string{"claude", "--model", "opus"}, nil)
	rep := claudeHookReport(resumeUUID2)
	rep.Argv = append(rep.Argv, "--model", "opus")
	var rejected *ResumeRejectedError
	if err := m.ReportHookResume(s.ID, rep); !errors.As(err, &rejected) {
		t.Fatalf("ReportHookResume = %v, want a rejection by the trust rules", err)
	}
	if calls.Load() != 0 {
		t.Fatal("arguments were read for a report that fails the trust rules")
	}
	if _, ok := m.ResumeRecord(s.ID); ok {
		t.Fatal("a rejected report left a record")
	}
}

func TestResumeHookFlagsLineTooLong(t *testing.T) {
	m, s, logs := flagsManager(t)
	long := "/" + strings.Repeat("a", 255)
	fakeForegroundArgv(m, []string{"claude", "--add-dir", long, "--add-dir", long}, nil)
	if err := m.ReportHookResume(s.ID, claudeHookReport(resumeUUID2)); err != nil {
		t.Fatalf("ReportHookResume = %v, want the report accepted", err)
	}
	r, ok := m.ResumeRecord(s.ID)
	if !ok || r.Flags != nil {
		t.Fatalf("record = %+v, want it accepted with no flags", r)
	}
	if !strings.Contains(logs.String(), "longer than 512") {
		t.Fatalf("log %q, want the reason", logs.String())
	}
}

func TestResumeHookFlagsFollowTheConfig(t *testing.T) {
	m, s, _ := flagsManager(t)
	fakeForegroundArgv(m, []string{"claude", "--model", "opus", "--add-dir", "/a", "--dangerously-skip-permissions"}, nil)

	if _, err := m.cfg.Patch(map[string]any{"restore": map[string]any{"keep_flags": []any{"--add-dir <value>", "--dangerously-skip-permissions"}}}); err != nil {
		t.Fatal(err)
	}
	if err := m.ReportHookResume(s.ID, claudeHookReport(resumeUUID2)); err != nil {
		t.Fatal(err)
	}
	if r, _ := m.ResumeRecord(s.ID); !slices.Equal(r.Flags, []string{"--add-dir", "/a", "--dangerously-skip-permissions"}) {
		t.Fatalf("flags = %q, want the patched allow list in effect", r.Flags)
	}

	if _, err := m.cfg.Patch(map[string]any{"restore": map[string]any{"keep_flags": []any{}}}); err != nil {
		t.Fatal(err)
	}
	if err := m.ReportHookResume(s.ID, claudeHookReport(resumeUUID2)); err != nil {
		t.Fatal(err)
	}
	if r, _ := m.ResumeRecord(s.ID); r.Flags != nil {
		t.Fatalf("flags = %q, want none with an empty allow list", r.Flags)
	}
}

// agent-resume「Kept resume flags stay private」, scenario "Command line typed
// in the shell": the command line the shell reports stays in command exactly
// as before, and nothing else in the listing carries a kept value.
func TestResumeHookFlagsLeaveTheCommandLineAsIs(t *testing.T) {
	m, s, logs := flagsManager(t)
	// The shell reports the command line it starts (shell integration).
	s.applyEvent(osc.Event{Kind: osc.EventCmdStart, Command: "claude --model sonnet"})
	fakeForegroundArgv(m, []string{"claude", "--model", "sonnet"}, nil)
	if err := m.ReportHookResume(s.ID, claudeHookReport(resumeUUID2)); err != nil {
		t.Fatal(err)
	}
	if r, _ := m.ResumeRecord(s.ID); !slices.Equal(r.Flags, []string{"--model", "sonnet"}) {
		t.Fatalf("flags = %q, want --model sonnet", r.Flags)
	}

	info := m.SessionInfo(s)
	if info.Command != "claude --model sonnet" || !info.Resumable {
		t.Fatalf("info = %+v, want the typed command line and resumable", info)
	}
	info.Command = ""
	raw, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "sonnet") {
		t.Fatalf("a field other than command carries the kept value: %s", raw)
	}
	if strings.Contains(logs.String(), "sonnet") {
		t.Fatalf("log holds the kept value:\n%s", logs.String())
	}
}
