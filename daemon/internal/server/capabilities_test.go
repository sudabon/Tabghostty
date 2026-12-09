// Tabghostty: tests for daemon capabilities announcement
// (openspec/changes/add-capabilities-handshake, spec bundled-daemon "Capabilities announcement").
// Not part of upstream webtabinal; see daemon/UPSTREAM.md.

package server

import (
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/sudabon/webtabinal/internal/agentdetect"
	"github.com/sudabon/webtabinal/internal/config"
	"github.com/sudabon/webtabinal/internal/session"
)

func newCapabilitiesTestServer(t *testing.T) (*httptest.Server, *config.Store, *session.Manager, *Hub) {
	t.Helper()
	store := testConfigStore(t)
	mgr := session.NewManager(store, log.New(io.Discard, "", 0))
	t.Cleanup(mgr.Close)
	hub := NewHub(mgr, store, log.New(io.Discard, "", 0))

	httpSrv := httptest.NewUnstartedServer(nil)
	t.Cleanup(httpSrv.Close)
	port := httpSrv.Listener.Addr().(*net.TCPAddr).Port
	if _, err := store.Patch(map[string]any{"port": port}); err != nil {
		t.Fatal(err)
	}
	srv := New(store, log.New(io.Discard, "", 0), hub, nil)
	httpSrv.Config.Handler = srv.Handler()
	httpSrv.Start()
	return httpSrv, store, mgr, hub
}

func dialCapabilitiesWS(t *testing.T, httpSrv *httptest.Server, token string) *websocket.Conn {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(httpSrv.URL, "http") + "/api/ws"
	header := http.Header{"Authorization": {"Bearer " + token}}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, header)
	if err != nil {
		t.Fatalf("dial %s: %v", wsURL, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func readTextJSONFrame(t *testing.T, conn *websocket.Conn) ([]byte, map[string]any) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	mt, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read ws frame: %v", err)
	}
	if mt != websocket.TextMessage {
		t.Fatalf("message type = %d, want text (%d)", mt, websocket.TextMessage)
	}
	var msg map[string]any
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatalf("unmarshal frame %q: %v", data, err)
	}
	return data, msg
}

func TestCapabilitiesHelloIsFirstFrame(t *testing.T) {
	httpSrv, store, mgr, hub := newCapabilitiesTestServer(t)
	sess, err := mgr.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	conn := dialCapabilitiesWS(t, httpSrv, store.AuthToken())

	rawHello, hello := readTextJSONFrame(t, conn)
	if hello["t"] != "hello" {
		t.Fatalf("first frame = %s, want hello", rawHello)
	}
	caps, ok := hello["caps"].([]any)
	if !ok {
		t.Fatalf("hello caps = %#v (%s), want JSON array", hello["caps"], rawHello)
	}
	// Tabghostty: add-program-status made the default list non-empty; the
	// hello frame carries whatever the running configuration supports.
	if want := anySlice(hub.capabilities()); !reflect.DeepEqual(caps, want) {
		t.Fatalf("hello caps = %#v, want %#v", caps, want)
	}

	rawSessions, sessions := readTextJSONFrame(t, conn)
	if sessions["t"] != "sessions" {
		t.Fatalf("second frame = %s, want sessions", rawSessions)
	}

	rawState, state := readTextJSONFrame(t, conn)
	if state["t"] != "state" || state["sid"] != sess.ID {
		t.Fatalf("third frame = %s, want state for session %s", rawState, sess.ID)
	}
}

func TestCapabilitiesHelloPrecedesDeferredBroadcast(t *testing.T) {
	httpSrv, store, _, hub := newCapabilitiesTestServer(t)

	conn := dialCapabilitiesWS(t, httpSrv, store.AuthToken())

	_, first := readTextJSONFrame(t, conn)
	if first["t"] != "hello" {
		t.Fatalf("first frame = %#v, want hello", first)
	}
	_, second := readTextJSONFrame(t, conn)
	if second["t"] != "sessions" {
		t.Fatalf("second frame = %#v, want sessions", second)
	}

	// Verify deferred broadcasts queued while syncing flush after hello and sessions.
	c := &wsClient{
		send:    make(chan []byte, 4),
		quit:    make(chan struct{}),
		syncing: true,
	}
	hub.mu.Lock()
	hub.clients[c] = struct{}{}
	hub.mu.Unlock()
	t.Cleanup(func() {
		hub.mu.Lock()
		delete(hub.clients, c)
		hub.mu.Unlock()
	})
	hub.broadcastAgentState(agentdetect.Snapshot{
		SessionID: "s1",
		AgentID:   "codex",
		State:     agentdetect.StateBlocked,
		Since:     time.Unix(1_700_000_000, 0).UTC(),
		Signal:    agentdetect.SignalScreen,
	})
	if len(c.send) != 0 {
		t.Fatal("broadcast was sent before initial sync completed")
	}
	hub.sendNow(c, map[string]any{"t": "hello", "caps": []string{}})
	hub.sendNow(c, map[string]any{"t": "sessions", "list": []any{}})
	hub.finishClientSync(c)

	if got := recvJSON(t, c); got["t"] != "hello" {
		t.Fatalf("first synced frame = %#v, want hello", got)
	}
	if got := recvJSON(t, c); got["t"] != "sessions" {
		t.Fatalf("second synced frame = %#v, want sessions", got)
	}
	if got := recvJSON(t, c); got["t"] != "agent_state" || got["agent_state"] != "blocked" {
		t.Fatalf("third synced frame = %#v, want deferred agent_state", got)
	}
}

