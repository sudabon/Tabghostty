//go:build !ghostty

// Tabghostty: the pure-Go screen model has no terminal snapshot (openspec/changes/snapshot-attach
// design D1, spec bundled-daemon "libghostty-vt screen model"). Not part of upstream webtabinal;
// see daemon/UPSTREAM.md.

package vtscreen

import "testing"

func TestPureGoBuildHasNoTerminalSnapshot(t *testing.T) {
	if TerminalSnapshotSupported() {
		t.Fatal("the pure-Go build must not announce terminal snapshots")
	}
	s, err := Open(Options{Cols: 80, Rows: 24, ScrollbackLines: 10000})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, ok := s.(TerminalEncoder); ok {
		t.Fatalf("%T must not implement TerminalEncoder", s)
	}
}

// Tabghostty: the pure-Go screen model cannot save its screen at shutdown
// (openspec/changes/restore-scrollback design D2, spec session-restore「Builds without the
// libghostty terminal save no screens」).
func TestPureGoBuildHasNoFinalExport(t *testing.T) {
	if FinalExportSupported() {
		t.Fatal("the pure-Go build must not announce final screen export")
	}
	s, err := Open(Options{Cols: 80, Rows: 24, ScrollbackLines: 10000})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, ok := s.(FinalExporter); ok {
		t.Fatalf("%T must not implement FinalExporter", s)
	}
}
