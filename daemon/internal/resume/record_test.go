// Tabghostty: tests for agent-resume "Session resume record" and the record
// effects of "Program resume report acceptance order" and "Program resume
// record clearing" (openspec/changes/add-precise-agent-resume design D2,
// assumptions A1, A2, A18). Not part of upstream webtabinal.
package resume

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

var t0 = time.Unix(testTime, 0)

func accept(pid int, ts int64, argv ...string) Result {
	return Result{Outcome: Accept, PID: pid, Time: ts, Argv: argv, Cwd: "/Users/me/proj"}
}

func current(t *testing.T, s *Store) string {
	t.Helper()
	r, ok := s.Current()
	if !ok {
		return ""
	}
	return strings.Join(r.Argv, " ")
}

func TestRecordHookReplacesHook(t *testing.T) {
	s := NewStore()
	s.SetHook([]string{"claude", "--resume", uuidA}, nil, "/Users/me/proj", "hook:claude", t0)
	s.SetHook([]string{"claude", "--resume", uuidB}, nil, "/Users/me/proj", "hook:claude", t0)

	r, ok := s.Current()
	if !ok || r.Source != "hook:claude" || r.Argv[2] != uuidB || r.Cwd != "/Users/me/proj" {
		t.Fatalf("Current = %+v, %v; want the second hook record", r, ok)
	}
	if !s.ClearHook() || s.Has() {
		t.Fatal("ClearHook did not leave the store empty")
	}
	if s.ClearHook() {
		t.Fatal("ClearHook reported a removal on an empty hook slot")
	}
}

func TestRecordPIDReplacesSamePID(t *testing.T) {
	s := NewStore()
	s.Apply(accept(4242, testTime, "pi", "--session", uuidA), t0)
	s.Apply(accept(4242, testTime, "pi", "--session", uuidB), t0)

	r, _ := s.Current()
	if r.Source != SourceOSC7577 || r.OwnerPID != 4242 || r.Argv[2] != uuidB {
		t.Fatalf("Current = %+v, want process 4242's second record", r)
	}
	if got := s.OwnerPIDs(); len(got) != 1 || got[0] != 4242 {
		t.Fatalf("OwnerPIDs = %v, want [4242]", got)
	}
}

func TestRecordLatestWinsAndEarlierTakesOver(t *testing.T) {
	s := NewStore()
	s.SetHook([]string{"claude", "--resume", uuidA}, nil, "/Users/me/proj", "hook:claude", t0)
	s.Apply(accept(4242, testTime, "pi", "--session", uuidB), t0)

	if got := current(t, s); got != "pi --session "+uuidB {
		t.Fatalf("current = %q, want the OSC 7577 record", got)
	}
	s.Apply(Result{Outcome: Clear, PID: 4242, Time: testTime}, t0)
	if got := current(t, s); got != "claude --resume "+uuidA {
		t.Fatalf("current = %q, want the hook record back", got)
	}
}

// Order of acceptance, not the time of the report, decides which is latest.
func TestRecordLatestIsByAcceptanceOrder(t *testing.T) {
	s := NewStore()
	s.Apply(accept(5151, testTime+30, "pi", "--session", uuidA), t0)
	s.Apply(accept(4242, testTime, "pi", "--session", uuidB), t0)
	if got := current(t, s); got != "pi --session "+uuidB {
		t.Fatalf("current = %q, want the record accepted last", got)
	}
	s.SetHook([]string{"claude", "--resume", uuidA}, nil, "/x", "hook:claude", t0)
	s.Apply(Result{Outcome: RejectOwner, PID: 4242, Time: testTime}, t0)
	if got := current(t, s); got != "claude --resume "+uuidA {
		t.Fatalf("current = %q, want the hook record", got)
	}
	s.ClearHook()
	if got := current(t, s); got != "pi --session "+uuidA {
		t.Fatalf("current = %q, want process 5151's record", got)
	}
}

func TestRecordClearKeepsOtherPIDs(t *testing.T) {
	s := NewStore()
	s.Apply(accept(4242, testTime, "pi", "--session", uuidA), t0)
	s.Apply(accept(5151, testTime, "pi", "--session", uuidB), t0)
	s.Apply(Result{Outcome: Clear, PID: 4242, Time: testTime + 5}, t0)

	if got := s.OwnerPIDs(); fmt.Sprint(got) != "[4242 5151]" {
		t.Fatalf("OwnerPIDs = %v, want 4242 still watched for its time and 5151", got)
	}
	if got := current(t, s); got != "pi --session "+uuidB {
		t.Fatalf("current = %q, want process 5151's record", got)
	}
	if last, ok := s.LastTime(4242); !ok || last != testTime+5 {
		t.Fatalf("LastTime(4242) = %d, %v; want the clear's time", last, ok)
	}
}

func TestRecordRejectOwnerKeepsLastTime(t *testing.T) {
	s := NewStore()
	s.SetHook([]string{"claude", "--resume", uuidA}, nil, "/x", "hook:claude", t0)
	s.Apply(accept(4242, testTime, "pi", "--session", uuidA), t0)
	s.Apply(accept(5151, testTime, "pi", "--session", uuidB), t0)
	s.Apply(Result{Outcome: RejectOwner, PID: 4242, Time: testTime + 10}, t0)

	if last, ok := s.LastTime(4242); !ok || last != testTime {
		t.Fatalf("LastTime(4242) = %d, %v; want the accepted %d kept", last, ok, testTime)
	}
	if r, _ := s.Current(); r.OwnerPID != 5151 {
		t.Fatalf("Current = %+v, want process 5151's record", r)
	}
	if !s.HasHook() {
		t.Fatal("the hook record was removed")
	}
}