func TestCapabilitiesRESTEndpoint(t *testing.T) {
	httpSrv, store, _, hub := newCapabilitiesTestServer(t)

	// Unauthenticated request returns 401 with X-Tabghostty-Daemon: 1, matching other /api routes.
	unauthResp, err := http.Get(httpSrv.URL + "/api/capabilities")
	if err != nil {
		t.Fatal(err)
	}
	defer unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want %d", unauthResp.StatusCode, http.StatusUnauthorized)
	}
	if got := unauthResp.Header.Get(daemonHeaderName); got != daemonHeaderValue {
		t.Fatalf("%s = %q, want %q", daemonHeaderName, got, daemonHeaderValue)
	}

	// Authenticated request returns 200 application/json {"caps":[...]}.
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
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("authenticated status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var restPayload map[string]any
	if err := json.Unmarshal(body, &restPayload); err != nil {
		t.Fatalf("unmarshal REST body %q: %v", body, err)
	}
	restCaps, ok := restPayload["caps"].([]any)
	if !ok {
		t.Fatalf("REST caps = %#v (%s), want JSON array (not null)", restPayload["caps"], body)
	}
	if want := anySlice(hub.capabilities()); !reflect.DeepEqual(restCaps, want) {
		t.Fatalf("REST caps = %#v, want %#v", restCaps, want)
	}

	// REST caps matches the hello frame from a WebSocket connection opened at the same moment.
	conn := dialCapabilitiesWS(t, httpSrv, store.AuthToken())
	rawHello, hello := readTextJSONFrame(t, conn)
	if hello["t"] != "hello" {
		t.Fatalf("first WS frame = %s, want hello", rawHello)
	}
	if !reflect.DeepEqual(restPayload["caps"], hello["caps"]) {
		t.Fatalf("REST caps = %#v, hello caps = %#v; want match", restPayload["caps"], hello["caps"])
	}
}

var capabilityValuePattern = regexp.MustCompile(`^[a-z0-9_]+(:\S+)?$`)

func TestCapabilitiesListFormat(t *testing.T) {
	store := testConfigStore(t)
	mgr := session.NewManager(store, log.New(io.Discard, "", 0))
	t.Cleanup(mgr.Close)
	hub := NewHub(mgr, store, log.New(io.Discard, "", 0))

	caps := hub.capabilities()
	if caps == nil {
		t.Fatal("capabilities() returned nil, want non-nil slice")
	}
	if !sort.StringsAreSorted(caps) {
		t.Fatalf("capabilities() = %v, want ascending order", caps)
	}
	seen := make(map[string]struct{}, len(caps))
	for _, v := range caps {
		if _, dup := seen[v]; dup {
			t.Fatalf("duplicate capability value %q in %v", v, caps)
		}
		seen[v] = struct{}{}
		if !capabilityValuePattern.MatchString(v) {
			t.Fatalf("capability value %q does not match %s", v, capabilityValuePattern)
		}
	}

	// Verify deduplication, sorting, filtering, and non-nil empty behavior directly.
	got := collectCapabilities(hub, []capabilityEntry{
		{value: "feature_b:1.0.0", enabled: func(*Hub) bool { return true }},
		{value: "feature_a", enabled: func(*Hub) bool { return true }},
		{value: "feature_a", enabled: func(*Hub) bool { return true }},
		{value: "disabled_cap", enabled: func(*Hub) bool { return false }},
	})
	want := []string{"feature_a", "feature_b:1.0.0"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("collectCapabilities = %v, want %v", got, want)
	}
	empty := collectCapabilities(hub, []capabilityEntry{
		{value: "disabled_cap", enabled: func(*Hub) bool { return false }},
	})
	if empty == nil || len(empty) != 0 {
		t.Fatalf("collectCapabilities(all disabled) = %#v, want non-nil empty slice", empty)
	}
}

// anySlice converts capability values to the shape json.Unmarshal produces.
func anySlice(values []string) []any {
	out := make([]any, 0, len(values))
	for _, v := range values {
		out = append(out, v)
	}
	return out
}
