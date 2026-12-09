# Spec Delta

## ADDED Requirements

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
