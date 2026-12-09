// Tabghostty: add-program-status — tests for daemon-connection「Agent state
// message and progress」 and program-status「Program status capability
// announcement」.
package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/sudabon/webtabinal/internal/agentdetect"
	"github.com/sudabon/webtabinal/internal/osc"
	"github.com/sudabon/webtabinal/internal/programstatus"
)

func TestAgentStateFrameCarriesMessageAndProgress(t *testing.T) {
	progress := 40
	msg := agentStateMsg(agentdetect.Snapshot{
		SessionID: "s1",
		AgentID:   agentdetect.IDClaude,
		State:     agentdetect.StateWorking,
		Signal:    agentdetect.SignalProgram,
		Message:   "Running tests",
		Progress:  &progress,
	})
	if msg["agent_state_message"] != "Running tests" || msg["agent_state_progress"] != 40 {
		t.Fatalf("frame = %#v, want message and progress", msg)
	}
	if msg["agent_state_signal"] != agentdetect.SignalProgram {
		t.Fatalf("frame = %#v, want signal program", msg)
	}
}

func TestAgentStateFrameOmitsEmptyMessageAndProgress(t *testing.T) {
	msg := agentStateMsg(agentdetect.Snapshot{SessionID: "s1", State: agentdetect.StateIdle})
	for _, key := range []string{"agent_state_message", "agent_state_progress"} {
		if _, ok := msg[key]; ok {
			t.Fatalf("frame = %#v, want %s omitted", msg, key)
		}
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "agent_state_message") || strings.Contains(string(raw), "agent_state_progress") {
		t.Fatalf("encoded frame = %s, want the fields omitted", raw)
	}
}

func TestZeroProgressIsSent(t *testing.T) {
	zero := 0
	msg := agentStateMsg(agentdetect.Snapshot{SessionID: "s1", State: agentdetect.StateWorking, Progress: &zero})
	if v, ok := msg["agent_state_progress"]; !ok || v != 0 {
		t.Fatalf("frame = %#v, want progress 0 sent", msg)
	}
}

func TestSessionsListCarriesMessageAndProgress(t *testing.T) {
	a := newAgentHub(t, "claude")
	progress := 70
	a.eng.OnProgramStatus(a.sess.ID, &programstatus.Aggregate{State: "working", Progress: &progress, Message: "Compiling"})

	raw, err := json.Marshal(map[string]any{"t": "sessions", "list": a.hub.manager.List()})
	if err != nil {
		t.Fatal(err)
	}
	var frame struct {
		List []map[string]any `json:"list"`
	}
	if err := json.Unmarshal(raw, &frame); err != nil {
		t.Fatal(err)
	}
	if len(frame.List) != 1 {
		t.Fatalf("list = %s, want one session", raw)
	}
	entry := frame.List[0]
	if entry["agent_state_message"] != "Compiling" || entry["agent_state_progress"] != float64(70) || entry["agent_state_signal"] != "program" {
		t.Fatalf("entry = %#v, want message, progress and signal program", entry)
	}

	a.eng.OnProgramStatus(a.sess.ID, nil)
	raw, err = json.Marshal(a.hub.manager.List())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "agent_state_message") || strings.Contains(string(raw), "agent_state_progress") {
		t.Fatalf("list = %s, want the fields omitted once the status goes", raw)
	}
}

func TestProgramStatusEventsDoNotSendStateFrames(t *testing.T) {
	a := newAgentHub(t, "")
	report := &osc.ProgramReport{State: "working"}
	a.hub.broadcastStateFromEvent(a.sess, osc.Event{Kind: osc.EventProgramStatus, Program: report})
	a.hub.broadcastStateFromEvent(a.sess, osc.Event{Kind: osc.EventTerminalReset})
	if n := len(a.conn.send); n != 0 {
		t.Fatalf("%d frames sent for program status events, want none", n)
	}
	a.hub.broadcastStateFromEvent(a.sess, osc.Event{Kind: osc.EventPrompt})
	if msg := recvJSON(t, a.conn); msg["t"] != "state" {
		t.Fatalf("frame = %#v, want the usual state frame for a shell event", msg)
	}
}

