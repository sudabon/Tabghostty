// Tabghostty: resume trust rules (openspec/changes/add-precise-agent-resume
// design D12, spec agent-resume "Resume trust rules" and "User resume trust
// configuration"). Not part of upstream webtabinal.
package resume

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sudabon/webtabinal/internal/config"
)

// Rule is one trust rule: the words a resume command must match one for one,
// and optionally the directory it must resume in or under. An invalid user
// rule is kept with no words, so it matches nothing yet still takes the place
// of the built-in rule of the same name.
type Rule struct {
	Name  string
	Words []string
	Dir   string
}

// Rules is a set of enabled trust rules, ordered by name.
type Rules []Rule

// builtinRules are the commands trusted with no configuration. Each resumes
// one conversation by its ID and takes no other argument.
var builtinRules = []Rule{
	{Name: "claude", Words: []string{"claude", "--resume", config.PlaceholderUUID}},
	{Name: "codex", Words: []string{"codex", "resume", config.PlaceholderUUID}},
	{Name: "pi", Words: []string{"pi", "--session", config.PlaceholderUUID}},
}

// Env supplies what matching needs from the system. A nil field means the
// real system.
type Env struct {
	// FileExists reports whether a path names an existing file that is not a
	// directory.
	FileExists func(string) bool
	// HomeDir returns the home directory a leading ~/ in a rule's dir means.
	HomeDir func() (string, error)
}

func (e Env) fileExists(path string) bool {
	if e.FileExists != nil {
		return e.FileExists(path)
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func (e Env) homeDir() (string, error) {
	if e.HomeDir != nil {
		return e.HomeDir()
	}
	return os.UserHomeDir()
}

// BuildRules assembles the trust rules from the restore configuration: the
// built-in rules, then each user rule replacing the built-in of its name or
// adding a new one, then every name in trust_disabled taken out. A user rule
// that fails config.ValidateTrustRule matches nothing, and is returned among
// the problems so the caller can log it; the other rules still apply.
func BuildRules(cfg config.RestoreConfig) (Rules, []error) {
	byName := make(map[string]Rule, len(builtinRules)+len(cfg.Trust))
	for _, r := range builtinRules {
		byName[r.Name] = Rule{Name: r.Name, Words: append([]string(nil), r.Words...)}
	}
	var problems []error
	names := make([]string, 0, len(cfg.Trust))
	for name := range cfg.Trust {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		rule := cfg.Trust[name]
		if err := config.ValidateTrustRule(name, rule); err != nil {
			problems = append(problems, fmt.Errorf("ignoring trust rule %q: %w", name, err))
			byName[name] = Rule{Name: name}
			continue
		}
		byName[name] = Rule{Name: name, Words: append([]string(nil), rule.Command...), Dir: rule.Dir}
	}
	for _, name := range cfg.TrustDisabled {
		delete(byName, strings.TrimSpace(name))
	}
	out := make(Rules, 0, len(byName))
	for _, r := range byName {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, problems
}

// Match reports the name of the first rule that argv matches when the command
// resumes in dir, or why none does. The reason never quotes argv, which can
// hold secrets, so it is safe to log.
func (rs Rules) Match(argv []string, dir string, env Env) (string, error) {
	if len(argv) == 0 {
		return "", errors.New("the command is empty")
	}
	for _, arg := range argv {
		if hasControlChar(arg) {
			return "", errors.New("the command contains a control character")
		}
	}
	if len(Join(argv)) > config.MaxResumeCommandLen {
		return "", fmt.Errorf("the command is longer than %d characters when typed", config.MaxResumeCommandLen)
	}
	for _, r := range rs {
		if r.matches(argv, dir, env) {
			return r.Name, nil
		}
	}
	return "", errors.New("the command matches no trust rule")
}

func (r Rule) matches(argv []string, dir string, env Env) bool {
	if len(r.Words) == 0 || len(argv) != len(r.Words) {
		return false
	}
	if !programMatches(argv[0], r.Words[0]) {
		return false
	}
	for i := 1; i < len(argv); i++ {
		if !wordMatches(argv[i], r.Words[i], env) {
			return false
		}
	}
	if r.Dir != "" && !dirWithin(dir, r.Dir, env) {
		return false
	}
	return true
}

// programMatches accepts the rule's program name itself, or an absolute path
// whose last component is that name. A relative path such as bin/claude could
// name a file inside a project, so it is never accepted.
func programMatches(arg, name string) bool {
	if arg == name {
		return true
	}
	if !filepath.IsAbs(arg) {
		return false
	}
	return arg[strings.LastIndex(arg, "/")+1:] == name
}

func wordMatches(arg, word string, env Env) bool {
	switch word {
	case config.PlaceholderUUID:
		return IsUUID(arg)
	case config.PlaceholderPath:
		return filepath.IsAbs(arg) && env.fileExists(arg)
	case config.PlaceholderID:
		return isID(arg)
	}
	return arg == word
}

// dirWithin reports whether dir is ruleDir or lies under it, compared by path
// components after cleaning both. Symbolic links are not resolved.
func dirWithin(dir, ruleDir string, env Env) bool {
	if !filepath.IsAbs(dir) {
		return false
	}
	if rest, ok := strings.CutPrefix(ruleDir, "~/"); ok {
		home, err := env.homeDir()
		if err != nil || !filepath.IsAbs(home) {
			return false
		}
		ruleDir = filepath.Join(home, rest)
	}
	if !filepath.IsAbs(ruleDir) {
		return false
	}
	dir, ruleDir = filepath.Clean(dir), filepath.Clean(ruleDir)
	if ruleDir == "/" || dir == ruleDir {
		return true
	}
	return strings.HasPrefix(dir, ruleDir+"/")
}

// IsUUID reports whether s has the form of a UUID: 8-4-4-4-12 hexadecimal
// digits.
func IsUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !isHex(c) {
				return false
			}
		}
	}
	return true
}

func isHex(c byte) bool {
	return ('0' <= c && c <= '9') || ('a' <= c && c <= 'f') || ('A' <= c && c <= 'F')
}

// isID reports whether s is 1 to 128 characters from A–Z, a–z, 0–9, _, ., -.
func isID(s string) bool {
	if len(s) < 1 || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '_' || c == '.' || c == '-') {
			return false
		}
	}
	return true
}

// hasControlChar reports whether s holds a C0 control, DEL, or a C1 control.
func hasControlChar(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return true
		}
	}
	return false
}
