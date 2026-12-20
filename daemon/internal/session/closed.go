// Tabghostty: the recently closed list (openspec/changes/add-undo-close-tab
// design D5, spec undo-close-tab "Recently closed list"). Not part of upstream
// webtabinal.
package session

import (
	"slices"
	"time"

	"github.com/sudabon/webtabinal/internal/resume"
)

// maxClosedEntries bounds the recently closed list. Hidden sessions are not
// counted: the grace period already bounds them.
const maxClosedEntries = 10

// closedEntry is one tab the user closed, remembered so it can be reopened as
// a new session. It lives in the daemon's memory only, because the resume
// record can carry a conversation ID.
type closedEntry struct {
	ID    string // the former session ID
	Cwd   string
	Memo  string
	Muted bool
	// Order is the tab's position when it was closed.
	Order   int
	GroupID string
	// Agent is the agent detected at the moment the session ended; empty
	// when none, and always for a tab whose shell had already exited.
	Agent string
	// Resume is the resume record the session held when it ended (nil when
	// none). Its Argv is the entry's own copy.
	Resume *resume.Record
	// ClosedAt is the time of the close request.
	ClosedAt time.Time
	// Cols and Rows are the tab's terminal size when its session ended,
	// which is its size at the close request: no client resizes a hidden
	// session. Zero when not known. Tabghostty: restore-tab-size design D3.
	Cols, Rows uint16

	// seq orders close requests across hidden sessions and entries; a larger
	// seq was closed later.
	seq uint64
}

// closedList holds the recently closed entries, most recently closed first.
// It is not safe for concurrent use; the Manager guards it with its mutex.
type closedList struct {
	entries []closedEntry
}

// add inserts e by its close order and drops the entry closed longest ago
// once the list holds more than maxClosedEntries.
func (l *closedList) add(e closedEntry) {
	i, _ := slices.BinarySearchFunc(l.entries, e.seq, func(x closedEntry, seq uint64) int {
		// Newest first: a larger seq sorts earlier.
		switch {
		case x.seq > seq:
			return -1
		case x.seq < seq:
			return 1
		}
		return 0
	})
	l.entries = slices.Insert(l.entries, i, e)
	if len(l.entries) > maxClosedEntries {
		l.entries = l.entries[:maxClosedEntries]
	}
}

// newest returns the most recently closed entry without removing it.
func (l *closedList) newest() (closedEntry, bool) {
	if len(l.entries) == 0 {
		return closedEntry{}, false
	}
	return l.entries[0], true
}

// take removes the entry for the former session id and returns it.
func (l *closedList) take(id string) (closedEntry, bool) {
	i := slices.IndexFunc(l.entries, func(e closedEntry) bool { return e.ID == id })
	if i < 0 {
		return closedEntry{}, false
	}
	e := l.entries[i]
	l.entries = slices.Delete(l.entries, i, i+1)
	return e, true
}

// list returns a copy of the entries, most recently closed first.
func (l *closedList) list() []closedEntry {
	return slices.Clone(l.entries)
}

// clear forgets every entry.
func (l *closedList) clear() {
	l.entries = nil
}
