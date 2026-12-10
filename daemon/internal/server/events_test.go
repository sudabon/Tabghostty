// Tabghostty: tests for the event stream (openspec/changes/add-automation-cli design D7, spec
// automation-cli「Event stream API」「Automation trust scope」). Not part of upstream webtabinal;
// see daemon/UPSTREAM.md.

package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sudabon/webtabinal/internal/agentdetect"
	"github.com/sudabon/webtabinal/internal/osc"
	"github.com/sudabon/webtabinal/internal/session"
)

// --- bus (tasks 3.1) ---

func fixedBus(initial ...session.Info) *eventBus {
	b := newEventBus(initial)
	b.now = func() time.Time { return time.Date(2026, 12, 10, 1, 2, 3, 456_789_000, time.FixedZone("JST", 9*3600)) }
	return b
}

func mustSubscribe(t *testing.T, b *eventBus, sid string, list ...session.Info) (*eventSubscriber, map[string]any) {
	t.Helper()
	sub, first, err := b.subscribe(sid, func() []session.Info { return list }, nil)
	if err != nil {
		t.Fatal(err)
	}
	return sub, decodeLine(t, first)
}

func decodeLine(t *testing.T, line []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(line, &m); err != nil {
		t.Fatalf("decode %q: %v", line, err)
	}
	return m
}

func takeEvent(t *testing.T, sub *eventSubscriber) map[string]any {
	t.Helper()
	select {
	case line := <-sub.queue:
		return decodeLine(t, line)
	case <-time.After(2 * time.Second):
		t.Fatal("no event queued")
		return nil
	}
}

func seqOf(t *testing.T, m map[string]any) int64 {
	t.Helper()
	f, ok := m["seq"].(float64)
	if !ok {
		t.Fatalf("seq missing or not a number in %#v", m)
	}
	return int64(f)
}

func TestEventSeqIncreasesByOneAndAtIsUTCMilliseconds(t *testing.T) {
	b := fixedBus()
	sub, first := mustSubscribe(t, b, "")
	if first["t"] != "sessions" || seqOf(t, first) != 0 {
		t.Fatalf("first line = %#v, want sessions with seq 0", first)
	}
	if first["at"] != "2026-12-09T16:02:03.456Z" {
		t.Fatalf("first at = %v, want RFC 3339 UTC with milliseconds", first["at"])
	}
	payload := map[string]any{"t": "state", "sid": "a", "state": "idle"}
	for i := 1; i <= 3; i++ {
		b.publish(payload)
		ev := takeEvent(t, sub)
		if seqOf(t, ev) != int64(i) || ev["at"] != "2026-12-09T16:02:03.456Z" || ev["state"] != "idle" {
			t.Fatalf("event %d = %#v", i, ev)
		}
	}
	if _, ok := payload["seq"]; ok {
		t.Fatal("publish changed the caller's payload (the WebSocket frame)")
	}
	// A later subscriber starts at the last published seq.
	_, later := mustSubscribe(t, b, "")
	if seqOf(t, later) != 3 {
		t.Fatalf("later first line seq = %v, want 3", later["seq"])
	}
}

func TestEventSessionFilter(t *testing.T) {
	a := session.Info{ID: "a", State: session.StateRunning}
	c := session.Info{ID: "c", State: session.StateIdle}
	b := fixedBus(a, c)
	sub, first := mustSubscribe(t, b, "a", a, c)
	list, _ := first["list"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["id"] != "a" || list[0].(map[string]any)["state"] != "running" {
		t.Fatalf("first line list = %#v, want only session a (running)", first["list"])
	}
	b.publish(map[string]any{"t": "state", "sid": "c"})
	b.publish(map[string]any{"t": "state", "sid": "a"})
	ev := takeEvent(t, sub)
	if ev["sid"] != "a" || seqOf(t, ev) != 2 {
		t.Fatalf("filtered event = %#v, want sid a with seq 2", ev)
	}
	select {
	case line := <-sub.queue:
		t.Fatalf("unexpected event %s", line)
	default:
	}
	if _, _, err := b.subscribe("nosuch", func() []session.Info { return []session.Info{a, c} }, nil); !errors.Is(err, errEventsNoSession) {
		t.Fatalf("subscribe(nosuch) err = %v, want errEventsNoSession", err)
	}
}

func TestEventOverflowEndsOnlyTheSlowSubscriber(t *testing.T) {
	b := fixedBus()
	slow, _ := mustSubscribe(t, b, "")
	fast, _ := mustSubscribe(t, b, "")
	var got []int64
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for len(got) < 300 {
			got = append(got, seqOf(t, takeEvent(t, fast)))
		}
	}()
	for i := 0; i < 300; i++ {
		b.publish(map[string]any{"t": "state", "sid": "a"})
	}
	wg.Wait()
	select {
	case <-slow.done:
	default:
		t.Fatal("the subscriber that did not read was not ended")
	}
	if slow.reason != eventEndOverflow {
		t.Fatalf("slow reason = %q, want overflow", slow.reason)
	}
	if len(slow.queue) != eventQueueSize {
		t.Fatalf("slow queue = %d, want it full at %d", len(slow.queue), eventQueueSize)
	}
	select {
	case <-fast.done:
		t.Fatal("the subscriber that kept reading was ended")
	default:
	}
	for i, seq := range got {
		if seq != int64(i+1) {
			t.Fatalf("fast seq[%d] = %d, want %d (gap or duplicate)", i, seq, i+1)
		}
	}
	if n := b.subscribers(); n != 1 {
		t.Fatalf("subscribers = %d, want 1", n)
	}
}

