# Spec Delta

## ADDED Requirements

### Requirement: Terminal from snapshot

The terminal engine SHALL create a terminal from a libghostty-vt terminal snapshot encoded by the same libghostty-vt version, compressing the restored scrollback history as it decodes. After creating it, the engine SHALL configure the terminal exactly as a newly created terminal: effect delivery (terminal-engine「Engine responses are delivered after the write completes」), the configured scrollback limit (terminal-engine「Configurable scrollback limit」), the Kitty graphics image storage limit, the cell pixel size, and the default colors. Colors that a program set with OSC sequences before the snapshot was encoded SHALL be kept.

The created terminal SHALL be equivalent to the terminal the snapshot was encoded from: its plain text, cell styles, cursor, modes, active screen, title, and scrollback (within the configured limit) SHALL be the same, and search and link detection SHALL find the same matches and links. Bytes written to it afterwards, including the rest of an escape sequence or UTF-8 character that was unfinished when the snapshot was encoded, SHALL produce the same state as writing them to the original terminal. Bytes that cannot be decoded as a snapshot SHALL produce an error and no terminal, and SHALL leave any existing terminal unchanged.

#### Scenario: Round trip of a recorded stream

- **WHEN** an agent fixture stream is written to a terminal with continuation tracking, a snapshot is encoded from it, and a second terminal is created from that snapshot
- **THEN** the two terminals produce identical plain text and identical VT-formatted output including all extras

#### Scenario: Unfinished sequence continues after restoring

- **WHEN** a terminal received `plain ESC[3`, a snapshot is encoded and a terminal is created from it, and `1mred ESC[0m end` is then written to both
- **THEN** both show `plain red end` with `red` in the same color, and the same holds when the split is inside the UTF-8 bytes of `日`

#### Scenario: Settings are applied after restoring

- **WHEN** a terminal is created with a scrollback limit of 100 lines from a snapshot whose terminal held 500 lines of scrollback, and `ESC[c` is then written to it
- **THEN** at most 100 lines are reported above the visible screen, and exactly one PTY write-back effect with the DA1 reply is delivered after the write returns

#### Scenario: Search and links on a restored terminal

- **WHEN** a snapshot holds `needle` in the scrollback and `https://example.com` on the screen, and a terminal is created from it
- **THEN** searching for `needle` finds the same matches as in the original terminal, and the URL is detected as a link at the same cells

#### Scenario: Snapshot that cannot be decoded

- **WHEN** truncated snapshot bytes or arbitrary bytes are given to the engine
- **THEN** creating the terminal fails with an error and no terminal is created
