# Spec Delta

## ADDED Requirements

### Requirement: Shell tab restore option in the General category

Under セッションの復元 in the 一般 category, below the checkbox for `restore.enabled`, the window SHALL offer シェルのタブも復元する, a checkbox for `restore.shell_tabs`, saved immediately like the other controls. The checkbox SHALL be disabled while `restore.enabled` is off. When the connected daemon's configuration has no `restore.shell_tabs` (an older daemon that cannot restore shell tabs), the checkbox SHALL be disabled, SHALL NOT send any change, and a hint SHALL say that the daemon must be updated to use it. The section's description SHALL say that tabs without a restorable agent reopen in their working directory with their memo, without running a command, and that notification mute is restored.

#### Scenario: Turn off shell tab restore

- **WHEN** the user unchecks シェルのタブも復元する
- **THEN** `PATCH /api/config` is sent with `restore.shell_tabs: false` and no other `restore` key

#### Scenario: Restore turned off

- **WHEN** セッションの復元's checkbox for `restore.enabled` is off
- **THEN** シェルのタブも復元する is shown disabled with its saved value

#### Scenario: Older daemon

- **WHEN** Tabghostty is connected to a daemon whose `GET /api/config` response has no `restore.shell_tabs`
- **THEN** シェルのタブも復元する is disabled, a hint says the daemon must be updated, and clicking it sends nothing
