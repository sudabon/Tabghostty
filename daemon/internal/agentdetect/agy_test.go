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

// agyInputBox is the input box agy 1.5.19 draws above its task rows and panels.
var agyInputBox = []string{
	"────────────────────────",
	">",
	"────────────────────────",
}

const agyStatusBar = "Model: Gemini 4 Neon | Thinking: high"

// agyScreen joins screen parts and appends blank rows below agy's status bar,
// as agy leaves them when its frame shrinks (0, 1 and 5 rows seen on 1.5.19).
func agyScreen(trailingBlank int, parts ...[]string) []string {
	var lines []string
	for _, p := range parts {
		lines = append(lines, p...)
	}
	for range trailingBlank {
		lines = append(lines, "")
	}
	return lines
}

// agySelectedTaskScreen is the task row after the user opened and closed the
// task details: agy prefixes the selected row with ">".
func agySelectedTaskScreen(trailingBlank int) []string {
	return agyScreen(trailingBlank,
		[]string{"○ Running (go test ./internal/...) (ctrl+o to expand)", ""},
		agyInputBox,
		[]string{
			"> ● [10:51:34] go test ./internal/... running",
			"────────────────────────",
			agyStatusBar,
		},
	)
}

// agyTaskDetailScreen is the task details panel agy shows below its input box.
// The Status row sits 12 rows above the bottom of agy's frame.
func agyTaskDetailScreen(status string, trailingBlank int) []string {
	return agyScreen(trailingBlank,
		[]string{"○ Running (go test ./internal/...) (ctrl+o to expand)", ""},
		agyInputBox,
		[]string{
			"Task Details",
			"",
			"Command: go test ./internal/...",
			"Status:  " + status,
			"Type:    Agent",
			"Started: 2026-11-29 10:51:34",
			"",
			"──────────────",
			"Output",
			"",
			"(no output)",
			"",
			"",
			"  ↑/↓ scroll · pgup/pgdown page · ctrl+end bottom · ctrl+home top · esc back",
			agyStatusBar,
		},
	)
}

func TestAgyRunningTaskViewsHoldWorking(t *testing.T) {
	cases := []struct {
		name  string
		lines []string
	}{
		{name: "selected-task-row", lines: agySelectedTaskScreen(5)},
		{name: "task-detail", lines: agyTaskDetailScreen("● running", 0)},
		{name: "task-detail-status-row-17th-from-bottom", lines: agyTaskDetailScreen("● running", 5)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, nil)
			identifyAgy(h)
			h.screen.set(tc.lines...)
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
		})
	}
}

func TestAgyTaskDetailCompletionReturnsIdle(t *testing.T) {
	cases := []struct {
		name  string
		lines []string
	}{
		{name: "status-changes-to-done", lines: agyTaskDetailScreen("● done", 0)},
		{name: "panel-closes", lines: agyScreen(0, agyInputBox, []string{agyStatusBar})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, nil)
			identifyAgy(h)
			h.screen.set(agyTaskDetailScreen("● running", 0)...)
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

func TestAgyConversationRunningLineDoesNotHoldWorking(t *testing.T) {
	h := newHarness(t, nil)
	identifyAgy(h)
	h.screen.set(agyScreen(0,
		[]string{
			"● Checked 1 task (task-373)",
			"○ Running (go test ./internal/...) (ctrl+o to expand)",
			"",
		},
		agyInputBox,
		[]string{agyStatusBar},
	)...)
	h.engine.OnOutput(h.id, 4)
	flushDebounce(h)
	h.clock.Advance(DefaultQuiescence)
	flushDebounce(h)
	s := mustSnap(t, h.engine, h.id)
	if s.State != StateIdle {
		t.Fatalf("state = %s, want idle", s.State)
	}
}

func TestAgyRunningTaskViewsDoNotAffectGeneric(t *testing.T) {
	cases := []struct {
		name  string
		lines []string
	}{
		{name: "selected-task-row", lines: agySelectedTaskScreen(0)},
		{name: "task-detail", lines: agyTaskDetailScreen("● running", 0)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, nil)
			h.engine.OnForegroundInfo(h.id, ForegroundInfo{Executable: "vim", UsingAlt: true})
			h.screen.set(tc.lines...)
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
