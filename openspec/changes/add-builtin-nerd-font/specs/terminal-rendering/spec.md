# Spec Delta

## MODIFIED Requirements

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
