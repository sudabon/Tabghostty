// Tabghostty: the Claude Code flags a resumed conversation keeps
// (openspec/changes/resume-keep-flags design D3, spec agent-resume "Kept
// resume flags", "Dangerous permission flags need explicit opt-in", "Print
// runs are not resumed", "Resume flag configuration"). Not part of upstream
// webtabinal.
//
// Kept flags are never matched against the trust rules: a hook report's argv
// passes or fails them exactly as before, and the flags are examined apart,
// by the closed rules here, both when a hook record is accepted and when a
// recorded entry is restored. Nothing here logs or returns an argument in an
// error.
package resume

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/sudabon/webtabinal/internal/config"
)

const (
	// maxFlagValueBytes bounds a kept flag's value.
	maxFlagValueBytes = 256
	// flagSkipPermissions is the flag the user must list for a bypass of
	// every permission check to be kept, whether it comes as itself or as
	// --permission-mode bypassPermissions (design A8).
	flagSkipPermissions = "--dangerously-skip-permissions"
	flagPermissionMode  = "--permission-mode"
	bypassPermissions   = "bypassPermissions"
)

// Allow is the flag allow list from restore.keep_flags: each flag name maps
// to whether the flag takes one value. A nil or empty Allow keeps nothing.
type Allow map[string]bool

// ParseAllow builds the allow list from restore.keep_flags. An entry
// config.ParseKeepFlag rejects, or one naming a flag an earlier entry already
// names, is left out and returned among the problems so the caller can log
// it; the other entries still apply.
func ParseAllow(entries []string) (Allow, []error) {
	allow := make(Allow, len(entries))
	var problems []error
	for _, entry := range entries {
		name, takesValue, err := config.ParseKeepFlag(entry)
		if err != nil {
			problems = append(problems, fmt.Errorf("ignoring keep_flags entry: %w", err))
			continue
		}
		if _, dup := allow[name]; dup {
			problems = append(problems, fmt.Errorf("ignoring keep_flags entry %.80q: %s is already listed", entry, name))
			continue
		}
		allow[name] = takesValue
	}
	return allow, problems
}

// ClaudeArgs returns, as a copy, the Claude Code arguments in argv: the
// elements after the claude element, when the last path component of the
// first element is claude, or when that of the first is node and that of the
// second is claude (the npm build's #!/usr/bin/env node). Anything else, such
// as npx, sudo, bun, or node with its own options, has no Claude Code
// arguments (design A4).
func ClaudeArgs(argv []string) ([]string, bool) {
	switch {
	case len(argv) >= 1 && baseName(argv[0]) == "claude":
		return slices.Clone(argv[1:]), true
	case len(argv) >= 2 && baseName(argv[0]) == "node" && baseName(argv[1]) == "claude":
		return slices.Clone(argv[2:]), true
	}
	return nil, false
}

func baseName(arg string) string {
	return arg[strings.LastIndex(arg, "/")+1:]
}

// KeepFlags returns, in order, the flags of args that allow keeps, each with
// its value:
//
//   - the first element that is exactly -- and everything after it are
//     ignored;
//   - --name=value, where --name takes a value, yields --name and value;
//   - --name, where --name takes a value, takes the next element as its
//     value whatever it is, and that element is not examined as a flag; with
//     no next element it yields nothing;
//   - --name, where --name takes no value, yields --name; --name=value then
//     yields nothing;
//   - a value must pass validFlagValue, or neither the flag nor the value is
//     kept;
//   - --permission-mode bypassPermissions, in any letter case, is kept only
//     when allow also lists --dangerously-skip-permissions;
//   - nothing else is kept: short options, positional arguments such as a
//     prompt, and flags allow does not list.
//
// The result examined again with the same allow is unchanged, so restore can
// read resume_flags with the same function (design D3).
func KeepFlags(args []string, allow Allow) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if !strings.HasPrefix(arg, "--") {
			continue
		}
		name, value, attached := strings.Cut(arg, "=")
		takesValue, listed := allow[name]
		if !listed {
			continue
		}
		if !takesValue {
			if !attached {
				out = append(out, name)
			}
			continue
		}
		if !attached {
			if i+1 >= len(args) {
				continue
			}
			i++
			value = args[i]
		}
		if !validFlagValue(value) {
			continue
		}
		if name == flagPermissionMode && strings.EqualFold(value, bypassPermissions) {
			if _, optedIn := allow[flagSkipPermissions]; !optedIn {
				continue
			}
		}
		out = append(out, name, value)
	}
	return out
}

// validFlagValue reports whether a kept flag's value is 1 to 256 bytes of
// valid UTF-8 with no control character and does not start with -, which
// Claude Code could read as another option (design A7). Other characters are
// allowed: the value is typed single-quoted.
func validFlagValue(v string) bool {
	if len(v) < 1 || len(v) > maxFlagValueBytes || !utf8.ValidString(v) {
		return false
	}
	return !strings.HasPrefix(v, "-") && !hasControlChar(v)
}

// IsPrintRun reports whether Claude Code arguments mark a print run: before
// the first element that is exactly --, an element is --print, starts with
// --print=, or is - followed by ASCII letters among which is p (-p, -dp).
// The check is broad on purpose: a run taken for a print run is only not
// recorded (design A9).
func IsPrintRun(args []string) bool {
	for _, arg := range args {
		if arg == "--" {
			return false
		}
		if arg == "--print" || strings.HasPrefix(arg, "--print=") || isPrintCluster(arg) {
			return true
		}
	}
	return false
}

func isPrintCluster(arg string) bool {
	if len(arg) < 2 || arg[0] != '-' {
		return false
	}
	hasP := false
	for i := 1; i < len(arg); i++ {
		c := arg[i]
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z') {
			return false
		}
		if c == 'p' {
			hasP = true
		}
	}
	return hasP
}

// FitsLine reports whether argv followed by flags, typed as Join types it,
// stays within config.MaxResumeCommandLen bytes, the bound the trust rules
// put on a typed line (design A15).
func FitsLine(argv, flags []string) bool {
	line := make([]string, 0, len(argv)+len(flags))
	line = append(append(line, argv...), flags...)
	return len(Join(line)) <= config.MaxResumeCommandLen
}

// FlagNames returns the flag names among kept flags, in order and without
// their values, which is all a log may name. A kept value never starts with -,
// so every element that does is a name.
func FlagNames(flags []string) []string {
	var names []string
	for _, f := range flags {
		if strings.HasPrefix(f, "-") {
			names = append(names, f)
		}
	}
	return names
}
