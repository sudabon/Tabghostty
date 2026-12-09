//go:build ghostty

// Tabghostty: tests for snapshot attach (ws.go, ws_binary.go, capabilities.go,
// openspec/changes/snapshot-attach design D3, spec bundled-daemon "Snapshot attach" and
// "Binary output frames format"). Not part of upstream webtabinal; see daemon/UPSTREAM.md.

package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/sudabon/webtabinal/internal/session"
	"github.com/sudabon/webtabinal/internal/vtscreen"
	"go.mitchellh.com/libghostty"
)

// newSnapshotHub returns a hub whose sessions run /bin/sh with a small ring buffer.
func newSnapshotHub(t *testing.T, ringBytes int) (*Hub, *session.Manager) {
	t.Helper()
	store := testConfigStore(t)
	if _, err := store.Patch(map[string]any{"shell": "/bin/sh", "ring_buffer_bytes": ringBytes}); err != nil {
		t.Fatal(err)
	}
	mgr := session.NewManager(store, log.New(io.Discard, "", 0))
	t.Cleanup(mgr.Close)
	return NewHub(mgr, store, log.New(io.Discard, "", 0)), mgr
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// waitForQuiet waits until the session's output has stopped for a while.
func waitForQuiet(t *testing.T, s *session.Session) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	last, stableSince := -1, time.Now()
	for {
		n := len(s.Ring.Bytes())
		if n != last {
			last, stableSince = n, time.Now()
		} else if n > 0 && time.Since(stableSince) > 300*time.Millisecond {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the session's output never settled")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func createQuietSession(t *testing.T, mgr *session.Manager) *session.Session {
	t.Helper()
	s, err := mgr.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	waitForQuiet(t, s)
	return s
}

// runScript runs a shell script in the session and waits for its marker on the active screen.
// The marker is printed as "DONE-" + "MARK" so that the echoed command line never matches.
func runScript(t *testing.T, s *session.Session, script string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "script.sh")
	if err := os.WriteFile(path, []byte(script+"\nprintf 'DONE-%s' MARK\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Write([]byte("sh " + path + "\n")); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the script's marker", func() bool {
		snap := s.ScreenSnapshot(vtscreen.SnapshotOptions{Buffer: vtscreen.BufferActive})
		return snap.Available && strings.Contains(strings.Join(snap.Lines, "\n"), "DONE-MARK")
	})
	waitForQuiet(t, s)
}

// sidOf returns the binary frame's payload when it is for sid.
func payloadOf(f []byte, sid string) []byte {
	return f[2+len(sid):]
}

func isStateFrame(f []byte, sid string) bool {
	if wsMessageType(f) != websocket.TextMessage {
		return false
	}
	var msg map[string]any
	return json.Unmarshal(f, &msg) == nil && msg["t"] == "state" && msg["sid"] == sid
}

// kindsOf lists the binary kinds of frames, with 'J' for each JSON frame.
func kindsOf(frames [][]byte) []byte {
	var kinds []byte
	for _, f := range frames {
		if wsMessageType(f) == websocket.BinaryMessage {
			kinds = append(kinds, f[0])
		} else {
			kinds = append(kinds, 'J')
		}
	}
	return kinds
}

// snapshotOf concatenates the 0x04 / 0x05 payloads of frames.
func snapshotOf(frames [][]byte, sid string) []byte {
	var snap []byte
	for _, f := range frames {
		if wsMessageType(f) == websocket.BinaryMessage && (f[0] == binaryKindSnapshot || f[0] == binaryKindSnapshotDone) {
			snap = append(snap, payloadOf(f, sid)...)
		}
	}
	return snap
}

func decodeSnapshot(t *testing.T, snap []byte) *libghostty.Terminal {
	t.Helper()
	d, err := libghostty.NewSnapshotDecoderBytes(snap)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	term, err := d.Decode()
	if err != nil {
		t.Fatalf("decode the attach snapshot: %v", err)
	}
	t.Cleanup(term.Close)
	return term
}

func formatVT(t *testing.T, term *libghostty.Terminal, extras libghostty.FormatterExtras) string {
	t.Helper()
	f, err := libghostty.NewFormatter(term, libghostty.WithFormatterFormat(libghostty.FormatterFormatVT), libghostty.WithFormatterExtras(extras))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out, err := f.FormatString()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// (a) A matching snapshot attach sends 0x04…0x05 instead of the replay, then the output
// buffered during the attach as 0x01, then the state frame.
func TestSnapshotAttachSendsSnapshotThenBufferedOutputThenState(t *testing.T) {
	h, mgr := newSnapshotHub(t, 64*1024)
	sess := createQuietSession(t, mgr)

	// A send queue that is more than half full keeps the attach waiting before the snapshot
	// while the session produces output, so that output is buffered for the attach. The client
	// is registered, so live output reaches it; its socket is never read.
	serverConn, _ := newSocketPair(t)
	c := newTestClient(nil)
	c.conn = serverConn
	const filler = 129 // more than cap/2 of 256
	for i := 0; i < filler; i++ {
		c.send <- []byte("{}")
	}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	t.Cleanup(func() { h.disconnect(c) })

	attached := make(chan struct{})
	go func() {
		h.handleClient(c, clientMsg{T: "attach", SID: sess.ID, Binary: true, Snapshot: vtscreen.LibraryVersion()})
		close(attached)
	}()
	waitUntil(t, "the attach to start", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.replaying[sess.ID]
	})
	if err := sess.Write([]byte("seq 1 200\n")); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "output buffered during the attach", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.pending[sess.ID]) > 0
	})

	for i := 0; i < filler; i++ {
		<-c.send
	}
	var frames [][]byte
	timeout := time.After(10 * time.Second)
