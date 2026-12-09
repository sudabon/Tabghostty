# Spec Delta

## MODIFIED Requirements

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
