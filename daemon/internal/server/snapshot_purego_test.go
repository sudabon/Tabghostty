//go:build !ghostty

// Tabghostty: the pure-Go daemon announces no terminal snapshot and answers every attach with the
// replay (openspec/changes/snapshot-attach design D7, spec bundled-daemon "Snapshot attach").
// Not part of upstream webtabinal; see daemon/UPSTREAM.md.

package server

import (
	"io"
	"log"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/sudabon/webtabinal/internal/session"
)

func TestPureGoBuildHasNoSnapshotCapability(t *testing.T) {
	httpSrv, store, _, hub := newCapabilitiesTestServer(t)
	for _, v := range hub.capabilities() {
		if strings.HasPrefix(v, "snapshot:") {
			t.Fatalf("capabilities() = %v, want no snapshot: value", hub.capabilities())
		}
	}
	conn := dialCapabilitiesWS(t, httpSrv, store.AuthToken())
	_, hello := readTextJSONFrame(t, conn)
	caps, _ := hello["caps"].([]any)
	for _, v := range caps {
		if s, _ := v.(string); strings.HasPrefix(s, "snapshot:") {
			t.Fatalf("hello caps = %v, want no snapshot: value", caps)
		}
	}
}

func TestPureGoBuildAnswersASnapshotAttachWithTheReplay(t *testing.T) {
	store := testConfigStore(t)
	mgr := session.NewManager(store, log.New(io.Discard, "", 0))
	t.Cleanup(mgr.Close)
	h := NewHub(mgr, store, log.New(io.Discard, "", 0))
	sess, err := mgr.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := newTestClient(nil)
	h.handleClient(c, clientMsg{T: "attach", SID: sess.ID, Binary: true, Snapshot: "1.0.0"})
	sawDone := false
	for _, f := range drain(c) {
		if wsMessageType(f) != websocket.BinaryMessage {
			continue
		}
		if f[0] == binaryKindSnapshot || f[0] == binaryKindSnapshotDone {
			t.Fatalf("snapshot frame %#x from the pure-Go build", f[0])
		}
		sawDone = sawDone || f[0] == binaryKindReplayDone
	}
	if !sawDone {
		t.Fatal("the replay never completed")
	}
}
