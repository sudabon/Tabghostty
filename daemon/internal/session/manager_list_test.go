// Tabghostty: tests that listing the sessions never stalls the manager
// (openspec/changes/fix-manager-list-deadlock tasks 1.1 and 1.3, spec
// bundled-daemon "Session listing never stalls the daemon", design D1 and D3).
package session

import (
	"slices"
	"testing"
	"time"
)

const listStallTimeout = 3 * time.Second

// bareManager is a manager over sessions without a shell, listed in the order
// given. Nothing in it starts a process or a timer.
func bareManager(ids ...string) *Manager {
	m := &Manager{sessions: make(map[string]*Session, len(ids))}
	for i, id := range ids {
		m.sessions[id] = &Session{ID: id, State: StateRunning, Order: i}
		m.order = append(m.order, id)
	}
	return m
}

// checkListing fails the test unless list holds each of want exactly once, in
// that order, numbered from 0.
func checkListing(t *testing.T, list []Info, want []string) {
	t.Helper()
	got := make([]string, 0, len(list))
	for i, info := range list {
		got = append(got, info.ID)
		if info.Order != i {
			t.Errorf("listing %v: %s has order %d, want %d", got, info.ID, info.Order, i)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("listing = %v, want %v", got, want)
	}
}

// TestListDoesNotStallWhenAWriterWaits stops List inside the manager's read
// lock (by holding the first session's lock, which List needs to read that
// session), makes another goroutine wait for the write lock, and only then
// lets List go on. A List that takes the read lock a second time on the way
// waits behind the writer, which waits for List: neither ever finishes.
func TestListDoesNotStallWhenAWriterWaits(t *testing.T) {
	for _, tc := range []struct {
		name  string
		write func(m *Manager) error
	}{
		{"set hooks", func(m *Manager) error { m.SetHooks(nil, nil, nil, nil); return nil }},
		// The path a tab whose shell exits on its own takes (handleExit),
		// closing the second tab while the first is being read.
		{"close a tab", func(m *Manager) error { return m.remove("b") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := bareManager("a", "b")
			first := m.sessions["a"]

			first.mu.Lock()
			listed := make(chan []Info, 1)
			go func() { listed <- m.List() }()
			// List holds the read lock once the write lock cannot be taken.
			waitWithin(t, "List to take the read lock", listStallTimeout, func() bool {
				if m.mu.TryLock() {
					m.mu.Unlock()
					return false
				}
				return true
			})

			written := make(chan error, 1)
			go func() { written <- tc.write(m) }()
			// A writer is waiting once a new read lock cannot be taken.
			waitWithin(t, "the writer to wait for the write lock", listStallTimeout, func() bool {
				if m.mu.TryRLock() {
					m.mu.RUnlock()
					return false
				}
				return true
			})
			first.mu.Unlock()

			deadline := time.After(listStallTimeout)
			var list []Info
			select {
			case list = <-listed:
			case <-deadline:
				t.Fatalf("List did not finish within %s once a writer was waiting", listStallTimeout)
			}
			select {
			case err := <-written:
				if err != nil {
					t.Errorf("writer: %v", err)
				}
			case <-deadline:
				t.Fatalf("the writer did not finish within %s of List starting", listStallTimeout)
			}
			// The listing was read before the writer ran.
			checkListing(t, list, []string{"a", "b"})
		})
	}
}

// TestListDuringReorder lists the sessions while another goroutine keeps
// switching the tabs between two orders. Every listing must hold each tab
// once, numbered from 0, in one of the two orders and never a mix of them.
func TestListDuringReorder(t *testing.T) {
	forward := []string{"a", "b", "c", "d"}
	backward := []string{"d", "c", "b", "a"}
	m := bareManager(forward...)
	const rounds = 2000

	reordered := make(chan error, 1)
	go func() {
		for i := range rounds {
			ids := forward
			if i%2 == 0 {
				ids = backward
			}
			if err := m.Reorder(ids); err != nil {
				reordered <- err
				return
			}
		}
		reordered <- nil
	}()

	for range rounds {
		list := m.List()
		want := forward
		if len(list) > 0 && list[0].ID == backward[0] {
			want = backward
		}
		checkListing(t, list, want)
		if t.Failed() {
			break
		}
	}
	if err := <-reordered; err != nil {
		t.Fatalf("Reorder: %v", err)
	}
}
