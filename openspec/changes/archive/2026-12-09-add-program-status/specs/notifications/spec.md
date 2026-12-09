# Spec Delta

## MODIFIED Requirements

### Requirement: Notification content

A completion notification's title SHALL be `✓ <command>` when the exit code is 0 or unknown, otherwise `✗ <command> (exit N)`. Its body SHALL be `<directory> ・ <seconds>s`, where `<directory>` is the working directory's last path component and `<seconds>` is `run_ms` divided by 1000 and rounded. A wait notification SHALL use the frame's trimmed title and body; an empty title SHALL fall back to the session's command, then to `Tabghostty`. When the `notify` frame's `kind` is `agent_done`, the title SHALL be `✓ ` followed by that title; when it is `agent_error`, the title SHALL be `✗ ` followed by that title; the body SHALL be the frame's trimmed body in both cases. A frame without `kind`, or with any other `kind`, SHALL be shown as a wait notification. The client SHALL read `kind` from the `notify` frame for this purpose only. Notifications SHALL play no sound.

#### Scenario: Failed build

- **WHEN** `make` exits with code 2 after 12.4 seconds in `/Users/me/app`
- **THEN** the notification title is `✗ make (exit 2)` and the body is `app ・ 12s`

#### Scenario: Hook notification

- **WHEN** a `notify` frame arrives with title `Claude Code` and body `Turn complete`
- **THEN** the notification shows that title and body

#### Scenario: Reported completion

- **WHEN** a `notify` frame arrives with `kind` `agent_done`, title `Claude Code`, and body `Refactor finished`
- **THEN** the notification title is `✓ Claude Code` and the body is `Refactor finished`

#### Scenario: Reported failure without a title

- **WHEN** a `notify` frame arrives with `kind` `agent_error`, an empty title, and body `Error`, for a session whose command is `./deploy.sh`
- **THEN** the notification title is `✗ ./deploy.sh` and the body is `Error`

#### Scenario: Unknown kind

- **WHEN** a `notify` frame arrives with `kind` `agent_paused`, title `Tool`, and body `Waiting`
- **THEN** the notification shows title `Tool` and body `Waiting`
