# Spec Delta

## MODIFIED Requirements

### Requirement: Binary output frames

The client SHALL include `"binary": true` in every `attach` frame. It SHALL also include `"snapshot": "<version>"`, where `<version>` is the version string of the libghostty-vt library the client runs with, only when both of the following hold, and SHALL omit the field otherwise:

- the capability set of the current connection (daemon-connection「Capabilities handshake」) contains `snapshot:<version>` with exactly the same version string;
- the session has not fallen back from a snapshot that could not be decoded (terminal-session「Attach starts a fresh replay」).

It SHALL accept session output, replay, and terminal snapshot data both as JSON text frames (`output`, `replay` with base64 data) and as binary WebSocket messages in the format defined by bundled-daemon「Binary output frames format」, including the terminal snapshot kinds `0x04` and `0x05`, and SHALL process all of them in the order received. A binary message whose first byte is not a known kind SHALL be read as JSON, and a message that cannot be read either way SHALL be ignored without disconnecting. A daemon that ignores the `binary` or `snapshot` field SHALL continue to work with the client unchanged, through JSON frames or the replay.

#### Scenario: Daemon with binary support

- **WHEN** the daemon supports binary frames and a session produces output
- **THEN** the client receives binary messages for that session and the terminal shows the same content as with JSON frames

#### Scenario: Older daemon

- **WHEN** the daemon does not support binary frames
- **THEN** the client receives JSON `output` and `replay` frames and works as before

#### Scenario: Replay completion in binary

- **WHEN** a binary replay message marks the end of the replay
- **THEN** the session enters the live phase exactly as with a JSON `replay` frame with `done: true`

#### Scenario: Matching snapshot capability

- **WHEN** the client runs libghostty-vt `1.0.0` and the current connection's `hello` announced `snapshot:1.0.0`
- **THEN** every `attach` frame it sends includes `"binary": true` and `"snapshot": "1.0.0"`

#### Scenario: Snapshot capability with another version

- **WHEN** the client runs libghostty-vt `1.0.0` and the current connection's `hello` announced `snapshot:1.1.0`
- **THEN** its `attach` frames include `"binary": true` and no `snapshot` field, and sessions start from the replay

#### Scenario: Daemon without the snapshot capability

- **WHEN** the daemon sent no `hello` frame (an older daemon), or its `caps` contain no `snapshot:` value (a pure-Go daemon)
- **THEN** the client's `attach` frames include no `snapshot` field, and sessions start from the replay exactly as before

#### Scenario: Snapshot messages reach the session in order

- **WHEN** messages `0x04`, `0x04`, `0x05` for one session arrive, interleaved with `0x01` messages for another session
- **THEN** the three snapshot payloads are delivered to the first session in the order received as one snapshot, and the other session's output is processed without waiting for it
