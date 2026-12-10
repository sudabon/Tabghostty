# Spec Delta

## MODIFIED Requirements

### Requirement: libghostty-vt screen model

When built with the `ghostty` build tag, the daemon's screen model SHALL use libghostty-vt (through `go.mitchellh.com/libghostty` pinned to a fixed revision, linked against the repository's vendored libghostty-vt) and SHALL produce snapshots normalized the same way as the default model: visible rows only, trailing spaces trimmed, wide-character continuation cells skipped, and combining marks kept with their base character. Without the tag, the daemon SHALL build as pure Go with its original screen model. The screen model's conformance, contract, agent-detection, and session tests SHALL pass in both builds.

In the `ghostty` build, each session's libghostty-vt terminal SHALL also hold the session's full terminal state for attach (bundled-daemon「Snapshot attach」):

- It SHALL keep up to `scrollback_lines` lines of scrollback (the value configured when the session is created; default 10000).
- It SHALL track unfinished escape sequences and UTF-8 characters from the moment it is created, so that its state can be encoded at any point of the byte stream.
- It SHALL be able to encode its complete state as a libghostty-vt terminal snapshot (the binary format of libghostty-vt's `snapshot.h`, distinct from the normalized snapshots above).
- When the session has produced no output for 30 seconds, the daemon SHALL compress that terminal's scrollback. Compression SHALL NOT change the terminal's content, the normalized snapshots, or the state that a terminal snapshot encoded afterwards restores.

The scrollback SHALL NOT change the normalized snapshots or agent-state detection: they SHALL be the same as with a terminal that keeps no scrollback. The pure-Go build SHALL NOT encode terminal snapshots.

#### Scenario: Ghostty build passes the screen model tests

- **WHEN** `go test -race -tags ghostty ./internal/vtscreen/... ./internal/agentdetect/... ./internal/session/...` runs in `daemon/`
- **THEN** all tests pass, including the conformance cases

#### Scenario: Default build unchanged

- **WHEN** `go test ./...` runs in `daemon/` without build tags
- **THEN** all tests pass and no cgo or libghostty-vt is required

#### Scenario: Pure-Go build has no terminal snapshot

- **WHEN** the daemon is built without the `ghostty` tag and a session is asked for a terminal snapshot
- **THEN** no terminal snapshot is produced and attach falls back to the replay

#### Scenario: Scrollback is kept for attach

- **WHEN** a session of the `ghostty` build with `scrollback_lines` 10000 and 40 rows prints 500 numbered lines, and its terminal snapshot is decoded into a new terminal
- **THEN** the decoded terminal holds the lines that scrolled off the screen in its scrollback, in order

#### Scenario: Encoding in the middle of a sequence

- **WHEN** a session's output so far ends inside an SGR sequence (`ESC [ 3`) or inside a UTF-8 character (`E6 97`, the first two bytes of `日`), and its terminal snapshot is encoded
- **THEN** encoding succeeds, and a terminal decoded from it that is then given the remaining bytes (`1m…` or `A5`) shows the same screen and styles as the daemon's terminal

#### Scenario: Agent detection is unaffected by the scrollback

- **WHEN** every agent fixture is replayed through the `ghostty` screen model that keeps scrollback
- **THEN** each final normalized screen equals the fixture's committed `screen.txt`, and the agent-detection tests give the same results as before

#### Scenario: Idle session is compressed

- **WHEN** a session whose terminal holds 10,000 lines of scrollback produces no output for 30 seconds
- **THEN** the memory that libghostty-vt reports for that terminal is lower than before, and a terminal snapshot encoded afterwards decodes to the same content as one encoded before compression

### Requirement: Binary output frames format

When a client's `attach` frame for a session includes `"binary": true`, the daemon SHALL send that session's replay, terminal snapshot, and `output` data to that connection as binary WebSocket messages until the client attaches the session again. Each message SHALL be: one byte kind, one byte sid length N (1–255), N bytes of ASCII sid, then the payload. The kinds SHALL be:

| Kind | Meaning | Payload |
|---|---|---|
| `0x01` | output | raw PTY bytes |
| `0x02` | replay chunk, more follow | raw PTY bytes |
| `0x03` | final replay chunk | raw PTY bytes |
| `0x04` | terminal snapshot chunk, more follow | the next piece of the snapshot |
| `0x05` | final terminal snapshot chunk | the last piece of the snapshot |

Replay and snapshot payloads SHALL be at most 1 MiB per message. An empty replay SHALL be sent as a single `0x03` message with no data. The payloads of a snapshot's `0x04` messages followed by its `0x05` message, concatenated in order, SHALL be exactly the encoded terminal snapshot; a snapshot of at most 1 MiB SHALL be sent as a single `0x05` message. Every binary message SHALL start with a byte in `0x01`–`0x05`, a range in which no JSON text frame starts. All other frames, and all frames for sessions attached without the flag, SHALL remain JSON text frames. A session whose id cannot be encoded this way SHALL be sent as JSON and SHALL NOT be answered with a terminal snapshot.

#### Scenario: Client declares binary

- **WHEN** a client attaches with `"binary": true` and the session then produces output
- **THEN** the client receives the replay as `0x02`… `0x03` messages followed by `0x01` messages carrying the raw bytes

#### Scenario: Client does not declare binary

- **WHEN** a client attaches without the field
- **THEN** it receives JSON `replay` and `output` frames exactly as before

#### Scenario: Output buffered during attach

- **WHEN** output arrives while the replay or terminal snapshot for a binary attach is being sent
- **THEN** the buffered output is delivered after the final replay or snapshot message as binary `0x01` messages

#### Scenario: Snapshot split into chunks

- **WHEN** the daemon answers an attach with a terminal snapshot of 2.5 MiB
- **THEN** the client receives two `0x04` messages with 1 MiB of payload each, then one `0x05` message with the remaining 0.5 MiB, and the concatenated payloads equal the encoded snapshot

#### Scenario: Small snapshot

- **WHEN** the daemon answers an attach with a terminal snapshot of 200 KiB
- **THEN** the client receives a single `0x05` message carrying the whole snapshot and no `0x04` message

## ADDED Requirements

### Requirement: Snapshot attach

In a `ghostty` build whose libghostty-vt library can be used, the daemon SHALL include the capability value `snapshot:<version>` in bundled-daemon「Capabilities announcement」, where `<version>` is the version string of the libghostty-vt library the daemon runs with (the same string it records as `libghostty_vt_version`). The pure-Go build SHALL NOT announce any `snapshot:` value.

An `attach` frame can carry `"snapshot": "<version>"`. The daemon SHALL answer such an attach with the session's terminal snapshot, sent as `0x04` / `0x05` messages (bundled-daemon「Binary output frames format」) in place of the replay, only when all of the following hold:

- the same `attach` frame has `"binary": true` and the sid can be sent in binary messages;
- `<version>` is exactly equal to the daemon's libghostty-vt version string;
- the session's libghostty-vt terminal is available;
- encoding the terminal snapshot succeeds.

Otherwise the daemon SHALL answer with the replay, exactly as for an attach without the field. A terminal snapshot SHALL reflect everything the session's PTY produced before the attach, not only the bytes still in the ring buffer: the screen contents and the scrollback (up to the session's scrollback limit), the alternate screen, scroll region, modes, current SGR, title, and any unfinished escape sequence or UTF-8 character. After the final snapshot message, the daemon SHALL send the output buffered during the attach and the session's `state` frame, and then continue with live output, as after a replay; when the buffered output overflows, it SHALL send the `attach_overflow` error as it does for a replay. The ring buffer SHALL keep recording every session's output regardless of how its attaches are answered.

