//go:build ghostty

// Tabghostty: shared terminal snapshot vectors for Tabghostty (openspec/changes/snapshot-attach
// design D5, spec terminal-engine "Terminal from snapshot" and terminal-session "Attach starts a
// fresh replay"). Not part of upstream webtabinal; see daemon/UPSTREAM.md.
//
//	go test -tags ghostty ./internal/server -run TestSnapshotAttachVectors -update-snapshot-vectors
//
// writes testdata/snapshot_attach/vectors.json: terminal snapshots that the daemon's screen model
// encoded inside the alternate screen, inside an SGR sequence and inside a UTF-8 character, the
// bytes that followed each, the plain screen they produce, and the libghostty-vt version.
// Tabghostty's Tests/TerminalCoreTests/SnapshotAttachVectorTests.swift restores each snapshot
// with VTTerminal(snapshot:), writes the bytes and expects the same screen. Without the flag, the
// test checks that the committed vectors still decode to their screens and match what this build
// encodes.

package server

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sudabon/webtabinal/internal/vtscreen"
	"go.mitchellh.com/libghostty"
)

var updateSnapshotVectors = flag.Bool("update-snapshot-vectors", false, "rewrite testdata/snapshot_attach/vectors.json")

var snapshotVectorsPath = filepath.Join("testdata", "snapshot_attach", "vectors.json")

type snapshotVectorFile struct {
	LibghosttyVtVersion string           `json:"libghostty_vt_version"`
	Vectors             []snapshotVector `json:"vectors"`
}

type snapshotVector struct {
	Name     string `json:"name"`
	Cols     int    `json:"cols"`
	Rows     int    `json:"rows"`
	Snapshot []byte `json:"snapshot"` // base64
	After    []byte `json:"after"`    // base64
	Plain    string `json:"plain"`
}

// snapshotVectorCases are the byte streams a session produced before the attach (head) and
// after it (after).
var snapshotVectorCases = []struct {
	name        string
	cols, rows  int
	head, after string
}{
	{
		name: "alternate screen with a scroll region",
		cols: 40, rows: 10,
		head:  numberedShellLines(30) + "\x1b[?1049h\x1b[H\x1b[2J\x1b[2;8r\x1b[1;1H\x1b[1mtitle\x1b[0m\x1b[8;1H",
		after: "\r\nfirst\r\nsecond\r\n\x1b[31mred\x1b[0m third",
	},
	{
		name: "inside an SGR sequence",
		cols: 40, rows: 6,
		head:  numberedShellLines(20) + "plain \x1b[3",
		after: "1mred\x1b[0m end",
	},
	{
		name: "inside a UTF-8 character",
		cols: 40, rows: 6,
		head:  "日本\xe8\xaa",
		after: "\x9e end\r\n",
	},
}

func numberedShellLines(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		b.WriteString("$ echo ")
		b.WriteString(strings.Repeat("x", i%7))
		b.WriteString("\r\n")
	}
	return b.String()
}

// encodeVectorSnapshot feeds bytes to the daemon's screen model, configured as a session's, and
// encodes its terminal snapshot.
func encodeVectorSnapshot(t *testing.T, cols, rows int, data string) []byte {
	t.Helper()
	screen, err := vtscreen.Open(vtscreen.Options{Cols: cols, Rows: rows, ScrollbackLines: 10000})
	if err != nil {
		t.Fatal(err)
	}
	defer screen.Close()
	if err := screen.Feed([]byte(data)); err != nil {
		t.Fatal(err)
	}
	snap, err := screen.(vtscreen.TerminalEncoder).EncodeTerminalSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

// vectorPlain restores snap, writes after and returns the plain screen the way Tabghostty's
// VTTerminal.plainText formats it (no unwrapping, trailing spaces trimmed).
func vectorPlain(t *testing.T, snap, after []byte) string {
	t.Helper()
	term := decodeSnapshot(t, snap)
	term.VTWrite(after)
	f, err := libghostty.NewFormatter(term,
		libghostty.WithFormatterFormat(libghostty.FormatterFormatPlain),
		libghostty.WithFormatterUnwrap(false),
		libghostty.WithFormatterTrim(true),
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

func buildSnapshotVectors(t *testing.T) snapshotVectorFile {
	t.Helper()
	file := snapshotVectorFile{LibghosttyVtVersion: vtscreen.LibraryVersion()}
	for _, tc := range snapshotVectorCases {
		snap := encodeVectorSnapshot(t, tc.cols, tc.rows, tc.head)
		file.Vectors = append(file.Vectors, snapshotVector{
			Name:     tc.name,
			Cols:     tc.cols,
			Rows:     tc.rows,
			Snapshot: snap,
			After:    []byte(tc.after),
			Plain:    vectorPlain(t, snap, []byte(tc.after)),
		})
	}
	return file
}

func TestSnapshotAttachVectors(t *testing.T) {
	built := buildSnapshotVectors(t)
	// The restored terminal shows the same screen as the daemon's terminal fed every byte.
	for i, tc := range snapshotVectorCases {
		whole := encodeVectorSnapshot(t, tc.cols, tc.rows, tc.head+tc.after)
		if want := vectorPlain(t, whole, nil); built.Vectors[i].Plain != want {
			t.Fatalf("%s: restored screen\n%q\nwant\n%q", tc.name, built.Vectors[i].Plain, want)
		}
	}

	if *updateSnapshotVectors {
		data, err := json.MarshalIndent(built, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(snapshotVectorsPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(snapshotVectorsPath, append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}

	data, err := os.ReadFile(snapshotVectorsPath)
	if err != nil {
		t.Fatalf("%v (run with -update-snapshot-vectors)", err)
	}
	var committed snapshotVectorFile
	if err := json.Unmarshal(data, &committed); err != nil {
		t.Fatal(err)
	}
	if committed.LibghosttyVtVersion != built.LibghosttyVtVersion {
		t.Fatalf("%s was written with libghostty-vt %s, this build links %s (run with -update-snapshot-vectors)",
			snapshotVectorsPath, committed.LibghosttyVtVersion, built.LibghosttyVtVersion)
	}
	if len(committed.Vectors) != len(built.Vectors) {
		t.Fatalf("%s has %d vectors, want %d (run with -update-snapshot-vectors)", snapshotVectorsPath, len(committed.Vectors), len(built.Vectors))
	}
	for i, v := range committed.Vectors {
		if got := vectorPlain(t, v.Snapshot, v.After); got != v.Plain {
			t.Fatalf("%s: the committed snapshot restores\n%q\nwant\n%q", v.Name, got, v.Plain)
		}
		b := built.Vectors[i]
		if v.Name != b.Name || string(v.Snapshot) != string(b.Snapshot) || string(v.After) != string(b.After) || v.Plain != b.Plain {
			t.Fatalf("%s: the committed vector differs from what this build encodes (run with -update-snapshot-vectors)", v.Name)
		}
	}
}
