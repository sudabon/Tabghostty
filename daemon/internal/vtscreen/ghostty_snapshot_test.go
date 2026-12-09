//go:build ghostty

// Tabghostty: tests for the libghostty-vt terminal snapshot of the screen model (ghostty.go,
// openspec/changes/snapshot-attach design D1, spec bundled-daemon "libghostty-vt screen model").
// Not part of upstream webtabinal; see daemon/UPSTREAM.md.

package vtscreen

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"go.mitchellh.com/libghostty"
)

func openSnapshotScreen(t *testing.T, opts Options) (*ghosttyScreen, TerminalEncoder) {
	t.Helper()
	s, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	enc, ok := s.(TerminalEncoder)
	if !ok {
		t.Fatalf("%T does not implement TerminalEncoder", s)
	}
	return s.(*ghosttyScreen), enc
}

func decodeTerminalSnapshot(t *testing.T, snap []byte) *libghostty.Terminal {
	t.Helper()
	d, err := libghostty.NewSnapshotDecoderBytes(snap)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	term, err := d.Decode()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(term.Close)
	return term
}

func formatTerminal(t *testing.T, term *libghostty.Terminal, format libghostty.FormatterFormat) string {
	t.Helper()
	f, err := libghostty.NewFormatter(term,
		libghostty.WithFormatterFormat(format),
		libghostty.WithFormatterExtras(libghostty.FormatterExtrasAll),
	)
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

// formatScreen formats the screen model's own terminal under its lock.
func formatScreen(t *testing.T, s *ghosttyScreen, format libghostty.FormatterFormat) string {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	return formatTerminal(t, s.term, format)
}

func residentBytes(t *testing.T, s *ghosttyScreen) uint64 {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	usage, err := s.term.MemoryUsage()
	if err != nil {
		t.Fatal(err)
	}
	return usage.Total().ResidentBytes
}

func numberedLines(from, to int) string {
	var b strings.Builder
	for i := from; i <= to; i++ {
		fmt.Fprintf(&b, "line %d\r\n", i)
	}
	return b.String()
}

// (a) The scrollback holds the lines that scrolled off the screen, in order.
func TestTerminalSnapshotKeepsScrollback(t *testing.T) {
	s, enc := openSnapshotScreen(t, Options{Cols: 80, Rows: 40, ScrollbackLines: 10000})
	if err := s.Feed([]byte(numberedLines(1, 500))); err != nil {
		t.Fatal(err)
	}
	snap, err := enc.EncodeTerminalSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	term := decodeTerminalSnapshot(t, snap)
	rows, err := term.ScrollbackRows()
	if err != nil {
		t.Fatal(err)
	}
	// 500 lines and the empty cursor line on a 40-row screen: 461 rows scrolled off.
	if rows != 461 {
		t.Fatalf("scrollback rows = %d, want 461", rows)
	}
	lines := strings.Split(formatTerminal(t, term, libghostty.FormatterFormatPlain), "\n")
	if len(lines) < 500 {
		t.Fatalf("decoded terminal has %d lines, want at least 500", len(lines))
	}
	for i := 1; i <= 500; i++ {
		if want := fmt.Sprintf("line %d", i); lines[i-1] != want {
			t.Fatalf("line %d = %q, want %q", i, lines[i-1], want)
		}
	}
}

// (b) Encoding works in the middle of an escape sequence or a UTF-8 character, and the
// decoded terminal continues exactly like the original.
func TestTerminalSnapshotInTheMiddleOfASequence(t *testing.T) {
	cases := []struct {
		name       string
		head, rest string
	}{
		{"sgr", "plain \x1b[3", "1mred\x1b[0m end"},
		{"utf8", "plain \xe6\x97", "\xa5 end"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, enc := openSnapshotScreen(t, Options{Cols: 40, Rows: 5, ScrollbackLines: 100})
			if err := s.Feed([]byte(tc.head)); err != nil {
				t.Fatal(err)
			}
			snap, err := enc.EncodeTerminalSnapshot()
			if err != nil {
				t.Fatalf("encode mid-sequence: %v", err)
			}
			term := decodeTerminalSnapshot(t, snap)
			term.VTWrite([]byte(tc.rest))
			if err := s.Feed([]byte(tc.rest)); err != nil {
				t.Fatal(err)
			}
			got := formatTerminal(t, term, libghostty.FormatterFormatVT)
			want := formatScreen(t, s, libghostty.FormatterFormatVT)
			if got != want {
				t.Fatalf("decoded terminal differs:\n got %q\nwant %q", got, want)
			}
		})
	}
}

