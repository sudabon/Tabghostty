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

	env := shellEnv("session-id", osc.PaletteFor("dark"))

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

	env := shellEnv("new-session-id", osc.PaletteFor("dark"))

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

	env := shellEnv("session-id", osc.PaletteFor("dark"))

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

	env := shellEnv("session-id", osc.PaletteFor("dark"))

	if got, ok := envValue(env, "TERM_THEME"); !ok || got == "stale" {
		t.Fatalf("TERM_THEME = %q (present=%v), want the palette value", got, ok)
	}
	if _, ok := envValue(env, "LANG"); !ok {
		t.Fatal("LANG should be set from the detected locale")
	}
}
