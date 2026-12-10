// Tabghostty: tests for the kept resume flags (openspec/changes/resume-keep-flags
// design D3, spec agent-resume "Kept resume flags", "Dangerous permission flags
// need explicit opt-in", "Print runs are not resumed"). Not part of upstream
// webtabinal.
package resume

import (
	"slices"
	"strings"
	"testing"

	"github.com/sudabon/webtabinal/internal/config"
)

const flagsTestUUID = "0f1c2d3e-0000-4000-8000-000000000001"

func defaultAllow(t *testing.T) Allow {
	t.Helper()
	allow, problems := ParseAllow(config.DefaultKeepFlags())
	if len(problems) > 0 {
		t.Fatalf("ParseAllow(defaults) problems: %v", problems)
	}
	return allow
}

func allowOf(t *testing.T, entries ...string) Allow {
	t.Helper()
	allow, problems := ParseAllow(entries)
	if len(problems) > 0 {
		t.Fatalf("ParseAllow(%q) problems: %v", entries, problems)
	}
	return allow
}

func TestClaudeArgs(t *testing.T) {
	tests := []struct {
		name string
		argv []string
		want []string
		ok   bool
	}{
		{"bare name", []string{"claude", "--model", "opus"}, []string{"--model", "opus"}, true},
		{"absolute path", []string{"/opt/homebrew/bin/claude", "--model", "opus"}, []string{"--model", "opus"}, true},
		{"no arguments", []string{"claude"}, []string{}, true},
		{"through node", []string{"node", "/opt/homebrew/bin/claude", "--model", "opus"}, []string{"--model", "opus"}, true},
		{"through node by path", []string{"/usr/local/bin/node", "/opt/homebrew/bin/claude"}, []string{}, true},
		{"npx", []string{"npx", "claude", "--model", "opus"}, nil, false},
		{"sudo", []string{"sudo", "claude", "--model", "opus"}, nil, false},
		{"another program", []string{"claude-dev", "--model", "opus"}, nil, false},
		{"bun", []string{"bun", "/opt/homebrew/bin/claude", "--model", "opus"}, nil, false},
		{"node with an option first", []string{"node", "--inspect", "/opt/homebrew/bin/claude"}, nil, false},
		{"node alone", []string{"node"}, nil, false},
		{"a shell", []string{"-zsh"}, nil, false},
		{"empty", nil, nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ClaudeArgs(tc.argv)
			if ok != tc.ok || !slices.Equal(got, tc.want) {
				t.Fatalf("ClaudeArgs(%q) = %q, %v; want %q, %v", tc.argv, got, ok, tc.want, tc.ok)
			}
			if ok && len(got) > 0 {
				got[0] = "tampered"
				if slices.Contains(tc.argv, "tampered") {
					t.Fatal("ClaudeArgs shares storage with its input")
				}
			}
		})
	}
}

func TestParseAllow(t *testing.T) {
	allow, problems := ParseAllow([]string{"--model <value>", "--continue", "--add-dir <value>", "--model", "-m <value>", "--dangerously-skip-permissions"})
	if len(problems) != 3 {
		t.Fatalf("ParseAllow problems = %v, want 3 (--continue, the second --model, -m)", problems)
	}
	want := Allow{"--model": true, "--add-dir": true, "--dangerously-skip-permissions": false}
	if len(allow) != len(want) {
		t.Fatalf("ParseAllow = %v, want %v", allow, want)
	}
	for name, takesValue := range want {
		if got, ok := allow[name]; !ok || got != takesValue {
			t.Fatalf("ParseAllow = %v, want %v", allow, want)
		}
	}
	// The valid entries still apply.
	got := KeepFlags([]string{"--continue", "--model", "opus", "--add-dir", "/a"}, allow)
	if w := []string{"--model", "opus", "--add-dir", "/a"}; !slices.Equal(got, w) {
		t.Fatalf("KeepFlags = %q, want %q", got, w)
	}

	empty, problems := ParseAllow([]string{})
	if len(problems) != 0 || len(empty) != 0 {
		t.Fatalf("ParseAllow([]) = %v, %v; want an empty allow list", empty, problems)
	}
	none, _ := ParseAllow(nil)
	if len(none) != 0 {
		t.Fatalf("ParseAllow(nil) = %v, want an empty allow list", none)
	}
}

