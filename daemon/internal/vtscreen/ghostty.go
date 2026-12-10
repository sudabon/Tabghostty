//go:build ghostty

// Tabghostty: libghostty-vt screen model (openspec/changes/phase6-daemon-ghostty-screen design D1).
// The terminal also keeps the session's scrollback and unfinished sequences so that its state can
// be encoded as a terminal snapshot for attach, and compresses that scrollback once idle
// (openspec/changes/snapshot-attach design D1). Not part of upstream webtabinal; see daemon/UPSTREAM.md.

package vtscreen

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"go.mitchellh.com/libghostty"
)

// ModelName names the screen model this build uses.
const ModelName = "ghostty"

// LibraryVersion reports the linked libghostty-vt version (ghostty_version()).
func LibraryVersion() string {
	return libghostty.Version()
}

// TerminalSnapshotSupported reports whether this build's screen model can encode libghostty-vt
// terminal snapshots (TerminalEncoder): it can whenever libghostty-vt is linked.
// Tabghostty: snapshot-attach design D1.
func TerminalSnapshotSupported() bool {
	return LibraryVersion() != ""
}

// CaptureSupported reports whether this build's screen model can write its rows out (Capturer).
// Tabghostty: add-automation-cli design D6.
func CaptureSupported() bool {
	return true
}

// FinalExportSupported reports whether this build's screen model can write its screen and
// scrollback out at shutdown (FinalExporter). Tabghostty: restore-scrollback design D2.
func FinalExportSupported() bool {
	return true
}

const (
	// continuationMaxBytes bounds the unfinished escape sequence or UTF-8 character the terminal
	// keeps for snapshots. It covers a Kitty graphics chunk and ordinary OSC 52 / OSC 8 strings;
	// a longer unfinished sequence makes encoding fail until it ends, and that attach falls back
	// to the replay (snapshot-attach design D1, docs/adr/0002-snapshot-attach.md 1.2).
	continuationMaxBytes = 64 << 10
	// defaultCompressAfter is how long a terminal stays idle before its scrollback is compressed.
	defaultCompressAfter = 30 * time.Second
)

// Open constructs a libghostty-vt backed screen with logging and geometry options.
func Open(opts Options) (Screen, error) {
	return openGhostty(opts)
}

func openGhostty(opts Options) (screen Screen, err error) {
	if opts.Cols <= 0 || opts.Rows <= 0 || opts.Cols > 0xFFFF || opts.Rows > 0xFFFF {
		return nil, ErrUnavailable
	}
	defer func() {
		if rec := recover(); rec != nil {
			err = ErrUnavailable
			screen = nil
			logFailure(opts.Logger, opts.Name, "construct", rec, defaultFailLogInterval, new(time.Time))
		}
	}()
	// No effects are registered, so terminal replies (DA/DSR/...) are dropped
	// like drainEmulatorReplies does for the charmbracelet model.
	// Tabghostty: snapshot-attach design D1. libghostty's default byte limit
	// (about one page) would cap the scrollback first, so it is lifted whenever
	// lines are kept, as Tabghostty's VTTerminal.setMaxScrollback does.
	// Continuation tracking starts with the terminal, so it can be encoded at
	// any point of the byte stream.
	termOpts := []libghostty.TerminalOption{
		libghostty.WithSize(uint16(opts.Cols), uint16(opts.Rows)),
		libghostty.WithMaxScrollbackLines(0),
		libghostty.WithContinuationMaxBytes(continuationMaxBytes),
	}
	if opts.ScrollbackLines > 0 {
		termOpts = append(termOpts,
			libghostty.WithMaxScrollbackBytes(^uint(0)),
			libghostty.WithMaxScrollbackLines(uint(opts.ScrollbackLines)),
		)
	}
	term, terr := libghostty.NewTerminal(termOpts...)
	if terr != nil {
		logFailure(opts.Logger, opts.Name, "construct", terr, defaultFailLogInterval, new(time.Time))
		return nil, ErrUnavailable
	}
	s := &ghosttyScreen{
		term:            term,
		cols:            opts.Cols,
		rows:            opts.Rows,
		primary:         make([]string, opts.Rows),
		alternate:       make([]string, opts.Rows),
		available:       true,
		dirty:           true,
		logger:          opts.Logger,
		name:            opts.Name,
		failLogInterval: defaultFailLogInterval,
		compressAfter:   opts.CompressAfter,
		scrollbackLines: opts.ScrollbackLines,
	}
	if s.compressAfter <= 0 {
		s.compressAfter = defaultCompressAfter
	}
	return s, nil
}