collect:
	for {
		select {
		case f := <-c.send:
			frames = append(frames, f)
		case <-attached:
			break collect
		case <-timeout:
			t.Fatalf("the attach never finished; kinds so far %q", kindsOf(frames))
		}
	}
	frames = append(frames, drain(c)...)

	// Only this session's binary frames and state frames matter; a state frame broadcast while
	// the attach waited may come first.
	var relevant [][]byte
	for _, f := range frames {
		if isStateFrame(f, sess.ID) || (wsMessageType(f) == websocket.BinaryMessage && string(f[2:2+int(f[1])]) == sess.ID) {
			relevant = append(relevant, f)
		}
	}
	kinds := kindsOf(relevant)
	i := 0
	for i < len(kinds) && kinds[i] == 'J' {
		i++
	}
	for i < len(kinds) && kinds[i] == binaryKindSnapshot {
		i++
	}
	if i >= len(kinds) || kinds[i] != binaryKindSnapshotDone {
		t.Fatalf("kinds = %q, want 0x04… then 0x05", kinds)
	}
	i++
	outputs := 0
	for i < len(kinds) && kinds[i] == binaryKindOutput {
		outputs++
		i++
	}
	if outputs == 0 || i >= len(kinds) || kinds[i] != 'J' {
		t.Fatalf("kinds = %q, want the buffered 0x01 output between the snapshot and the state frame", kinds)
	}
	if bytes.ContainsAny(kinds, string([]byte{binaryKindReplay, binaryKindReplayDone})) {
		t.Fatalf("kinds = %q, a snapshot attach sent replay frames", kinds)
	}
	decodeSnapshot(t, snapshotOf(relevant, sess.ID))
}

