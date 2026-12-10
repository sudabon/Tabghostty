// Tabghostty: the reported shape of the session-list stall — closing tabs one
// after another while the daemon keeps sending the session list
// (openspec/changes/fix-manager-list-deadlock task 1.4, spec bundled-daemon
// "Session listing never stalls the daemon", design D3). Not part of upstream
// webtabinal.
package server

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/sudabon/webtabinal/internal/session"
)

const listStallAnswerTimeout = 5 * time.Second

// within runs fn and reports whether it returned within d. A call that does
// not return is left running: the test fails, and the daemon it stands for
// would have stopped answering.
func within(d time.Duration, fn func()) bool {
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

// newListStallServer is newUndoServer's server with no grace period, so a
// close ends the tab's shell at once, and with the manager's detector as in
// the daemon. Unlike newUndoServer it gives closing the manager a time limit:
// a stalled manager never finishes Close, and the test is to fail, not hang.
func newListStallServer(t *testing.T) *undoServer {
	t.Helper()
	store := testConfigStore(t)
	if _, err := store.Patch(map[string]any{
		"shell":        "/bin/sh",
		"color_scheme": "dark",
		"undo_close":   map[string]any{"grace_seconds": 0},
	}); err != nil {
		t.Fatal(err)
	}
	mgr := session.NewManager(store, log.New(io.Discard, "", 0))
	t.Cleanup(func() {
		if !within(listStallAnswerTimeout, mgr.Close) {
			t.Errorf("closing the manager did not finish within %s; its shells are left to end with the test binary", listStallAnswerTimeout)
		}
	})
	hub := NewHub(mgr, store, log.New(io.Discard, "", 0))
	srv := New(store, log.New(io.Discard, "", 0), hub, nil)
	c := &wsClient{
		attach:       map[string]bool{},
		replaying:    map[string]bool{},
		pending:      map[string][][]byte{},
		pendingBytes: map[string]int{},
		send:         make(chan []byte, 1024),
		quit:         make(chan struct{}),
	}
	hub.mu.Lock()
	hub.clients[c] = struct{}{}
	hub.mu.Unlock()
	return &undoServer{srv: srv, hub: hub, mgr: mgr, store: store, conn: c}
}

// TestListStallClosingTabsOneAfterAnother closes four tabs back to back, one of
// whose shells has just been told to `exit 0` (so it also closes itself), while
// another goroutine keeps answering GET /api/sessions and sending the sessions
// frame. Each close ends the tab's shell at once (no grace period), and every
// shell exit sends the session list again. This shape depends on timing, so it
// may miss a stall, but it never fails without one; the deterministic check is
// session.TestListDoesNotStallWhenAWriterWaits.
func TestListStallClosingTabsOneAfterAnother(t *testing.T) {
	u := newListStallServer(t)
	keep := u.create(t)
	closing := make([]*session.Session, 4)
	for i := range closing {
		closing[i] = u.create(t)
	}

	stop := make(chan struct{})
	// Stopped here on every way out; before the manager is closed, since
	// cleanups run last registered first.
	stopListing := sync.OnceFunc(func() { close(stop) })
	t.Cleanup(stopListing)
	var wg sync.WaitGroup
	// The test client stands for a connected app: it takes every frame, so
	// the hub never drops it for being slow.
	wg.Go(func() {
		for {
			select {
			case <-u.conn.send:
			case <-stop:
				return
			}
		}
	})
	stalled := make(chan string, 1)
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			var code int
			if !within(listStallAnswerTimeout, func() {
				code = u.do(t, http.MethodGet, "/api/sessions", "", true).Code
			}) {
				stalled <- "GET /api/sessions"
				return
			}
			if code != http.StatusOK {
				stalled <- fmt.Sprintf("GET /api/sessions = %d, want 200", code)
				return
			}
			if !within(listStallAnswerTimeout, u.hub.broadcastSessions) {
				stalled <- "sending the sessions frame"
				return
			}
		}
	})

	if err := closing[0].Write([]byte("exit 0\n")); err != nil {
		t.Fatal(err)
	}
	for i, s := range closing {
		var code int
		if !within(listStallAnswerTimeout, func() {
			code = u.do(t, http.MethodDelete, "/api/sessions/"+s.ID, "", true).Code
		}) {
			t.Fatalf("DELETE of tab %d was not answered within %s", i, listStallAnswerTimeout)
		}
		// The tab that exits on its own may already be gone: unknown is 400.
		if code != http.StatusNoContent && (i != 0 || code != http.StatusBadRequest) {
			t.Fatalf("DELETE of tab %d = %d, want 204", i, code)
		}
	}
	stopListing()
	// A listing call that stalls gives up after its own timeout first.
	if !within(2*listStallAnswerTimeout, wg.Wait) {
		t.Fatalf("the listing goroutine did not stop within %s", 2*listStallAnswerTimeout)
	}
	select {
	case what := <-stalled:
		t.Fatalf("%s was not answered within %s, or failed", what, listStallAnswerTimeout)
	default:
	}

	var last struct {
		code int
		body []byte
	}
	if !within(listStallAnswerTimeout, func() {
		rec := u.do(t, http.MethodGet, "/api/sessions", "", true)
		last.code, last.body = rec.Code, rec.Body.Bytes()
	}) {
		t.Fatalf("the last GET /api/sessions was not answered within %s", listStallAnswerTimeout)
	}
	if last.code != http.StatusOK {
		t.Fatalf("the last GET /api/sessions = %d %s, want 200", last.code, last.body)
	}
	var payload struct {
		Sessions []session.Info `json:"sessions"`
	}
	if err := json.Unmarshal(last.body, &payload); err != nil {
		t.Fatal(err)
	}
	if ids := sessionIDs(payload.Sessions); !slices.Equal(ids, []string{keep.ID}) {
		t.Fatalf("the last GET /api/sessions = %v, want only the tab left open (%s)", ids, keep.ID)
	}
}
