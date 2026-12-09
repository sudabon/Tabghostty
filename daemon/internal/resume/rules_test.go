// Tabghostty: tests for agent-resume "Resume trust rules" and "User resume
// trust configuration" (openspec/changes/add-precise-agent-resume design D12).
// Not part of upstream webtabinal.
package resume

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sudabon/webtabinal/internal/config"
)

const (
	uuidA = "0f1c2d3e-0000-4000-8000-000000000001"
	uuidB = "9e8d7c6b-0000-4000-8000-000000000003"
)

// fakeEnv resolves ~ to /Users/me and treats only the listed paths as files.
func fakeEnv(files ...string) Env {
	set := map[string]bool{}
	for _, f := range files {
		set[f] = true
	}
	return Env{
		FileExists: func(p string) bool { return set[p] },
		HomeDir:    func() (string, error) { return "/Users/me", nil },
	}
}

func split(s string) []string { return strings.Fields(s) }

func TestRuleBuiltins(t *testing.T) {
	rules, problems := BuildRules(config.RestoreConfig{})
	if len(problems) != 0 {
		t.Fatalf("problems = %v, want none", problems)
	}
	for _, tc := range []struct{ argv, rule string }{
		{"claude --resume " + uuidA, "claude"},
		{"codex resume " + uuidA, "codex"},
		{"pi --session " + uuidA, "pi"},
		{"/opt/homebrew/bin/claude --resume " + uuidA, "claude"},
		{"claude --resume 0F1C2D3E-0000-4000-8000-00000000000A", "claude"},
	} {
		name, err := rules.Match(split(tc.argv), "/Users/me/proj", fakeEnv())
		if err != nil || name != tc.rule {
			t.Errorf("Match(%q) = %q, %v; want %q", tc.argv, name, err, tc.rule)
		}
	}
}

func TestRuleRejects(t *testing.T) {
	rules, _ := BuildRules(config.RestoreConfig{})
	for _, argv := range [][]string{
		split("claude --resume " + uuidA + " --model opus"),
		split("claude --resume " + uuidA + " --dangerously-skip-permissions"),
		split("claude --resume"),
		split("claude --continue"),
		split("claude --resume latest"),
		split("claude --resume 0f1c2d3e00004000800000000000000"),
		split("claude --resume 0f1c2d3e-0000-4000-8000-00000000000g"),
		split("claude --resume " + uuidA[:len(uuidA)-1]),
		split("bin/claude --resume " + uuidA),
		split("./claude --resume " + uuidA),
		split("claude-dev --resume " + uuidA),
		split("/opt/bin/claude-dev --resume " + uuidA),
		split("codex --resume " + uuidA),
		{"/opt/claude/", "--resume", uuidA},
		{},
		nil,
	} {
		if name, err := rules.Match(argv, "/Users/me/proj", fakeEnv()); err == nil {
			t.Errorf("Match(%q) matched %q, want no match", argv, name)
		}
	}
}

func TestRuleMismatchReasonDoesNotQuoteArgv(t *testing.T) {
	rules, _ := BuildRules(config.RestoreConfig{})
	for _, argv := range [][]string{
		split("claude --resume " + uuidA + " --model opus"),
		{"claude", "--resume", uuidA + "\n"},
		{"claude", "--resume", strings.Repeat("x", 600)},
	} {
		_, err := rules.Match(argv, "/Users/me/proj", fakeEnv())
		if err == nil {
			t.Fatalf("Match(%q) matched, want no match", argv)
		}
		for _, word := range argv {
			if len(word) > 3 && strings.Contains(err.Error(), word) {
				t.Fatalf("reason %q quotes argv element %q", err, word)
			}
		}
	}
}

func TestRulePathPlaceholder(t *testing.T) {
	rules, _ := BuildRules(config.RestoreConfig{Trust: map[string]config.TrustRule{
		"nvim": {Command: []string{"nvim", "-S", "<path>"}},
	}})
	env := fakeEnv("/Users/me/src/app/Session.vim")
	if name, err := rules.Match(split("nvim -S /Users/me/src/app/Session.vim"), "/Users/me/src/app", env); err != nil || name != "nvim" {
		t.Fatalf("existing file: %q, %v; want nvim", name, err)
	}
	for _, argv := range []string{
		"nvim -S /Users/me/src/app/Missing.vim",
		"nvim -S src/app/Session.vim",
		"nvim -S",
	} {
		if _, err := rules.Match(split(argv), "/Users/me/src/app", env); err == nil {
			t.Errorf("Match(%q) matched, want no match", argv)
		}
	}
}