func TestEventCloseAllAndShutdown(t *testing.T) {
	b := fixedBus()
	one, _ := mustSubscribe(t, b, "")
	two, _ := mustSubscribe(t, b, "")
	b.closeAll(eventEndDisabled)
	for _, sub := range []*eventSubscriber{one, two} {
		select {
		case <-sub.done:
		default:
			t.Fatal("closeAll left a subscriber open")
		}
		if sub.reason != eventEndDisabled {
			t.Fatalf("reason = %q, want disabled", sub.reason)
		}
	}
	// Subscribing again after closeAll works; after shutdown it does not.
	three, _ := mustSubscribe(t, b, "")
	b.shutdown()
	if three.reason != eventEndShutdown {
		t.Fatalf("reason = %q, want shutdown", three.reason)
	}
	if _, _, err := b.subscribe("", nil, nil); !errors.Is(err, errEventsClosed) {
		t.Fatalf("subscribe after shutdown err = %v", err)
	}
	// A disallowed subscription is refused under the bus lock.
	b2 := fixedBus()
	if _, _, err := b2.subscribe("", nil, func() bool { return false }); !errors.Is(err, errEventsNotAllowed) {
		t.Fatalf("disallowed subscribe err = %v", err)
	}
}

func TestEventSessionsDiff(t *testing.T) {
	a := session.Info{ID: "a"}
	b := fixedBus(a)
	sub, _ := mustSubscribe(t, b, "", a)
	n := session.Info{ID: "n", Memo: "dev"}
	b.publishSessions(func() []session.Info { return []session.Info{a, n} })
	created := takeEvent(t, sub)
	if created["t"] != "session_created" || created["sid"] != "n" {
		t.Fatalf("event = %#v, want session_created for n", created)
	}
	if info, _ := created["session"].(map[string]any); info["memo"] != "dev" {
		t.Fatalf("session_created session = %#v", created["session"])
	}
	// The same list again publishes nothing; a reorder publishes nothing.
	b.publishSessions(func() []session.Info { return []session.Info{n, a} })
	b.publishSessions(func() []session.Info { return []session.Info{n} })
	closed := takeEvent(t, sub)
	if closed["t"] != "session_closed" || closed["sid"] != "a" || seqOf(t, closed) != seqOf(t, created)+1 {
		t.Fatalf("event = %#v, want session_closed for a right after the creation", closed)
	}
}

// --- hub publishing (tasks 3.2) ---

func newEventsHub(t *testing.T) (*Hub, *session.Manager, *wsClient) {
	t.Helper()
	store := testConfigStore(t)
	mgr := session.NewManager(store, log.New(io.Discard, "", 0))
	t.Cleanup(mgr.Close)
	h := NewHub(mgr, store, log.New(io.Discard, "", 0))
	c := &wsClient{send: make(chan []byte, 256), quit: make(chan struct{})}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	return h, mgr, c
}

func takeEventOfType(t *testing.T, sub *eventSubscriber, kind string) map[string]any {
	t.Helper()
	return takeEventFor(t, sub, kind, "")
}

// takeEventFor returns the next event of kind (for sid when it is not empty), skipping others.
func takeEventFor(t *testing.T, sub *eventSubscriber, kind, sid string) map[string]any {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case line := <-sub.queue:
			if ev := decodeLine(t, line); ev["t"] == kind && (sid == "" || ev["sid"] == sid) {
				return ev
			}
		case <-deadline:
			t.Fatalf("no %s event", kind)
			return nil
		}
	}
}

