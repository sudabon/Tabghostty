// Tabghostty: add-program-status — keeps one session's Program Status (OSC
// 7501) records and reduces them to the one status the tab shows. Requirements:
// program-status「Program status records」「Program status record lifetimes」
// 「Program status record limit」「Session program status aggregate」「Program
// status display text」.
package programstatus

import (
	"strings"
	"sync"

	"github.com/sudabon/webtabinal/internal/osc"
)

// MaxRecords is the most records one session keeps.
const MaxRecords = 256

// Aggregate is the one status a session shows for its records.
type Aggregate struct {
	State string
	// Kind is set only when State is blocked.
	Kind string
	// Progress is set only when State is working or blocked.
	Progress *int
	// Message is the chosen record's decoded msg, without invisible
	// formatting characters.
	Message string
	// App is the chosen record's app, or its nearest ancestor's.
	App string
}

// Equal reports whether a and b describe the same status. Either may be nil.
func (a *Aggregate) Equal(b *Aggregate) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.State != b.State || a.Kind != b.Kind || a.Message != b.Message || a.App != b.App {
		return false
	}
	if (a.Progress == nil) != (b.Progress == nil) {
		return false
	}
	return a.Progress == nil || *a.Progress == *b.Progress
}

type record struct {
	state    string
	kind     string
	progress *int
	app      string
	title    string
	msg      string
	// seq orders updates: the oldest is evicted first, and the newest wins
	// a tie in the aggregate.
	seq uint64
	// seen marks a done or error record the user has come back to; it stays
	// a record but no longer shows (design D3).
	seen bool
}

// Store holds one session's records. It is safe for concurrent use.
type Store struct {
	mu      sync.Mutex
	records map[string]*record
	seq     uint64
}

// NewStore returns an empty store.
func NewStore() *Store {
	return &Store{records: map[string]*record{}}
}

// Apply replaces the report's record, or removes records for a clear report.
func (s *Store) Apply(r osc.ProgramReport) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.State == "clear" {
		s.clearLocked(r.ID)
		return
	}
	if _, ok := s.records[r.ID]; !ok && len(s.records) >= MaxRecords {
		s.evictOldestLocked()
	}
	s.seq++
	rec := &record{
		state: r.State,
		kind:  r.Kind,
		app:   r.App,
		title: StripInvisible(r.Title),
		msg:   StripInvisible(r.Msg),
		seq:   s.seq,
	}
	if r.Progress != nil {
		p := *r.Progress
		rec.progress = &p
	}
	s.records[r.ID] = rec
}

func (s *Store) clearLocked(id string) {
	if id == "" {
		clear(s.records)
		return
	}
	prefix := id + "/"
	for key := range s.records {
		if key == id || strings.HasPrefix(key, prefix) {
			delete(s.records, key)
		}
	}
}

func (s *Store) evictOldestLocked() {
	var oldest string
	var oldestSeq uint64
	found := false
	for id, rec := range s.records {
		if !found || rec.seq < oldestSeq {
			oldest, oldestSeq, found = id, rec.seq, true
		}
	}
	if found {
		delete(s.records, oldest)
	}
}

// OnPrompt handles a new shell prompt (OSC 133 A).
func (s *Store) OnPrompt() { s.dropUnfinished() }

// OnCommandEnd handles the end of a shell command (OSC 133 D).
func (s *Store) OnCommandEnd() { s.dropUnfinished() }

// OnExit handles the shell's exit.
func (s *Store) OnExit() { s.dropUnfinished() }

// dropUnfinished removes working, blocked, and idle records, keeping done and
// error ones.
func (s *Store) dropUnfinished() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, rec := range s.records {
		switch rec.state {
		case "working", "blocked", "idle":
			delete(s.records, id)
		}
	}
}

// OnCommandStart handles the start of a shell command (OSC 133 C or the
// command report): done and error records are marked seen.
func (s *Store) OnCommandStart() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rec := range s.records {
		if rec.state == "done" || rec.state == "error" {
			rec.seen = true
		}
	}
}

// OnReset handles a full reset (RIS): every record goes.
func (s *Store) OnReset() { s.Reset() }

// Reset removes every record, as when program status is turned off.
func (s *Store) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.records)
}

// Len returns how many records the store holds, seen or not.
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.records)
}

var statePriority = map[string]int{
	"blocked": 5,
	"error":   4,
	"working": 3,
	"done":    2,
	"idle":    1,
}

// Aggregate returns the session's status, or nil when no record that is not
// seen remains.
func (s *Store) Aggregate() *Aggregate {
	s.mu.Lock()
	defer s.mu.Unlock()
	chosenID, chosen := "", (*record)(nil)
	if root, ok := s.records[""]; ok && !root.seen {
		chosen = root
	} else {
		for id, rec := range s.records {
			if rec.seen {
				continue
			}
			if chosen == nil || outranks(rec, chosen) {
				chosenID, chosen = id, rec
			}
		}
	}
	if chosen == nil {
		return nil
	}
	agg := &Aggregate{State: chosen.state, Message: chosen.msg, App: chosen.app}
	if chosen.state == "blocked" {
		agg.Kind = chosen.kind
	}
	if (chosen.state == "working" || chosen.state == "blocked") && chosen.progress != nil {
		p := *chosen.progress
		agg.Progress = &p
	}
	if agg.App == "" {
		agg.App = s.inheritedAppLocked(chosenID)
	}
	return agg
}

func outranks(a, b *record) bool {
	pa, pb := statePriority[a.state], statePriority[b.state]
	if pa != pb {
		return pa > pb
	}
	return a.seq > b.seq
}

// inheritedAppLocked returns the app of id's nearest ancestor that has one,
// seen or not; the root record is every record's last ancestor.
func (s *Store) inheritedAppLocked(id string) string {
	for id != "" {
		if i := strings.LastIndexByte(id, '/'); i >= 0 {
			id = id[:i]
		} else {
			id = ""
		}
		if rec, ok := s.records[id]; ok && rec.app != "" {
			return rec.app
		}
	}
	return ""
}

// StripInvisible removes the invisible formatting characters that could make
// a program's text read differently from what it is: U+061C, U+200B–U+200F,
// U+202A–U+202E, U+2060–U+2064, U+2066–U+2069, and U+FEFF.
func StripInvisible(text string) string {
	if !strings.ContainsFunc(text, isInvisible) {
		return text
	}
	return strings.Map(func(r rune) rune {
		if isInvisible(r) {
			return -1
		}
		return r
	}, text)
}

func isInvisible(r rune) bool {
	switch {
	case r == 0x061C, r == 0xFEFF:
		return true
	case r >= 0x200B && r <= 0x200F:
		return true
	case r >= 0x202A && r <= 0x202E:
		return true
	case r >= 0x2060 && r <= 0x2064:
		return true
	case r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}
