# Spec Delta

## ADDED Requirements

### Requirement: Standalone runtime identity

The bundled daemon SHALL operate in its own runtime namespace, completely separate from webtabinal, so both daemons can run side by side without interfering with each other:

- Support directory: `~/Library/Application Support/Tabghostty` (holding `config.json`, `restore.json`, `images/`, `manifests/`, and shell integration files).
- Log directory: `~/Library/Logs/Tabghostty` (`daemon.log` and `daemon.stdio.log`).
- Default listen port: `8643`.
- CLI name in usage and hook snippets: `tabghostty-daemon`.
- Auth cookie name: `tabghostty_token`.
- LaunchAgent label: `com.tabghostty.daemon`.
- HTTP security headers on every response SHALL include `X-Tabghostty-Daemon: 1`, and the daemon's own loopback listening check SHALL require that header so a webtabinal daemon on the same port is not mistaken for a running Tabghostty daemon.
- Session environment variable: `TABGHOSTTY_SESSION_ID` (and `TABGHOSTTY_*` variables for shell integration), used by `tabghostty-daemon notify` and shell integration guards. When spawning a session shell, the daemon SHALL strip all inherited `WEBTABINAL_*` and `TABGHOSTTY_*` variables from the parent environment before setting the new session's `TABGHOSTTY_*` variables, so sessions launched under Tabghostty never route hooks or integration to webtabinal or to a parent Tabghostty session.

#### Scenario: Concurrent operation with webtabinal

- **WHEN** a webtabinal daemon is already listening on port 8642 using `~/Library/Application Support/WebTabinal` and `tabghostty-daemon serve` starts with default settings
- **THEN** `tabghostty-daemon` listens on port 8643, creates and uses `~/Library/Application Support/Tabghostty` and `~/Library/Logs/Tabghostty`, and does not read or modify webtabinal's files

#### Scenario: Probe distinguishes Tabghostty from webtabinal

- **WHEN** a webtabinal daemon is listening on the same port configured for Tabghostty (without `X-Tabghostty-Daemon: 1`)
- **THEN** the loopback listening probe reports that Tabghostty is not listening and the server does not treat the port as already served by Tabghostty

#### Scenario: Inherited webtabinal environment is stripped

- **WHEN** `tabghostty-daemon` is started from an environment containing `WEBTABINAL_SESSION_ID=wt-1` and creates a new session
- **THEN** the session's shell environment contains `TABGHOSTTY_SESSION_ID` and does not contain `WEBTABINAL_SESSION_ID`

### Requirement: Native-only static endpoint

The bundled daemon SHALL NOT require a webtabinal checkout or built browser frontend. Requests to non-API HTTP routes when no static frontend is embedded SHALL return a lightweight informational page explaining that the Tabghostty daemon is for the native Tabghostty app, and starting the daemon SHALL NOT log a warning about a missing frontend.

#### Scenario: Non-API HTTP request

- **WHEN** a browser or HTTP client requests `GET /` on the Tabghostty daemon
- **THEN** the daemon responds with the informational page naming Tabghostty and logs no missing-frontend warning at startup

## MODIFIED Requirements

### Requirement: Daemon source in the repository

The repository SHALL contain the daemon's Go module under `daemon/`, originally copied from a recorded webtabinal revision and maintained locally for Tabghostty's standalone operation. `daemon/UPSTREAM.md` SHALL record that origin revision, the copied paths, and every file the repository adds or changes relative to the upstream copy. Building, testing, or bundling the daemon SHALL NOT read or modify any local webtabinal checkout.

#### Scenario: Upstream record

- **WHEN** a developer reads `daemon/UPSTREAM.md`
- **THEN** it names the webtabinal revision the copy came from and lists each locally added or changed file

#### Scenario: webtabinal stays unchanged

- **WHEN** `make app` runs with a webtabinal checkout present
- **THEN** the build does not read or modify the webtabinal checkout and `git status` in the webtabinal checkout shows no changes

#### Scenario: Self-contained build and test

- **WHEN** `make daemon`, `make daemon-test`, or `make app` runs on a machine with no webtabinal checkout
- **THEN** all commands succeed without looking for or referencing a webtabinal directory

### Requirement: Daemon build commands

The repository SHALL provide `make daemon`, which builds the daemon from `daemon/` with the `ghostty` tag against the vendored libghostty-vt, and `make daemon-test`, which runs the daemon's tests in both the default and the `ghostty`-tagged builds. Neither SHALL require `pkg-config`, Zig, Node.js, or a webtabinal checkout. When the vendored libghostty-vt is missing, both SHALL fail with a message instructing the developer to run `make deps`.

#### Scenario: Build with Command Line Tools and Go

- **WHEN** a developer with the Command Line Tools and Go installed runs `make deps` then `make daemon`
- **THEN** `daemon/bin/tabghostty-daemon` is built and its embedded build settings (`go version -m`) show the `ghostty` tag
