package agentdetect

import (
	"os"
	"path/filepath"
	"testing"
)

func identifyAgy(h *harness) {
	h.engine.OnCommandStart(h.id, "agy")
}

func TestAgyRecognizedByCommand(t *testing.T) {
	for _, cmd := range []string{
		"agy",
		"agy --resume",
		"/opt/tools/bin/agy --resume",
		"./agy",
		"  /opt/tools/bin/agy",
	} {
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
	for _, cmd := range []string{
		"agyx",
		"magy",
		"vim /opt/tools/bin/agy",
		"cat /usr/local/bin/agy",
		"echo agy",
		"/opt/tools/bin/magy",
		"/opt/tools/bin/agyx",
	} {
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

func TestAgyPathArgumentInVimRemainsGeneric(t *testing.T) {
	h := newHarness(t, nil)
	h.engine.OnCommandStart(h.id, "vim /opt/tools/bin/agy")
	h.engine.OnForegroundInfo(h.id, ForegroundInfo{Executable: "vim", UsingAlt: true})
	s := mustSnap(t, h.engine, h.id)
	if s.AgentID != IDGeneric {
		t.Fatalf("agent_id = %q, want %q", s.AgentID, IDGeneric)
	}
}

func TestAgyLocalManifestWithDifferentIDWinsOverBundled(t *testing.T) {
	dir := t.TempDir()
	local := validJSON("antigravity", map[string]any{
		"display_name": "Local Antigravity",
		"match": map[string]any{
			"executables":      []string{"agy"},
			"command_patterns": []string{"^\\s*(\\S*/)?agy(\\s|$)"},
		},
	})
	if err := os.WriteFile(filepath.Join(dir, "antigravity.json"), local, 0o644); err != nil {
		t.Fatal(err)
	}
	reg := Load(LoadOptions{LocalDir: dir})
	if len(reg.Errors()) != 0 {
		t.Fatalf("registry errors: %v", reg.Errors())
	}

	t.Run("executable", func(t *testing.T) {
		h := newHarness(t, reg)
		h.engine.OnForegroundInfo(h.id, ForegroundInfo{Executable: "agy"})
		s := mustSnap(t, h.engine, h.id)
		if s.AgentID != "antigravity" {
			t.Fatalf("agent_id = %q, want antigravity", s.AgentID)
		}
	})
	t.Run("command", func(t *testing.T) {
		h := newHarness(t, reg)
		h.engine.OnCommandStart(h.id, "/opt/tools/bin/agy --resume")
		s := mustSnap(t, h.engine, h.id)
		if s.AgentID != "antigravity" {
			t.Fatalf("agent_id = %q, want antigravity", s.AgentID)
		}
	})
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
