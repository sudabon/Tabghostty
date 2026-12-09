// Tabghostty: typing a recorded resume command into a restored tab
// (openspec/changes/add-precise-agent-resume design D1, spec session-restore
// "Typing a recorded argv"). Not part of upstream webtabinal.
//
// Package resume holds what the daemon needs to resume the exact conversation
// or program a tab was running: the per-session resume records, the OSC 7577
// (Rex Program Resume Protocol) report checks, the trust rules a resume
// command must match, and the quoting that turns an argv into a typed line.
// It does not import internal/session or internal/restore, so both can use it.
package resume

import "strings"

// Join quotes each element of argv for a POSIX shell and joins them with
// single spaces. Every element is enclosed in single quotes, and a single
// quote inside one closes the quoting, is escaped, and reopens it:
//
//	[it's, a b]  ->  'it'\''s' 'a b'
//
// A shell that reads the line therefore sees exactly the elements of argv as
// its words, one word per element, with no expansion of any kind.
func Join(argv []string) string {
	var b strings.Builder
	for i, arg := range argv {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteByte('\'')
		b.WriteString(strings.ReplaceAll(arg, `'`, `'\''`))
		b.WriteByte('\'')
	}
	return b.String()
}
