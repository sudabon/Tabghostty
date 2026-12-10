# keyboard-shortcuts Specification

## Purpose
Defines the app-level keyboard shortcuts for tab creation and navigation, including the configurable prefix chord, and guarantees they never leak keystrokes to the terminal.

## Requirements

### Requirement: Command shortcuts

Command-N SHALL create a new tab. Command-1 through Command-9 SHALL select the tab at that position when it exists and do nothing otherwise. These shortcuts SHALL be menu key equivalents and SHALL NOT send bytes to the session.

#### Scenario: Select second tab

- **WHEN** three tabs exist and the user presses Command-2
- **THEN** the second tab becomes active and nothing is sent to any session

#### Scenario: Missing position

- **WHEN** two tabs exist and the user presses Command-5
- **THEN** nothing happens and nothing is sent to any session

### Requirement: Key binding notation and validation

Key bindings SHALL use the `key_bindings` setting (`enabled`, `prefix`, `next_tab`, `prev_tab`, `toggle_sidebar`, `attention`; defaults `false`, `ctrl+j`, `n`, `p`, `j`, `a`). A binding is a lowercase string of modifiers in the order `ctrl`, `alt`, `shift`, `meta` followed by one key, joined with `+` (`space` and `escape` name those keys). A key event SHALL be normalized to this notation using the produced key in lowercase; modifier-only presses and keys pressed during input-method composition SHALL normalize to nothing. An empty `attention` SHALL mean that the attention action has no key; it SHALL pass validation. A configuration SHALL be rejected when a binding is unparsable, uses `escape`, the prefix has no modifier, two of the action keys (`next_tab`, `prev_tab`, `toggle_sidebar`, and a non-empty `attention`) are the same, or the prefix is `meta+1`…`meta+9`, `meta+n`, `meta+c`, or `meta+v`.

When a configuration is read whose `attention` is missing, empty, or the same as another action key — by the daemon from its configuration file, or by the app from a daemon that does not report `attention` — `attention` SHALL become `a` when no other action key is `a`, and SHALL stay empty otherwise, so that a configuration written before `attention` existed remains valid.

#### Scenario: Normalization order

- **WHEN** the user presses Control+Shift+K
- **THEN** the event normalizes to `ctrl+shift+k`

#### Scenario: Reserved prefix

- **WHEN** the configuration's prefix is `meta+n`
- **THEN** the configuration is rejected as reserved

#### Scenario: Duplicate attention key

- **WHEN** a change sets `attention` to `n` while `next_tab` is `n`
- **THEN** the change is rejected as a duplicate action key

#### Scenario: Configuration without attention

- **WHEN** the configuration file has `key_bindings` without `attention` and the default action keys
- **THEN** `attention` is `a`

#### Scenario: Older configuration already using a

- **WHEN** the configuration file has `key_bindings` without `attention` and `toggle_sidebar` is `a`
- **THEN** `attention` is empty, the configuration is valid, and the other chords keep working

#### Scenario: Daemon without attention

- **WHEN** the app reads the configuration of a daemon that does not report `key_bindings.attention`
- **THEN** the app uses `a` for the attention key unless another action key is `a`

### Requirement: Prefix chord for tab navigation

When `key_bindings.enabled` is true, pressing the prefix SHALL arm a pending chord for 3 seconds. While pending:

- the next-tab key SHALL select the next tab and the previous-tab key SHALL select the previous tab, both wrapping around (with one tab they do nothing);
- the toggle-sidebar key SHALL toggle the sidebar;
- the attention key, when it is not empty, SHALL select the first tab in the attention order (attention-switcher) without opening the attention popover; when no tab is listed, the active tab SHALL NOT change;
- pressing the prefix again SHALL restart the 3-second timer;
- Escape or any other key SHALL cancel the chord.

The prefix and every key handled or cancelled by the chord SHALL be consumed and SHALL NOT reach the terminal. The chord SHALL be evaluated before terminal key handling. When `enabled` is false, all keys SHALL pass through to the terminal unchanged.

#### Scenario: Next tab

- **WHEN** chords are enabled and the user presses Control-J then N on the last tab
- **THEN** the first tab becomes active and neither key reaches the terminal

#### Scenario: Cancel

- **WHEN** the user presses Control-J then X
- **THEN** the chord is cancelled, the active tab does not change, and X is not sent to the terminal

#### Scenario: Disabled passthrough

- **WHEN** chords are disabled and the user presses Control-J
- **THEN** the terminal receives `0x0a`

#### Scenario: Jump to the waiting tab

- **WHEN** chords are enabled, tab 4 has been `blocked` the longest, and the user presses Control-J then A
- **THEN** tab 4 becomes active, the attention popover does not open, and neither key reaches the terminal

#### Scenario: Nothing waiting

- **WHEN** chords are enabled, no tab is listed in the attention order, and the user presses Control-J then A
- **THEN** the active tab does not change and A is not sent to the terminal

#### Scenario: Attention key unassigned

- **WHEN** `attention` is empty and the user presses Control-J then A
- **THEN** the chord is cancelled, the active tab does not change, and A is not sent to the terminal

### Requirement: Pending chord is visible and cancellable

While a chord is pending, the window SHALL show an indicator at the bottom center with the prefix in display form (for example `Ctrl+J …`, with `meta` shown as `Cmd`). The pending chord SHALL be cancelled when it times out after 3 seconds, when the window loses focus, or when the settings window or memo editor opens. Chords SHALL NOT be recognized while the settings window or memo editor is open or while a text field has focus.

#### Scenario: Timeout

- **WHEN** the user presses Control-J and waits 3 seconds
- **THEN** the indicator disappears and the next key goes to the terminal

#### Scenario: Memo editor open

- **WHEN** the memo editor is open and the user presses Control-J
- **THEN** no chord is armed

### Requirement: Attention switcher shortcut

The View menu SHALL contain the item 対応待ちのタブ… with the key equivalent Command-. (period). Choosing it SHALL open the attention popover (attention-switcher) over the main window, or close the popover when it is already open. The shortcut SHALL be a menu key equivalent and SHALL NOT send bytes to the session. The item SHALL be disabled on the startup and startup failure screens and while the memo editor or a confirmation sheet is open.

#### Scenario: Open with Command-.

- **WHEN** tabs are shown and the user presses Command-.
- **THEN** the attention popover opens and nothing is sent to any session

#### Scenario: Close with Command-.

- **WHEN** the attention popover is open and the user presses Command-.
- **THEN** the popover closes and the active tab does not change

#### Scenario: Memo editor open

- **WHEN** the memo editor is open and the user presses Command-.
- **THEN** the attention popover does not open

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
