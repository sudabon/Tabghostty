# terminal-rendering Specification

## Purpose
Defines how a session's terminal state is drawn in the native view — cells, colors, fonts, cursor, and the mapping between view size and terminal grid — so it looks the same as the web client.

## Requirements

### Requirement: Font resolution from the configured font stack

The terminal view SHALL derive its font from `font_family` and `font_size` (defaults `Menlo, Monaco, 'Courier New', monospace` and 14). `font_family` is a CSS-style comma-separated list: entries SHALL be trimmed and unquoted, and the first installed family SHALL be used; `monospace` SHALL map to the system monospaced font. Bold and italic SHALL use the corresponding traits of the chosen family. Characters the chosen font cannot render (CJK, emoji, symbols) SHALL be drawn with a system fallback font, except that Nerd Font glyphs missing from the chosen font SHALL be resolved using the bundled Symbols Nerd Font Mono so Nerd Font icons render without requiring the user to install or configure a patched font. When the chosen primary font already contains a glyph for a Nerd Font codepoint, the primary font SHALL be used instead of the bundled symbol font. Standard Unicode, CJK, and emoji characters SHALL continue to resolve through the primary font and system fallback without being overridden by the bundled symbol font. Both the Metal renderer and the Core Text renderer SHALL use the same resolved fallback font.

#### Scenario: First installed family wins

- **WHEN** `font_family` is `NoSuchFont, Menlo, monospace`
- **THEN** the terminal renders with Menlo

#### Scenario: Generic monospace

- **WHEN** `font_family` is `monospace`
- **THEN** the terminal renders with the system monospaced font

#### Scenario: Fallback glyphs

- **WHEN** output contains `日本語` and `👨‍👩‍👧` and the chosen font lacks those glyphs
- **THEN** the characters are drawn with a fallback font rather than as missing-glyph boxes

#### Scenario: Built-in Nerd Font fallback with default font

- **WHEN** `font_family` is the default `Menlo, Monaco, 'Courier New', monospace` and output contains Nerd Font icons such as Seti/Custom folders (`U+E5FF`, `U+E5FE`), Devicons (`U+E627`), Codicons (`U+EAF0`), Font Awesome (`U+F15B`), Powerline (`U+E0A0`), or Material Design (`U+F0001`)
- **THEN** each icon resolves to the bundled Symbols Nerd Font Mono and draws a valid glyph instead of a missing-glyph box in both the Metal and Core Text renderers

#### Scenario: Primary font Nerd Font glyphs take precedence

- **WHEN** the user configures a primary font that already includes a glyph for a Nerd Font codepoint (such as a Nerd Font patched family)
- **THEN** the terminal uses the primary font's glyph rather than substituting the bundled symbol font

#### Scenario: Missing bundled font degrades gracefully

- **WHEN** the bundled Symbols Nerd Font file cannot be located at runtime (for example, in an incomplete build environment)
- **THEN** the terminal does not crash and falls back to the existing system font fallback behavior

### Requirement: Cell drawing

The terminal view SHALL draw each cell's character with its foreground and background colors and its bold, italic, underline, strikethrough, inverse, faint, and invisible attributes. Wide characters SHALL occupy two cells. The colors SHALL come from the active color scheme: the default foreground, background, and cursor colors SHALL equal the values the daemon reports for OSC 10/11/12 (dark: foreground `#cccccc`, background `#1e1e1e`, cursor `#ffffff`; light: foreground `#333333`, background `#ffffff`, cursor `#000000`), the 16 ANSI colors SHALL equal the web client's (xterm.js default) palette, and 256-color and 24-bit colors SHALL be supported. Foreground colors SHALL be adjusted to reach a minimum contrast ratio of 4.5 against their background, as the web client does.

#### Scenario: SGR colors

- **WHEN** output contains `ESC[31mred ESC[1;4mbold-underline ESC[38;2;10;20;30mtruecolor`
- **THEN** each run is drawn with the specified color and attributes

#### Scenario: Default colors match the daemon

- **WHEN** the dark scheme is active and a program queries `OSC 11 ?`
- **THEN** the color the daemon reports equals the background the view draws

#### Scenario: Wide characters

- **WHEN** output contains `が` followed by `a`
- **THEN** `が` spans two cells and `a` is drawn in the third cell

#### Scenario: Low-contrast foreground

- **WHEN** text is drawn in a foreground color whose contrast ratio against its background is below 4.5
- **THEN** the drawn foreground is adjusted so the ratio is at least 4.5

### Requirement: Cursor

The terminal view SHALL draw the cursor at the terminal's cursor position using the shape the terminal requests (block, underline, or bar), SHALL hide it when the terminal hides it, and SHALL blink it while the view has keyboard focus. When the view does not have keyboard focus, the cursor SHALL be drawn as a non-blinking hollow block.

#### Scenario: Shape change

