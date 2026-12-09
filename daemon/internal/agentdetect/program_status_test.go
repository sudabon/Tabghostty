// Tabghostty: add-program-status — tests for agent-state-detection「Program
// status takes precedence over screen inference」「Done and error states」
// 「Screen inference resumes without program status」「Program status changes
// refresh the agent state」.
package agentdetect

import (
	"testing"
	"time"

	"github.com/sudabon/webtabinal/internal/programstatus"
)

func status(state string) *programstatus.Aggregate {
	return &programstatus.Aggregate{State: state}
}

func progressOf(v int) *int { return &v }

func recordSnaps(h *harness) *[]Snapshot {
	var snaps []Snapshot
	h.engine.Subscribe(func(s Snapshot) { snaps = append(snaps, s) })
	return &snaps
}

func TestProgramStatusOverridesBlockedScreenPattern(t *testing.T) {
	h := newHarness(t, nil)
	identifyClaude(h)
	h.engine.OnProgramStatus(h.id, status("working"))
	h.screen.set("Do you want to proceed?")
	h.engine.OnOutput(h.id, 40)
	flushDebounce(h)

	s := mustSnap(t, h.engine, h.id)
	if s.State != StateWorking || s.Signal != SignalProgram {
		t.Fatalf("snapshot = %+v, want working from program", s)
	}
}

func TestProgramStatusSurvivesQuiescence(t *testing.T) {
	h := newHarness(t, nil)
	identifyClaude(h)
	h.engine.OnProgramStatus(h.id, status("working"))
	h.screen.set("  ❯  ")
	h.engine.OnOutput(h.id, 40)
	h.clock.Advance(10 * time.Second)

	s := mustSnap(t, h.engine, h.id)
	if s.State != StateWorking || s.Signal != SignalProgram {
		t.Fatalf("snapshot = %+v, want working after 10 s of quiet", s)
	}
}

func TestProgramStatusIgnoresOSCNotification(t *testing.T) {
	h := newHarness(t, nil)
	identifyClaude(h)
	h.engine.OnProgramStatus(h.id, status("working"))
	h.engine.OnOSC(h.id, OSC9)
	h.clock.Advance(time.Second)

	if s := mustSnap(t, h.engine, h.id); s.State != StateWorking {
		t.Fatalf("snapshot = %+v, want OSC 9 ignored while program status is set", s)
	}
}

func TestProgramStatusBlockedDetailIsKind(t *testing.T) {
	h := newHarness(t, nil)
	identifyClaude(h)
	h.engine.OnProgramStatus(h.id, &programstatus.Aggregate{State: "blocked", Kind: "permission"})

	s := mustSnap(t, h.engine, h.id)
	if s.State != StateBlocked || s.Signal != SignalProgram || s.Detail != "permission" {
		t.Fatalf("snapshot = %+v, want blocked/program/permission", s)
	}

	h.engine.OnProgramStatus(h.id, status("blocked"))
	if s := mustSnap(t, h.engine, h.id); s.Detail != "" {
		t.Fatalf("detail = %q, want none without a kind", s.Detail)
	}
}

func TestProgramStatusDoneAndError(t *testing.T) {
	h := newHarness(t, nil)
	identifyClaude(h)
	for _, st := range []State{StateDone, StateError} {
		h.engine.OnProgramStatus(h.id, status(string(st)))
		s := mustSnap(t, h.engine, h.id)
		if s.State != st || s.Signal != SignalProgram {
			t.Fatalf("snapshot = %+v, want %s from program", s, st)
		}
	}
}

func TestProgramStatusWithoutManifestUsesAppThenProgram(t *testing.T) {
	h := newHarness(t, nil)
	h.engine.OnCommandStart(h.id, "./deploy.sh")
	if s := mustSnap(t, h.engine, h.id); s.State != StateNone {
		t.Fatalf("setup: %+v, want none for an unknown command", s)
	}

	h.engine.OnProgramStatus(h.id, &programstatus.Aggregate{State: "working", App: "terraform"})
	if s := mustSnap(t, h.engine, h.id); s.AgentID != "terraform" || s.State != StateWorking {
		t.Fatalf("snapshot = %+v, want agent terraform working", s)
	}

	h.engine.OnProgramStatus(h.id, status("working"))
	if s := mustSnap(t, h.engine, h.id); s.AgentID != "program" || s.State != StateWorking {
		t.Fatalf("snapshot = %+v, want agent program working", s)
	}
}