// ghosttyScreen keeps normalized copies of the primary and alternate screens like
// emulatorScreen does. libghostty only exposes the active screen's grid, so the
// screen being left is captured right before each alternate-screen transition and
// the active screen is captured lazily when a snapshot is taken.
type ghosttyScreen struct {
	mu              sync.Mutex
	term            *libghostty.Terminal
	cols            int
	rows            int
	primary         []string
	alternate       []string
	altOn           bool
	dirty           bool
	available       bool
	closed          bool
	logger          *log.Logger
	name            string
	failLogInterval time.Duration
	lastFailLog     time.Time

	// Idle compression (snapshot-attach design D1): compressTimer fires
	// compressAfter after the last Feed. compressedActivity is the terminal's
	// compression activity token right after the last compression, so an idle
	// terminal that has not changed since is not compressed again.
	// compressDisabled stops further attempts once compression turned out to
	// be unsupported or failed. compressions counts the compressions (tests).
	compressAfter      time.Duration
	compressTimer      *time.Timer
	compressedActivity uint64
	compressedOnce     bool
	compressDisabled   bool
	compressions       int

	// scrollbackLines is the scrollback the terminal keeps (Capturer).
	// Tabghostty: add-automation-cli design D6.
	scrollbackLines int
}

var (
	_ TerminalEncoder        = (*ghosttyScreen)(nil)
	_ TerminalMemoryReporter = (*ghosttyScreen)(nil)
	_ Capturer               = (*ghosttyScreen)(nil)
	_ FinalExporter          = (*ghosttyScreen)(nil)
)

// leaveAlternateScreen switches a terminal back to the primary screen, whichever of ?1049h,
// ?1047h or ?47h entered the alternate one (restore-scrollback tasks 1.1 (c)).
var leaveAlternateScreen = []byte("\x1b[?1049l")

// ExportFinalVT writes the primary screen and its scrollback out with libghostty's VT formatter,
// without extras (FinalExporter). The formatter's output already has CRLF line breaks, includes
// the scrollback without a selection, and reads compressed scrollback (restore-scrollback design
// D2「tasks 1 で確かめた結果」).
func (s *ghosttyScreen) ExportFinalVT() (out []byte, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.available {
		return nil, ErrUnavailable
	}
	defer func() {
		if rec := recover(); rec != nil {
			s.markUnavailableLocked("panic", rec)
			out, err = nil, ErrUnavailable
		}
	}()
	// The terminal may be switched to the primary screen below, so the model's state no longer
	// matches what the session showed: nothing reads it again, whatever the outcome.
	defer s.retireLocked()
	screen, err := s.term.ActiveScreen()
	if err != nil {
		return nil, err
	}
	if screen == libghostty.ScreenAlternate {
		s.term.VTWrite(leaveAlternateScreen)
		if screen, err = s.term.ActiveScreen(); err != nil {
			return nil, err
		}
		if screen == libghostty.ScreenAlternate {
			return nil, ErrUnavailable
		}
	}
	f, err := libghostty.NewFormatter(s.term,
		libghostty.WithFormatterFormat(libghostty.FormatterFormatVT),
		libghostty.WithFormatterExtras(libghostty.FormatterExtrasNone),
		libghostty.WithFormatterUnwrap(true),
		libghostty.WithFormatterTrim(true),
	)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out, err = f.Format()
	if err != nil {
		return nil, fmt.Errorf("vtscreen: format final screen: %w", err)
	}
	return out, nil
}

