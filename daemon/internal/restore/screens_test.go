// Tabghostty: tests for the saved tab screens (screens.go), openspec/changes/restore-scrollback
// design D3, D4, D6; spec session-restore「Saved screen files are private」「Saved screen size
// limit」「Saved screens are removed after use」「Restoring a saved screen」. Not part of upstream
// webtabinal; see daemon/UPSTREAM.md.

package restore

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"
)

const resetSGR = "\x1b[0m"

// numberedScreen builds VT text of numbered, styled lines like the formatter writes: lines joined
// with CRLF and no line break after the last one.
func numberedScreen(size int) ([]byte, int) {
	var b bytes.Buffer
	n := 0
	for b.Len() < size {
		if n > 0 {
			b.WriteString("\r\n")
		}
		fmt.Fprintf(&b, "\x1b[0m\x1b[38;5;%dmline %07d\x1b[0m %s", n%8, n, strings.Repeat("x", 80))
		n++
	}
	return b.Bytes(), n
}

var lineNumber = regexp.MustCompile(`line (\d{7})`)

func TestTrimScreenDropsTheOldestLines(t *testing.T) {
	content, lines := numberedScreen(3 << 20)

	got := TrimScreen(content, MaxScreenBytes)

	if len(got) > MaxScreenBytes {
		t.Fatalf("trimmed screen is %d bytes, want at most %d", len(got), MaxScreenBytes)
	}
	if !bytes.HasPrefix(got, []byte(resetSGR)) {
		t.Fatalf("trimmed screen starts %q, want the default style first", got[:20])
	}
	kept := got[len(resetSGR):]
	if !bytes.HasSuffix(content, kept) {
		t.Fatal("trimmed screen is not the end of the content")
	}
	if start := len(content) - len(kept); content[start-1] != '\n' {
		t.Fatalf("trimmed screen starts inside a line (byte before it is %q)", content[start-1])
	}
	matches := lineNumber.FindAllSubmatch(kept, -1)
	if len(matches) == 0 {
		t.Fatal("trimmed screen holds no line")
	}
	first, _ := strconv.Atoi(string(matches[0][1]))
	for i, m := range matches {
		if n, _ := strconv.Atoi(string(m[1])); n != first+i {
			t.Fatalf("line %d of the trimmed screen is number %d, want %d", i, n, first+i)
		}
	}
	if last, _ := strconv.Atoi(string(matches[len(matches)-1][1])); last != lines-1 {
		t.Fatalf("trimmed screen ends with line %d, want the last line %d", last, lines-1)
	}
	if first == 0 {
		t.Fatal("trimmed screen still holds the first line")
	}
}

func TestTrimScreenKeepsASmallScreenWhole(t *testing.T) {
	content, _ := numberedScreen(200 << 10)

	got := TrimScreen(content, MaxScreenBytes)

	if !bytes.Equal(got, content) {
		t.Fatalf("a %d-byte screen was changed to %d bytes, want it kept whole", len(content), len(got))
	}
}

// A newest line longer than the limit is cut inside, never inside an escape sequence or a UTF-8
// character. limit-4 bytes fit after the default style, so the first kept byte is at
// len(content)-(limit-4); each input puts that byte inside a sequence or a character.
func TestTrimScreenCutsAVeryLongLineOutsideSequencesAndCharacters(t *testing.T) {
	const limit = MaxScreenBytes
	head := strings.Repeat("a", 4096)
	csi := "\x1b[38;2;255;0;0m" // 15 bytes

	tests := []struct {
		name    string
		content string
		want    string
	}{
		{
			// The first kept byte is the 6th byte of the CSI; the cut moves past its end.
			name:    "inside a CSI",
			content: head + csi + strings.Repeat("z", limit-14),
			want:    resetSGR + strings.Repeat("z", limit-14),
		},
		{
			// Past the CSI's end the next escape sequence is where the cut goes, so the kept
			// text starts with its own style.
			name:    "inside a CSI with a later style",
			content: head + csi + strings.Repeat("z", 100) + "\x1b[0m\x1b[38;5;2m" + strings.Repeat("g", limit-100-14-12),
			want:    resetSGR + "\x1b[0m\x1b[38;5;2m" + strings.Repeat("g", limit-100-14-12),
		},
		{
			// The first kept byte is the 2nd byte of 日 (3 bytes).
			name:    "inside a UTF-8 character",
			content: head + "日" + strings.Repeat("z", limit-6),
			want:    resetSGR + strings.Repeat("z", limit-6),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if strings.Contains(tc.content, "\n") || len(tc.content) <= limit {
				t.Fatalf("bad input: %d bytes", len(tc.content))
			}
			got := TrimScreen([]byte(tc.content), limit)
			if len(got) > limit {
				t.Fatalf("trimmed line is %d bytes, want at most %d", len(got), limit)
			}
			if !utf8.Valid(got) {
				t.Fatal("trimmed line is not valid UTF-8")
			}
			if string(got) != tc.want {
				t.Fatalf("trimmed line starts %q (%d bytes), want %q (%d bytes)", got[:24], len(got), tc.want[:24], len(tc.want))
			}
		})
	}
}

