package restore

import (
	"log"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/sudabon/webtabinal/internal/tabgroup"
)

// DefaultInterval is how often the recorder compares live sessions against
// what it last wrote. Snapshot writing is off the PTY path entirely, so the
// period only bounds how much of the last moments a crash can lose.
const DefaultInterval = 5 * time.Second

// Observed is one live session as the recorder sees it. It mirrors the fields
// the recorder needs from a session listing without importing the session
// package, keeping the restore policy testable as plain data.
type Observed struct {
	TabGroupID string
	// ID is the session's ID. It is not recorded: it only ties an entry to
	// the session it was made from, for Final. Tabghostty: restore-scrollback
	// design D1.
	ID    string
	Order int
	Cwd   string
	Memo  string
	Agent string
	// NotificationsMuted is whether the tab's notifications are muted.
	NotificationsMuted bool
	// Exited is whether the tab's shell has exited. It is a flag rather than
	// the session state so this package need not know the session states.
	Exited bool
	// Argv and ResumeSource are the session's resume record, if it holds
	// one. Only an agent entry carries them. Tabghostty:
	// add-precise-agent-resume.
	Argv         []string
	ResumeSource string
	// Flags are the record's kept flags. Only an agent entry whose argv came
	// from a Claude Code hook carries them. Tabghostty: resume-keep-flags.
	Flags []string
	// Cols and Rows are the tab's terminal size. Every entry, agent or
	// shell, carries them. Tabghostty: restore-tab-size design D1.
	Cols int
	Rows int
}

// hookClaudeSource is the resume source of a Claude Code hook record, the only
// one with kept flags. Tabghostty: resume-keep-flags design D6.
const hookClaudeSource = "hook:claude"

// Entries builds the snapshot entries for a set of live sessions, in the order
// given. Every tab that is still running and has a working directory is
// recorded: a tab whose detected agent has a resume command as an agent entry,
// carrying the session's resume record when it holds one, and any other tab as
// a shell entry, which carries no agent and no record because nothing will be
// run in it. An exited tab, or one with no directory to reopen in, is
// left out. Configuration that only decides what to restore, such as
// restore.shell_tabs and the limits, is applied when restoring, not here.
func Entries(observed []Observed, overrides map[string]string, now time.Time) []Entry {
	recorded := record(observed, overrides, now)
	out := make([]Entry, len(recorded))
	for i, r := range recorded {
		out[i] = r.Entry
	}
	return out
}

// Recorded is a snapshot entry and the session it was made from. Tabghostty:
// restore-scrollback design D1.
type Recorded struct {
	Entry
	// SessionID is the ID of the session the entry was made from.
	SessionID string
}

// record builds the entries as Entries does, each with its session's ID.
func record(observed []Observed, overrides map[string]string, now time.Time) []Recorded {
	out := make([]Recorded, 0, len(observed))
	for _, o := range observed {
		if o.Exited || o.Cwd == "" {
			continue
		}
		e := Entry{
			TabGroupID:         o.TabGroupID,
			Order:              o.Order,
			Cwd:                o.Cwd,
			Memo:               o.Memo,
			SeenAt:             now,
			Kind:               KindShell,
			NotificationsMuted: o.NotificationsMuted,
			// Tabghostty: restore-tab-size design D1.
			Cols: o.Cols,
			Rows: o.Rows,
		}
		if Restorable(o.Agent, overrides) {
			e.Kind = KindAgent
			e.Agent = o.Agent
			// The entry's cwd stays the tab's; the record's directory only
			// decided whether it was trusted (design A13). An empty argv is
			// recorded as none, so nil and empty never differ in a comparison.
			if len(o.Argv) > 0 {
				e.Argv = append([]string(nil), o.Argv...)
				e.ResumeSource = o.ResumeSource
				// Kept flags ride only with a Claude Code hook's argv, and
				// none is recorded as nil for the same reason as argv.
				// Tabghostty: resume-keep-flags design D6.
				if o.ResumeSource == hookClaudeSource && len(o.Flags) > 0 {
					e.ResumeFlags = append([]string(nil), o.Flags...)
				}
			}
		}
		out = append(out, Recorded{Entry: e, SessionID: o.ID})
	}
	return out
}

// Observation is one consistent snapshot, including groups without tabs.
type Observation struct {
	Sessions []Observed
	Groups   []tabgroup.Definition
}