#### Scenario: Snapshot capability in the ghostty build

- **WHEN** a client connects to a `ghostty`-tagged daemon linked against libghostty-vt `1.0.0`
- **THEN** the `hello` frame's `caps` and `GET /api/capabilities` both contain `snapshot:1.0.0`

#### Scenario: No snapshot capability in the pure-Go build

- **WHEN** a client connects to a daemon built without the `ghostty` tag
- **THEN** `caps` contains no value starting with `snapshot:`, and an attach with `"binary": true, "snapshot": "1.0.0"` is answered with the replay (`0x02` / `0x03`)

#### Scenario: Matching version

- **WHEN** a `ghostty`-tagged daemon running libghostty-vt `1.0.0` receives `{"t": "attach", "sid": "<sid>", "binary": true, "snapshot": "1.0.0"}`
- **THEN** it sends that session's terminal snapshot as `0x04` / `0x05` messages and no `0x02` or `0x03` message, then the output buffered during the attach as `0x01` messages, then the session's `state` frame

#### Scenario: Version mismatch

- **WHEN** the same daemon receives an attach with `"binary": true, "snapshot": "1.0.1"`
- **THEN** it answers with the replay as `0x02` / `0x03` messages and sends no `0x04` or `0x05` message

#### Scenario: Snapshot requested without binary

