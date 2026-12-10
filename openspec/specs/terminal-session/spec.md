# terminal-session Specification

## Purpose
Defines the per-session attach, replay, and live lifecycle that keeps each displayed terminal consistent with the daemon's session without injecting stale terminal responses into the shell.

## Requirements

### Requirement: Attach starts a fresh replay

When the client attaches to a session it SHALL reset that session's terminal state, send an `attach` frame (asking for a terminal snapshot when daemon-connection「Binary output frames」 allows it), and enter the replaying phase. The daemon answers with either a replay or a terminal snapshot, and the client SHALL accept either answer whether or not it asked for a snapshot.

- `replay` frames SHALL be written to the terminal in order. When a `replay` frame with `done: true` arrives the session SHALL enter the live phase.
- Terminal snapshot messages SHALL be collected in order without being written to the terminal. When the final snapshot message arrives, the client SHALL create a new terminal from the collected snapshot (terminal-engine「Terminal from snapshot」), replace the session's terminal with it, resize it to the grid size of the view displaying the session, and enter the live phase.

On entering the live phase either way, the client SHALL send a `resize` frame with the current grid size of the view displaying the session. `output` frames that arrive while the session is replaying SHALL be discarded, because the daemon includes their content in the replay or snapshot that follows; in the live phase, `output` frames SHALL be written to the terminal in the order received.

When a terminal snapshot cannot be decoded, the client SHALL discard it, reset the terminal, and attach again without asking for a snapshot, so that the session starts from the replay. For as long as the client keeps that session's terminal (until the app quits or the session leaves the session list), it SHALL NOT ask for a snapshot for that session again, including when it re-attaches after a reconnect or an `attach_overflow`.

#### Scenario: Replay then live

- **WHEN** the client attaches and receives three `replay` chunks, the last with `done: true`, followed by `output`
- **THEN** the terminal shows the replayed content followed by the live output, and a `resize` frame for the view's grid size is sent after the last replay chunk

#### Scenario: Empty ring buffer

- **WHEN** the daemon answers an attach with a single `replay` frame with empty data and `done: true`
- **THEN** the session enters the live phase with an empty terminal

#### Scenario: Snapshot then live

- **WHEN** the client attaches asking for a snapshot and receives two `0x04` messages and one `0x05` message, followed by `0x01` output
- **THEN** the terminal shows the restored content followed by the live output, nothing is written to the terminal before the `0x05` message arrives, and a `resize` frame for the view's grid size is sent after the `0x05` message

#### Scenario: Full-screen program survives an app restart

- **WHEN** vim or Claude Code is running full-screen in a session, the app quits and starts again, and the session is attached with a matching snapshot version
- **THEN** the session shows the program's full-screen view on the alternate screen exactly as the daemon's terminal holds it, and keys typed after the session is live reach the program

#### Scenario: Attach in the middle of a sequence

- **WHEN** a session's output before the attach ends with `ESC [ 3` or with the first two bytes of `日`, and the rest (`1mred ESC [0m` or the last byte of `日`) arrives as live output after the snapshot
- **THEN** the first line shows `red` in red or `日` with no stray characters, the same as the daemon's terminal

#### Scenario: Snapshot that cannot be decoded

- **WHEN** the final snapshot message arrives and the collected bytes cannot be decoded into a terminal
- **THEN** the client resets the terminal, sends an `attach` frame without `snapshot`, enters the live phase after the replay, and every later `attach` frame for that session omits `snapshot` even after a reconnect

#### Scenario: Daemon answers a snapshot request with a replay

- **WHEN** the client asks for a snapshot and the daemon answers with `replay` data ending with `done: true`
- **THEN** the session processes the replay and enters the live phase exactly as for an attach without `snapshot`

### Requirement: No terminal responses during replay

While a session is replaying, including while it is receiving a terminal snapshot and while its terminal is being created from that snapshot, the client SHALL discard every response the terminal engine generates for the PTY (for example DA, DSR, size reports, keyboard-protocol replies) and SHALL NOT send user key input for that session. In the live phase, such responses SHALL be sent to the session as `input` frames.

#### Scenario: Historical query in replay

- **WHEN** replay data contains `ESC[c` (DA1) and `ESC[6n` (DSR)
- **THEN** no `input` frame is sent for that session during the replay

#### Scenario: Same query when live

- **WHEN** the same `ESC[c` arrives in an `output` frame after the session is live
- **THEN** the terminal's DA response is sent to that session as an `input` frame

#### Scenario: Typing during replay

- **WHEN** the user presses keys while the session is replaying
- **THEN** no `input` frame is sent for those keys

#### Scenario: Typing while a snapshot arrives

- **WHEN** the user presses keys after the first `0x04` message and before the `0x05` message of a session's snapshot
- **THEN** no `input` frame is sent for those keys

