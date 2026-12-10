package vtscreen

import "errors"

// BufferKind selects which visible buffer a snapshot reads.
type BufferKind string

const (
	BufferActive    BufferKind = "active"
	BufferPrimary   BufferKind = "primary"
	BufferAlternate BufferKind = "alternate"
)

// ErrUnavailable is returned when the screen model cannot be used.
var ErrUnavailable = errors.New("vtscreen: model unavailable")

// SnapshotOptions controls which visible rows a snapshot returns.
type SnapshotOptions struct {
	Buffer BufferKind
	Lines  int
}

// Snapshot is an immutable copy of normalized visible rows.
type Snapshot struct {
	Available bool
	Buffer    BufferKind
	Active    BufferKind
	Cols      int
	Rows      int
	Lines     []string
}

// Screen is the session-owned headless terminal model.
type Screen interface {
	Feed(data []byte) error
	Resize(cols, rows int) error
	Snapshot(opts SnapshotOptions) Snapshot
	Close() error
}

// Factory constructs a screen from a PTY's initial geometry.
// A returned error must not prevent session creation; callers treat the model as unavailable.
type Factory func(cols, rows int) (Screen, error)

// FinalExporter is implemented by a screen model that can write its screen and scrollback out as
// VT text when the daemon stops, so the restored tab can show them at the next start. Only the
// ghostty build's model implements it; check FinalExportSupported for the build as a whole.
// Tabghostty: restore-scrollback design D2 (spec session-restore「Saving tab screens at
// shutdown」).
type FinalExporter interface {
	// ExportFinalVT returns the primary screen's scrollback and rows, oldest first, as text with
	// the SGR sequences of its colors and styles and CRLF line breaks; lines the terminal wrapped
	// are joined. No other terminal state (modes, cursor, palette, title, working directory) is
	// written. When the alternate screen is active it is left first, so the output is what the
	// tab showed before the full-screen program started; if the primary screen cannot be reached,
	// it returns ErrUnavailable. Exporting changes the terminal, so the model is unusable
	// afterwards: every later call returns ErrUnavailable or an unavailable snapshot. A closed or
	// unavailable model returns ErrUnavailable.
	ExportFinalVT() ([]byte, error)
}
