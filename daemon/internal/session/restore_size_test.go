package session

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/sudabon/webtabinal/internal/vtscreen"
)

// Tabghostty: restore-tab-size — a restored tab is created at its recorded
// size (design D2, D3, D4; spec session-restore「Restoring at the recorded
// size」).

func TestRestoreSize(t *testing.T) {
	cases := []struct {
		cols, rows int
		want       Size
	}{
		{176, 63, Size{Cols: 176, Rows: 63}},
		{1, 1, Size{Cols: 1, Rows: 1}},
		{10000, 10000, Size{Cols: 10000, Rows: 10000}},
		{0, 63, Size{}},
		{176, 0, Size{}},
		{10001, 63, Size{}},
		{176, -1, Size{}},
		{0, 0, Size{}},
	}
	for _, c := range cases {
		if got := RestoreSize(c.cols, c.rows); got != c.want {
			t.Errorf("RestoreSize(%d, %d) = %+v, want %+v", c.cols, c.rows, got, c.want)
		}
	}
}

// The size is in Info for the recorder, but not in the JSON clients and
// `ls --json` read (design D2).
func TestInfoSizeFollowsCreateAndResize(t *testing.T) {
	m := testManager(t)
	defer m.Close()

	s, err := m.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if info := s.Info(); info.Cols != 120 || info.Rows != 40 {
		t.Fatalf("info size = %dx%d, want the default 120x40", info.Cols, info.Rows)
	}
	if err := s.Resize(150, 50); err != nil {
		t.Fatal(err)
	}
	info := s.Info()
	if info.Cols != 150 || info.Rows != 50 {
		t.Fatalf("info size = %dx%d after a resize, want 150x50", info.Cols, info.Rows)
	}

	data, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"cols", "rows", "Cols", "Rows"} {
		if _, ok := raw[key]; ok {
			t.Fatalf("info JSON has %q: %s", key, data)
		}
	}
}

// ptySize reads the size of s's PTY as the kernel holds it.
func ptySize(t *testing.T, s *Session) (rows, cols int) {
	t.Helper()
	s.mu.Lock()
	f := s.pty
	s.mu.Unlock()
	rows, cols, err := pty.Getsize(f)
	if err != nil {
		t.Fatal(err)
	}
	return rows, cols
}

func TestCreateRestoredSizeStartsTheShellAtThatSize(t *testing.T) {
	m := testManager(t)
	defer m.Close()

	cases := []struct {
		name       string
		size       Size
		cols, rows int
	}{
		{"recorded", Size{Cols: 176, Rows: 63}, 176, 63},
		{"none", Size{}, 120, 40},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, err := m.CreateRestored(t.TempDir(), "", false, nil, c.size)
			if err != nil {
				t.Fatal(err)
			}
			if rows, cols := ptySize(t, s); cols != c.cols || rows != c.rows {
				t.Fatalf("PTY = %d cols x %d rows, want %dx%d", cols, rows, c.cols, c.rows)
			}
			if info := s.Info(); int(info.Cols) != c.cols || int(info.Rows) != c.rows {
				t.Fatalf("info size = %dx%d, want %dx%d", info.Cols, info.Rows, c.cols, c.rows)
			}
			if snap := s.ScreenSnapshot(vtscreen.SnapshotOptions{}); snap.Cols != c.cols || snap.Rows != c.rows {
				t.Fatalf("screen model = %dx%d (available %v), want %dx%d", snap.Cols, snap.Rows, snap.Available, c.cols, c.rows)
			}

			// No resize has been sent: the shell sees the size it was created at.
			if err := s.Write([]byte("stty size\n")); err != nil {
				t.Fatal(err)
			}
			waitForRing(t, s, fmt.Sprintf("%d %d", c.rows, c.cols))
		})
	}
}

// A resize to the size a tab already has changes nothing, so the program in it
// gets no SIGWINCH; a resize to another size does (design D4; spec「The app's
// first resize changes nothing」).
func TestResizeSameSizeSendsNoWinch(t *testing.T) {
	// wait returns as soon as a trapped signal arrives, so the trap runs at
	// once rather than after the sleep.
	s, err := Create(CreateOpts{
		Shell: scriptShell(t, `trap 'echo WINCH' WINCH; echo ready; while :; do sleep 1 & wait $!; done`),
		Cwd:   t.TempDir(),
		Cols:  176,
		Rows:  63,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	waitForRing(t, s, "ready")

	if err := s.Resize(176, 63); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if ring := string(s.Ring.Bytes()); strings.Contains(ring, "WINCH") {
		t.Fatalf("ring = %q, want no WINCH after a resize to the same size", ring)
	}
	if rows, cols := ptySize(t, s); cols != 176 || rows != 63 {
		t.Fatalf("PTY = %d cols x %d rows, want 176x63", cols, rows)
	}
	if info := s.Info(); info.Cols != 176 || info.Rows != 63 {
		t.Fatalf("info size = %dx%d, want 176x63", info.Cols, info.Rows)
	}

	if err := s.Resize(150, 50); err != nil {
		t.Fatal(err)
	}
	waitForRing(t, s, "WINCH")
}
