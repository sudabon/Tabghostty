// Tabghostty: add-program-status — tests for program-status「Program status
// attention notifications」 (agent_done / agent_error, and how reported idle
// and blocked are notified).
package server

import (
	"testing"

	"github.com/sudabon/webtabinal/internal/agentdetect"
	"github.com/sudabon/webtabinal/internal/notifyarbiter"
)

// programTransition delivers a program-reported state after from.
func (a *agentHub) programTransition(from agentdetect.State, to agentdetect.State, message string) {
	a.hub.mu.Lock()
	if from == "" {
		delete(a.hub.lastAgent, a.sess.ID)
	} else {
		a.hub.lastAgent[a.sess.ID] = from
	}
	a.hub.mu.Unlock()
	a.hub.onAgentSnapshot(agentdetect.Snapshot{
		SessionID: a.sess.ID,
		AgentID:   agentdetect.IDClaude,
		State:     to,
		Since:     a.clock.Now(),
		Signal:    agentdetect.SignalProgram,
		Message:   message,
	})
}

func (a *agentHub) patchState(t *testing.T, state map[string]any) {
	t.Helper()
	if _, err := a.store.Patch(map[string]any{"state": state}); err != nil {
		t.Fatal(err)
	}
}

func TestReportedDoneNotifiesOnce(t *testing.T) {
	a := newAgentHub(t, "claude")
	a.programTransition(agentdetect.StateWorking, agentdetect.StateDone, "Refactor finished")

	msg := a.nextNotify(t)
	if msg == nil {
		t.Fatal("expected an agent_done notify frame")
	}
	if msg["kind"] != "agent_done" || msg["source"] != "program" {
		t.Fatalf("frame = %#v, want kind agent_done from program", msg)
	}
	if msg["title"] != "Claude Code" || msg["body"] != "Refactor finished" {
		t.Fatalf("frame = %#v, want title Claude Code and the message as body", msg)
	}
	if extra := a.nextNotify(t); extra != nil {
		t.Fatalf("expected exactly one notify, got another: %#v", extra)
	}
}

func TestReportedDoneAndErrorWithoutMessage(t *testing.T) {
	for state, want := range map[agentdetect.State][2]string{
		agentdetect.StateDone:  {"agent_done", "Done"},
		agentdetect.StateError: {"agent_error", "Error"},
	} {
		t.Run(string(state), func(t *testing.T) {
			a := newAgentHub(t, "claude")
			a.programTransition(agentdetect.StateWorking, state, "")
			msg := a.nextNotify(t)
			if msg == nil || msg["kind"] != want[0] || msg["body"] != want[1] {
				t.Fatalf("frame = %#v, want kind %s body %s", msg, want[0], want[1])
			}
		})
	}
}

func TestReportedErrorWithMessage(t *testing.T) {
	a := newAgentHub(t, "claude")
	a.programTransition(agentdetect.StateBlocked, agentdetect.StateError, "Tests failed")
	msg := a.nextNotify(t)
	if msg == nil || msg["kind"] != "agent_error" || msg["body"] != "Tests failed" || msg["source"] != "program" {
		t.Fatalf("frame = %#v, want agent_error with the message", msg)
	}
}

func TestDoneFromNoneDoesNotNotify(t *testing.T) {
	for name, from := range map[string]agentdetect.State{"none": agentdetect.StateNone, "first sight": ""} {
		t.Run(name, func(t *testing.T) {
			a := newAgentHub(t, "claude")
			a.programTransition(from, agentdetect.StateDone, "old result")
			if msg := a.nextNotify(t); msg != nil {
				t.Fatalf("done straight from none notified: %#v", msg)
			}
			a.programTransition(from, agentdetect.StateError, "")
			if msg := a.nextNotify(t); msg != nil {
				t.Fatalf("error straight from none notified: %#v", msg)
			}
		})
	}
}

func TestRepeatedDoneDoesNotNotifyAgain(t *testing.T) {
	a := newAgentHub(t, "claude")
	a.programTransition(agentdetect.StateDone, agentdetect.StateDone, "again")
	if msg := a.nextNotify(t); msg != nil {
		t.Fatalf("done -> done notified: %#v", msg)
	}
}

