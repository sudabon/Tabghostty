# daemon-connection Specification

## Purpose
Defines how Tabghostty finds, starts, authenticates with, and stays connected to the existing webtabinal daemon over its unchanged REST and WebSocket protocol.

## Requirements

### Requirement: Read daemon settings from the config file

The client SHALL read `port` and `auth_token` from `~/Library/Application Support/Tabghostty/config.json`. A missing or zero `port` SHALL mean the default port 8643. A `port` that is not an integer in 1–65535 SHALL be reported as a configuration error, and the client SHALL NOT connect to a guessed port.

#### Scenario: Default port

- **WHEN** the config file does not exist or has no `port` field
- **THEN** the client connects to `127.0.0.1:8643`

#### Scenario: Invalid port

- **WHEN** the config file has `"port": true` or `"port": 70000`
- **THEN** the client shows a configuration error naming the config file and does not attempt a connection

### Requirement: Detect or start the daemon

On launch the client SHALL determine whether a Tabghostty daemon is listening on the configured port by sending an unauthenticated `GET /api/config` and recognizing the Tabghostty daemon's `401` response signature, including its `X-Tabghostty-Daemon: 1` header. If no daemon is detected, the client SHALL start the daemon bundled inside the app (`tabghostty-daemon serve`) as a detached process that outlives the app, appending its stdout and stderr to `~/Library/Logs/Tabghostty/daemon.stdio.log`, and SHALL wait up to 15 seconds for it to start listening. If something other than a Tabghostty daemon—including a webtabinal daemon—is listening on the port, the client SHALL NOT start a second daemon and SHALL show an error naming the port.

#### Scenario: Daemon already running

- **WHEN** a Tabghostty daemon is already listening on the configured port
- **THEN** the client connects to it without starting another daemon

#### Scenario: Daemon not running

- **WHEN** nothing is listening on the configured port
- **THEN** the client starts the bundled `tabghostty-daemon`, connects once it is listening, and the daemon keeps running after the app quits

#### Scenario: Daemon fails to start

- **WHEN** the bundled daemon does not start listening within 15 seconds
- **THEN** the client shows an error that points to `~/Library/Logs/Tabghostty/daemon.stdio.log`

#### Scenario: Foreign process on the port

- **WHEN** a process that is not a Tabghostty daemon (including a webtabinal daemon) answers on the configured port
- **THEN** the client does not start a daemon and shows an error naming the port

### Requirement: Authenticated requests

Every REST request and the WebSocket upgrade request SHALL carry `Authorization: Bearer <auth_token>` and SHALL address the daemon as `127.0.0.1:<port>`. The client SHALL NOT send an `Origin` header. The auth token SHALL NOT appear in logs, error messages, or user-visible text.

#### Scenario: WebSocket upgrade

- **WHEN** the client opens `ws://127.0.0.1:<port>/api/ws`
- **THEN** the upgrade request carries the Bearer token and no `Origin` header, and the daemon accepts it

#### Scenario: Token is never printed

- **WHEN** any request fails, including with `401 unauthorized`
- **THEN** neither the log output nor the error shown to the user contains the token value

### Requirement: Session list synchronization

The client SHALL treat each `sessions` frame as the complete, ordered list of sessions, replacing its previous list, and SHALL apply `state` and `agent_state` frames to the matching session. Session fields the client does not know SHALL be ignored, and frames of unknown type SHALL be ignored without disconnecting.

#### Scenario: Initial sync

- **WHEN** the WebSocket connection opens
- **THEN** the client's session list equals the daemon's `sessions` list in the daemon's order

#### Scenario: Unknown fields

- **WHEN** a `sessions` frame contains fields not known to the client
- **THEN** the frame is still applied and the unknown fields are ignored

### Requirement: Keepalive and reconnection

The client SHALL answer the daemon's WebSocket pings so the connection is not closed by the daemon's 60-second read deadline. When the connection is lost, the client SHALL reconnect with exponential backoff starting at 500 ms and capped at 5 seconds, and SHALL reset the backoff after a successful connection. The client SHALL keep reading frames promptly enough that the daemon does not disconnect it as a slow client during sustained output.

#### Scenario: Idle connection stays open

- **WHEN** the connection carries no session output for 5 minutes
- **THEN** the connection remains open

#### Scenario: Daemon restart

- **WHEN** the daemon is stopped and started again
- **THEN** the client reconnects without user action within 5 seconds of the daemon listening again

#### Scenario: Backoff growth

- **WHEN** consecutive reconnection attempts fail
- **THEN** the delays between attempts are approximately 0.5 s, 1 s, 2 s, 4 s, 5 s, 5 s, …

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

### Requirement: Capabilities handshake

The client SHALL keep, for the current WebSocket connection, the set of capability values the daemon announced in bundled-daemon「Capabilities announcement」. The set SHALL be empty when a connection opens, SHALL be replaced by the values of each `hello` frame received on that connection, and SHALL become empty again when the connection is lost, until the next connection's `hello` arrives. When a `sessions` frame arrives before any `hello` frame on a connection, as it does from a daemon that does not send `hello`, the client SHALL apply the `sessions` frame as usual and treat the set as empty. A `hello` frame without `caps` SHALL be treated as announcing nothing; a `hello` frame that cannot be read SHALL be ignored without disconnecting and SHALL leave the set unchanged. Values the client does not recognize SHALL be ignored without error. Every client feature that depends on a capability value SHALL behave as it did before that feature existed whenever the set does not contain that value.

