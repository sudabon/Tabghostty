// Tabghostty: libghostty-vt terminal snapshots of the screen model (openspec/changes/snapshot-attach
// design D1, spec bundled-daemon "libghostty-vt screen model"). Not part of upstream webtabinal;
// see daemon/UPSTREAM.md.

package vtscreen

// TerminalEncoder is implemented by a screen model that can encode its complete terminal state as
// a libghostty-vt terminal snapshot (the binary format of libghostty-vt's snapshot.h). Only the
// ghostty build's model implements it; check TerminalSnapshotSupported for the build as a whole.
//
// A terminal snapshot is not the normalized Snapshot of the Screen interface: it carries the
// scrollback, modes, styles, and any unfinished escape sequence, and only libghostty-vt of the
// same version (LibraryVersion) can decode it.
type TerminalEncoder interface {
	// EncodeTerminalSnapshot returns the terminal snapshot. It returns ErrUnavailable when the
	// model is closed or unavailable, and another error when the terminal cannot be encoded at
	// this point of the byte stream (an unfinished sequence longer than the continuation limit);
	// the model stays usable then, and a later call can succeed.
	EncodeTerminalSnapshot() ([]byte, error)
}

// TerminalMemoryReporter is implemented by a screen model that can report the memory libghostty-vt
// holds for its terminal: both screens' resident page bytes (a compressed page counts its
// compressed size) plus Kitty graphics image bytes. It is used for measurements
// (docs/performance.md); only the ghostty build's model implements it.
type TerminalMemoryReporter interface {
	TerminalMemoryBytes() (uint64, error)
}
