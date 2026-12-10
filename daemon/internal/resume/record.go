// Tabghostty: per-session resume records (openspec/changes/add-precise-agent-resume
// design D2, spec agent-resume "Session resume record"). Not part of upstream
// webtabinal.
package resume

import (
	"slices"
	"sort"
	"sync"
	"time"
)

// SourceOSC7577 is the source of a record reported over OSC 7577. A hook
// record's source is "hook:<agent>".
const SourceOSC7577 = "osc7577"

// MaxPIDSlots bounds the OSC 7577 records one session holds, one per process.
// Accepting a record for one more process drops the oldest.
const MaxPIDSlots = 16

// Record is one accepted resume command.
type Record struct {
	Argv       []string
	Cwd        string
	Source     string
	OwnerPID   int // OSC 7577 records only
	ReportedAt time.Time
	// Flags are the kept flags of a hook record (KeepFlags), held apart from
	// Argv and never matched against the trust rules; nil when there are
	// none. OSC 7577 records never carry any. Tabghostty: resume-keep-flags
	// design D4.
	Flags []string

	// seq orders acceptance; the session's record is the one with the
	// highest seq still held, so two records accepted in the same instant
	// are still ordered.
	seq uint64
}

// Store holds one session's resume records: one slot for the hook and one
// slot per reporting process for OSC 7577, plus the time of the last report
// accepted from each process. It lives in memory only. It is safe for
// concurrent use.
type Store struct {
	mu       sync.Mutex
	seq      uint64
	hook     *Record
	pids     map[int]*Record
	lastTime map[int]int64
}

// NewStore returns an empty store.
func NewStore() *Store {
	return &Store{pids: map[int]*Record{}, lastTime: map[int]int64{}}
}

// Has reports whether the session holds a resume record.
func (s *Store) Has() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hook != nil || len(s.pids) > 0
}

// HasHook reports whether the session holds a hook record.
func (s *Store) HasHook() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hook != nil
}

// Current returns the session's resume record: the most recently accepted
// record it still holds. The returned Argv and Flags are copies.
func (s *Store) Current() (Record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	best := s.hook
	for _, r := range s.pids {
		if best == nil || r.seq > best.seq {
			best = r
		}
	}
	if best == nil {
		return Record{}, false
	}
	out := *best
	out.Argv = slices.Clone(best.Argv)
	out.Flags = slices.Clone(best.Flags)
	return out, true
}

// SetHook replaces the hook record. flags are its kept flags; an empty list
// is held as none.
func (s *Store) SetHook(argv, flags []string, cwd, source string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	var kept []string
	if len(flags) > 0 {
		kept = slices.Clone(flags)
	}
	s.hook = &Record{Argv: slices.Clone(argv), Cwd: cwd, Source: source, ReportedAt: now, Flags: kept, seq: s.seq}
}

// ClearHook removes the hook record and reports whether there was one.
func (s *Store) ClearHook() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	had := s.hook != nil
	s.hook = nil
	return had
}

// LastTime returns the time of the last report accepted from pid.
func (s *Store) LastTime(pid int) (int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.lastTime[pid]
	return t, ok
}

// Apply applies the result of checking one OSC 7577 report, accepted at now.
func (s *Store) Apply(res Result, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch res.Outcome {
	case RejectOwner:
		delete(s.pids, res.PID)
	case Clear:
		delete(s.pids, res.PID)
		s.lastTime[res.PID] = res.Time
	case Accept:
		s.seq++
		s.pids[res.PID] = &Record{
			Argv:       slices.Clone(res.Argv),
			Cwd:        res.Cwd,
			Source:     SourceOSC7577,
			OwnerPID:   res.PID,
			ReportedAt: now,
			seq:        s.seq,
		}
		s.lastTime[res.PID] = res.Time
		s.dropOldestLocked()
	}
}

func (s *Store) dropOldestLocked() {
	for len(s.pids) > MaxPIDSlots {
		oldest := 0
		var oldestSeq uint64
		for pid, r := range s.pids {
			if oldest == 0 || r.seq < oldestSeq {
				oldest, oldestSeq = pid, r.seq
			}
		}
		delete(s.pids, oldest)
	}
}

// OwnerPIDs returns, in ascending order, every process the store remembers:
// those holding a record and those with a last accepted time. Each must be
// watched so that its exit can be noticed.
func (s *Store) OwnerPIDs() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	set := make(map[int]bool, len(s.pids)+len(s.lastTime))
	for pid := range s.pids {
		set[pid] = true
	}
	for pid := range s.lastTime {
		set[pid] = true
	}
	out := make([]int, 0, len(set))
	for pid := range set {
		out = append(out, pid)
	}
	sort.Ints(out)
	return out
}

// OwnerGone forgets a process that has exited: its record and its last
// accepted time.
func (s *Store) OwnerGone(pid int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pids, pid)
	delete(s.lastTime, pid)
}
