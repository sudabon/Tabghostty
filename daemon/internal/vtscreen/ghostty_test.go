//go:build ghostty

// Tabghostty: tests for the libghostty-vt screen model (ghostty.go). Not part of upstream webtabinal.
// The normalization cases mirror Tabghostty's Tests/TerminalCoreTests/ScreenNormalizerTests.swift.

package vtscreen

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"go.mitchellh.com/libghostty"
)

func feedAndSnapshot(t *testing.T, cols, rows int, data string, buffer BufferKind) Snapshot {
	t.Helper()
	s, err := Open(Options{Cols: cols, Rows: rows})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Feed([]byte(data)); err != nil {
		t.Fatal(err)
	}
	return s.Snapshot(SnapshotOptions{Buffer: buffer, Lines: rows})
}

func TestGhosttyModelIdentity(t *testing.T) {
	if ModelName != "ghostty" {
		t.Fatalf("ModelName = %q", ModelName)
	}
	if LibraryVersion() == "" {
		t.Fatal("LibraryVersion is empty")
	}
}

func TestGhosttyNormalizesWideCombiningAndTrailingSpaces(t *testing.T) {
	cases := []struct {
		name       string
		cols, rows int
		data       string
		want       []string
	}{
		{"japanese and trailing spaces", 20, 2, "日本語 abc   \r\n  末尾  ", []string{"日本語 abc", "  末尾"}},
		{"wide char wrapped at last column", 5, 2, "abcd日", []string{"abcd", "日"}},
		{"combining marks stay with base", 10, 2, "éx\r\nがき", []string{"éx", "がき"}},
		{"visible rows only", 20, 3, "one\r\ntwo\r\nthree\r\nfour\r\nfive", []string{"three", "four", "five"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := feedAndSnapshot(t, tc.cols, tc.rows, tc.data, BufferActive)
			if !got.Available || !reflect.DeepEqual(got.Lines, tc.want) {
				t.Fatalf("lines = %#v, want %#v", got.Lines, tc.want)
			}
		})
	}
}