func TestProgramStatusManifestIdentityBeatsApp(t *testing.T) {
	h := newHarness(t, nil)
	identifyClaude(h)
	h.engine.OnProgramStatus(h.id, &programstatus.Aggregate{State: "working", App: "claude-code"})
	if s := mustSnap(t, h.engine, h.id); s.AgentID != IDClaude {
		t.Fatalf("agent = %q, want the manifest identity %q", s.AgentID, IDClaude)
	}
}

func TestProgramStatusClearedResumesScreenInference(t *testing.T) {
	h := newHarness(t, nil)
	identifyClaude(h)
	h.engine.OnProgramStatus(h.id, &programstatus.Aggregate{State: "done", Message: "Finished"})
	h.screen.set("  ❯  ")

	h.engine.OnProgramStatus(h.id, nil)
	h.clock.Advance(2 * time.Second)

	s := mustSnap(t, h.engine, h.id)
	if s.Signal == SignalProgram || s.State != StateIdle || s.Message != "" {
		t.Fatalf("snapshot = %+v, want idle from the screen with no message", s)
	}
}

func TestProgramStatusClearedWhileScreenShowsWork(t *testing.T) {
	h := newHarness(t, nil)
	identifyClaude(h)
	h.engine.OnProgramStatus(h.id, status("idle"))
	h.screen.set("esc to interrupt")

	h.engine.OnProgramStatus(h.id, nil)
	h.clock.Advance(0)

	s := mustSnap(t, h.engine, h.id)
	if s.State != StateWorking || s.Signal != SignalScreen {
		t.Fatalf("snapshot = %+v, want working from the screen at once", s)
	}
}

func TestProgramStatusClearedWithoutManifestIsNone(t *testing.T) {
	h := newHarness(t, nil)
	h.engine.OnCommandStart(h.id, "./deploy.sh")
	h.engine.OnProgramStatus(h.id, &programstatus.Aggregate{State: "working", App: "terraform"})
	snaps := recordSnaps(h)

	h.engine.OnProgramStatus(h.id, nil)

	s := mustSnap(t, h.engine, h.id)
	if s.State != StateNone || s.AgentID != "" || s.Signal == SignalProgram {
		t.Fatalf("snapshot = %+v, want none", s)
	}
	if len(*snaps) != 1 || (*snaps)[0].State != StateNone {
		t.Fatalf("notifications = %+v, want one none", *snaps)
	}
}

func TestProgramStatusProgressChangeNotifiesWithoutMovingSince(t *testing.T) {
	h := newHarness(t, nil)
	identifyClaude(h)
	snaps := recordSnaps(h)
	h.engine.OnProgramStatus(h.id, &programstatus.Aggregate{State: "working", Progress: progressOf(10)})
	h.clock.Advance(3 * time.Second)
	h.engine.OnProgramStatus(h.id, &programstatus.Aggregate{State: "working", Progress: progressOf(50)})

	if len(*snaps) != 2 {
		t.Fatalf("notifications = %d (%+v), want 2", len(*snaps), *snaps)
	}
	first, second := (*snaps)[0], (*snaps)[1]
	if second.Progress == nil || *second.Progress != 50 {
		t.Fatalf("second progress = %v, want 50", second.Progress)
	}
	if !second.Since.Equal(first.Since) {
		t.Fatalf("since moved from %v to %v on a progress-only change", first.Since, second.Since)
	}
}

func TestProgramStatusMessageAndKindChangesNotify(t *testing.T) {
	h := newHarness(t, nil)
	identifyClaude(h)
	snaps := recordSnaps(h)
	h.engine.OnProgramStatus(h.id, &programstatus.Aggregate{State: "blocked", Kind: "question"})
	h.engine.OnProgramStatus(h.id, &programstatus.Aggregate{State: "blocked", Kind: "auth"})
	h.engine.OnProgramStatus(h.id, &programstatus.Aggregate{State: "blocked", Kind: "auth", Message: "Log in"})

	if len(*snaps) != 3 {
		t.Fatalf("notifications = %d (%+v), want 3", len(*snaps), *snaps)
	}
	if got := (*snaps)[2]; got.Detail != "auth" || got.Message != "Log in" {
		t.Fatalf("last = %+v, want detail auth and message", got)
	}
}

