package agentdetect

import (
	"testing"
)

func identifyAgy(h *harness) {
	h.engine.OnCommandStart(h.id, "agy")
}

func TestAgyRecognizedByCommand(t *testing.T) {
	for _, cmd := range []string{"agy", "/opt/tools/bin/agy --resume"} {
		t.Run(cmd, func(t *testing.T) {
			h := newHarness(t, nil)
			h.engine.OnCommandStart(h.id, cmd)
			s := mustSnap(t, h.engine, h.id)
			if s.AgentID != IDAgy {
				t.Fatalf("command %q: agent_id = %q, want %q", cmd, s.AgentID, IDAgy)
			}
		})
	}
}

func TestAgyBackgroundHoldsWorking(t *testing.T) {
	h := newHarness(t, nil)
	identifyAgy(h)
	h.screen.set(
		"────────────────────────",
		"  › ",
		"────────────────────────",
		"● [22:37:41] make daemon-test running",
	)
	h.engine.OnOutput(h.id, 4)
	flushDebounce(h)
	h.clock.Advance(2 * DefaultQuiescence)
	flushDebounce(h)
	s := mustSnap(t, h.engine, h.id)
	if s.State != StateWorking {
		t.Fatalf("state = %s, want working", s.State)
	}
	if s.Signal != SignalScreen {
		t.Fatalf("signal = %s, want screen", s.Signal)
	}
}

func TestAgyBackgroundCompletionReturnsIdle(t *testing.T) {
	cases := []struct {
		name  string
		lines []string
	}{
		{
			name: "line-disappears",
			lines: []string{
				"────────────────────────",
				"  › ",
				"────────────────────────",
			},
		},
		{
			name: "status-changes-to-done",
			lines: []string{
				"────────────────────────",
				"  › ",
				"────────────────────────",
				"● [22:37:41] make daemon-test done",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, nil)
			identifyAgy(h)
			h.screen.set(
				"────────────────────────",
				"  › ",
				"────────────────────────",
				"● [22:37:41] make daemon-test running",
			)
			h.engine.OnOutput(h.id, 4)
			flushDebounce(h)
			if got := mustSnap(t, h.engine, h.id); got.State != StateWorking {
				t.Fatalf("setup: state = %s, want working", got.State)
			}
			h.screen.set(tc.lines...)
			h.engine.OnOutput(h.id, 4)
			flushDebounce(h)
			h.clock.Advance(DefaultQuiescence)
			flushDebounce(h)
			s := mustSnap(t, h.engine, h.id)
			if s.State != StateIdle {
				t.Fatalf("state = %s, want idle", s.State)
			}
		})
	}
}

func TestAgySimilarCommandsNotRecognized(t *testing.T) {
	for _, cmd := range []string{"agyx", "magy"} {
		t.Run(cmd, func(t *testing.T) {
			h := newHarness(t, nil)
			h.engine.OnCommandStart(h.id, cmd)
			s := mustSnap(t, h.engine, h.id)
			if s.AgentID == IDAgy {
				t.Fatalf("command %q unexpectedly identified as %q", cmd, IDAgy)
			}
		})
	}
}

func TestAgyBackgroundLineDoesNotAffectGeneric(t *testing.T) {
	h := newHarness(t, nil)
	h.engine.OnForegroundInfo(h.id, ForegroundInfo{Executable: "vim", UsingAlt: true})
	h.screen.set("● [22:37:41] make daemon-test running")
	h.engine.OnOutput(h.id, 4)
	flushDebounce(h)
	h.clock.Advance(DefaultQuiescence)
	flushDebounce(h)
	s := mustSnap(t, h.engine, h.id)
	if s.AgentID != IDGeneric {
		t.Fatalf("agent_id = %q, want %q", s.AgentID, IDGeneric)
	}
	if s.State != StateIdle {
		t.Fatalf("state = %s, want idle for generic TUI", s.State)
	}
}