// retireLocked makes the model unavailable on purpose, without logging a failure, and stops idle
// compression. Close still releases the terminal.
func (s *ghosttyScreen) retireLocked() {
	s.available = false
	if s.compressTimer != nil {
		s.compressTimer.Stop()
	}
}

// KeepsScrollback reports whether the terminal keeps scrollback (Capturer).
func (s *ghosttyScreen) KeepsScrollback() bool {
	return s.scrollbackLines > 0
}

// Capture writes the rows opts selects with libghostty's formatter (Capturer). The range is given
// to the formatter as a selection in screen coordinates (scrollback included), so a style that
// starts above the range does not leak into it (add-automation-cli design D6, tasks 1.2).
// Capturing does not change the terminal.
func (s *ghosttyScreen) Capture(opts CaptureOptions) (out Capture, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.available {
		return Capture{}, ErrUnavailable
	}
	defer func() {
		if rec := recover(); rec != nil {
			s.markUnavailableLocked("panic", rec)
			out, err = Capture{}, ErrUnavailable
		}
	}()
	format := opts.Format
	if format == "" {
		format = CaptureText
	}
	screen, err := s.term.ActiveScreen()
	if err != nil {
		return Capture{}, err
	}
	total, err := s.term.TotalRows()
	if err != nil {
		return Capture{}, err
	}
	alternate := screen == libghostty.ScreenAlternate
	out = Capture{Cols: s.cols, Rows: s.rows, Alternate: alternate}
	if total == 0 {
		return out, nil
	}
	visible := uint(s.rows)
	if visible > total {
		visible = total
	}
	lo, hi := total-visible, total-1
	if !alternate && (opts.Scrollback || opts.Lines > 0) {
		lo = 0
	}
	if opts.Lines > 0 {
		// The last row with text: the formatter leaves out blank rows at the
		// end, and a row of styled blanks is dropped here.
		plain, err := s.formatRowsLocked(lo, hi, libghostty.FormatterFormatPlain, true)
		if err != nil {
			return Capture{}, err
		}
		rows := finishCaptureRows(splitCaptureRows(plain, CaptureText), 0, CaptureText, true)
		if len(rows) == 0 {
			return out, nil
		}
		last := lo + uint(len(rows)) - 1
		start := lo
		if n := uint(opts.Lines); last+1-lo > n {
			start = last + 1 - n
		}
		lo, hi = start, last
	}
	emit := libghostty.FormatterFormatPlain
	if format == CaptureVT {
		emit = libghostty.FormatterFormatVT
	}
	text, err := s.formatRowsLocked(lo, hi, emit, false)
	if err != nil {
		return Capture{}, err
	}
	rows := finishCaptureRows(splitCaptureRows(text, format), int(hi-lo+1), format, opts.Trim)
	out.Text = strings.Join(rows, "\n")
	return out, nil
}

// formatRowsLocked formats screen rows lo through hi (screen coordinates, scrollback included).
func (s *ghosttyScreen) formatRowsLocked(lo, hi uint, emit libghostty.FormatterFormat, trim bool) (string, error) {
	cols, err := s.term.Cols()
	if err != nil {
		return "", err
	}
	start, err := s.term.GridRef(libghostty.Point{Tag: libghostty.PointTagScreen, X: 0, Y: uint32(lo)})
	if err != nil {
		return "", err
	}
	end, err := s.term.GridRef(libghostty.Point{Tag: libghostty.PointTagScreen, X: cols - 1, Y: uint32(hi)})
	if err != nil {
		return "", err
	}
	f, err := libghostty.NewFormatter(s.term,
		libghostty.WithFormatterFormat(emit),
		libghostty.WithFormatterTrim(trim),
		libghostty.WithFormatterExtras(libghostty.FormatterExtrasNone),
		libghostty.WithFormatterSelection(&libghostty.Selection{Start: *start, End: *end}),
	)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return f.FormatString()
}

