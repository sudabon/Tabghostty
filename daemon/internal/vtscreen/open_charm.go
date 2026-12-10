//go:build !ghostty

package vtscreen

// ModelName names the screen model this build uses.
const ModelName = "charmbracelet"

// LibraryVersion reports the linked libghostty-vt version; the default build links none.
func LibraryVersion() string {
	return ""
}

// TerminalSnapshotSupported reports whether this build's screen model can encode libghostty-vt
// terminal snapshots (TerminalEncoder). The default build cannot.
// Tabghostty: snapshot-attach design D1.
func TerminalSnapshotSupported() bool {
	return false
}

// CaptureSupported reports whether this build's screen model can write its rows out (Capturer).
// The default build cannot. Tabghostty: add-automation-cli design D6.
func CaptureSupported() bool {
	return false
}

// FinalExportSupported reports whether this build's screen model can write its screen and
// scrollback out at shutdown (FinalExporter). The default build cannot.
// Tabghostty: restore-scrollback design D2.
func FinalExportSupported() bool {
	return false
}

// Open constructs a screen with logging and geometry options.
// The default (pure Go) build uses charmbracelet/x/vt; build with -tags ghostty for libghostty-vt.
func Open(opts Options) (Screen, error) {
	return openCharm(opts)
}
