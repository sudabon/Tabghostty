// Tabghostty: a fake GET /api/events for the tests of new --wait, wait, and events
// (openspec/changes/add-automation-cli design D15). Not part of upstream webtabinal; see
// daemon/UPSTREAM.md.

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"testing"
)

// fakeStream serves GET /api/events. Each subscription takes the next script; a script writes
// its lines (flushing each) and then either hangs until the client leaves (hold) or ends the
// response (a lost connection unless it wrote an end line). live, when set, receives further lines
// for the subscription that is open.
type fakeStream struct {
	mu      sync.Mutex
	scripts []streamScript
	queries []string
	live    chan string
}

type streamScript struct {
	lines []string
	hold  bool
}

func (s *fakeStream) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.queries = append(s.queries, r.URL.RawQuery)
		if len(s.scripts) == 0 {
			s.mu.Unlock()
			t.Error("unexpected subscription")
			http.Error(w, "no more scripts", http.StatusInternalServerError)
			return
		}
		script := s.scripts[0]
		s.scripts = s.scripts[1:]
		live := s.live
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.WriteHeader(http.StatusOK)
		flusher := w.(http.Flusher)
		flusher.Flush()
		for _, line := range script.lines {
			_, _ = io.WriteString(w, line+"\n")
			flusher.Flush()
		}
		if !script.hold {
			return
		}
		for {
			select {
			case line := <-live:
				_, _ = io.WriteString(w, line+"\n")
				flusher.Flush()
			case <-r.Context().Done():
				return
			}
		}
	}
}

func (s *fakeStream) subscriptions() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.queries...)
}

// jsonLine encodes one stream line.
func jsonLine(v map[string]any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func firstLine(seq int, sessions ...map[string]any) string {
	list := make([]any, 0, len(sessions))
	for _, s := range sessions {
		list = append(list, s)
	}
	return jsonLine(map[string]any{"t": "sessions", "list": list, "seq": seq, "at": "2026-12-10T01:00:00.000Z"})
}

func stateLine(seq int, sid, state string, exit any) string {
	return jsonLine(map[string]any{"t": "state", "sid": sid, "cwd": "/w", "cmd": "make", "state": state, "exit": exit, "integrated": true, "run_ms": 5, "seq": seq, "at": "2026-12-10T01:00:01.000Z"})
}

func agentLine(seq int, sid, state string) string {
	return jsonLine(map[string]any{"t": "agent_state", "sid": sid, "agent": "claude", "agent_state": state, "agent_state_since": "", "agent_state_signal": "screen", "seq": seq, "at": "2026-12-10T01:00:02.000Z"})
}

func closedLine(seq int, sid string) string {
	return jsonLine(map[string]any{"t": "session_closed", "sid": sid, "seq": seq, "at": "2026-12-10T01:00:03.000Z"})
}

func endLine(reason string) string {
	return jsonLine(map[string]any{"t": "end", "reason": reason})
}

func withState(s map[string]any, state string, exit any) map[string]any {
	s["state"], s["exit"] = state, exit
	return s
}

func withAgent(s map[string]any, state string) map[string]any {
	s["agent"], s["agent_state"] = "claude", state
	return s
}
