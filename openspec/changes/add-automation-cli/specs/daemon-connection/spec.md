# Spec Delta

## ADDED Requirements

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