func withUmask(t *testing.T, mask int) {
	t.Helper()
	old := syscall.Umask(mask)
	t.Cleanup(func() { syscall.Umask(old) })
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestWriteScreenIsOwnerOnlyAndLeavesNoTemporaryFile(t *testing.T) {
	withUmask(t, 0o022)
	dir := filepath.Join(t.TempDir(), "restore-screens")

	if err := PrepareScreens(dir); err != nil {
		t.Fatal(err)
	}
	if err := WriteScreen(dir, 3, []byte("saved\r\nlines")); err != nil {
		t.Fatal(err)
	}

	if got := mode(t, dir); got != 0o700 {
		t.Fatalf("directory mode = %o, want 700", got)
	}
	path := filepath.Join(dir, "3.vt")
	if got := mode(t, path); got != 0o600 {
		t.Fatalf("file mode = %o, want 600", got)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "saved\r\nlines" {
		t.Fatalf("file = %q, %v", got, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".screen-") {
			t.Fatalf("temporary file %s left behind", e.Name())
		}
	}
	if len(entries) != 1 {
		t.Fatalf("directory holds %d files, want 1", len(entries))
	}
}

// A directory left from before with a wider mode is narrowed.
func TestPrepareScreensNarrowsAnExistingDirectory(t *testing.T) {
	withUmask(t, 0o022)
	dir := filepath.Join(t.TempDir(), "restore-screens")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := PrepareScreens(dir); err != nil {
		t.Fatal(err)
	}

	if got := mode(t, dir); got != 0o700 {
		t.Fatalf("directory mode = %o, want 700", got)
	}
}

func TestWriteScreenSkipsAnEmptyScreen(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "restore-screens")
	if err := PrepareScreens(dir); err != nil {
		t.Fatal(err)
	}

	for i, content := range []string{"", "\r\n\r\n", "  \r\n ", resetSGR + "\r\n" + resetSGR} {
		if err := WriteScreen(dir, i, []byte(content)); err != nil {
			t.Fatalf("WriteScreen(%q): %v", content, err)
		}
	}

	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("directory holds %d files, want none for empty screens", len(entries))
	}
}

func TestLoadScreen(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "restore-screens")

	if _, _, ok, err := LoadScreen(dir, 0); ok || err != nil {
		t.Fatalf("LoadScreen without a directory = ok %v, err %v; want neither", ok, err)
	}

	if err := PrepareScreens(dir); err != nil {
		t.Fatal(err)
	}
	if err := WriteScreen(dir, 1, []byte("BUILD OK")); err != nil {
		t.Fatal(err)
	}
	saved := time.Date(2026, 12, 8, 10, 0, 0, 0, time.Local)
	if err := os.Chtimes(filepath.Join(dir, "1.vt"), saved, saved); err != nil {
		t.Fatal(err)
	}

	if _, _, ok, err := LoadScreen(dir, 0); ok || err != nil {
		t.Fatalf("LoadScreen of a missing order = ok %v, err %v; want neither", ok, err)
	}
	content, savedAt, ok, err := LoadScreen(dir, 1)
	if err != nil || !ok {
		t.Fatalf("LoadScreen = ok %v, err %v", ok, err)
	}
	if string(content) != "BUILD OK" {
		t.Fatalf("content = %q", content)
	}
	if !savedAt.Equal(saved) {
		t.Fatalf("saved at %v, want the file's modification time %v", savedAt, saved)
	}
}

func TestRemoveScreens(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "restore-screens")
	if err := PrepareScreens(dir); err != nil {
		t.Fatal(err)
	}
	if err := WriteScreen(dir, 0, []byte("saved")); err != nil {
		t.Fatal(err)
	}
	// What a write interrupted by SIGKILL leaves.
	if err := os.WriteFile(filepath.Join(dir, ".screen-123.vt"), []byte("part"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := RemoveScreens(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("directory still exists: %v", err)
	}
	if err := RemoveScreens(dir); err != nil {
		t.Fatalf("RemoveScreens of a missing directory: %v", err)
	}
	if err := RemoveScreens(""); err != nil {
		t.Fatalf("RemoveScreens of no directory: %v", err)
	}
}

func TestSeparator(t *testing.T) {
	got := string(Separator(time.Date(2026, 12, 8, 10, 0, 0, 0, time.Local)))

	want := "\x1b[0m\r\n\x1b[2m── 12/08 10:00 のセッションから復元 ──\x1b[0m\r\n"
	if got != want {
		t.Fatalf("separator = %q, want %q", got, want)
	}
}