// (b) Without a matching version, binary, or an available terminal, the attach is answered
// with the replay exactly as before.
func TestSnapshotAttachFallsBackToTheReplay(t *testing.T) {
	h, mgr := newSnapshotHub(t, 64*1024)
	version := vtscreen.LibraryVersion()
	cases := []struct {
		name        string
		msg         func(sid string) clientMsg
		unavailable bool
		wantJSON    bool
	}{
		{name: "version mismatch", msg: func(sid string) clientMsg {
			return clientMsg{T: "attach", SID: sid, Binary: true, Snapshot: version + "-other"}
		}},
		{name: "no binary", wantJSON: true, msg: func(sid string) clientMsg {
			return clientMsg{T: "attach", SID: sid, Snapshot: version}
		}},
		{name: "terminal unavailable", unavailable: true, msg: func(sid string) clientMsg {
			return clientMsg{T: "attach", SID: sid, Binary: true, Snapshot: version}
		}},
		{name: "no snapshot", msg: func(sid string) clientMsg {
			return clientMsg{T: "attach", SID: sid, Binary: true}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sess := createQuietSession(t, mgr)
			if tc.unavailable {
				sess.MarkScreenUnavailable()
			}
			c := newTestClient(nil)
			h.handleClient(c, tc.msg(sess.ID))
			frames := drain(c)
			kinds := kindsOf(frames)
			if bytes.ContainsAny(kinds, string([]byte{binaryKindSnapshot, binaryKindSnapshotDone})) {
				t.Fatalf("kinds = %q, want no snapshot frames", kinds)
			}
			sawDone := false
			for _, f := range frames {
				if wsMessageType(f) == websocket.BinaryMessage {
					if tc.wantJSON {
						t.Fatalf("binary frame %#x without the binary declaration", f[0])
					}
					sawDone = sawDone || f[0] == binaryKindReplayDone
					continue
				}
				var msg map[string]any
				if err := json.Unmarshal(f, &msg); err != nil {
					t.Fatalf("text frame is not JSON: %q", f)
				}
				if msg["t"] == "replay" {
					if !tc.wantJSON {
						t.Fatal("JSON replay sent despite the binary declaration")
					}
					sawDone = sawDone || msg["done"] == true
				}
			}
			if !sawDone {
				t.Fatalf("kinds = %q, the replay never completed", kinds)
			}
			if !isStateFrame(frames[len(frames)-1], sess.ID) {
				t.Fatalf("kinds = %q, want the state frame last", kinds)
			}
		})
	}
}

// (c) A snapshot is split into 1 MiB payloads: 0x04 for all but the last, 0x05 for the last.
func TestSnapshotIsSplitIntoMebibyteChunks(t *testing.T) {
	h := &Hub{}
	for _, tc := range []struct {
		size int
		want []int
	}{
		{size: 5*binarySnapshotChunk/2 + 0, want: []int{binarySnapshotChunk, binarySnapshotChunk, binarySnapshotChunk / 2}},
		{size: binarySnapshotChunk, want: []int{binarySnapshotChunk}},
		{size: 200 * 1024, want: []int{200 * 1024}},
	} {
		snap := make([]byte, tc.size)
		for i := range snap {
			snap[i] = byte(i * 7)
		}
		c := newTestClient(nil)
		h.sendSnapshotBinary(c, "s", snap)
		frames := drain(c)
		if len(frames) != len(tc.want) {
			t.Fatalf("%d bytes: %d frames, want %d", tc.size, len(frames), len(tc.want))
		}
		var joined []byte
		for i, f := range frames {
			want := binaryKindSnapshot
			if i == len(frames)-1 {
				want = binaryKindSnapshotDone
			}
			if f[0] != want || len(payloadOf(f, "s")) != tc.want[i] {
				t.Fatalf("%d bytes: frame %d = kind %#x with %d bytes, want %#x with %d", tc.size, i, f[0], len(payloadOf(f, "s")), want, tc.want[i])
			}
			joined = append(joined, payloadOf(f, "s")...)
		}
		if !bytes.Equal(joined, snap) {
			t.Fatalf("%d bytes: the payloads do not join into the snapshot", tc.size)
		}
	}
}

