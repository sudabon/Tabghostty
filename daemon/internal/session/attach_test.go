// Tabghostty: tests for the attach boundary (session.go BeginAttach, openspec/changes/snapshot-attach
// design D2, spec bundled-daemon "Attach boundary consistency"). Not part of upstream webtabinal;
// see daemon/UPSTREAM.md.

package session

import (
	"bytes"
	"sync"
	"testing"
	"time"

	"github.com/sudabon/webtabinal/internal/vtscreen"
)

// attachRecord is one attach of a pretend client: the sequence number BeginAttach returned and
// the numbers of the chunks delivered to the client as live output afterwards.
type attachRecord struct {
	start AttachStart
	live  []uint64
}

// attachRecorder plays the hub: onOutput delivers each chunk to the client's latest attach, and
// mark switches the client to a new attach.
type attachRecorder struct {
	mu      sync.Mutex
	current *attachRecord
	chunks  map[uint64][]byte
	last    uint64
}

func (r *attachRecorder) onOutput(s *Session, data []byte) {
	// onOutput runs inside feedMu, right after outputSeq counted this chunk.
	seq := s.outputSeq
	r.mu.Lock()
	defer r.mu.Unlock()
	r.chunks[seq] = data
	r.last = seq
	if r.current != nil {
		r.current.live = append(r.current.live, seq)
	}
}

func (r *attachRecorder) liveCount(a *attachRecord) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(a.live)
}

func (r *attachRecorder) lastSeq() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last
}

// startFloodingSession starts a shell that prints numbered lines until it is closed.
func startFloodingSession(t *testing.T, rec *attachRecorder) *Session {
	t.Helper()
	s, err := Create(CreateOpts{
		Shell:           "/bin/sh",
		Cwd:             t.TempDir(),
		Cols:            80,
		Rows:            24,
		ScrollbackLines: 1000,
		OnOutput:        rec.onOutput,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Write([]byte("exec seq 1 1000000000\n")); err != nil {
		t.Fatal(err)
	}
	// Wait until the numbered lines are flowing.
	deadline := time.Now().Add(10 * time.Second)
	for rec.lastSeq() < 50 {
		if time.Now().After(deadline) {
			t.Fatal("the session produced no output")
		}
		time.Sleep(5 * time.Millisecond)
	}
	return s
}

func testRepeatedAttaches(t *testing.T, wantSnapshot bool) {
	rec := &attachRecorder{chunks: map[uint64][]byte{}}
	s := startFloodingSession(t, rec)

	const attaches = 100
	var records []*attachRecord
	for i := 0; i < attaches; i++ {
		a := &attachRecord{}
		a.start = s.BeginAttach(wantSnapshot, func() {
			rec.mu.Lock()
			rec.current = a
			rec.mu.Unlock()
		})
		records = append(records, a)
		// Let a few live chunks reach this attach before the next one.
		deadline := time.Now().Add(2 * time.Second)
		for rec.liveCount(a) < 2 && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
	}
	rec.mu.Lock()
	rec.current = nil
	rec.mu.Unlock()

	rec.mu.Lock()
	defer rec.mu.Unlock()
	snapshots := 0
	for i, a := range records {
		if a.start.Snapshot != nil {
			snapshots++
			if a.start.Replay != nil {
				t.Fatalf("attach %d: both a snapshot and a replay", i)
			}
		} else if a.start.Replay == nil {
			t.Fatalf("attach %d: neither a snapshot nor a replay", i)
		}
		// Live output continues right after the last chunk in the initial content: nothing
		// skipped, nothing repeated.
		for k, seq := range a.live {
			if want := a.start.Seq + 1 + uint64(k); seq != want {
				t.Fatalf("attach %d: live chunk %d is #%d, want #%d (Seq %d)", i, k, seq, want, a.start.Seq)
			}
		}
		// The next attach took over exactly where this one's live output ended.
		if i+1 < len(records) {
			end := a.start.Seq + uint64(len(a.live))
			if next := records[i+1].start.Seq; next != end {
				t.Fatalf("attach %d ended at #%d but attach %d starts after #%d", i, end, i+1, next)
			}
		}
		// A replay ends with the last chunk counted before the attach.
		if a.start.Replay != nil && a.start.Seq > 0 {
			if last := rec.chunks[a.start.Seq]; !bytes.HasSuffix(a.start.Replay, last) {
				t.Fatalf("attach %d: the replay does not end with chunk #%d", i, a.start.Seq)
			}
		}
	}
	switch {
	case wantSnapshot && vtscreen.TerminalSnapshotSupported() && snapshots != attaches:
		t.Fatalf("%d of %d attaches got a snapshot", snapshots, attaches)
	case (!wantSnapshot || !vtscreen.TerminalSnapshotSupported()) && snapshots != 0:
		t.Fatalf("%d attaches got a snapshot without asking or without support", snapshots)
	}
}

func TestRepeatedSnapshotAttachesUnderHeavyOutput(t *testing.T) {
	testRepeatedAttaches(t, true)
}

func TestRepeatedReplayAttachesUnderHeavyOutput(t *testing.T) {
	testRepeatedAttaches(t, false)
}

// An unavailable screen model answers a snapshot attach with the replay.
func TestSnapshotAttachFallsBackToTheReplay(t *testing.T) {
	rec := &attachRecorder{chunks: map[uint64][]byte{}}
	s := startFloodingSession(t, rec)
	s.MarkScreenUnavailable()
	marked := false
	start := s.BeginAttach(true, func() { marked = true })
	if !marked {
		t.Fatal("mark was not called")
	}
	if start.Snapshot != nil || start.Replay == nil {
		t.Fatalf("start = snapshot %d bytes, replay %d bytes; want the replay", len(start.Snapshot), len(start.Replay))
	}
}