func TestProgramStatusCapabilityFollowsSettings(t *testing.T) {
	_, store, _, hub := newCapabilitiesTestServer(t)
	if caps := hub.capabilities(); !slices.Contains(caps, "program_status") {
		t.Fatalf("caps = %v, want program_status with the defaults", caps)
	}
	for _, state := range []map[string]any{
		{"program_status": false},
		{"program_status": true, "enabled": false},
	} {
		if _, err := store.Patch(map[string]any{"state": state}); err != nil {
			t.Fatal(err)
		}
		if caps := hub.capabilities(); slices.Contains(caps, "program_status") {
			t.Fatalf("caps = %v after %v, want program_status omitted", caps, state)
		}
	}
}

func TestDefaultHelloAndRESTListProgramStatus(t *testing.T) {
	httpSrv, store, _, _ := newCapabilitiesTestServer(t)
	conn := dialCapabilitiesWS(t, httpSrv, store.AuthToken())
	_, hello := readTextJSONFrame(t, conn)
	if hello["t"] != "hello" || !slices.Contains(anyStrings(hello["caps"]), "program_status") {
		t.Fatalf("hello = %#v, want program_status", hello)
	}

	req, err := http.NewRequest(http.MethodGet, httpSrv.URL+"/api/capabilities", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+store.AuthToken())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(anyStrings(body["caps"]), "program_status") {
		t.Fatalf("REST caps = %#v, want program_status", body["caps"])
	}
}

func TestHelloIsSentAgainWhenCapabilitiesChange(t *testing.T) {
	httpSrv, store, _, _ := newCapabilitiesTestServer(t)
	conn := dialCapabilitiesWS(t, httpSrv, store.AuthToken())
	readUntil(t, conn, "sessions")

	// A change that leaves the capability list alone sends no hello. A read
	// timeout would break the connection, so this is checked by order: had
	// that change sent a hello, it would be the next one read, and it would
	// still list program_status.
	patchConfig(t, httpSrv, store.AuthToken(), `{"state":{"notify_on_done":false}}`)

	patchConfig(t, httpSrv, store.AuthToken(), `{"state":{"enabled":false}}`)
	frame := nextFrameOfType(conn, "hello", 3*time.Second)
	if frame == nil {
		t.Fatal("no new hello after state.enabled=false")
	}
	if caps := anyStrings(frame["caps"]); caps == nil || slices.Contains(caps, "program_status") {
		t.Fatalf("hello caps = %#v, want a list without program_status (an unchanged list was announced again?)", frame["caps"])
	}

	patchConfig(t, httpSrv, store.AuthToken(), `{"state":{"enabled":true}}`)
	frame = nextFrameOfType(conn, "hello", 3*time.Second)
	if frame == nil || !slices.Contains(anyStrings(frame["caps"]), "program_status") {
		t.Fatalf("hello = %#v after state.enabled=true, want program_status back", frame)
	}
}

func TestTurningProgramStatusOffClearsRecordsThroughTheAPI(t *testing.T) {
	httpSrv, store, mgr, _ := newCapabilitiesTestServer(t)
	s, err := mgr.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.ProgramStatus().Apply(osc.ProgramReport{State: "done"})
	patchConfig(t, httpSrv, store.AuthToken(), `{"state":{"program_status":false}}`)
	if n := s.ProgramStatus().Len(); n != 0 {
		t.Fatalf("records = %d, want 0 after PATCH state.program_status=false", n)
	}
}

func patchConfig(t *testing.T, httpSrv *httptest.Server, token, body string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPatch, httpSrv.URL+"/api/config", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpSrv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH %s = %d", body, resp.StatusCode)
	}
}

func readUntil(t *testing.T, conn *websocket.Conn, frameType string) {
	t.Helper()
	if nextFrameOfType(conn, frameType, 5*time.Second) == nil {
		t.Fatalf("no %s frame", frameType)
	}
}

// nextFrameOfType reads text frames until one of frameType arrives, or
// returns nil when none arrives within wait.
func nextFrameOfType(conn *websocket.Conn, frameType string, wait time.Duration) map[string]any {
	deadline := time.Now().Add(wait)
	for {
		if err := conn.SetReadDeadline(deadline); err != nil {
			return nil
		}
		kind, data, err := conn.ReadMessage()
		if err != nil {
			return nil
		}
		if kind != websocket.TextMessage {
			continue
		}
		var msg map[string]any
		if json.Unmarshal(data, &msg) == nil && msg["t"] == frameType {
			return msg
		}
	}
}

func anyStrings(v any) []string {
	list, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