func (s *ghosttyScreen) Feed(data []byte) (err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.available {
		return ErrUnavailable
	}
	defer func() {
		if rec := recover(); rec != nil {
			s.markUnavailableLocked("panic", rec)
			err = ErrUnavailable
		}
	}()
	for _, chunk := range splitAltTransitions(data) {
		transition := altScreenSeqLen(chunk) == len(chunk)
		if transition {
			if cerr := s.captureIfDirtyLocked(); cerr != nil {
				s.markUnavailableLocked("capture", cerr)
				return ErrUnavailable
			}
		}
		s.term.VTWrite(chunk)
		s.dirty = true
	}
	s.scheduleCompressionLocked()
	return nil
}

// EncodeTerminalSnapshot encodes the terminal's complete state (snapshot-attach design D1).
// Encoding does not decompress compressed scrollback for good, so it does not undo idle
// compression.
func (s *ghosttyScreen) EncodeTerminalSnapshot() (snap []byte, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.available {
		return nil, ErrUnavailable
	}
	defer func() {
		if rec := recover(); rec != nil {
			s.markUnavailableLocked("panic", rec)
			snap, err = nil, ErrUnavailable
		}
	}()
	snap, err = s.term.Snapshot()
	if err != nil {
		return nil, fmt.Errorf("vtscreen: encode terminal snapshot: %w", err)
	}
	if len(snap) == 0 {
		return nil, fmt.Errorf("vtscreen: encode terminal snapshot: empty snapshot")
	}
	return snap, nil
}

// scheduleCompressionLocked (re)starts the idle timer after a Feed.
func (s *ghosttyScreen) scheduleCompressionLocked() {
	if s.compressDisabled {
		return
	}
	if s.compressTimer == nil {
		s.compressTimer = time.AfterFunc(s.compressAfter, s.compressIdle)
		return
	}
	s.compressTimer.Reset(s.compressAfter)
}

// compressIdle compresses the scrollback of a terminal that received no output for
// compressAfter. It runs on the timer's goroutine.
func (s *ghosttyScreen) compressIdle() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.available || s.compressDisabled {
		return
	}
	defer func() {
		if rec := recover(); rec != nil {
			s.markUnavailableLocked("panic", rec)
		}
	}()
	activity, err := s.term.CompressionActivity()
	if err == nil && s.compressedOnce && activity == s.compressedActivity {
		return
	}
	result, err := s.term.Compress(libghostty.TerminalCompressionFull)
	if err != nil || result == libghostty.TerminalCompressionUnsupported {
		s.compressDisabled = true
		detail := any(err)
		if err == nil {
			detail = "unsupported"
		}
		if s.logger != nil {
			s.logger.Printf("vtscreen %s: scrollback compression disabled: %v", s.name, detail)
		}
		return
	}
	s.compressions++
	if activity, err := s.term.CompressionActivity(); err == nil {
		s.compressedActivity = activity
		s.compressedOnce = true
	}
}

// TerminalMemoryBytes reports the memory libghostty-vt holds for the terminal (TerminalMemoryReporter).
func (s *ghosttyScreen) TerminalMemoryBytes() (n uint64, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.available {
		return 0, ErrUnavailable
	}
	defer func() {
		if rec := recover(); rec != nil {
			s.markUnavailableLocked("panic", rec)
			n, err = 0, ErrUnavailable
		}
	}()
	usage, err := s.term.MemoryUsage()
	if err != nil {
		return 0, err
	}
	total := usage.Total()
	return total.ResidentBytes + total.ImageBytes, nil
}

// compressionCount reports how many times the terminal was compressed (tests).
func (s *ghosttyScreen) compressionCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.compressions
}

func (s *ghosttyScreen) Resize(cols, rows int) (err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.available {
		return ErrUnavailable
	}
	if cols <= 0 || rows <= 0 || cols > 0xFFFF || rows > 0xFFFF {
		s.markUnavailableLocked("resize", fmt.Errorf("invalid geometry %dx%d", cols, rows))
		return ErrUnavailable
	}
	defer func() {
		if rec := recover(); rec != nil {
			s.markUnavailableLocked("panic", rec)
			err = ErrUnavailable
		}
	}()
	if rerr := s.term.Resize(uint16(cols), uint16(rows), 0, 0); rerr != nil {
		s.markUnavailableLocked("resize", rerr)
		return ErrUnavailable
	}
	s.cols, s.rows = cols, rows
	s.primary = resizeLines(s.primary, rows)
	s.alternate = resizeLines(s.alternate, rows)
	s.dirty = true
	return nil
}

