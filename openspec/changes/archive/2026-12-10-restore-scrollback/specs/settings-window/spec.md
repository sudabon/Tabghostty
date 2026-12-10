# Spec Delta

## ADDED Requirements

### Requirement: Scrollback restore option in the General category

Under セッションの復元 in the 一般 category, below シェルのタブも復元する, the window SHALL offer 画面とスクロールバックも復元する, a checkbox for `restore.scrollback`, saved immediately like the other controls. It SHALL be unchecked when the daemon reports `restore.scrollback: false`. The checkbox SHALL be disabled while `restore.enabled` is off. When the connected daemon's configuration has no `restore.scrollback` (an older daemon that cannot restore screens), the checkbox SHALL be disabled, SHALL NOT send any change, and a hint SHALL say that the daemon must be updated to use it. A description under the checkbox SHALL say that, when it is on, each tab's screen and scrollback (up to 2 MiB per tab) are saved as plain text in `~/Library/Application Support/Tabghostty/restore-screens` when the daemon stops, shown above a separator line in the restored tab, and deleted after the next start.

#### Scenario: Turn on scrollback restore

- **WHEN** the user checks 画面とスクロールバックも復元する
- **THEN** `PATCH /api/config` is sent with `restore.scrollback: true` and no other `restore` key

#### Scenario: Off by default

- **WHEN** the settings window opens for a daemon whose configuration has `restore.scrollback: false`
- **THEN** 画面とスクロールバックも復元する is shown unchecked and enabled, and its description says that the terminal contents are saved as plain text

#### Scenario: Restore turned off

- **WHEN** セッションの復元's checkbox for `restore.enabled` is off
- **THEN** 画面とスクロールバックも復元する is shown disabled with its saved value

#### Scenario: Older daemon

- **WHEN** Tabghostty is connected to a daemon whose `GET /api/config` response has no `restore.scrollback`
- **THEN** 画面とスクロールバックも復元する is disabled, a hint says the daemon must be updated, and clicking it sends nothing

#### Scenario: Save fails

- **WHEN** the user checks 画面とスクロールバックも復元する and the `PATCH /api/config` fails
- **THEN** the checkbox returns to unchecked and the error is shown in the window
