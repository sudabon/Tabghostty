# Spec Delta

## ADDED Requirements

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