func assertNoMoreEvents(t *testing.T, sub *eventSubscriber) {
	t.Helper()
	select {
	case line := <-sub.queue:
		t.Fatalf("unexpected event %s", line)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestBroadcastsPublishOneEventEachAndLeaveWebSocketFramesUnchanged(t *testing.T) {
	h, mgr, c := newEventsHub(t)
	all, _, err := h.events.subscribe("", mgr.List, nil)
	if err != nil {
		t.Fatal(err)
	}

	s, err := mgr.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	created := takeEventOfType(t, all, "session_created")
	if created["sid"] != s.ID {
		t.Fatalf("session_created = %#v, want sid %s", created, s.ID)
	}

	// A session outside the manager keeps the shell's own events out of the count.
	fake := &session.Session{ID: "fake-session", State: session.StateIdle}
	one, _, err := h.events.subscribe("fake-session", func() []session.Info { return []session.Info{fake.Info()} }, nil)
	if err != nil {
		t.Fatal(err)
	}
	drainClient(c)

	exit := 2
	fake.ExitCode = &exit
	h.broadcastStateFromEvent(fake, osc.Event{Kind: osc.EventCmdEnd, ExitCode: &exit})
	if ev := takeEvent(t, one); ev["t"] != "state" || ev["state"] != "idle" || ev["exit"] != float64(2) {
		t.Fatalf("command end event = %#v", ev)
	}
	assertNoMoreEvents(t, one)

	h.broadcastAgentState(agentdetect.Snapshot{SessionID: "fake-session", AgentID: "claude", State: agentdetect.StateBlocked})
	if ev := takeEvent(t, one); ev["t"] != "agent_state" || ev["agent_state"] != "blocked" {
		t.Fatalf("agent_state event = %#v", ev)
	}
	assertNoMoreEvents(t, one)

	h.broadcastNotify(fake, osc.Event{Kind: osc.EventNotify, Title: "Claude", Body: "Waiting"})
	if ev := takeEvent(t, one); ev["t"] != "notify" || ev["title"] != "Claude" || ev["body"] != "Waiting" {
		t.Fatalf("notify event = %#v", ev)
	}
	assertNoMoreEvents(t, one)

	// The WebSocket frames carry neither seq nor at.
	for _, kind := range []string{"state", "agent_state", "notify"} {
		frame := nextQueuedFrameOfType(t, c, kind)
		if _, ok := frame["seq"]; ok {
			t.Fatalf("%s frame carries seq: %#v", kind, frame)
		}
		if _, ok := frame["at"]; ok {
			t.Fatalf("%s frame carries at: %#v", kind, frame)
		}
	}

	h.notifyFromHook(s.ID, "Claude", "Done", notifyKindAgentIdle)
	if ev := takeEventFor(t, all, "notify", s.ID); ev["source"] != "hook" || ev["body"] != "Done" {
		t.Fatalf("hook notify event = %#v", ev)
	}

	if err := mgr.Delete(s.ID); err != nil {
		t.Fatal(err)
	}
	takeEventFor(t, all, "session_closed", s.ID)
	h.events.unsubscribe(all)
	h.events.unsubscribe(one)
}

func TestRestoredSessionsAreNotAnnouncedAsCreated(t *testing.T) {
	store := testConfigStore(t)
	mgr := session.NewManager(store, log.New(io.Discard, "", 0))
	t.Cleanup(mgr.Close)
	restored, err := mgr.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := NewHub(mgr, store, log.New(io.Discard, "", 0))
	sub, _, err := h.events.subscribe("", mgr.List, nil)
	if err != nil {
		t.Fatal(err)
	}
	h.broadcastSessions()
	for {
		select {
		case line := <-sub.queue:
			if ev := decodeLine(t, line); ev["t"] == "session_created" {
				t.Fatalf("restored session %s announced as created: %#v", restored.ID, ev)
			}
		case <-time.After(100 * time.Millisecond):
			return
		}
	}
}

func nextQueuedFrameOfType(t *testing.T, c *wsClient, kind string) map[string]any {
	t.Helper()
	for {
		select {
		case raw := <-c.send:
			var m map[string]any
			if json.Unmarshal(raw, &m) == nil && m["t"] == kind {
				return m
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("no %s frame queued", kind)
			return nil
		}
	}
}

// --- GET /api/events (tasks 3.3) ---

type eventStream struct {
	resp  *http.Response
	lines chan map[string]any // closed after the last line; err then holds why
	err   error
}

func openEventStream(t *testing.T, httpSrv *httptest.Server, token, query string) *eventStream {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, httpSrv.URL+"/api/events"+query, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET /api/events%s = %d %s", query, resp.StatusCode, body)
	}
	st := &eventStream{resp: resp, lines: make(chan map[string]any, 4096)}
	go func() {
		defer close(st.lines)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			var m map[string]any
			if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
				st.err = fmt.Errorf("line %q: %w", sc.Bytes(), err)
				return
			}
			st.lines <- m
		}
		st.err = sc.Err()
	}()
	return st
}

