// Tabghostty: each recorded tab's screen and scrollback, saved at a graceful shutdown and fed into
// the restored tab at the next start (openspec/changes/restore-scrollback design D3, D4, D6; spec
// session-restore「Saving tab screens at shutdown」「Saved screen files are private」「Saved screen
// size limit」「Saved screens are removed after use」). Not part of upstream webtabinal; see
// daemon/UPSTREAM.md.

package restore

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"time"
	"unicode/utf8"
)

// MaxScreenBytes bounds one saved screen file (2 MiB).
const MaxScreenBytes = 2 << 20

// defaultStyle starts a trimmed screen, so no color or style of the dropped content carries over.
var defaultStyle = []byte("\x1b[0m")

// TrimScreen keeps the newest content of a saved screen within limit bytes. Content that fits is
// returned as is. Otherwise the oldest content is dropped and the kept content starts with the
// default style: at the start of a line when one fits; failing that, inside the oldest kept line,
// at its next escape sequence, or else at a UTF-8 character, never inside either.
//
// The screens it is given are VT text written without extras: characters, SGR sequences, and line
// breaks, so CSI is the only escape sequence it needs to step over.
func TrimScreen(content []byte, limit int) []byte {
	if len(content) <= limit {
		return content
	}
	// The first byte that can be kept with the default style in front of it.
	b := len(content) - (limit - len(defaultStyle))
	if b < 1 {
		b = 1
	}
	if cut := lineStartFrom(content, b); cut < len(content) {
		return withDefaultStyle(content[cut:])
	}
	b = skipSequence(content, b)
	if i := bytes.IndexByte(content[b:], 0x1b); i >= 0 {
		return withDefaultStyle(content[b+i:])
	}
	for b < len(content) && !utf8.RuneStart(content[b]) {
		b++
	}
	return withDefaultStyle(content[b:])
}

// lineStartFrom returns the first start of a line at or after b, or len(content) when no line
// starts there.
func lineStartFrom(content []byte, b int) int {
	i := bytes.IndexByte(content[b-1:], '\n')
	if i < 0 {
		return len(content)
	}
	return b + i
}

// skipSequence moves b past the escape sequence it is inside, if any. The bytes before b on its
// line are scanned from the line's start, so the state is known exactly.
func skipSequence(content []byte, b int) int {
	start := bytes.LastIndexByte(content[:b], '\n') + 1
	const (
		text = iota
		escape
		csi
	)
	state := text
	for i := start; i < len(content); i++ {
		if i >= b && state == text {
			return i
		}
		c := content[i]
		switch state {
		case text:
			if c == 0x1b {
				state = escape
			}
		case escape:
			switch {
			case c == '[':
				state = csi
			case c == 0x1b:
			default:
				state = text
			}
		case csi:
			if c >= 0x40 && c <= 0x7e {
				state = text
			}
		}
	}
	return len(content)
}

func withDefaultStyle(kept []byte) []byte {
	out := make([]byte, 0, len(defaultStyle)+len(kept))
	out = append(out, defaultStyle...)
	return append(out, kept...)
}

// screenFile is the file name of the screen saved for the entry at order.
func screenFile(dir string, order int) string {
	return filepath.Join(dir, strconv.Itoa(order)+".vt")
}

// RemoveScreens removes dir and everything in it. A missing directory, or none named, is not an
// error.
func RemoveScreens(dir string) error {
	if dir == "" {
		return nil
	}
	return os.RemoveAll(dir)
}

// PrepareScreens creates dir readable, writable and searchable by its owner only. A directory
// already there is narrowed to the same mode.
func PrepareScreens(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}

// WriteScreen saves the screen of the entry at order in dir, readable and writable by its owner
// only. The file is replaced atomically, so a reader sees either no file or the complete one; a
// write cut short leaves only a temporary file, which RemoveScreens removes. A screen with nothing
// to show creates no file.
func WriteScreen(dir string, order int, content []byte) error {
	if screenEmpty(content) {
		return nil
	}
	tmp, err := os.CreateTemp(dir, ".screen-*.vt")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		// A no-op once the rename succeeded; cleans up on every failure path.
		_ = os.Remove(tmpName)
	}()
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, screenFile(dir, order))
}

// screenEmpty reports whether content shows nothing: only line breaks, spaces and the default style.
func screenEmpty(content []byte) bool {
	rest := bytes.ReplaceAll(content, defaultStyle, nil)
	return len(bytes.Trim(rest, " \r\n")) == 0
}

// LoadScreen reads the screen saved for the entry at order in dir, and when it was saved (the file's
// modification time). ok is false when there is none.
func LoadScreen(dir string, order int) (content []byte, savedAt time.Time, ok bool, err error) {
	if dir == "" {
		return nil, time.Time{}, false, nil
	}
	path := screenFile(dir, order)
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, time.Time{}, false, nil
	}
	if err != nil {
		return nil, time.Time{}, false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, time.Time{}, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, time.Time{}, false, fmt.Errorf("%s is not a regular file", path)
	}
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(f); err != nil {
		return nil, time.Time{}, false, err
	}
	return buf.Bytes(), info.ModTime(), true, nil
}

// Separator is the line fed between a saved screen and the restored tab's new shell: the time the
// screen was saved, in the local time zone, drawn faint, on a line of its own and followed by a
// line break.
func Separator(savedAt time.Time) []byte {
	return []byte("\x1b[0m\r\n\x1b[2m── " + savedAt.Local().Format("01/02 15:04") + " のセッションから復元 ──\x1b[0m\r\n")
}