func TestKeepFlags(t *testing.T) {
	long := strings.Repeat("a", 256)
	tooLong := strings.Repeat("a", 257)
	tests := []struct {
		name  string
		args  []string
		allow []string // nil means the default allow list
		want  []string
	}{
		{"default allow list", []string{"--model", "opus", "--permission-mode", "plan", "--add-dir", "/Users/me/lib"}, nil,
			[]string{"--model", "opus", "--permission-mode", "plan", "--add-dir", "/Users/me/lib"}},
		{"attached value", []string{"--model=opus"}, nil, []string{"--model", "opus"}},
		{"attached value with an equals sign", []string{"--add-dir=/a=b"}, nil, []string{"--add-dir", "/a=b"}},
		{"continue dropped", []string{"--continue", "--model", "opus"}, nil, []string{"--model", "opus"}},
		{"resume and its value dropped", []string{"--resume", "9e8d7c6b-0000-4000-8000-000000000003", "--model", "opus"}, nil, []string{"--model", "opus"}},
		{"short options dropped", []string{"-c", "-r", "abc", "-m", "x", "--model", "opus"}, nil, []string{"--model", "opus"}},
		{"prompt dropped", []string{"--model", "opus", "fix the login bug"}, nil, []string{"--model", "opus"}},
		{"after the separator", []string{"--", "--model", "opus"}, nil, nil},
		{"before and after the separator", []string{"--model", "opus", "--", "--add-dir", "/a"}, nil, []string{"--model", "opus"}},
		{"flag outside the allow list", []string{"--verbose", "--model", "opus"}, nil, []string{"--model", "opus"}},
		{"variadic add-dir keeps the first", []string{"--add-dir", "/a", "/b"}, nil, []string{"--add-dir", "/a"}},
		{"add-dir twice", []string{"--add-dir", "/a", "--add-dir", "/b"}, nil, []string{"--add-dir", "/a", "--add-dir", "/b"}},
		{"value of 256 bytes", []string{"--model", long}, nil, []string{"--model", long}},
		{"value with spaces and non-ASCII", []string{"--add-dir", "/Users/me/my proj/日本語"}, nil, []string{"--add-dir", "/Users/me/my proj/日本語"}},
		{"empty value", []string{"--model", "", "--add-dir", "/a"}, nil, []string{"--add-dir", "/a"}},
		{"empty attached value", []string{"--model="}, nil, nil},
		{"value of 257 bytes", []string{"--model", tooLong}, nil, nil},
		{"value with a line feed", []string{"--model", "opus\nrm -rf /"}, nil, nil},
		{"value with DEL", []string{"--model", "op\x7fus"}, nil, nil},
		{"value with a C1 control", []string{"--model", "op\u0085us"}, nil, nil},
		{"value with invalid UTF-8", []string{"--model", "op\xffus"}, nil, nil},
		{"value starting with a dash", []string{"--model", "-opus"}, nil, nil},
		{"flag as value drops both", []string{"--model", "--verbose"}, nil, nil},
		{"value taken is not examined as a flag", []string{"--model", "--add-dir", "/a"}, nil, nil},
		{"trailing flag without value", []string{"--add-dir", "/a", "--model"}, nil, []string{"--add-dir", "/a"}},
		{"value-less flag written with a value", []string{"--verbose=1"}, []string{"--verbose"}, nil},
		{"value-less flag", []string{"--verbose", "--model", "opus"}, []string{"--verbose"}, []string{"--verbose"}},
		{"empty allow list", []string{"--model", "opus"}, []string{}, nil},
		{"no arguments", nil, nil, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			allow := defaultAllow(t)
			if tc.allow != nil {
				allow = allowOf(t, tc.allow...)
			}
			got := KeepFlags(tc.args, allow)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("KeepFlags(%q) = %q, want %q", tc.args, got, tc.want)
			}
			// Examining the result again with the same allow list changes
			// nothing (design D3): restore reads resume_flags the same way.
			if again := KeepFlags(got, allow); !slices.Equal(again, got) {
				t.Fatalf("KeepFlags is not idempotent: %q then %q", got, again)
			}
		})
	}
}

func TestKeepFlagsDoesNotShareStorage(t *testing.T) {
	args := []string{"--model", "opus"}
	got := KeepFlags(args, defaultAllow(t))
	got[1] = "tampered"
	if args[1] != "opus" {
		t.Fatal("KeepFlags shares storage with its input")
	}
}

