# Spec Delta

## MODIFIED Requirements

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