- **WHEN** output contains `ESC[6 q`
- **THEN** the cursor is drawn as a bar

#### Scenario: Unfocused

- **WHEN** the window loses focus
- **THEN** the cursor stops blinking and is drawn as a hollow block

### Requirement: Grid size follows the view

The terminal grid size SHALL be computed from the view size minus a 4-point inner padding, divided by the cell size derived from the font (advance width and line height, rounded to device pixels). While the window is undergoing a live drag resize, intermediate view-size changes SHALL be deferred without emitting intermediate grid changes or `resize` frames; as soon as the live resize ends, the terminal SHALL be resized to the final grid size immediately and, when the session is live and the final grid size differs from the previously applied grid, a single `resize` frame SHALL be sent. For view-size changes outside a live window drag (such as toggling the sidebar, changing font size, zooming/tiling, or programmatic resizing), after the view size stops changing for 50 ms, the terminal SHALL be resized and, when the session is live and the grid size changed, a `resize` frame SHALL be sent. The cell size SHALL be given to the terminal in device pixels. Moving the window between displays with different scale factors SHALL recompute the cell size.

#### Scenario: Window resize

- **WHEN** the user resizes the window and stops
- **THEN** within 100 ms a single `resize` frame with the new cols and rows is sent and `stty size` in the shell reports the same values

#### Scenario: Live window drag defers intermediate resizes until drag ends

- **WHEN** the user drags the window border through several intermediate sizes (pausing longer than 50 ms mid-drag) and then releases the mouse at a new final size
- **THEN** no `resize` frame is sent during the drag, and upon ending the live resize a single `resize` frame for the final cols and rows is sent immediately

#### Scenario: Live drag returning to the starting grid sends no resize

- **WHEN** the user starts a live window drag, shrinks the window mid-drag, and returns it to a size producing the same grid before releasing the mouse
- **THEN** no `resize` frame is sent during or after the drag

#### Scenario: Non-live resize keeps the 50 ms debounce

- **WHEN** the terminal view's size changes outside a live window drag (for example, collapsing the sidebar or changing font size)
- **THEN** the grid change is applied after the 50 ms debounce and a `resize` frame is sent if the grid changed

#### Scenario: Unchanged grid

- **WHEN** the view size changes by less than one cell
- **THEN** no `resize` frame is sent

#### Scenario: Display change

- **WHEN** the window moves from a Retina display to a non-Retina display
- **THEN** glyphs are re-rasterized for the new scale and the cell pixel size reported to the terminal changes accordingly

### Requirement: Incremental redraw

The terminal view SHALL redraw only rows that changed since the last frame, and SHALL not redraw at all when nothing changed apart from the cursor blink.

#### Scenario: Single line update

- **WHEN** one character is echoed on the prompt line
- **THEN** only that row (and the cursor) is redrawn

### Requirement: Responsiveness under heavy output

While a session produces sustained heavy output, the app SHALL keep responding to user input: a key typed into any session SHALL be sent, and its echo SHALL appear, within 100 ms. Window interaction (switching tabs, scrolling, resizing) SHALL remain usable.

#### Scenario: 50 MB of text

- **WHEN** `cat` prints a 50 MB text file in one tab and the user types in another tab
- **THEN** each typed character is echoed within 100 ms and the UI does not freeze

#### Scenario: Interrupt heavy output

- **WHEN** the user presses Control-C during the 50 MB `cat`
- **THEN** `0x03` is sent within 100 ms

### Requirement: Idle efficiency

When no session produces output and the user is not interacting, the app SHALL draw nothing except the cursor blink, keeping CPU usage near zero. Frames SHALL be drawn in sync with the display refresh, and no frame SHALL be drawn when nothing changed.

#### Scenario: Idle CPU

- **WHEN** Tabghostty is idle with 10 tabs open for one minute
- **THEN** its average CPU usage is below 1% of one core

#### Scenario: Hidden window

- **WHEN** the window is minimized or fully hidden
- **THEN** no frames are drawn, including cursor blink frames

### Requirement: Synchronized output

When a program enables synchronized output (DECSET 2026), the terminal view SHALL not present intermediate screen states until the program disables it or the terminal engine's safety timeout expires.

#### Scenario: Flicker-free redraw

- **WHEN** a TUI wraps a full-screen redraw in `ESC[?2026h` … `ESC[?2026l`
- **THEN** only the completed screen is displayed, with no partially drawn frame

### Requirement: Rendering parity

Switching between rendering implementations SHALL NOT change what is displayed: colors, attributes, wide characters, fallback glyphs, cursor, selection, and IME marked text SHALL look the same as specified by the existing rendering requirements.

#### Scenario: Visual comparison

- **WHEN** the same session is displayed with each renderer
- **THEN** screenshots of `ls --color`, `vim`, `htop`, and a CJK/emoji sample match apart from anti-aliasing differences