func TestProgramStatusAppChangeNotifiesAndMovesSince(t *testing.T) {
	h := newHarness(t, nil)
	h.engine.OnCommandStart(h.id, "./deploy.sh")
	snaps := recordSnaps(h)
	h.engine.OnProgramStatus(h.id, &programstatus.Aggregate{State: "working", App: "a"})
	h.clock.Advance(time.Second)
	h.engine.OnProgramStatus(h.id, &programstatus.Aggregate{State: "working", App: "b"})

	if len(*snaps) != 2 || (*snaps)[1].AgentID != "b" || (*snaps)[1].Since.Equal((*snaps)[0].Since) {
		t.Fatalf("notifications = %+v, want a second one for agent b with a new since", *snaps)
	}
}

func TestProgramStatusSameReportDoesNotNotifyAgain(t *testing.T) {
	h := newHarness(t, nil)
	identifyClaude(h)
	snaps := recordSnaps(h)
	h.engine.OnProgramStatus(h.id, &programstatus.Aggregate{State: "working", Progress: progressOf(10), Message: "Build"})
	h.engine.OnProgramStatus(h.id, &programstatus.Aggregate{State: "working", Progress: progressOf(10), Message: "Build"})
	h.engine.OnOutput(h.id, 40)
	flushDebounce(h)
	h.clock.Advance(5 * time.Second)

	if len(*snaps) != 1 {
		t.Fatalf("notifications = %d (%+v), want 1", len(*snaps), *snaps)
	}
}

func TestProgramStatusAppliesWithoutDebounce(t *testing.T) {
	h := newHarness(t, nil)
	identifyClaude(h)
	h.engine.OnProgramStatus(h.id, status("blocked"))
	// No clock advance: the report applies synchronously.
	if s := mustSnap(t, h.engine, h.id); s.State != StateBlocked {
		t.Fatalf("snapshot = %+v, want blocked at once", s)
	}
}

func TestNilProgramStatusOnSessionThatNeverReportedChangesNothing(t *testing.T) {
	h := newHarness(t, nil)
	identifyCodex(h)
	h.screen.set("Allow this command to run?")
	h.engine.OnOutput(h.id, 4)
	flushDebounce(h)
	before := mustSnap(t, h.engine, h.id)
	snaps := recordSnaps(h)
	calls := h.screen.snapshots()

	h.engine.OnProgramStatus(h.id, nil)

	if after := mustSnap(t, h.engine, h.id); after != before {
		t.Fatalf("snapshot changed from %+v to %+v", before, after)
	}
	if len(*snaps) != 0 || h.screen.snapshots() != calls {
		t.Fatalf("nil status on a session that never reported triggered work: %d notifications, %d screen reads", len(*snaps), h.screen.snapshots()-calls)
	}
}

func TestDisableDropsProgramStatus(t *testing.T) {
	h := newHarness(t, nil)
	identifyClaude(h)
	h.engine.OnProgramStatus(h.id, status("working"))
	h.engine.Configure(RuntimeConfig{Enabled: false, Debounce: DefaultDebounce, Quiescence: DefaultQuiescence, BottomLines: 15})
	if s := mustSnap(t, h.engine, h.id); s.State != StateNone || s.Signal == SignalProgram {
		t.Fatalf("disabled snapshot = %+v, want none", s)
	}
	h.engine.Configure(RuntimeConfig{Enabled: true, Debounce: DefaultDebounce, Quiescence: DefaultQuiescence, BottomLines: 15})
	h.clock.Advance(0)
	if s := mustSnap(t, h.engine, h.id); s.Signal == SignalProgram {
		t.Fatalf("re-enabled snapshot = %+v, want screen inference", s)
	}
}

func TestProgramStatusMessageAndProgressOnlyWhileInEffect(t *testing.T) {
	h := newHarness(t, nil)
	identifyClaude(h)
	h.engine.OnProgramStatus(h.id, &programstatus.Aggregate{State: "working", Progress: progressOf(70), Message: "Tests"})
	s := mustSnap(t, h.engine, h.id)
	if s.Message != "Tests" || s.Progress == nil || *s.Progress != 70 {
		t.Fatalf("snapshot = %+v, want message and progress", s)
	}
	h.engine.OnProgramStatus(h.id, nil)
	s = mustSnap(t, h.engine, h.id)
	if s.Message != "" || s.Progress != nil {
		t.Fatalf("snapshot = %+v, want no message or progress after the status goes", s)
	}
}