func TestDoneNotificationSettings(t *testing.T) {
	for name, state := range map[string]map[string]any{
		"notify_on_done off": {"notify_on_done": false},
		"program_status off": {"program_status": false},
		"detection off":      {"enabled": false},
	} {
		t.Run(name, func(t *testing.T) {
			a := newAgentHub(t, "claude")
			a.patchState(t, state)
			a.programTransition(agentdetect.StateWorking, agentdetect.StateDone, "")

			var sawAgentState bool
			for len(a.conn.send) > 0 {
				msg := recvJSON(t, a.conn)
				switch msg["t"] {
				case "notify":
					t.Fatalf("notified with %s: %#v", name, msg)
				case "agent_state":
					sawAgentState = msg["agent_state"] == "done"
				}
			}
			if !sawAgentState {
				t.Fatal("agent_state frame did not still say done")
			}
		})
	}
}

func TestReportedIdleNeverNotifiesPromptReturn(t *testing.T) {
	a := newAgentHub(t, "claude")
	a.enableIdleNotify(t)
	a.programTransition(agentdetect.StateWorking, agentdetect.StateIdle, "")
	if msg := a.nextNotify(t); msg != nil {
		t.Fatalf("reported idle notified: %#v", msg)
	}
}

func TestReportedBlockedFollowsNotifyOnBlocked(t *testing.T) {
	a := newAgentHub(t, "claude")
	a.programTransition(agentdetect.StateWorking, agentdetect.StateBlocked, "Approve deploy?")
	msg := a.nextNotify(t)
	if msg == nil || msg["kind"] != "agent_blocked" || msg["body"] != "Waiting for input" || msg["source"] != "program" {
		t.Fatalf("frame = %#v, want agent_blocked from program with the usual body", msg)
	}

	b := newAgentHub(t, "claude")
	b.patchState(t, map[string]any{"notify_on_blocked": false})
	b.programTransition(agentdetect.StateWorking, agentdetect.StateBlocked, "")
	if msg := b.nextNotify(t); msg != nil {
		t.Fatalf("reported blocked notified with notify_on_blocked off: %#v", msg)
	}
}

func TestStopHookAndReportedDoneNotifyOnce(t *testing.T) {
	t.Run("hook first", func(t *testing.T) {
		a := newAgentHub(t, "claude")
		a.hub.notifyFromHook(a.sess.ID, "Claude Code", "Turn complete", "agent_idle")
		if msg := a.nextNotify(t); msg == nil {
			t.Fatal("expected the hook notify")
		}
		a.clock.Advance(notifyarbiter.Window / 2)
		a.programTransition(agentdetect.StateWorking, agentdetect.StateDone, "")
		if msg := a.nextNotify(t); msg != nil {
			t.Fatalf("reported done within the window notified again: %#v", msg)
		}
	})
	t.Run("report first", func(t *testing.T) {
		a := newAgentHub(t, "claude")
		a.programTransition(agentdetect.StateWorking, agentdetect.StateDone, "")
		if msg := a.nextNotify(t); msg == nil {
			t.Fatal("expected the agent_done notify")
		}
		a.clock.Advance(notifyarbiter.Window / 2)
		a.hub.notifyFromHook(a.sess.ID, "Claude Code", "Turn complete", "agent_idle")
		if msg := a.nextNotify(t); msg != nil {
			t.Fatalf("hook within the window notified again: %#v", msg)
		}
	})
}

func TestAttentionEventTable(t *testing.T) {
	cases := []struct {
		prev   agentdetect.State
		next   agentdetect.State
		signal agentdetect.Signal
		kind   string
	}{
		{"", agentdetect.StateDone, agentdetect.SignalProgram, ""},
		{agentdetect.StateNone, agentdetect.StateError, agentdetect.SignalProgram, ""},
		{agentdetect.StateIdle, agentdetect.StateDone, agentdetect.SignalProgram, "agent_done"},
		{agentdetect.StateError, agentdetect.StateDone, agentdetect.SignalProgram, "agent_done"},
		{agentdetect.StateDone, agentdetect.StateError, agentdetect.SignalProgram, "agent_error"},
		{agentdetect.StateWorking, agentdetect.StateIdle, agentdetect.SignalProgram, ""},
		{agentdetect.StateWorking, agentdetect.StateIdle, agentdetect.SignalScreen, "agent_idle"},
		{"", agentdetect.StateBlocked, agentdetect.SignalProgram, "agent_blocked"},
		{agentdetect.StateDone, agentdetect.StateWorking, agentdetect.SignalProgram, ""},
	}
	for _, tc := range cases {
		kind, _, ok := attentionEvent(tc.prev, agentdetect.Snapshot{State: tc.next, Signal: tc.signal})
		if ok != (tc.kind != "") || kind != tc.kind {
			t.Errorf("%q -> %s (%s): kind = %q ok = %v, want %q", tc.prev, tc.next, tc.signal, kind, ok, tc.kind)
		}
	}
}
