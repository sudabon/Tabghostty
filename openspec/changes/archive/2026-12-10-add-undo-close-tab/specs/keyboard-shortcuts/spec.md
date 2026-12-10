# Spec Delta

## ADDED Requirements

### Requirement: Reopen closed tab shortcut

The File menu SHALL contain the item 閉じたタブを開く with the key equivalent Command-Shift-T. Choosing it SHALL reopen the most recently closed tab (undo-close-tab "Reopen a closed tab from the app"). The shortcut SHALL be a menu key equivalent and SHALL NOT send bytes to the session. The item SHALL be disabled when the current connection's capabilities do not contain `undo_close` (including while disconnected and when connected to a daemon that does not send `hello`), on the startup and startup failure screens, and while the memo editor or a confirmation sheet is open.

#### Scenario: Reopen with Command-Shift-T

- **WHEN** the connected daemon announces `undo_close`, a tab was just closed, and the user presses Command-Shift-T
- **THEN** the closed tab is reopened and nothing is sent to any session

#### Scenario: Older daemon

- **WHEN** the app is connected to a daemon whose capabilities do not contain `undo_close`
- **THEN** 閉じたタブを開く is disabled, and pressing Command-Shift-T sends no request and nothing to any session

#### Scenario: Memo editor open

- **WHEN** the memo editor is open and the user presses Command-Shift-T
- **THEN** no tab is reopened