#### Scenario: Daemon announces capabilities

- **WHEN** the daemon sends `{"t": "hello", "caps": ["feature_a", "feature_b:1.0.0"]}` followed by a `sessions` frame
- **THEN** the client's set is exactly `feature_a` and `feature_b:1.0.0` by the time it applies the `sessions` frame, and its session list equals the daemon's list

#### Scenario: Older daemon without hello

- **WHEN** the daemon sends a `sessions` frame without sending `hello` first
- **THEN** the client's session list equals the daemon's list and its set of capability values is empty

#### Scenario: Reconnect resets the capabilities

- **WHEN** the client is connected to a daemon that announced `feature_a`, the connection is lost, and the client reconnects to a daemon that does not send `hello`
- **THEN** the set is empty while disconnected and stays empty after the new connection's `sessions` frame is applied

#### Scenario: Unrecognized and malformed hello

- **WHEN** the daemon sends a `hello` frame whose `caps` holds values the client does not know, or a `hello` frame whose `caps` is not an array of strings
- **THEN** the connection stays open, later frames are processed normally, and no feature is enabled by those values

### Requirement: Agent state message and progress

The daemon SHALL put the session's program status message in `agent_state_message` (a string) and its progress in `agent_state_progress` (an integer from 0 to 100) in both `agent_state` frames and the entries of `sessions` frames, and SHALL omit each field when it has no value. The client SHALL store both fields with the session. When an `agent_state` frame omits a field, the client SHALL clear that field for the session; each `sessions` frame SHALL set both fields from its entries, so a reconnected client shows the same values without waiting for a new `agent_state` frame. A daemon that does not send these fields SHALL leave them empty, and the client SHALL treat `agent_state` values it does not know as no pill rather than as an error.

#### Scenario: Message and progress

- **WHEN** an `agent_state` frame arrives with `agent_state_message` `Running tests` and `agent_state_progress` 40
- **THEN** the session's message is `Running tests` and its progress is 40

#### Scenario: Fields removed

- **WHEN** a later `agent_state` frame for the same session has neither field
- **THEN** the session has no message and no progress

#### Scenario: Reconnect

- **WHEN** the client reconnects while a session is reporting `state=working:progress=70`
- **THEN** the new connection's `sessions` frame carries `agent_state_progress` 70 for that session and the client shows it at once

#### Scenario: Older daemon

- **WHEN** the client is connected to a daemon that never sends these fields
- **THEN** every session has no message and no progress, and the client shows its pills as before

### Requirement: Activate frame

The client SHALL accept the JSON text frame `{"t": "activate", "sid": "<id>"}`, by which the daemon asks the app to show a session (automation-cli「Focus request API」). When the session is in the client's current session list, the client SHALL make it active as tab-operations「Selection when other programs create tabs」describes. When it is not in the current list, the client SHALL ignore the frame and SHALL NOT activate the session if it appears later. A frame whose `sid` is missing or is not a string SHALL be ignored without disconnecting, and later frames SHALL be processed normally. The client SHALL NOT send anything to the daemon in reply. A client that does not know this frame ignores it as a frame of unknown type (「Session list synchronization」), so its selection does not change.

#### Scenario: Activate a listed session

- **WHEN** the client's list holds sessions A and B, A is active, and an `activate` frame for B arrives
- **THEN** B becomes active and its terminal is shown

#### Scenario: Session not in the list

- **WHEN** an `activate` frame arrives for a session ID that is not in the current list, and a later `sessions` frame lists that ID
- **THEN** the active session does not change at either point

#### Scenario: Malformed frame

- **WHEN** the daemon sends `{"t": "activate"}` followed by an `output` frame
- **THEN** the connection stays open, the active session does not change, and the output is shown

#### Scenario: Older app

- **WHEN** an app that predates this frame receives an `activate` frame
- **THEN** it stays connected and its active session does not change

### Requirement: Started daemon has the default signal state

When the client starts the bundled daemon, the daemon process SHALL begin with no blocked signals and with every signal at its default disposition, regardless of the signal mask or signal dispositions of the thread or process that starts it. Programs running in sessions inherit the daemon's signal state through the session shell, so they SHALL receive window-size and job-control signals (including `SIGWINCH`, `SIGTSTP`, `SIGCONT`, `SIGTTIN`, and `SIGTTOU`) the same way they would in a shell that is not started through Tabghostty.

#### Scenario: Started from a context that blocks signals

- **WHEN** the client starts the daemon from a thread that blocks `SIGWINCH`
- **THEN** the started daemon process has an empty signal mask, and a `SIGWINCH` sent to it is delivered rather than left pending

#### Scenario: Full-screen program follows a window resize

- **WHEN** the client started the daemon, a full-screen program (such as Claude Code) is running in a session, and the user shrinks the window and then enlarges it back
- **THEN** the program receives `SIGWINCH` for each new grid size and redraws at that size, without the user pressing Ctrl+L

#### Scenario: Job control in a session

- **WHEN** the client started the daemon and the user presses Ctrl+Z while a foreground program such as `sleep 100` runs in a session
- **THEN** the program is stopped and the shell prompt returns, and `fg` resumes it