func TestGhosttyKeepsPrimaryWhileAlternateIsActive(t *testing.T) {
	s, err := Open(Options{Cols: 10, Rows: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Feed([]byte("primary\x1b[?1049h\x1b[Halt")); err != nil {
		t.Fatal(err)
	}
	active := s.Snapshot(SnapshotOptions{Buffer: BufferActive, Lines: 2})
	if active.Active != BufferAlternate || !reflect.DeepEqual(active.Lines, []string{"alt", ""}) {
		t.Fatalf("active = %+v", active)
	}
	primary := s.Snapshot(SnapshotOptions{Buffer: BufferPrimary, Lines: 2})
	if !reflect.DeepEqual(primary.Lines, []string{"primary", ""}) {
		t.Fatalf("primary = %#v", primary.Lines)
	}
	if err := s.Feed([]byte("\x1b[?1049l")); err != nil {
		t.Fatal(err)
	}
	back := s.Snapshot(SnapshotOptions{Buffer: BufferActive, Lines: 2})
	if back.Active != BufferPrimary || !reflect.DeepEqual(back.Lines, []string{"primary", ""}) {
		t.Fatalf("after leaving alternate = %+v", back)
	}
	alternate := s.Snapshot(SnapshotOptions{Buffer: BufferAlternate, Lines: 2})
	if !reflect.DeepEqual(alternate.Lines, []string{"alt", ""}) {
		t.Fatalf("alternate kept = %#v", alternate.Lines)
	}
}

// Tabghostty: add-automation-cli tasks 5.1 — Capturer (capture.go, design D6).

func openCapturer(t *testing.T, cols, rows, scrollback int, data string) Capturer {
	t.Helper()
	s, err := Open(Options{Cols: cols, Rows: rows, ScrollbackLines: scrollback})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Feed([]byte(data)); err != nil {
		t.Fatal(err)
	}
	c, ok := s.(Capturer)
	if !ok {
		t.Fatal("the ghostty screen model is not a Capturer")
	}
	return c
}

func mustCapture(t *testing.T, c Capturer, opts CaptureOptions) Capture {
	t.Helper()
	got, err := c.Capture(opts)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func numbered(from, to int) string {
	var b strings.Builder
	for i := from; i <= to; i++ {
		fmt.Fprintf(&b, "line %03d\r\n", i)
	}
	return b.String()
}

func numberedRows(from, to int) []string {
	var out []string
	for i := from; i <= to; i++ {
		out = append(out, fmt.Sprintf("line %03d", i))
	}
	return out
}

func TestCaptureSupportedAndScrollback(t *testing.T) {
	if !CaptureSupported() {
		t.Fatal("CaptureSupported() = false in the ghostty build")
	}
	if openCapturer(t, 20, 5, 0, "").KeepsScrollback() {
		t.Fatal("KeepsScrollback() = true without scrollback")
	}
	if !openCapturer(t, 20, 5, 100, "").KeepsScrollback() {
		t.Fatal("KeepsScrollback() = false with scrollback")
	}
}

func TestCaptureVisibleRowsAndScrollback(t *testing.T) {
	c := openCapturer(t, 20, 5, 100, numbered(1, 12)+"$ ")

	visible := mustCapture(t, c, CaptureOptions{})
	want := append(numberedRows(9, 12), "$ ")
	if visible.Text != strings.Join(want, "\n") || visible.Cols != 20 || visible.Rows != 5 || visible.Alternate {
		t.Fatalf("visible capture = %+v, want rows %q", visible, want)
	}

	all := mustCapture(t, c, CaptureOptions{Scrollback: true})
	want = append(numberedRows(1, 12), "$ ")
	if all.Text != strings.Join(want, "\n") {
		t.Fatalf("scrollback capture = %q, want %q", all.Text, strings.Join(want, "\n"))
	}
	if trimmed := mustCapture(t, c, CaptureOptions{Scrollback: true, Trim: true}); trimmed.Text != strings.Join(append(numberedRows(1, 12), "$"), "\n") {
		t.Fatalf("trimmed scrollback capture = %q", trimmed.Text)
	}
}

// --lines counts back from the last row that has text, through the scrollback, and does not count
// blank rows below it.
func TestCaptureLinesCountsFromTheLastRowWithText(t *testing.T) {
	c := openCapturer(t, 20, 24, 1000, numbered(1, 300))
	got := mustCapture(t, c, CaptureOptions{Lines: 80})
	if want := strings.Join(numberedRows(221, 300), "\n"); got.Text != want {
		t.Fatalf("--lines 80 = %q..., want lines 221–300", firstLine(got.Text))
	}
	if got := mustCapture(t, c, CaptureOptions{Lines: 100000}); got.Text != strings.Join(numberedRows(1, 300), "\n") {
		t.Fatalf("--lines 100000 = %q..., want every line", firstLine(got.Text))
	}

	short := openCapturer(t, 20, 10, 100, "a\r\nb\r\nc")
	if got := mustCapture(t, short, CaptureOptions{Lines: 2}); got.Text != "b\nc" {
		t.Fatalf("--lines 2 = %q, want b and c (blank rows below not counted)", got.Text)
	}
	if got := mustCapture(t, short, CaptureOptions{}); got.Text != "a\nb\nc"+strings.Repeat("\n", 7) {
		t.Fatalf("visible rows = %q, want 10 rows", got.Text)
	}
	empty := openCapturer(t, 20, 10, 100, "")
	if got := mustCapture(t, empty, CaptureOptions{Lines: 5}); got.Text != "" {
		t.Fatalf("--lines on an empty screen = %q, want empty", got.Text)
	}
}

func TestCaptureAlternateScreenReadsItsVisibleRows(t *testing.T) {
	c := openCapturer(t, 20, 4, 100, numbered(1, 10)+"\x1b[?1049h\x1b[Halt1\r\nalt2")
	for _, opts := range []CaptureOptions{{}, {Scrollback: true}, {Lines: 50}} {
		got := mustCapture(t, c, opts)
		if !got.Alternate {
			t.Fatalf("%+v: Alternate = false", opts)
		}
		want := "alt1\nalt2\n\n"
		if opts.Lines > 0 {
			want = "alt1\nalt2"
		}
		if got.Text != want {
			t.Fatalf("%+v: capture = %q, want %q", opts, got.Text, want)
		}
	}
	if got := mustCapture(t, c, CaptureOptions{Lines: 1}); got.Text != "alt2" {
		t.Fatalf("--lines 1 = %q, want alt2", got.Text)
	}
	if got := mustCapture(t, c, CaptureOptions{Trim: true}); got.Text != "alt1\nalt2" {
		t.Fatalf("trimmed = %q", got.Text)
	}
}

func TestCaptureVTKeepsStylesAndTrim(t *testing.T) {
	c := openCapturer(t, 20, 3, 100, "plain \x1b[31mred\x1b[0m   \r\n")
	vt := mustCapture(t, c, CaptureOptions{Format: CaptureVT})
	rows := strings.Split(vt.Text, "\n")
	if len(rows) != 3 || !strings.Contains(rows[0], "\x1b[") || !strings.Contains(rows[0], "red") {
		t.Fatalf("vt capture = %q, want 3 rows with SGR", vt.Text)
	}
	if strings.Contains(vt.Text, "\r") {
		t.Fatalf("vt capture = %q, want rows joined with line feeds only", vt.Text)
	}
	trimmed := mustCapture(t, c, CaptureOptions{Format: CaptureVT, Trim: true})
	if strings.Contains(trimmed.Text, "\n") || strings.HasSuffix(trimmed.Text, " ") || !strings.Contains(trimmed.Text, "red") {
		t.Fatalf("trimmed vt capture = %q, want one row without trailing spaces", trimmed.Text)
	}

	text := mustCapture(t, c, CaptureOptions{})
	if text.Text != "plain red   \n\n" {
		t.Fatalf("text capture = %q, want trailing spaces and blank rows kept", text.Text)
	}
	if got := mustCapture(t, c, CaptureOptions{Trim: true}); got.Text != "plain red" {
		t.Fatalf("trimmed text capture = %q", got.Text)
	}
}

// Capturing reads compressed scrollback and does not change the screen.
func TestCaptureReadsCompressedScrollbackAndChangesNothing(t *testing.T) {
	s, err := Open(Options{Cols: 40, Rows: 5, ScrollbackLines: 10000})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Feed([]byte(numbered(1, 3000))); err != nil {
		t.Fatal(err)
	}
	g := s.(*ghosttyScreen)
	g.mu.Lock()
	if _, err := g.term.Compress(libghostty.TerminalCompressionFull); err != nil {
		g.mu.Unlock()
		t.Fatal(err)
	}
	g.mu.Unlock()
	before := s.Snapshot(SnapshotOptions{Buffer: BufferActive})
	got := mustCapture(t, g, CaptureOptions{Scrollback: true, Trim: true})
	if got.Text != strings.Join(numberedRows(1, 3000), "\n") {
		t.Fatalf("capture of compressed scrollback starts %q", firstLine(got.Text))
	}
	if after := s.Snapshot(SnapshotOptions{Buffer: BufferActive}); !reflect.DeepEqual(before, after) {
		t.Fatalf("capture changed the screen: %+v -> %+v", before, after)
	}
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// Tabghostty: restore-scrollback tasks 2.3 — FinalExporter (design D2; spec session-restore
// 「Saving tab screens at shutdown」). The formatter's behavior these rely on was checked in
// tasks 1.1 (design D2「tasks 1 で確かめた結果」).

func openExporter(t *testing.T, cols, rows int, data string) (Screen, FinalExporter) {
	t.Helper()
	s, err := Open(Options{Cols: cols, Rows: rows, ScrollbackLines: 10000})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Feed([]byte(data)); err != nil {
		t.Fatal(err)
	}
	e, ok := s.(FinalExporter)
	if !ok {
		t.Fatal("the ghostty screen model is not a FinalExporter")
	}
	return s, e
}

func mustExport(t *testing.T, e FinalExporter) string {
	t.Helper()
	out, err := e.ExportFinalVT()
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestExportFinalVTWritesScrollbackAndStyles(t *testing.T) {
	if !FinalExportSupported() {
		t.Fatal("FinalExportSupported() = false in the ghostty build")
	}
	long := strings.Repeat("w", 100) // wraps at 80 columns
	_, e := openExporter(t, 80, 24, numbered(1, 500)+"\x1b[31mFAIL\x1b[0m "+long+"\r\n$ ")

	got := mustExport(t, e)

	if strings.Count(got, "\n") != strings.Count(got, "\r\n") {
		t.Fatalf("export has line feeds without a carriage return: %q", got[len(got)-120:])
	}
	lines := strings.Split(got, "\r\n")
	if len(lines) != 502 {
		t.Fatalf("export has %d lines, want 500 numbered lines, the FAIL line and the prompt", len(lines))
	}
	// Lines pushed off the 24-row screen come first, oldest to newest.
	if want := numberedRows(1, 500); !reflect.DeepEqual(lines[:500], want) {
		t.Fatalf("export starts %q, want lines 001-500 in order", lines[:3])
	}
	fail := lines[500]
	if !strings.Contains(fail, "\x1b[") || !strings.Contains(fail, "FAIL") {
		t.Fatalf("FAIL line = %q, want it styled with SGR", fail)
	}
	if !strings.Contains(fail, "\x1b[38;5;1mFAIL") && !strings.Contains(fail, "\x1b[31mFAIL") {
		t.Fatalf("FAIL line = %q, want FAIL in red", fail)
	}
	if !strings.HasSuffix(fail, " "+long) {
		t.Fatalf("FAIL line = %q, want the wrapped line joined into one", fail)
	}
	if strings.TrimRight(lines[501], " ") != "$" {
		t.Fatalf("last line = %q, want the prompt", lines[501])
	}
}

func TestExportFinalVTCarriesNoTerminalState(t *testing.T) {
	_, e := openExporter(t, 40, 5,
		"\x1b[?2004h\x1b[?1000h\x1b[?1006h\x1b]7;file://host/tmp/other\x07\x1b]0;my title\x07\x1b[4 q\x1b[?25l"+
			"\x1b[31mred\x1b[0m text\r\n$ ")

	got := mustExport(t, e)

	for _, seq := range []string{"\x1b[?", "\x1b]", "2004", "1000", "/tmp/other", "my title", " q"} {
		if strings.Contains(got, seq) {
			t.Fatalf("export = %q, want no %q", got, seq)
		}
	}
	if !strings.Contains(got, "red") || !strings.Contains(got, "text") {
		t.Fatalf("export = %q, want the text", got)
	}
	// Only SGR sequences are left.
	if rest := vtSequence.ReplaceAllStringFunc(got, func(seq string) string {
		if strings.HasSuffix(seq, "m") && strings.HasPrefix(seq, "\x1b[") {
			return ""
		}
		return seq
	}); strings.Contains(rest, "\x1b") {
		t.Fatalf("export = %q, want only SGR sequences", got)
	}
}

// A tab on the alternate screen saves the primary screen: what it showed before the full-screen
// program started. Each way of entering the alternate screen is left with ?1049l (tasks 1.1 (c)).
func TestExportFinalVTSavesThePrimaryScreenOfAFullScreenProgram(t *testing.T) {
	for _, enter := range []string{"\x1b[?1049h", "\x1b[?1047h", "\x1b[?47h"} {
		t.Run(fmt.Sprintf("%q", enter), func(t *testing.T) {
			_, e := openExporter(t, 40, 5, "$ ls\r\nmain.go  go.mod\r\n$ vim\r\n"+enter+
				"\x1b[2J\x1b[H~ VIM SCREEN\r\n~\r\n~\r\n\x1b[7m-- INSERT --\x1b[0m")

			got := mustExport(t, e)

			if want := "$ ls\r\nmain.go  go.mod\r\n$ vim"; strings.TrimRight(got, " ") != want {
				t.Fatalf("export = %q, want %q", got, want)
			}
		})
	}
}

func TestExportFinalVTLeavesTheModelUnusable(t *testing.T) {
	s, e := openExporter(t, 40, 5, "saved\r\n$ ")
	mustExport(t, e)

	if err := s.Feed([]byte("more")); err != ErrUnavailable {
		t.Fatalf("Feed after export = %v, want ErrUnavailable", err)
	}
	if snap := s.Snapshot(SnapshotOptions{}); snap.Available {
		t.Fatalf("Snapshot after export = %+v, want unavailable", snap)
	}
	if _, err := s.(TerminalEncoder).EncodeTerminalSnapshot(); err != ErrUnavailable {
		t.Fatalf("EncodeTerminalSnapshot after export = %v, want ErrUnavailable", err)
	}
	if _, err := e.ExportFinalVT(); err != ErrUnavailable {
		t.Fatalf("second export = %v, want ErrUnavailable", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close after export: %v", err)
	}
	closed, ce := openExporter(t, 40, 5, "x")
	_ = closed.Close()
	if _, err := ce.ExportFinalVT(); err != ErrUnavailable {
		t.Fatalf("export of a closed model = %v, want ErrUnavailable", err)
	}
}

func TestExportFinalVTReadsCompressedScrollback(t *testing.T) {
	data := numbered(1, 3000) + "\x1b[32mgreen\x1b[0m\r\n$ "
	_, plain := openExporter(t, 40, 5, data)
	s, compressed := openExporter(t, 40, 5, data)
	g := s.(*ghosttyScreen)
	g.mu.Lock()
	_, err := g.term.Compress(libghostty.TerminalCompressionFull)
	g.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	want := mustExport(t, plain)
	if got := mustExport(t, compressed); got != want {
		t.Fatalf("export of the compressed terminal starts %q, want %q", firstLine(got), firstLine(want))
	}
	if !strings.HasPrefix(want, "line 001\r\n") {
		t.Fatalf("export starts %q, want line 001", firstLine(want))
	}
}