#### Scenario: No responses from restoring a snapshot

- **WHEN** a session whose earlier output contained `ESC[c` and `ESC[6n` is attached from a snapshot
- **THEN** no `input` frame is sent for that session while the snapshot is received, while the terminal is created from it, or when the session enters the live phase

### Requirement: Recover from attach overflow

When the client receives an `error` frame with code `attach_overflow` for a session, it SHALL reset that session's terminal and attach again from the beginning, asking for a terminal snapshot under the same conditions as for any other attach.

#### Scenario: Overflow during heavy output

- **WHEN** an `attach_overflow` error arrives for a replaying session
- **THEN** the terminal is reset, a new `attach` is sent, and the screen ends up matching the daemon's session without duplicated content

#### Scenario: Overflow after a snapshot

- **WHEN** an `attach_overflow` error arrives for a session that was attached from a snapshot, and the connection still announces a matching `snapshot:` capability
- **THEN** the new `attach` frame asks for a snapshot again, and the screen ends up matching the daemon's terminal without duplicated content

### Requirement: Re-attach after reconnect

After the WebSocket reconnects, the client SHALL re-attach every session it is displaying (resetting each terminal first) and, once live, SHALL send the current grid size. The shell's input line SHALL NOT receive any bytes generated by replaying history.

#### Scenario: Shell input line stays clean

- **WHEN** the daemon is restarted while a shell prompt is displayed, and the client reconnects and replays
- **THEN** the screen is restored and the shell's input line contains no stray characters

### Requirement: Effects handled by other components are ignored

The client SHALL NOT raise desktop notifications from OSC 9, OSC 99, or OSC 777 sequences in the terminal stream, because the daemon parses the same bytes and delivers deduplicated `notify` frames. Terminal title changes SHALL NOT change the tab label. The bell SHALL produce no sound, Dock bounce, or unread mark, matching the current web client.

#### Scenario: OSC 9 in output

- **WHEN** live output contains `ESC]9;done BEL`
- **THEN** the client itself shows no notification for that sequence

#### Scenario: Bell

- **WHEN** live output contains `BEL` outside any OSC sequence
- **THEN** no sound plays and the Dock icon does not bounce

### Requirement: All sessions stay attached

The client SHALL attach every session in the session list and keep each session's terminal updated with its output whether or not it is the active tab. Sessions that appear in a new `sessions` list SHALL be attached; sessions that disappear SHALL have their terminal state released. Only the active session's terminal SHALL be drawn. Switching tabs SHALL NOT reset or replay any session.

#### Scenario: Background output

- **WHEN** a background tab prints 100 lines and the user then selects it
- **THEN** all 100 lines are shown without a replay, including in its scrollback

#### Scenario: New session from browser

- **WHEN** a session is created from the browser client
- **THEN** Tabghostty attaches it as soon as it appears in the session list

#### Scenario: Removed session

- **WHEN** a session is deleted
- **THEN** Tabghostty releases that session's terminal state

### Requirement: All sessions share the window's grid size

Every session's terminal SHALL use the grid size of the window's terminal area, so that background output is laid out at the size it will be shown. When a session becomes live, and whenever the grid size changes, the client SHALL resize each live session's terminal and send a `resize` frame for each live session. When multiple grid-size updates occur back-to-back or while a session is busy processing heavy output, the client SHALL serialize propagation so that every session's terminal and its last sent `resize` frame converge to the latest grid size rather than being overwritten by an earlier size. When resizing a live session also produces terminal write-back effects (such as a mode 2048 in-band size report), the client SHALL enqueue the `resize` frame before those `input` frames so the daemon updates the PTY size before the in-band report reaches the program. When a session becomes active, the client SHALL send its current grid size again, because another client may have resized the PTY in the meantime.

#### Scenario: Window resized with background tabs

- **WHEN** three sessions are live and the user resizes the window
- **THEN** each of the three sessions receives one `resize` frame with the new grid size, and `stty size` in a background tab reports it

#### Scenario: Re-assert size on activation

- **WHEN** the browser client resized a session's PTY and the user then selects that tab in Tabghostty
- **THEN** Tabghostty sends a `resize` frame with its own grid size for that session

#### Scenario: Rapid grid changes converge to the latest size

- **WHEN** a live session is processing heavy output and the window's grid size changes from 120×40 to 60×20 and then back to 120×40
- **THEN** after propagation settles, the session's terminal grid is 120×40 and the last `resize` frame sent for that session is 120×40

#### Scenario: Resize frame precedes mode 2048 report

- **WHEN** a live session has enabled in-band resize reporting (`ESC[?2048h`) and the view's grid size changes from 60×20 to 120×40
- **THEN** the `resize` frame for 120×40 is sent before the `input` frame carrying the mode 2048 size report (`ESC[48;40;120;...t`)
