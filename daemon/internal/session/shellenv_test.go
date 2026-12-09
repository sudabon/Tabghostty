package session

import (
	"strings"
	"testing"

	"github.com/sudabon/webtabinal/internal/osc"
)

func envValue(env []string, key string) (string, bool) {
	prefix := key + "="
	for i := len(env) - 1; i >= 0; i-- {
		if strings.HasPrefix(env[i], prefix) {
			return strings.TrimPrefix(env[i], prefix), true
		}
	}
	return "", false
}

// A terminal emulator whose shell integration exports PROMPT_COMMAND would
// otherwise hand Tabghostty sessions a hook whose defining function is never
// sourced, producing `command not found` on every prompt.
func TestShellEnvDropsInheritedPromptCommand(t *testing.T) {
	t.Setenv("PROMPT_COMMAND", "_cmux_prompt_command")

	env := shellEnv("session-id", osc.PaletteFor("dark"), "")

	if got, ok := envValue(env, "PROMPT_COMMAND"); ok {
		t.Fatalf("PROMPT_COMMAND = %q, want it dropped", got)
	}
}

func TestShellEnvDropsAllInheritedWebTabinalAndTabghosttyVars(t *testing.T) {
	t.Setenv("WEBTABINAL_SESSION_ID", "wt-1")
	t.Setenv("WEBTABINAL_INJECTION", "1")
	t.Setenv("WEBTABINAL_INTEGRATION_PATH", "/tmp/wt-integration.zsh")
	t.Setenv("TABGHOSTTY_SESSION_ID", "old-session")
	t.Setenv("TABGHOSTTY_INTEGRATION_LOADED", "1")
	t.Setenv("TABGHOSTTY_INJECTION", "1")
	t.Setenv("TABGHOSTTY_ZSHRC_LOADED", "1")
	t.Setenv("TABGHOSTTY_BASHRC_LOADED", "1")
	t.Setenv("TABGHOSTTY_INSTALL_DIR", "/tmp/apps")

	env := shellEnv("new-session-id", osc.PaletteFor("dark"), "")

	for _, key := range []string{
		"WEBTABINAL_SESSION_ID",
		"WEBTABINAL_INJECTION",
		"WEBTABINAL_INTEGRATION_PATH",
		"TABGHOSTTY_INTEGRATION_LOADED",
		"TABGHOSTTY_INJECTION",
		"TABGHOSTTY_ZSHRC_LOADED",
		"TABGHOSTTY_BASHRC_LOADED",
		"TABGHOSTTY_INSTALL_DIR",
	} {
		if got, ok := envValue(env, key); ok {
			t.Fatalf("%s = %q, want it dropped", key, got)
		}
	}
	if got, ok := envValue(env, "TABGHOSTTY_SESSION_ID"); !ok || got != "new-session-id" {
		t.Fatalf("TABGHOSTTY_SESSION_ID = %q (present=%v), want %q", got, ok, "new-session-id")
	}
}

func TestShellEnvPreservesUnrelatedEnvironment(t *testing.T) {
	t.Setenv("PROMPT_COMMAND", "_cmux_prompt_command")
	t.Setenv("SHELLENV_PROBE", "keep-me")
	t.Setenv("PATH", "/usr/bin:/bin")

	env := shellEnv("session-id", osc.PaletteFor("dark"), "")

	if got, ok := envValue(env, "SHELLENV_PROBE"); !ok || got != "keep-me" {
		t.Fatalf("unrelated variable = %q (present=%v), want %q", got, ok, "keep-me")
	}
	if got, ok := envValue(env, "PATH"); !ok || got != "/usr/bin:/bin" {
		t.Fatalf("PATH = %q (present=%v), want it preserved", got, ok)
	}
	if got, ok := envValue(env, "TABGHOSTTY_SESSION_ID"); !ok || got != "session-id" {
		t.Fatalf("TABGHOSTTY_SESSION_ID = %q (present=%v), want %q", got, ok, "session-id")
	}
	if got, ok := envValue(env, "TERM"); !ok || got != "xterm-256color" {
		t.Fatalf("TERM = %q (present=%v), want xterm-256color", got, ok)
	}
}

