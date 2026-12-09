# Proposal: 対応待ちのタブへすぐ移れるようにする（Activity ポップオーバー）

## Why

コーディングエージェントを何本ものタブで動かしていると、どのタブが入力を待っているかを探すのに時間がかかる。サイドバーの pill と未読のドットは見えるが、タブが 10 本を超えると、目で探してクリックするか、Command-1〜9 の届かない位置まで移る必要がある。Rex の Activity ポップオーバー（Command-.）のように、待っているタブを優先度の順に並べて、少ない打鍵で移れるようにする。

`add-program-status`（F1）が入ると `done`・`error` とその `message` が使えて効果が上がるが、F1 が無いデーモンでも、今ある `blocked`・`working`・未読だけで役に立つ。

## What Changes

- **対応待ちの順序**（新規 `Sources/Shell/Attention.swift`、純粋な関数）
  - `blocked`（`agent_state_since` が古い順）→ `error` → 未読の `done` → 未読のドットがあるタブ → `working` の順に並べる。
  - `idle`・`none` で未読でないタブと、アクティブなタブは並べない。
  - F1 の無いデーモンでは、`error` と `done` の群が空になるだけで、そのほかは同じに動く。
- **ポップオーバー**（新規 `Sources/Shell/AttentionPopover.swift`）
  - 行: 番号、メモか作業ディレクトリ、エージェント名、状態、`agent_state_message`（あれば）、経過時間。
  - ↑↓ と Enter、または数字キー 1〜9 で移る。Escape で閉じる。対象が無ければ「対応待ちのタブはありません」と出す。
- **メニューのショートカット**: View メニューに「対応待ちのタブ…」（Command-.）を足す。Command-. が `cancelOperation:` として端末やウィンドウに先に取られる場合は、代わりのキー（Command-Shift-A）にする（実装の最初に確かめる）。
- **コードのキー**: `key_bindings.attention`（既定 `a`）を足す。Control-J → A で、順序の先頭のタブへ移る（ポップオーバーは開かない）。
  - デーモンの `KeyBindingsConfig` と Swift の `KeyBindings` に足し、重複の検証に含める。
  - `attention` を知らない設定（古い config.json、古いデーモン）では `a` を使う。`a` がほかの操作に使われていれば未割り当てにして、既存の設定を無効にしない。
- **設定画面**: 「キーボード」に「対応待ちのタブ」の記録ボタンを足す。
- README のキーボードショートカットの表と `daemon/UPSTREAM.md` を更新する。

利用者から見た変更: Command-.（または代わりのキー）でポップオーバーが開き、Enter か数字キーで待っているタブに移れる。コードを有効にしていれば、Control-J → A で最も待たせているタブに直接移れる。

## Non-goals

- Dock のアイコンのメニューに `blocked` のタブを並べること（後続: `add-attention-dock-menu`）。
- `done`・`error` の状態や `agent_state_message` をデーモンで作ること（`add-program-status` の範囲）。この change はあれば使う。
- 対応待ちの通知の出し方や未読の付け方を変えること。

## Capabilities

### New Capabilities

- `attention-switcher`: 対応待ちのタブの順序の規則、ポップオーバーの行と表示、キー操作、空のときの表示。

### Modified Capabilities

- `keyboard-shortcuts`:
  - View メニューの「対応待ちのタブ…」（Command-.）を新しい要件として足す（ADDED。「Command shortcuts」は `add-undo-close-tab` も変えるので触らない）。
  - 「Key binding notation and validation」に `attention` の設定・既定値・検証・古い設定の扱いを足す。
  - 「Prefix chord for tab navigation」に、`attention` のキーで順序の先頭のタブへ移る動作を足す。
- `settings-window`:「Keyboard category」に「対応待ちのタブ」の記録ボタンを足す。

## Impact

- Swift
  - `Sources/Shell/Attention.swift`（新規）、`Sources/Shell/AttentionPopover.swift`（新規）
  - `Sources/Shell/Keymap.swift`（`ChordAction.attention`、検証）、`ChordController.swift`、`TabShellController.swift`（振り分けとポップオーバーの表示）
  - `Sources/Shell/Settings/KeyboardPane.swift`、`SettingsRules.swift`
  - `Sources/DaemonClient/TabSettings.swift`（`KeyBindings.attention`）。`Frames.swift`・`SessionStore.swift`（`agent_state_message` を `add-program-status` より先に入れる場合だけ、同じ名前と型で受け取る）
  - `Sources/TabghosttyApp/AppDelegate.swift`（View メニュー）
  - テスト: `Tests/ShellTests/`（新規 `AttentionTests.swift` ほか）、`Tests/TabghosttyAppTests/AppMenuTests.swift`、`Tests/DaemonClientTests/TabSettingsTests.swift`
- デーモン: `daemon/internal/config/config.go`・`config_test.go`（`attention` の構造体・既定値・補い・検証）、`daemon/UPSTREAM.md`
- README（キーボードショートカット）
- 版ずれ: 新しいアプリと古いデーモンでは、`attention` は保存されず既定の `a` に戻る（コードとポップオーバーは使える）。古いアプリは `attention` を無視する（Go 側と同じく未知のフィールドを捨てる）。移行の手順は不要。
- ほかの change と共有する要件: keyboard-shortcuts の「Key binding notation and validation」「Prefix chord for tab navigation」と settings-window の「Keyboard category」は MODIFIED で全文を写している。ほかの change（`add-undo-close-tab` など）が同じ要件を先に archive した場合は、archive の直前に、この差分を最新の main spec の上に当て直す。`Frames.swift`・`SessionStore.swift` は `add-program-status` と重なるので、後から入る方が合わせる。