// (d) The ghostty build announces snapshot:<libghostty-vt version> in hello and the REST list.
func TestSnapshotCapabilityInTheGhosttyBuild(t *testing.T) {
	httpSrv, store, _, _ := newCapabilitiesTestServer(t)
	want := "snapshot:" + vtscreen.LibraryVersion()

	conn := dialCapabilitiesWS(t, httpSrv, store.AuthToken())
	_, hello := readTextJSONFrame(t, conn)
	if hello["t"] != "hello" || !containsAny(hello["caps"], want) {
		t.Fatalf("hello = %v, want caps with %q", hello, want)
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
	if !containsAny(body["caps"], want) {
		t.Fatalf("GET /api/capabilities = %v, want %q", body, want)
	}
}

func containsAny(list any, want string) bool {
	values, _ := list.([]any)
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

// (e) State set before the ring buffer's contents (alternate screen, scroll region) is restored
// by a snapshot attach, and the restored screen equals the daemon's.
func TestSnapshotAttachRestoresStateOlderThanTheRing(t *testing.T) {
	const ring = 16 * 1024
	h, mgr := newSnapshotHub(t, ring)
	sess := createQuietSession(t, mgr)
	runScript(t, sess, `printf '\033[?1049h\033[H\033[2J\033[5;20r\033[5;1H'
seq 1 20000`)
	if n := len(sess.Ring.Bytes()); n != ring {
		t.Fatalf("ring holds %d bytes, want it full (%d)", n, ring)
	}

	c := newTestClient(nil)
	h.handleClient(c, clientMsg{T: "attach", SID: sess.ID, Binary: true, Snapshot: vtscreen.LibraryVersion()})
	term := decodeSnapshot(t, snapshotOf(drain(c), sess.ID))

	screen, err := term.ActiveScreen()
	if err != nil || screen != libghostty.ScreenAlternate {
		t.Fatalf("active screen = %v (%v), want alternate", screen, err)
	}
	if region := formatVT(t, term, libghostty.FormatterExtraScrollingRegion); !strings.Contains(region, "\x1b[5;20r") {
		t.Fatalf("restored scroll region: %q, want 5;20", region)
	}
	daemon := sess.ScreenSnapshot(vtscreen.SnapshotOptions{Buffer: vtscreen.BufferActive})
	restored := restoredLines(t, term, daemon.Cols, daemon.Rows)
	if strings.Join(restored, "\n") != strings.Join(daemon.Lines, "\n") {
		t.Fatalf("restored screen:\n%s\n\ndaemon screen:\n%s", strings.Join(restored, "\n"), strings.Join(daemon.Lines, "\n"))
	}
}

// restoredLines normalizes the active area of term like the screen model does.
func restoredLines(t *testing.T, term *libghostty.Terminal, cols, rows int) []string {
	t.Helper()
	lines := make([]string, rows)
	for y := 0; y < rows; y++ {
		var b strings.Builder
		for x := 0; x < cols; x++ {
			ref, err := term.GridRef(libghostty.Point{Tag: libghostty.PointTagActive, X: uint16(x), Y: uint32(y)})
			if err != nil {
				t.Fatal(err)
			}
			cell, err := ref.Cell()
			if err != nil {
				t.Fatal(err)
			}
			wide, err := cell.Wide()
			if err != nil {
				t.Fatal(err)
			}
			switch wide {
			case libghostty.CellWideSpacerTail:
				continue
			case libghostty.CellWideSpacerHead:
				b.WriteByte(' ')
				continue
			}
			cps, err := ref.Graphemes()
			if err != nil {
				t.Fatal(err)
			}
			if len(cps) == 0 {
				b.WriteByte(' ')
				continue
			}
			for _, cp := range cps {
				b.WriteRune(rune(cp))
			}
		}
		lines[y] = strings.TrimRight(b.String(), " ")
	}
	return lines
}

// registerSocketClient registers a client whose server end runs writeClient on a real socket.
func registerSocketClient(t *testing.T, h *Hub) (*wsClient, *websocket.Conn) {
	t.Helper()
	serverConn, clientConn := newSocketPair(t)
	c := newTestClient(nil)
	c.conn = serverConn
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	go h.writeClient(c)
	t.Cleanup(func() { h.disconnect(c) })
	return c, clientConn
}

// A client that stops reading is disconnected once its send queue is full; meanwhile another
// client's attaches complete and the session's output keeps flowing to it.
func TestStalledClientDoesNotHoldBackOthers(t *testing.T) {
	h, mgr := newSnapshotHub(t, 64*1024)
	sess := createQuietSession(t, mgr)
	version := vtscreen.LibraryVersion()

	// The stalled client attaches while it still reads, then stops reading.
	stalled, stalledConn := registerSocketClient(t, h)
	stalledAttached := make(chan struct{})
	go func() {
		for {
			_, data, err := stalledConn.ReadMessage()
			if err != nil || isStateFrame(data, sess.ID) {
				close(stalledAttached)
				return
			}
		}
	}()
	h.handleClient(stalled, clientMsg{T: "attach", SID: sess.ID, Binary: true, Snapshot: version})
	<-stalledAttached

	// The other client keeps reading and records when each live output arrives.
	other, otherConn := registerSocketClient(t, h)
	var mu sync.Mutex
	var outputAt []time.Time
	go func() {
		for {
			_, data, err := otherConn.ReadMessage()
			if err != nil {
				return
			}
			if len(data) > 0 && data[0] == binaryKindOutput {
				mu.Lock()
				outputAt = append(outputAt, time.Now())
				mu.Unlock()
			}
		}
	}()

	if err := sess.Write([]byte("exec seq 1 1000000000\n")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		done := make(chan struct{})
		go func() {
			h.handleClient(other, clientMsg{T: "attach", SID: sess.ID, Binary: true, Snapshot: version})
			close(done)
		}()
		select {
		case <-done:
		case <-other.quit:
			t.Fatalf("the reading client was disconnected during attach %d", i)
		case <-time.After(10 * time.Second):
			t.Fatalf("attach %d of the reading client never finished", i)
		}
	}
	select {
	case <-stalled.quit:
	case <-time.After(15 * time.Second):
		t.Fatal("the stalled client was never disconnected")
	}
	// Output keeps reaching the reading client after the stalled one is gone.
	mu.Lock()
	before := len(outputAt)
	mu.Unlock()
	waitUntil(t, "output after the stalled client was disconnected", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(outputAt) > before+10
	})
	mu.Lock()
	defer mu.Unlock()
	for i := 1; i < len(outputAt); i++ {
		if gap := outputAt[i].Sub(outputAt[i-1]); gap > 2*time.Second {
			t.Fatalf("live output paused for %v", gap)
		}
	}
	select {
	case <-other.quit:
		t.Fatal("the reading client was disconnected")
	default:
	}
}

// clientTerminal decodes an attach snapshot into a terminal with the daemon's scrollback limits,
// as Tabghostty does before writing live output to it.
func clientTerminal(t *testing.T, snap []byte, scrollback uint) *libghostty.Terminal {
	t.Helper()
	term := decodeSnapshot(t, snap)
	unlimited := ^uint(0)
	if err := term.SetScrollbackMaxBytes(&unlimited); err != nil {
		t.Fatal(err)
	}
	if err := term.SetScrollbackMaxLines(&scrollback); err != nil {
		t.Fatal(err)
	}
	return term
}

// attachSegment is one attach seen by a client: its snapshot and the live output that followed.
type attachSegment struct {
	snapshot []byte
	live     [][]byte
}

// splitAttachSegments splits a client's binary frames for sid into attaches.
func splitAttachSegments(frames [][]byte, sid string) []attachSegment {
	var segments []attachSegment
	collecting := false
	for _, f := range frames {
		if wsMessageType(f) != websocket.BinaryMessage || string(f[2:2+int(f[1])]) != sid {
			continue
		}
		switch f[0] {
		case binaryKindSnapshot, binaryKindSnapshotDone:
			if !collecting {
				segments = append(segments, attachSegment{})
				collecting = true
			}
			last := &segments[len(segments)-1]
			last.snapshot = append(last.snapshot, payloadOf(f, sid)...)
			if f[0] == binaryKindSnapshotDone {
				collecting = false
			}
		case binaryKindOutput:
			if len(segments) > 0 {
				last := &segments[len(segments)-1]
				last.live = append(last.live, payloadOf(f, sid))
			}
		}
	}
	return segments
}

// assertSameTerminal checks that got (a client's terminal) equals want (the daemon's terminal,
// decoded from its snapshot): the screen and every piece of state the VT formatter emits must be
// identical, and so must every scrollback row both still hold. libghostty prunes scrollback by
// whole pages, so two terminals with the same limit can keep a different number of their oldest
// rows; that difference is all that is allowed. Both terminals are modified.
func assertSameTerminal(t *testing.T, label string, got, want *libghostty.Terminal) {
	t.Helper()
	gotVT := formatVT(t, got, libghostty.FormatterExtrasAll)
	wantVT := formatVT(t, want, libghostty.FormatterExtrasAll)
	if gotVT != wantVT {
		gotLines := strings.Split(gotVT, "\n")
		wantLines := strings.Split(wantVT, "\n")
		n := min(len(gotLines), len(wantLines)) - 1 // the first line also carries the leading state
		if diff := max(len(gotLines), len(wantLines)) - min(len(gotLines), len(wantLines)); diff > 1000 {
			t.Fatalf("%s: %d vs %d lines; more than the pages libghostty may prune differently", label, len(gotLines), len(wantLines))
		}
		for k := 1; k <= n; k++ {
			if g, w := gotLines[len(gotLines)-k], wantLines[len(wantLines)-k]; g != w {
				t.Fatalf("%s: line %d from the end differs:\n got %q\nwant %q", label, k, g, w)
			}
		}
	}
	// Without the scrollback, everything must match exactly, including the leading state.
	got.VTWrite([]byte("\x1b[3J"))
	want.VTWrite([]byte("\x1b[3J"))
	if g, w := formatVT(t, got, libghostty.FormatterExtrasAll), formatVT(t, want, libghostty.FormatterExtrasAll); g != w {
		t.Fatalf("%s: the screen or terminal state differs:\n got %q\nwant %q", label, g, w)
	}
}

// Repeated snapshot attaches under heavy output: every attach's snapshot plus its live output
// equals the daemon's terminal at the next attach (its snapshot), and the last one equals the
// daemon's terminal once the output has stopped. A chunk skipped or repeated at any boundary
// would make a pair differ.
func TestSnapshotAttachConsistencyUnderHeavyOutput(t *testing.T) {
	h, mgr := newSnapshotHub(t, 64*1024)
	sess := createQuietSession(t, mgr)
	version := vtscreen.LibraryVersion()
	const scrollback = 10000 // the config's default scrollback_lines

	serverConn, _ := newSocketPair(t)
	c := newTestClient(nil)
	c.conn = serverConn
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	t.Cleanup(func() { h.disconnect(c) })
	var mu sync.Mutex
	var frames [][]byte
	stop := make(chan struct{})
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		for {
			select {
			case f := <-c.send:
				mu.Lock()
				frames = append(frames, f)
				mu.Unlock()
			case <-stop:
				return
			}
		}
	}()

	if err := sess.Write([]byte("seq 1 400000\n")); err != nil {
		t.Fatal(err)
	}
	const attaches = 100
	for i := 0; i < attaches; i++ {
		h.handleClient(c, clientMsg{T: "attach", SID: sess.ID, Binary: true, Snapshot: version})
		time.Sleep(2 * time.Millisecond)
	}
	waitForQuiet(t, sess)
	// Let the drainer take everything queued, then stop it.
	waitUntil(t, "the send queue to drain", func() bool { return len(c.send) == 0 })
	time.Sleep(50 * time.Millisecond)
	close(stop)
	<-drained
	select {
	case <-c.quit:
		t.Fatal("the client was disconnected")
	default:
	}

	final := sess.BeginAttach(true, nil)
	if final.Snapshot == nil {
		t.Fatal("no final snapshot of the daemon's terminal")
	}
	mu.Lock()
	segments := splitAttachSegments(frames, sess.ID)
	mu.Unlock()
	if len(segments) != attaches {
		t.Fatalf("%d snapshot attaches seen, want %d", len(segments), attaches)
	}
	liveTotal := 0
	for i, seg := range segments {
		term := clientTerminal(t, seg.snapshot, scrollback)
		for _, data := range seg.live {
			term.VTWrite(data)
			liveTotal += len(data)
		}
		next := final.Snapshot
		if i+1 < len(segments) {
			next = segments[i+1].snapshot
		}
		daemonTerm := clientTerminal(t, next, scrollback)
		assertSameTerminal(t, fmt.Sprintf("attach %d (%d live chunks)", i, len(seg.live)), term, daemonTerm)
		term.Close()
		daemonTerm.Close()
	}
	if liveTotal == 0 {
		t.Fatal("no live output reached the client; the test did not exercise the boundary")
	}
}