// Theme and locale handling must keep working alongside the new filter.
func TestShellEnvStillAppliesThemeAndLocale(t *testing.T) {
	t.Setenv("PROMPT_COMMAND", "_cmux_prompt_command")
	t.Setenv("TERM_THEME", "stale")

	env := shellEnv("session-id", osc.PaletteFor("dark"), "")

	if got, ok := envValue(env, "TERM_THEME"); !ok || got == "stale" {
		t.Fatalf("TERM_THEME = %q (present=%v), want the palette value", got, ok)
	}
	if _, ok := envValue(env, "LANG"); !ok {
		t.Fatal("LANG should be set from the detected locale")
	}
}

// Tabghostty: add-precise-agent-resume — agent-resume「Program resume token」
// and bundled-daemon「Standalone runtime identity」(design D3).

func countEnv(env []string, key string) int {
	n := 0
	for _, e := range env {
		if strings.HasPrefix(e, key+"=") {
			n++
		}
	}
	return n
}

func isBase64URL43(s string) bool {
	if len(s) != 43 {
		return false
	}
	for _, c := range s {
		if !('A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func TestResumeTokenIsBase64URL(t *testing.T) {
	a, b := newResumeToken(), newResumeToken()
	if !isBase64URL43(a) || !isBase64URL43(b) {
		t.Fatalf("tokens %q, %q, want 43 characters of A-Z a-z 0-9 _ -", a, b)
	}
	if a == b {
		t.Fatal("two tokens are equal")
	}
}

func TestShellEnvExportsTheSessionTokenOnce(t *testing.T) {
	t.Setenv("OSC7577_TOKEN", "parent-token")

	env := shellEnv("session-id", osc.PaletteFor("dark"), "session-token")

	if n := countEnv(env, "OSC7577_TOKEN"); n != 1 {
		t.Fatalf("OSC7577_TOKEN appears %d times, want once", n)
	}
	if got, _ := envValue(env, "OSC7577_TOKEN"); got != "session-token" {
		t.Fatalf("OSC7577_TOKEN = %q, want the session's token", got)
	}
}

func TestShellEnvWithoutTokenDropsTheInheritedOne(t *testing.T) {
	t.Setenv("OSC7577_TOKEN", "parent-token")

	env := shellEnv("session-id", osc.PaletteFor("dark"), "")

	if got, ok := envValue(env, "OSC7577_TOKEN"); ok {
		t.Fatalf("OSC7577_TOKEN = %q, want it absent", got)
	}
}

// Only the exact name is dropped; a variable that merely starts with it is
// someone else's.
func TestShellEnvKeepsLookalikeTokenNames(t *testing.T) {
	t.Setenv("OSC7577_TOKEN_EXTRA", "keep")

	env := shellEnv("session-id", osc.PaletteFor("dark"), "")

	if got, ok := envValue(env, "OSC7577_TOKEN_EXTRA"); !ok || got != "keep" {
		t.Fatalf("OSC7577_TOKEN_EXTRA = %q (present=%v), want it kept", got, ok)
	}
}

func createTokenSession(t *testing.T) *Session {
	t.Helper()
	s, err := Create(CreateOpts{Shell: "/bin/sh", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestCreatedSessionsGetTheirOwnToken(t *testing.T) {
	t.Setenv("OSC7577_TOKEN", "parent-token")

	a, b := createTokenSession(t), createTokenSession(t)

	for _, s := range []*Session{a, b} {
		if !isBase64URL43(s.resumeToken) {
			t.Fatalf("token %q, want 43 characters of base64url", s.resumeToken)
		}
		if n := countEnv(s.cmd.Env, "OSC7577_TOKEN"); n != 1 {
			t.Fatalf("shell environment has %d OSC7577_TOKEN, want 1", n)
		}
		if got, _ := envValue(s.cmd.Env, "OSC7577_TOKEN"); got != s.resumeToken || got == "parent-token" {
			t.Fatalf("shell OSC7577_TOKEN = %q, want the session's own token", got)
		}
	}
	if a.resumeToken == b.resumeToken {
		t.Fatal("two sessions share a token")
	}
}

func TestRootDaemonExportsNoToken(t *testing.T) {
	t.Setenv("OSC7577_TOKEN", "parent-token")
	orig := geteuid
	geteuid = func() int { return 0 }
	t.Cleanup(func() { geteuid = orig })

	s := createTokenSession(t)

	if s.resumeToken != "" {
		t.Fatalf("token = %q, want none when running as root", s.resumeToken)
	}
	if got, ok := envValue(s.cmd.Env, "OSC7577_TOKEN"); ok {
		t.Fatalf("shell OSC7577_TOKEN = %q, want it absent", got)
	}
}