// The default file check follows the real filesystem and refuses a directory.
func TestRulePathPlaceholderUsesTheFilesystem(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "Session.vim")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	rules, _ := BuildRules(config.RestoreConfig{Trust: map[string]config.TrustRule{
		"nvim": {Command: []string{"nvim", "-S", "<path>"}},
	}})
	if _, err := rules.Match([]string{"nvim", "-S", file}, dir, Env{}); err != nil {
		t.Fatalf("existing file: %v", err)
	}
	if _, err := rules.Match([]string{"nvim", "-S", dir}, dir, Env{}); err == nil {
		t.Fatal("a directory matched <path>")
	}
	if _, err := rules.Match([]string{"nvim", "-S", filepath.Join(dir, "missing")}, dir, Env{}); err == nil {
		t.Fatal("a missing file matched <path>")
	}
}

func TestRuleIDPlaceholder(t *testing.T) {
	rules, _ := BuildRules(config.RestoreConfig{Trust: map[string]config.TrustRule{
		"tool": {Command: []string{"tool", "--id", "<id>"}},
	}})
	for id, want := range map[string]bool{
		"abc":                       true,
		"A-Z_a.z-0.9":               true,
		strings.Repeat("a", 128):    true,
		strings.Repeat("a", 129):    false,
		"":                          false,
		"a/b":                       false,
		"a b":                       false,
		"a;b":                       false,
		"日本":                        false,
		"$(id)":                     false,
		"0f1c2d3e-0000-4000-8000-1": true,
	} {
		_, err := rules.Match([]string{"tool", "--id", id}, "/Users/me", fakeEnv())
		if (err == nil) != want {
			t.Errorf("<id> %q: matched=%v, want %v (%v)", id, err == nil, want, err)
		}
	}
}

func TestRuleDir(t *testing.T) {
	rules, _ := BuildRules(config.RestoreConfig{Trust: map[string]config.TrustRule{
		"nvim": {Command: []string{"nvim", "-S", "<path>"}, Dir: "~/src"},
		"abs":  {Command: []string{"abs", "<id>"}, Dir: "/srv/work/"},
	}})
	env := fakeEnv("/Users/me/src/app/Session.vim")
	argv := split("nvim -S /Users/me/src/app/Session.vim")
	for dir, want := range map[string]bool{
		"/Users/me/src/app":    true,
		"/Users/me/src":        true,
		"/Users/me/src/":       true,
		"/Users/me/src/a/../b": true,
		"/Users/me/srcold":     false,
		"/Users/me":            false,
		"/Users/me/src/..":     false,
		"src/app":              false,
		"":                     false,
	} {
		_, err := rules.Match(argv, dir, env)
		if (err == nil) != want {
			t.Errorf("dir %q: matched=%v, want %v (%v)", dir, err == nil, want, err)
		}
	}
	for dir, want := range map[string]bool{
		"/srv/work":       true,
		"/srv/work/x/y":   true,
		"/srv/workspace":  false,
		"/srv":            false,
		"/Users/me/src/a": false,
	} {
		_, err := rules.Match([]string{"abs", "x"}, dir, env)
		if (err == nil) != want {
			t.Errorf("abs dir %q: matched=%v, want %v (%v)", dir, err == nil, want, err)
		}
	}
}

// Without a home directory a ~ rule cannot be placed, so it matches nothing
// rather than matching somewhere unintended.
func TestRuleDirWithoutHome(t *testing.T) {
	rules, _ := BuildRules(config.RestoreConfig{Trust: map[string]config.TrustRule{
		"tool": {Command: []string{"tool", "<id>"}, Dir: "~/src"},
	}})
	env := Env{HomeDir: func() (string, error) { return "", errors.New("no home") }}
	if _, err := rules.Match([]string{"tool", "x"}, "/src", env); err == nil {
		t.Fatal("matched with no home directory")
	}
}

func TestRuleTrustDisabled(t *testing.T) {
	rules, _ := BuildRules(config.RestoreConfig{TrustDisabled: []string{"codex"}})
	if _, err := rules.Match(split("codex resume "+uuidA), "/Users/me", fakeEnv()); err == nil {
		t.Fatal("disabled codex rule matched")
	}
	if name, err := rules.Match(split("claude --resume "+uuidA), "/Users/me", fakeEnv()); err != nil || name != "claude" {
		t.Fatalf("claude: %q, %v; want claude", name, err)
	}

	rules, _ = BuildRules(config.RestoreConfig{
		Trust:         map[string]config.TrustRule{"tool": {Command: []string{"tool", "<id>"}}},
		TrustDisabled: []string{"tool"},
	})
	if _, err := rules.Match([]string{"tool", "x"}, "/Users/me", fakeEnv()); err == nil {
		t.Fatal("disabled user rule matched")
	}
}