- **WHEN** the daemon receives an attach with `"snapshot": "1.0.0"` but without `"binary": true`
- **THEN** it answers with JSON `replay` frames exactly as before

#### Scenario: Terminal unavailable

- **WHEN** a session's screen model has been marked unavailable and a client attaches with a matching `snapshot` version
- **THEN** the daemon answers with the replay

#### Scenario: Client that does not request a snapshot

- **WHEN** an older client attaches with `"binary": true` and without `snapshot`
- **THEN** it receives the replay and live output exactly as before

#### Scenario: State set before the ring buffer is restored

- **WHEN** a session switched to the alternate screen and set a scroll region, then produced more output than the ring buffer holds, and a client attaches with a matching `snapshot` version
- **THEN** a terminal decoded from the snapshot is on the alternate screen with the same scroll region, and its screen equals the daemon's terminal

### Requirement: Attach boundary consistency

The daemon SHALL number the chunks of output it reads from each session's PTY with consecutive sequence numbers. When it answers an attach, it SHALL capture the initial content (the terminal snapshot or the replay) and start buffering that session's live output for that client as one step that no output chunk can interleave with. As a result, for the number N of the last chunk processed before that step:

- every chunk numbered N or lower is reflected in the initial content (for a replay, as far as the ring buffer still holds it) and SHALL NOT be sent to that client as live output of this attach;
- every chunk numbered above N is not reflected in the initial content and SHALL be sent to that client as live output exactly once, in order, until the client attaches the session again, disconnects, or the buffered output overflows (`attach_overflow`).

The daemon SHALL NOT wait for any client while output is being processed or while that step is taken: delivering output to a client whose send queue is full SHALL disconnect that client, as before, and SHALL NOT delay output processing for the session or delivery to other clients. The snapshot or replay messages themselves SHALL be sent after that step, so that waiting for room in the attaching client's own send queue never holds back output processing.

#### Scenario: Repeated snapshot attaches under heavy output

- **WHEN** a session prints numbered lines as fast as it can while a client attaches it with a matching `snapshot` version 100 times in a row
- **THEN** for every attach, the first live chunk the client receives is numbered one above the last chunk reflected in the snapshot, no chunk is skipped or repeated, and after the output stops, the client's terminal (decoded snapshot plus live output) has the same screen as the daemon's terminal

#### Scenario: Repeated replay attaches under heavy output

- **WHEN** the same test attaches without `snapshot` 100 times in a row
- **THEN** for every attach, the replay ends with the last chunk before the first live chunk, and no chunk appears both in the replay and in the live output

#### Scenario: Stalled client does not hold back output

- **WHEN** one client stops reading while a session produces continuous output, and another client attaches the same session
- **THEN** the stalled client is disconnected once its send queue is full, the other client's attach completes, and the session keeps reading its PTY without pause