func TestRecordDiscardChangesNothing(t *testing.T) {
	s := NewStore()
	s.Apply(accept(4242, testTime, "pi", "--session", uuidA), t0)
	s.Apply(Result{Outcome: Discard, PID: 4242, Time: testTime + 10}, t0)
	if got := current(t, s); got != "pi --session "+uuidA {
		t.Fatalf("current = %q, want the record kept", got)
	}
	if last, _ := s.LastTime(4242); last != testTime {
		t.Fatalf("LastTime = %d, want %d", last, testTime)
	}
}

// Check reads the store's last accepted time: the same time passes, an older
// one is discarded, and another process is independent.
func TestRecordMonotonicThroughCheck(t *testing.T) {
	s := NewStore()
	d := deps()
	d.LastTime = s.LastTime
	apply := func(pid int, ts int64) Outcome {
		res := Check(sign(piBody(pid, ts), testToken), testNow, d)
		s.Apply(res, t0)
		return res.Outcome
	}
	if got := apply(4242, testTime); got != Accept {
		t.Fatalf("first = %v, want accept", got)
	}
	if got := apply(4242, testTime); got != Accept {
		t.Fatalf("same time = %v, want accept", got)
	}
	if got := apply(4242, testTime-10); got != Discard {
		t.Fatalf("older time = %v, want discard", got)
	}
	if got := apply(5151, testTime-10); got != Accept {
		t.Fatalf("other pid = %v, want accept", got)
	}
}

func TestRecordOwnerGoneRemovesTime(t *testing.T) {
	s := NewStore()
	s.Apply(accept(4242, testTime, "pi", "--session", uuidA), t0)
	s.Apply(accept(5151, testTime, "pi", "--session", uuidB), t0)
	s.OwnerGone(4242)

	if _, ok := s.LastTime(4242); ok {
		t.Fatal("LastTime(4242) kept after the owner exited")
	}
	if got := s.OwnerPIDs(); fmt.Sprint(got) != "[5151]" {
		t.Fatalf("OwnerPIDs = %v, want [5151]", got)
	}
	if got := current(t, s); got != "pi --session "+uuidB {
		t.Fatalf("current = %q, want process 5151's record", got)
	}
}

func TestRecordSlotLimitDropsOldest(t *testing.T) {
	s := NewStore()
	for pid := 1001; pid <= 1000+MaxPIDSlots; pid++ {
		s.Apply(accept(pid, testTime, "pi", "--session", uuidA), t0)
	}
	// Refreshing 1001 makes 1002 the oldest.
	s.Apply(accept(1001, testTime, "pi", "--session", uuidB), t0)
	s.Apply(accept(2000, testTime, "pi", "--session", uuidA), t0)

	s.mu.Lock()
	n := len(s.pids)
	_, has1001 := s.pids[1001]
	_, has1002 := s.pids[1002]
	_, has2000 := s.pids[2000]
	s.mu.Unlock()
	if n != MaxPIDSlots || !has1001 || has1002 || !has2000 {
		t.Fatalf("slots = %d (1001=%v 1002=%v 2000=%v), want %d without 1002", n, has1001, has1002, has2000, MaxPIDSlots)
	}
}

func TestRecordCurrentIsACopy(t *testing.T) {
	s := NewStore()
	s.SetHook([]string{"claude", "--resume", uuidA}, nil, "/x", "hook:claude", t0)
	r, _ := s.Current()
	r.Argv[0] = "tampered"
	if got := current(t, s); got != "claude --resume "+uuidA {
		t.Fatalf("current = %q, want the caller's write not to reach the store", got)
	}
}

// Tabghostty: resume-keep-flags task 5.1 — the hook record's kept flags.

func TestRecordHookFlagsAreCopies(t *testing.T) {
	s := NewStore()
	flags := []string{"--model", "opus"}
	s.SetHook([]string{"claude", "--resume", uuidA}, flags, "/x", "hook:claude", t0)
	flags[1] = "tampered"

	r, ok := s.Current()
	if !ok || strings.Join(r.Flags, " ") != "--model opus" {
		t.Fatalf("Current().Flags = %q, want the flags as accepted", r.Flags)
	}
	r.Flags[1] = "tampered"
	if again, _ := s.Current(); strings.Join(again.Flags, " ") != "--model opus" {
		t.Fatalf("Current().Flags = %q, want the caller's write not to reach the store", again.Flags)
	}
}

func TestRecordHookWithoutFlags(t *testing.T) {
	s := NewStore()
	s.SetHook([]string{"claude", "--resume", uuidA}, nil, "/x", "hook:claude", t0)
	if r, _ := s.Current(); r.Flags != nil {
		t.Fatalf("Current().Flags = %#v, want nil", r.Flags)
	}
	s.SetHook([]string{"claude", "--resume", uuidA}, []string{}, "/x", "hook:claude", t0)
	if r, _ := s.Current(); r.Flags != nil {
		t.Fatalf("Current().Flags = %#v, want an empty list kept as nil", r.Flags)
	}
}

func TestRecordOSC7577HasNoFlags(t *testing.T) {
	s := NewStore()
	s.SetHook([]string{"claude", "--resume", uuidA}, []string{"--model", "opus"}, "/x", "hook:claude", t0)
	s.Apply(accept(4242, testTime, "pi", "--session", uuidB), t0)

	r, _ := s.Current()
	if r.Source != SourceOSC7577 || r.Flags != nil {
		t.Fatalf("Current = %+v, want the OSC 7577 record with no flags", r)
	}
}