func (st *eventStream) next(t *testing.T) map[string]any {
	t.Helper()
	select {
	case m, ok := <-st.lines:
		if !ok {
			t.Fatalf("stream ended: %v", st.err)
		}
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("no line from the event stream")
	}
	return nil
}

func TestEventStreamFirstLineAndHeaders(t *testing.T) {
	httpSrv, store, mgr, hub := newCapabilitiesTestServer(t)
	s, err := mgr.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		hub.events.publish(map[string]any{"t": "state", "sid": "elsewhere"})
	}
	hub.events.mu.Lock()
	want := hub.events.seq
	hub.events.mu.Unlock()

	st := openEventStream(t, httpSrv, store.AuthToken(), "")
	if ct := st.resp.Header.Get("Content-Type"); ct != "application/x-ndjson" {
		t.Fatalf("Content-Type = %q", ct)
	}
	first := st.next(t)
	if first["t"] != "sessions" || seqOf(t, first) < want {
		t.Fatalf("first line = %#v, want sessions with seq >= %d", first, want)
	}
	if _, ok := first["at"].(string); !ok {
		t.Fatalf("first line at = %#v", first["at"])
	}
	list, _ := first["list"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["id"] != s.ID {
		t.Fatalf("first line list = %#v", first["list"])
	}

	one := openEventStream(t, httpSrv, store.AuthToken(), "?session="+s.ID)
	if first := one.next(t); len(first["list"].([]any)) != 1 {
		t.Fatalf("filtered first line = %#v", first)
	}

	req, _ := http.NewRequest(http.MethodGet, httpSrv.URL+"/api/events?session=nosuch", nil)
	req.Header.Set("Authorization", "Bearer "+store.AuthToken())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("?session=nosuch = %d, want 404", resp.StatusCode)
	}
}

func TestEventStreamRequiresToken(t *testing.T) {
	httpSrv, _, _, hub := newCapabilitiesTestServer(t)
	resp, err := http.Get(httpSrv.URL + "/api/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get(daemonHeaderName) != daemonHeaderValue {
		t.Fatalf("no token: status %d, %s %q", resp.StatusCode, daemonHeaderName, resp.Header.Get(daemonHeaderName))
	}
	if n := hub.events.subscribers(); n != 0 {
		t.Fatalf("subscribers = %d, want no stream started", n)
	}
}

// Events published while a client subscribes are delivered once each: those before the first line
// are reflected by its seq, and every later one follows without a gap.
func TestEventStreamHasNoGapOrDuplicateAroundTheFirstLine(t *testing.T) {
	httpSrv, store, _, hub := newCapabilitiesTestServer(t)
	const total = 400
	started := make(chan struct{})
	finished := make(chan int64, 1)
	go func() {
		close(started)
		for i := 0; i < total; i++ {
			hub.broadcastState(session.Info{ID: "racing", State: session.StateRunning})
			if i%20 == 0 {
				time.Sleep(time.Millisecond)
			}
		}
		hub.events.mu.Lock()
		finished <- hub.events.seq
		hub.events.mu.Unlock()
	}()
	<-started
	st := openEventStream(t, httpSrv, store.AuthToken(), "")
	prev := seqOf(t, st.next(t))
	last := <-finished
	for prev < last {
		seq := seqOf(t, st.next(t))
		if seq != prev+1 {
			t.Fatalf("seq %d after %d: gap or duplicate", seq, prev)
		}
		prev = seq
	}
}

// blockingWriter is a ResponseWriter whose writes after the first line block until released, like
// a client that stopped reading. It keeps every line it wrote.
type blockingWriter struct {
	header  http.Header
	release chan struct{}
	mu      sync.Mutex
	lines   []string
}

func (w *blockingWriter) Header() http.Header { return w.header }
func (w *blockingWriter) WriteHeader(int)     {}
func (w *blockingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	n := len(w.lines)
	w.mu.Unlock()
	if n > 0 {
		<-w.release
	}
	w.mu.Lock()
	w.lines = append(w.lines, strings.TrimSuffix(string(p), "\n"))
	w.mu.Unlock()
	return len(p), nil
}

