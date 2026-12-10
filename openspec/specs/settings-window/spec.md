# settings-window Specification

## Purpose
Defines the native settings window that edits the daemon's shared configuration, and how configuration changes made by any client are reflected in Tabghostty.

## Requirements

### Requirement: Settings window layout

Choosing 設定 in the sidebar or pressing Command-, SHALL open a single settings window with the categories 外観, 一般, 通知, and キーボード, in that order, opening on 外観. There SHALL be no save button: each change SHALL be saved immediately with `PATCH /api/config`. If a save fails, the control SHALL return to its previous value and the error SHALL be shown in the window.

#### Scenario: Immediate save

- **WHEN** the user turns off 通知を有効にする
- **THEN** `PATCH /api/config` is sent with `notification.enabled: false` without any further action

#### Scenario: Save failure

- **WHEN** the daemon rejects a change
- **THEN** the control shows the previous value and an error message is displayed

### Requirement: Appearance category

The 外観 category SHALL offer テーマ with the choices ライト, ダーク, and 自動, saved as `color_scheme` `light`, `dark`, and `system`.

#### Scenario: Choose dark

- **WHEN** the user selects ダーク
- **THEN** `color_scheme: "dark"` is saved and the app switches to the dark scheme immediately

### Requirement: General category

The 一般 category SHALL offer:

- 起動シェル, a text field for `shell` that commits on focus loss or Enter (not during input-method composition), trims the value, reverts without saving when empty or unchanged, reverts when the daemon rejects the path, and explains that the change applies to new tabs.
- セッションの復元, a checkbox for `restore.enabled`.

#### Scenario: Invalid shell

- **WHEN** the user enters `/no/such/shell` and presses Enter
- **THEN** the daemon rejects it, the field returns to the previous shell, and an error is shown

### Requirement: Notifications category

The 通知 category SHALL offer:

- 通知を有効にする (`notification.enabled`).
- 操作中も通知する (`notification.always`).
- 通知するコマンド, an editable list of `notification.commands`. Adding trims the name and ignores a case-insensitive duplicate. Removing deletes the entry. An empty list is described as 「すべてのセッションが通知します」.
- 状態検出を有効にする (`state.enabled`).
- blocked を通知する (`state.notify_on_blocked`).
- 画面検知でプロンプト復帰を通知する (`state.notify_on_idle`). This and the previous item are disabled while state detection is off.
- A collapsible 詳細設定 section with numeric fields `state.debounce_ms` (20–5000), `state.quiescence_ms` (0–60000), and `state.bottom_lines` (1–200), and a text field `state.manifest_dir`, each committed on focus loss, reverting when not a number or unchanged.
- The notification permission state and the authorization button defined by the notifications capability.

Controls SHALL be disabled while a save from this category is in progress.

#### Scenario: Add command

- **WHEN** the user adds ` Codex ` while `codex` is already listed
- **THEN** the list is unchanged and nothing is saved

#### Scenario: Detection off

- **WHEN** the user turns off 状態検出を有効にする
- **THEN** the two state notification checkboxes become disabled

### Requirement: Keyboard category

The キーボード category SHALL offer:

- Shift+Enter で改行する (`shift_enter_newline`).
- ショートカットを有効にする (`key_bindings.enabled`).
- Recorder buttons for プレフィックス, 次のタブ, 前のタブ, サイドバー開閉, and 対応待ちのタブ (`key_bindings.attention`). Clicking one shows 「キーを入力…」 and records the next non-modifier key press in key binding notation. Escape cancels recording. A button whose binding is empty shows 「未割り当て」.
- キー割り当てをリセット, which restores the default bindings while keeping `enabled`.

A recorded binding that fails validation SHALL be rejected with a message and the previous binding kept.

#### Scenario: Record prefix

- **WHEN** the user clicks プレフィックス and presses Control+K
- **THEN** `key_bindings.prefix: "ctrl+k"` is saved and the chord uses Control-K immediately

#### Scenario: Reserved

- **WHEN** the user records Command-N as the prefix
- **THEN** the binding is rejected as reserved and the previous prefix remains

#### Scenario: Record attention key

- **WHEN** the user clicks 対応待ちのタブ and presses B
- **THEN** `key_bindings.attention: "b"` is saved and Control-J then B selects the first tab in the attention order immediately

#### Scenario: Duplicate attention key

- **WHEN** the user records N for 対応待ちのタブ while 次のタブ is `n`
- **THEN** the binding is rejected with a message and the previous attention key remains

#### Scenario: Reset restores the attention key

- **WHEN** `attention` is empty and the user chooses キー割り当てをリセット
- **THEN** `key_bindings.attention: "a"` is saved together with the other default bindings

### Requirement: Configuration changes take effect without restart

Tabghostty SHALL re-read the configuration with `GET /api/config` when the app becomes active, when the settings window opens, and after the WebSocket reconnects. Changed values SHALL take effect immediately:

- `color_scheme`, `shift_enter_newline`, `copy_on_select`, `key_bindings`, `notification.*`, `confirm_close_running`, and `quit_when_no_tabs` for all behavior.
- `font_family` and `font_size` for all terminals, with a grid resize.
- `sidebar_width` for the sidebar.
- `scrollback_lines` for terminals created afterwards.

#### Scenario: Changed in browser

- **WHEN** the user turns off notifications in the browser client and then switches to Tabghostty
- **THEN** Tabghostty stops showing notifications without restarting

#### Scenario: Font change

- **WHEN** `font_size` changes to 16 in the configuration and Tabghostty becomes active
- **THEN** all terminals redraw at 16 points and send `resize` with the new grid size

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
