# Spec Delta

## ADDED Requirements

### Requirement: Completion and failure notification toggle

While the connection's capability values (daemon-connection「Capabilities handshake」) contain `program_status`, the 通知 category SHALL offer 完了・失敗を通知する (`state.notify_on_done`), placed with the other state notification items, and SHALL save a change immediately like the other items. It SHALL be disabled while state detection is off and while a save from this category is in progress. While the capability values do not contain `program_status`, the item SHALL NOT be shown, and the category SHALL look as it did before this item existed.

#### Scenario: Turn off completion notifications

- **WHEN** the app is connected to a daemon that announces `program_status` and the user turns off 完了・失敗を通知する
- **THEN** `PATCH /api/config` is sent with `state.notify_on_done: false`

#### Scenario: Older daemon

- **WHEN** the app is connected to a daemon that does not send `hello`
- **THEN** the 通知 category does not show 完了・失敗を通知する

#### Scenario: Detection off

- **WHEN** the item is shown and the user turns off 状態検出を有効にする
- **THEN** 完了・失敗を通知する becomes disabled