func TestRuleUserRuleReplacesBuiltin(t *testing.T) {
	rules, _ := BuildRules(config.RestoreConfig{Trust: map[string]config.TrustRule{
		"claude": {Command: []string{"claude", "--resume", "<uuid>"}, Dir: "~/work"},
	}})
	argv := split("claude --resume " + uuidA)
	if _, err := rules.Match(argv, "/Users/me/work/app", fakeEnv()); err != nil {
		t.Fatalf("inside ~/work: %v", err)
	}
	if _, err := rules.Match(argv, "/Users/me/proj", fakeEnv()); err == nil {
		t.Fatal("matched outside ~/work, want the built-in claude rule replaced")
	}
	// The other built-ins are untouched.
	if _, err := rules.Match(split("pi --session "+uuidA), "/Users/me/proj", fakeEnv()); err != nil {
		t.Fatalf("pi: %v", err)
	}
}

func TestRuleInvalidUserRulesAreIgnoredAndReported(t *testing.T) {
	rules, problems := BuildRules(config.RestoreConfig{Trust: map[string]config.TrustRule{
		"bad":    {Command: []string{"nvim", "<name>"}},
		"good":   {Command: []string{"nvim", "-S", "<path>"}},
		"claude": {Command: []string{"<path>"}},
	}})
	if len(problems) != 2 {
		t.Fatalf("problems = %v, want the two invalid rules", problems)
	}
	joined := problems[0].Error() + "\n" + problems[1].Error()
	if !strings.Contains(joined, "bad") || !strings.Contains(joined, "claude") {
		t.Fatalf("problems %q, want them to name bad and claude", joined)
	}
	if _, err := rules.Match([]string{"nvim", "<name>"}, "/Users/me", fakeEnv()); err == nil {
		t.Fatal("invalid rule matched")
	}
	if _, err := rules.Match(split("nvim -S /f"), "/Users/me", fakeEnv("/f")); err != nil {
		t.Fatalf("valid rule next to an invalid one: %v", err)
	}
	// An invalid rule still takes the place of the built-in of its name, so a
	// malformed restriction never falls back to the looser built-in.
	if _, err := rules.Match(split("claude --resume "+uuidA), "/Users/me", fakeEnv()); err == nil {
		t.Fatal("claude matched the built-in rule its invalid replacement should hide")
	}
}

func TestRuleControlCharacters(t *testing.T) {
	rules, _ := BuildRules(config.RestoreConfig{Trust: map[string]config.TrustRule{
		"tool": {Command: []string{"tool", "--flag", "<id>"}},
	}})
	for _, bad := range []string{"--fl\nag", "--fl\x7fag", "--fl\u0085ag", "--fl\x00ag"} {
		if _, err := rules.Match([]string{"tool", bad, "x"}, "/Users/me", fakeEnv()); err == nil {
			t.Errorf("element %q with a control character matched", bad)
		}
	}
}

func TestRuleLineLengthLimit(t *testing.T) {
	rules, _ := BuildRules(config.RestoreConfig{Trust: map[string]config.TrustRule{
		"tool": {Command: []string{"tool", "<path>"}},
	}})
	// 'tool' '<path>' adds 2+4+1+2 quote and space characters around the path.
	fits := "/" + strings.Repeat("a", config.MaxResumeCommandLen-len("'tool' ''")-1)
	over := fits + "a"
	env := fakeEnv(fits, over)
	if got := len(Join([]string{"tool", fits})); got != config.MaxResumeCommandLen {
		t.Fatalf("test setup: line is %d characters, want %d", got, config.MaxResumeCommandLen)
	}
	if _, err := rules.Match([]string{"tool", fits}, "/Users/me", env); err != nil {
		t.Fatalf("line of exactly %d characters: %v", config.MaxResumeCommandLen, err)
	}
	if _, err := rules.Match([]string{"tool", over}, "/Users/me", env); err == nil {
		t.Fatalf("line of %d characters matched", config.MaxResumeCommandLen+1)
	}
}

func TestIsUUID(t *testing.T) {
	for s, want := range map[string]bool{
		uuidA:                                  true,
		uuidB:                                  true,
		"abc; rm -rf ~":                        false,
		"":                                     false,
		"{" + uuidA + "}":                      false,
		uuidA + " ":                            false,
		"0f1c2d3e-0000-4000-8000_000000000001": false,
	} {
		if got := IsUUID(s); got != want {
			t.Errorf("IsUUID(%q) = %v, want %v", s, got, want)
		}
	}
}
