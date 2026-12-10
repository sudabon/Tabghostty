// Tabghostty: writing a screen model's rows out as text or VT for GET /api/sessions/{id}/screen
// (openspec/changes/add-automation-cli design D6, spec automation-cli「Capture a tab's screen」
// 「Session screen API」). Not part of upstream webtabinal; see daemon/UPSTREAM.md.

package vtscreen

import (
	"regexp"
	"strings"
)

// CaptureFormat selects how captured rows are written.
type CaptureFormat string

const (
	// CaptureText writes plain text.
	CaptureText CaptureFormat = "text"
	// CaptureVT writes the rows with the escape sequences that reproduce their colors and styles.
	CaptureVT CaptureFormat = "vt"
)

// MaxCaptureLines bounds CaptureOptions.Lines.
const MaxCaptureLines = 100000

// CaptureOptions selects the rows a capture writes.
//
// Without Lines and Scrollback it writes the active screen's visible rows. Scrollback adds the
// primary screen's scrollback above them. Lines (1–MaxCaptureLines; 0 for none) writes the last
// Lines rows ending at the last row that has text, taken from the scrollback and the visible rows
// together. While the alternate screen is active there is no scrollback, so every option reads its
// visible rows. Rows are screen rows: a line the terminal wrapped is several rows.
type CaptureOptions struct {
	Lines      int
	Scrollback bool
	Format     CaptureFormat
	// Trim removes trailing whitespace from every row and blank rows at the end.
	Trim bool
}

// Capture is a screen model's rows written out.
type Capture struct {
	Cols      int
	Rows      int
	Alternate bool
	// Text is the rows joined with line feeds.
	Text string
}

// Capturer is implemented by a screen model that can write its rows out (only the ghostty build's
// model). It is not part of Screen, so the default model and test fakes need no implementation.
type Capturer interface {
	Capture(opts CaptureOptions) (Capture, error)
	// KeepsScrollback reports whether the model keeps scrollback, so that a capture from it can
	// include rows that scrolled out of view.
	KeepsScrollback() bool
}

// finishCaptureRows makes rows exactly want rows long (the formatter leaves out blank rows at the
// end) and applies trim.
func finishCaptureRows(rows []string, want int, format CaptureFormat, trim bool) []string {
	for len(rows) < want {
		rows = append(rows, "")
	}
	if !trim {
		return rows
	}
	for i, row := range rows {
		rows[i] = strings.TrimRight(row, " \t")
	}
	for len(rows) > 0 && captureRowBlank(rows[len(rows)-1], format) {
		rows = rows[:len(rows)-1]
	}
	return rows
}

// vtSequence matches the CSI and OSC sequences the VT formatter writes.
var vtSequence = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

func captureRowBlank(row string, format CaptureFormat) bool {
	if format == CaptureVT {
		row = vtSequence.ReplaceAllString(row, "")
	}
	return strings.TrimSpace(row) == ""
}

// splitCaptureRows splits formatter output into rows.
func splitCaptureRows(out string, format CaptureFormat) []string {
	if out == "" {
		return nil
	}
	sep := "\n"
	if format == CaptureVT {
		sep = "\r\n"
	}
	return strings.Split(out, sep)
}