// (c) An idle terminal is compressed once; compression lowers its memory and does not change
// what a snapshot restores. A closed screen's timer does nothing.
func TestTerminalSnapshotIdleCompression(t *testing.T) {
	s, enc := openSnapshotScreen(t, Options{Cols: 120, Rows: 40, ScrollbackLines: 10000, CompressAfter: 50 * time.Millisecond})
	var b strings.Builder
	for i := 0; i < 10500; i++ {
		fmt.Fprintf(&b, "\x1b[3%dmline %d\x1b[0m %s 日本語\r\n", i%8, i, strings.Repeat("x", i%90))
	}
	if err := s.Feed([]byte(b.String())); err != nil {
		t.Fatal(err)
	}
	before, err := enc.EncodeTerminalSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	beforeBytes := residentBytes(t, s)

	deadline := time.Now().Add(5 * time.Second)
	for s.compressionCount() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the idle terminal was never compressed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	afterBytes := residentBytes(t, s)
	if afterBytes >= beforeBytes {
		t.Fatalf("resident bytes %d -> %d, want lower after compression", beforeBytes, afterBytes)
	}
	after, err := enc.EncodeTerminalSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if a, b := formatTerminal(t, decodeTerminalSnapshot(t, before), libghostty.FormatterFormatVT),
		formatTerminal(t, decodeTerminalSnapshot(t, after), libghostty.FormatterFormatVT); a != b {
		t.Fatal("a snapshot encoded after compression restores different content")
	}
	// Nothing new was written, so the timer does not compress again.
	time.Sleep(150 * time.Millisecond)
	if n := s.compressionCount(); n != 1 {
		t.Fatalf("compressions = %d, want 1", n)
	}

	closed, _ := openSnapshotScreen(t, Options{Cols: 80, Rows: 24, ScrollbackLines: 10000, CompressAfter: 20 * time.Millisecond})
	if err := closed.Feed([]byte(numberedLines(1, 200))); err != nil {
		t.Fatal(err)
	}
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if n := closed.compressionCount(); n != 0 {
		t.Fatalf("a closed screen was compressed %d times", n)
	}
}

// (d) A closed or unavailable terminal cannot be encoded.
func TestTerminalSnapshotUnavailable(t *testing.T) {
	closed, enc := openSnapshotScreen(t, Options{Cols: 80, Rows: 24, ScrollbackLines: 100})
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := enc.EncodeTerminalSnapshot(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("closed: err = %v, want ErrUnavailable", err)
	}

	broken, enc := openSnapshotScreen(t, Options{Cols: 80, Rows: 24, ScrollbackLines: 100})
	if err := broken.Resize(0, 0); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("invalid resize: err = %v", err)
	}
	if _, err := enc.EncodeTerminalSnapshot(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unavailable: err = %v, want ErrUnavailable", err)
	}
}

// A sequence longer than the continuation limit cannot be encoded until it ends; the error is
// not ErrUnavailable, and the screen stays usable (tasks 1.2).
func TestTerminalSnapshotOverTheContinuationLimit(t *testing.T) {
	s, enc := openSnapshotScreen(t, Options{Cols: 80, Rows: 24, ScrollbackLines: 100})
	if err := s.Feed([]byte("\x1b]52;c;" + strings.Repeat("QUFB", 20<<10))); err != nil {
		t.Fatal(err)
	}
	if _, err := enc.EncodeTerminalSnapshot(); err == nil || errors.Is(err, ErrUnavailable) {
		t.Fatalf("over the limit: err = %v, want an encoding error", err)
	}
	if err := s.Feed([]byte("\x07after")); err != nil {
		t.Fatal(err)
	}
	if _, err := enc.EncodeTerminalSnapshot(); err != nil {
		t.Fatalf("after the sequence ended: %v", err)
	}
}

func TestTerminalSnapshotSupportedInTheGhosttyBuild(t *testing.T) {
	if !TerminalSnapshotSupported() {
		t.Fatal("the ghostty build must support terminal snapshots")
	}
}
