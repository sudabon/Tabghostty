# Spec Delta

## RENAMED Requirements

- FROM: `### Requirement: Read daemon settings from the shared config file`
- TO: `### Requirement: Read daemon settings from the config file`

## MODIFIED Requirements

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
