# Spec Delta

## ADDED Requirements

### Requirement: Automation permission in the General category

The 一般 category SHALL offer 外部のプログラムからのタブの操作を許可する, a checkbox for `automation.enabled`, in its own section after the session restore section, saved immediately like the other controls. Its description SHALL say that turning it off makes the daemon refuse the `tabghostty-daemon` commands that create, type into, read, wait for, or show tabs (`new`, `send`, `capture`, `wait`, `events`, `focus`) and their APIs; that the app and `ls` keep working; and that it does not stop a program that can read the configuration file from changing the setting back. When the connected daemon's `GET /api/config` response has no `automation.enabled` (an older daemon), the checkbox SHALL be disabled, SHALL NOT send any change, and a hint SHALL say that the daemon must be updated to use it. Whether the checkbox is usable SHALL be decided from the configuration, not from the connection's capability values, because `automation` is absent from them while the setting is off.

#### Scenario: Turn off automation

- **WHEN** the user unchecks 外部のプログラムからのタブの操作を許可する
- **THEN** `PATCH /api/config` is sent with `automation.enabled: false` and no other key

#### Scenario: Turn it back on

- **WHEN** the setting is off, the connection's capability values therefore lack `automation`, and the user checks the checkbox
- **THEN** `PATCH /api/config` is sent with `automation.enabled: true`

#### Scenario: Older daemon

- **WHEN** Tabghostty is connected to a daemon whose `GET /api/config` response has no `automation`
- **THEN** the checkbox is disabled, a hint says the daemon must be updated, and clicking it sends nothing