// RecorderOpts configures a Recorder. Observe and Overrides are read on every
// tick so the recorder follows live sessions and live configuration.
type RecorderOpts struct {
	Path          string
	Observe       func() []Observed
	ObserveLayout func() Observation // supersedes Observe when set
	Overrides     func() map[string]string
	Logger        *log.Logger
	// Interval defaults to DefaultInterval.
	Interval time.Duration
	// Now defaults to time.Now.
	Now func() time.Time
	// Ticks replaces the internal ticker when set, so tests drive the loop
	// instead of waiting on the wall clock.
	Ticks <-chan time.Time
	// Final, when set, is called once by Stop, after the final comparison,
	// with the final snapshot's entries and the sessions they were made from,
	// but only when the snapshot on disk lists exactly those entries (the
	// comparison wrote them or found them unchanged). It runs synchronously,
	// so it finishes before Stop returns. Periodic ticks never call it.
	// Tabghostty: restore-scrollback design D1.
	Final func([]Recorded)
}

// Recorder keeps the on-disk snapshot in step with the live sessions.
type Recorder struct {
	opts     RecorderOpts
	stop     chan struct{}
	finished chan struct{}
	stopOnce sync.Once

	mu      sync.Mutex
	written []Entry
	groups  []tabgroup.Definition
	// haveWritten separates "wrote an empty set" from "never wrote", so the
	// first tick with no tabs still clears a stale snapshot.
	haveWritten bool
}

// StartRecorder begins recording and returns the running Recorder.
func StartRecorder(opts RecorderOpts) *Recorder {
	if opts.Interval <= 0 {
		opts.Interval = DefaultInterval
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	r := &Recorder{
		opts:     opts,
		stop:     make(chan struct{}),
		finished: make(chan struct{}),
	}
	go r.loop()
	return r
}

func (r *Recorder) loop() {
	defer close(r.finished)
	ticks := r.opts.Ticks
	if ticks == nil {
		t := time.NewTicker(r.opts.Interval)
		defer t.Stop()
		ticks = t.C
	}
	for {
		select {
		case <-r.stop:
			return
		case <-ticks:
			r.Tick()
		}
	}
}

// Tick compares the live sessions against the last written set and saves only
// when they differ. It is exported so tests can step the recorder directly.
func (r *Recorder) Tick() {
	r.tick()
}

// tick is Tick, returning the entries it compared, each with its session, and
// whether the snapshot on disk now lists exactly those entries: it wrote them,
// or they were unchanged since the last write. Tabghostty: restore-scrollback
// design D1.
func (r *Recorder) tick() ([]Recorded, bool) {
	var view Observation
	switch {
	case r.opts.ObserveLayout != nil:
		view = r.opts.ObserveLayout()
	case r.opts.Observe != nil:
		view.Sessions = r.opts.Observe()
	default:
		return nil, false
	}
	var overrides map[string]string
	if r.opts.Overrides != nil {
		overrides = r.opts.Overrides()
	}
	recorded := record(view.Sessions, overrides, r.opts.Now())
	entries := make([]Entry, len(recorded))
	for i, rec := range recorded {
		entries[i] = rec.Entry
	}

	r.mu.Lock()
	unchanged := r.haveWritten && entriesEqual(r.written, entries) && slices.Equal(r.groups, view.Groups)
	r.mu.Unlock()
	if unchanged {
		return recorded, true
	}

	if err := Save(r.opts.Path, Snapshot{UpdatedAt: r.opts.Now(), Sessions: entries, TabGroups: view.Groups}); err != nil {
		if r.opts.Logger != nil {
			r.opts.Logger.Printf("restore: save snapshot: %v", err)
		}
		return recorded, false
	}
	r.mu.Lock()
	r.written = entries
	r.groups = slices.Clone(view.Groups)
	r.haveWritten = true
	r.mu.Unlock()
	return recorded, true
}

// Stop ends the recording goroutine and writes one final snapshot, so a
// graceful shutdown records the state at the moment of exit, then calls Final
// when the snapshot on disk matches the final comparison. A nil Recorder (one
// never started) does nothing.
func (r *Recorder) Stop() {
	if r == nil {
		return
	}
	r.stopOnce.Do(func() {
		close(r.stop)
		<-r.finished
		recorded, onDisk := r.tick()
		if onDisk && r.opts.Final != nil {
			r.opts.Final(recorded)
		}
	})
}

// entriesEqual compares two entry sets ignoring SeenAt, which advances on every
// tick and would otherwise make every comparison differ. Every other field
// counts, so a change of kind or of mute alone rewrites the snapshot.
func entriesEqual(a, b []Entry) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		x.SeenAt, y.SeenAt = time.Time{}, time.Time{}
		if !reflect.DeepEqual(x, y) {
			return false
		}
	}
	return true
}