func (s *ghosttyScreen) Snapshot(opts SnapshotOptions) (snap Snapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.available {
		return Snapshot{Available: false}
	}
	defer func() {
		if rec := recover(); rec != nil {
			s.markUnavailableLocked("panic", rec)
			snap = Snapshot{Available: false}
		}
	}()
	if err := s.captureIfDirtyLocked(); err != nil {
		s.markUnavailableLocked("capture", err)
		return Snapshot{Available: false}
	}
	kind := opts.Buffer
	if kind == "" {
		kind = BufferActive
	}
	active := BufferPrimary
	if s.altOn {
		active = BufferAlternate
	}
	resolved := kind
	lines := s.primary
	switch kind {
	case BufferAlternate:
		lines = s.alternate
	case BufferActive:
		resolved = active
		if s.altOn {
			lines = s.alternate
		}
	default:
		resolved = BufferPrimary
	}
	k := opts.Lines
	if k <= 0 || k > len(lines) {
		k = len(lines)
	}
	start := len(lines) - k
	out := append([]string(nil), lines[start:]...)
	return Snapshot{
		Available: true,
		Buffer:    resolved,
		Active:    active,
		Cols:      s.cols,
		Rows:      s.rows,
		Lines:     out,
	}
}

func (s *ghosttyScreen) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	s.available = false
	if s.compressTimer != nil {
		s.compressTimer.Stop()
	}
	s.term.Close()
	return nil
}

// captureIfDirtyLocked stores the active screen's normalized rows if anything
// was written since the last capture.
func (s *ghosttyScreen) captureIfDirtyLocked() error {
	if !s.dirty {
		return nil
	}
	screen, err := s.term.ActiveScreen()
	if err != nil {
		return err
	}
	lines, err := s.readActiveLinesLocked()
	if err != nil {
		return err
	}
	s.altOn = screen == libghostty.ScreenAlternate
	if s.altOn {
		s.alternate = lines
	} else {
		s.primary = lines
	}
	s.dirty = false
	return nil
}

// readActiveLinesLocked normalizes the active area the same way cellsToLines does:
// wide-character continuation cells are skipped, empty cells become spaces, a
// cell's grapheme cluster (base plus combining marks) is kept together, and
// trailing spaces are trimmed. Tabghostty's ScreenNormalizer applies the same rules.
func (s *ghosttyScreen) readActiveLinesLocked() ([]string, error) {
	lines := make([]string, s.rows)
	var b strings.Builder
	for y := 0; y < s.rows; y++ {
		b.Reset()
		for x := 0; x < s.cols; x++ {
			ref, err := s.term.GridRef(libghostty.Point{Tag: libghostty.PointTagActive, X: uint16(x), Y: uint32(y)})
			if err != nil {
				return nil, err
			}
			cell, err := ref.Cell()
			if err != nil {
				return nil, err
			}
			wide, err := cell.Wide()
			if err != nil {
				return nil, err
			}
			switch wide {
			case libghostty.CellWideSpacerTail:
				continue
			case libghostty.CellWideSpacerHead:
				b.WriteByte(' ')
				continue
			}
			codepoints, err := ref.Graphemes()
			if err != nil {
				return nil, err
			}
			if len(codepoints) == 0 {
				b.WriteByte(' ')
				continue
			}
			for _, cp := range codepoints {
				b.WriteRune(rune(cp))
			}
		}
		lines[y] = strings.TrimRight(b.String(), " ")
	}
	return lines, nil
}

func (s *ghosttyScreen) markUnavailableLocked(kind string, detail any) {
	s.available = false
	logFailure(s.logger, s.name, kind, detail, s.failLogInterval, &s.lastFailLog)
}