// Scenario: Slow subscriber (spec F5.8). A subscriber that stops reading is ended; a reading
// subscriber and a WebSocket client receive every event, and the WebSocket client stays connected.
func TestSlowEventSubscriberDoesNotAffectOthers(t *testing.T) {
	httpSrv, store, _, hub := newCapabilitiesTestServer(t)
	srv := New(store, log.New(io.Discard, "", 0), hub, nil)

	slow := &blockingWriter{header: http.Header{}, release: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	slowDone := make(chan struct{})
	go func() {
		defer close(slowDone)
		req := httptest.NewRequest(http.MethodGet, "/api/events", nil).WithContext(ctx)
		srv.handleEvents(slow, req)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-slow.release:
		default:
			close(slow.release)
		}
		<-slowDone
	})

	fast := openEventStream(t, httpSrv, store.AuthToken(), "")
	fastFirst := seqOf(t, fast.next(t))

	conn := dialCapabilitiesWS(t, httpSrv, store.AuthToken())
	readUntil(t, conn, "sessions")
	var wsCount sync.WaitGroup
	wsCount.Add(1)
	wsGot := 0
	go func() {
		defer wsCount.Done()
		for wsGot < 300 {
			if nextFrameOfType(conn, "state", 5*time.Second) == nil {
				return
			}
			wsGot++
		}
	}()

	for deadline := time.Now().Add(2 * time.Second); hub.events.subscribers() < 2; {
		if time.Now().After(deadline) {
			t.Fatal("the slow subscriber did not subscribe")
		}
		time.Sleep(5 * time.Millisecond)
	}

	prev := fastFirst
	for i := 0; i < 300; i++ {
		hub.broadcastState(session.Info{ID: "busy", State: session.StateRunning})
		if i%50 == 49 {
			// Let the readers keep pace; the slow subscriber never does.
			for prev < fastFirst+int64(i+1) {
				seq := seqOf(t, fast.next(t))
				if seq != prev+1 {
					t.Fatalf("fast subscriber seq %d after %d", seq, prev)
				}
				prev = seq
			}
		}
	}
	wsCount.Wait()
	if wsGot != 300 {
		t.Fatalf("WebSocket client got %d state frames, want 300", wsGot)
	}
	if n := hub.events.subscribers(); n != 1 {
		t.Fatalf("subscribers = %d, want only the reading one left", n)
	}
	hub.mu.Lock()
	clients := len(hub.clients)
	hub.mu.Unlock()
	if clients != 1 {
		t.Fatalf("WebSocket clients = %d, want 1 still connected", clients)
	}

	close(slow.release)
	select {
	case <-slowDone:
	case <-time.After(5 * time.Second):
		t.Fatal("the slow stream's handler did not return")
	}
	slow.mu.Lock()
	last := slow.lines[len(slow.lines)-1]
	slow.mu.Unlock()
	if last != `{"reason":"overflow","t":"end"}` {
		t.Fatalf("slow stream's last line = %q, want the overflow end line", last)
	}
}

// The daemon's shutdown is not held up by an open stream, which ends.
func TestShutdownEndsOpenEventStreams(t *testing.T) {
	store := testConfigStore(t)
	mgr := session.NewManager(store, log.New(io.Discard, "", 0))
	t.Cleanup(mgr.Close)
	hub := NewHub(mgr, store, log.New(io.Discard, "", 0))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	if _, err := store.Patch(map[string]any{"port": port}); err != nil {
		t.Fatal(err)
	}
	srv := New(store, log.New(io.Discard, "", 0), hub, nil)
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- srv.Run(ctx) }()

	url := fmt.Sprintf("http://127.0.0.1:%d/api/events", port)
	var resp *http.Response
	for deadline := time.Now().Add(2 * time.Second); ; {
		req, _ := http.NewRequest(http.MethodGet, url, nil)
		req.Header.Set("Authorization", "Bearer "+store.AuthToken())
		resp, err = http.DefaultClient.Do(req)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("server did not listen: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	defer resp.Body.Close()
	reader := bufio.NewReader(resp.Body)
	if _, err := reader.ReadBytes('\n'); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return with an event stream open")
	}
	rest, _ := io.ReadAll(reader)
	if !strings.Contains(string(rest), `"reason":"shutdown"`) {
		t.Fatalf("stream after shutdown = %q, want the shutdown end line", rest)
	}
}
