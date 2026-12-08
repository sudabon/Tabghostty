# Spec Delta

## ADDED Requirements

### Requirement: Capabilities announcement

The daemon SHALL announce the features it supports as a list of capability values. On every WebSocket connection to `/api/ws`, the first message the daemon sends SHALL be the JSON text frame `{"t": "hello", "caps": [...]}`, sent before the initial `sessions` frame and before any frame that was held back while the initial sync was in progress. The daemon SHALL answer an authenticated `GET /api/capabilities` with `200`, `Content-Type: application/json`, and the body `{"caps": [...]}`, holding the same list that a `hello` frame sent at that moment would hold; the request SHALL be authenticated like every other `/api` route.

`caps` SHALL always be a JSON array (empty when nothing is announced, never `null` or absent) without duplicate values. Each value SHALL be either a name, or a name followed by `:` and a version, where the name consists of lowercase ASCII letters, digits, and `_`, and the version is non-empty and contains no whitespace (for example `feature_a` or `feature_b:1.0.0`). The order of values carries no meaning. The daemon SHALL list a value only while the feature it names is supported by the running build and enabled by the current configuration, and SHALL omit it otherwise. Each value and its meaning SHALL be defined by the requirement of the feature it announces; the daemon SHALL NOT list a value that no requirement defines.

#### Scenario: hello is the first frame

- **WHEN** a client opens `ws://127.0.0.1:<port>/api/ws` with a valid token while sessions exist and another session changes state during the initial sync
- **THEN** the first message the client receives is the `hello` frame, followed by the `sessions` frame, the initial `state` frames, and then the frames held back during the sync

#### Scenario: Nothing to announce

- **WHEN** the running daemon supports none of the features that have capability values
- **THEN** the `hello` frame is `{"t": "hello", "caps": []}` and `GET /api/capabilities` returns `{"caps": []}`

#### Scenario: Unsupported feature is not announced

- **WHEN** the running build or the current configuration does not provide a feature that has a capability value
- **THEN** that value is absent from both the `hello` frame and the `GET /api/capabilities` response

#### Scenario: REST answer matches hello

- **WHEN** a client sends `GET /api/capabilities` with `Authorization: Bearer <auth_token>`
- **THEN** the daemon responds `200` with a JSON body whose `caps` holds the same values as the `hello` frame of a WebSocket connection opened at the same moment

#### Scenario: REST request without a token

- **WHEN** a client sends `GET /api/capabilities` without a valid token
- **THEN** the daemon responds `401` with the same response as other `/api` routes, including the `X-Tabghostty-Daemon: 1` header

#### Scenario: Client that does not know hello

- **WHEN** a client that ignores frames of unknown type connects
- **THEN** it ignores the `hello` frame and receives the `sessions` and `state` frames exactly as before