func TestDangerousFlags(t *testing.T) {
	withSkip := []string{"--model <value>", "--permission-mode <value>", "--dangerously-skip-permissions"}
	tests := []struct {
		name  string
		args  []string
		allow []string // nil means the default allow list
		want  []string
	}{
		{"skip permissions not kept by default", []string{"--dangerously-skip-permissions", "--model", "opus"}, nil, []string{"--model", "opus"}},
		{"skip permissions listed", []string{"--dangerously-skip-permissions", "--model", "opus"}, []string{"--model <value>", "--dangerously-skip-permissions"},
			[]string{"--dangerously-skip-permissions", "--model", "opus"}},
		{"skip permissions with a value", []string{"--dangerously-skip-permissions=true"}, withSkip, nil},
		{"bypass mode not kept by default", []string{"--permission-mode", "bypassPermissions"}, nil, nil},
		{"bypass mode in upper case", []string{"--permission-mode", "BYPASSPERMISSIONS"}, nil, nil},
		{"bypass mode capitalised", []string{"--permission-mode", "BypassPermissions", "--model", "opus"}, nil, []string{"--model", "opus"}},
		{"bypass mode attached", []string{"--permission-mode=bypassPermissions"}, nil, nil},
		{"bypass mode listed", []string{"--permission-mode", "bypassPermissions"}, withSkip, []string{"--permission-mode", "bypassPermissions"}},
		{"bypass mode in upper case listed", []string{"--permission-mode", "BYPASSPERMISSIONS"}, withSkip, []string{"--permission-mode", "BYPASSPERMISSIONS"}},
		{"bypass mode attached listed", []string{"--permission-mode=bypassPermissions"}, withSkip, []string{"--permission-mode", "bypassPermissions"}},
		{"other modes kept", []string{"--permission-mode", "plan"}, nil, []string{"--permission-mode", "plan"}},
		{"auto mode kept", []string{"--permission-mode", "auto"}, nil, []string{"--permission-mode", "auto"}},
		{"skip permissions taken as a value", []string{"--model", "--dangerously-skip-permissions"}, withSkip, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			allow := defaultAllow(t)
			if tc.allow != nil {
				allow = allowOf(t, tc.allow...)
			}
			got := KeepFlags(tc.args, allow)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("KeepFlags(%q) = %q, want %q", tc.args, got, tc.want)
			}
			if again := KeepFlags(got, allow); !slices.Equal(again, got) {
				t.Fatalf("KeepFlags is not idempotent: %q then %q", got, again)
			}
		})
	}
}

func TestIsPrintRun(t *testing.T) {
	tests := []struct {
		args []string
		want bool
	}{
		{[]string{"-p", "summarize the diff"}, true},
		{[]string{"--print"}, true},
		{[]string{"--print", "--model", "opus"}, true},
		{[]string{"--print=x"}, true},
		{[]string{"-dp"}, true},
		{[]string{"--model", "opus", "-p"}, true},
		{[]string{"--", "-p"}, false},
		{[]string{"--model", "opus"}, false},
		{[]string{"-p is great"}, false},
		{[]string{"-d"}, false},
		{[]string{"-"}, false},
		{[]string{"-p1"}, false},
		{[]string{"--printer"}, false},
		{[]string{"print"}, false},
		{nil, false},
	}
	for _, tc := range tests {
		if got := IsPrintRun(tc.args); got != tc.want {
			t.Errorf("IsPrintRun(%q) = %v, want %v", tc.args, got, tc.want)
		}
	}
}

func TestFitsLine(t *testing.T) {
	argv := []string{"claude", "--resume", flagsTestUUID}
	// The length of the typed line with an empty value, so the value can be
	// sized to land exactly on the limit.
	base := len(Join(append(slices.Clone(argv), "--add-dir", "")))
	exact := []string{"--add-dir", strings.Repeat("a", config.MaxResumeCommandLen-base)}
	over := []string{"--add-dir", strings.Repeat("a", config.MaxResumeCommandLen-base+1)}

	if got := len(Join(append(slices.Clone(argv), exact...))); got != config.MaxResumeCommandLen {
		t.Fatalf("test setup: line is %d characters, want %d", got, config.MaxResumeCommandLen)
	}
	if !FitsLine(argv, exact) {
		t.Fatalf("FitsLine rejected a line of exactly %d characters", config.MaxResumeCommandLen)
	}
	if FitsLine(argv, over) {
		t.Fatalf("FitsLine accepted a line of %d characters", config.MaxResumeCommandLen+1)
	}
	if !FitsLine(argv, nil) {
		t.Fatal("FitsLine rejected argv with no flags")
	}
	// FitsLine must not write into argv's spare capacity.
	backing := make([]string, 3, 8)
	copy(backing, argv)
	FitsLine(backing, []string{"--model", "opus"})
	if extended := backing[:4]; extended[3] != "" {
		t.Fatalf("FitsLine wrote into argv's backing array: %q", extended)
	}
}

func TestFlagNames(t *testing.T) {
	got := FlagNames([]string{"--model", "opus", "--dangerously-skip-permissions", "--add-dir", "/Users/me/secret"})
	if want := []string{"--model", "--dangerously-skip-permissions", "--add-dir"}; !slices.Equal(got, want) {
		t.Fatalf("FlagNames = %q, want %q", got, want)
	}
	if got := FlagNames(nil); got != nil {
		t.Fatalf("FlagNames(nil) = %q, want nil", got)
	}
}
