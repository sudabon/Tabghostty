# Spec Delta

## MODIFIED Requirements

### Requirement: OSC 52 clipboard access

A program's OSC 52 request to write the clipboard SHALL write the decoded text to the system pasteboard only when the session is live: never from replayed history, never while the session is receiving a terminal snapshot, and never while its terminal is being created from that snapshot. OSC 52 requests to read the clipboard SHALL be refused with no reply.

#### Scenario: Remote copy

- **WHEN** a program in a live session emits `OSC 52 ; c ; <base64 of "hello"> BEL`
- **THEN** the pasteboard contains `hello`

#### Scenario: Replayed clipboard write

- **WHEN** replay data contains an OSC 52 write
- **THEN** the pasteboard is not changed

#### Scenario: Clipboard write before a snapshot attach

- **WHEN** a session's earlier output contained an OSC 52 write and the session is attached from a terminal snapshot
- **THEN** the pasteboard is not changed while the snapshot is received, while the terminal is created from it, or when the session enters the live phase

#### Scenario: Read refused

- **WHEN** a program emits `OSC 52 ; c ; ? BEL`
- **THEN** no reply is sent to the session and the pasteboard is not read
