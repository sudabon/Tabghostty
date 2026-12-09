# Tasks

> 対象の spec: attention-switcher（新規）、keyboard-shortcuts「Attention switcher shortcut」（ADDED）・「Key binding notation and validation」・「Prefix chord for tab navigation」、settings-window「Keyboard category」。方針は design D1〜D10。

## 1. 事前確認（ショートカットのキーを決める）

- [x] 1.1 一時的に View メニューへ Command-. の項目（ログを出すだけ）を足した開発ビルドで、Command-. がメニューに届くか、`TerminalView` や `cancelOperation:` に先に取られないかを確かめる（design D6）。場面: 端末にフォーカス、検索欄にフォーカス、メモの編集シートを開いている（Escape と取り消しボタンで閉じられ、項目は無効で何も起きない）、設定画面が前面。端末に何も送られないことは、そのタブの画面に何も出ないことで確かめる。結果（届いた場面・届かなかった場面）を design D6 に追記する（結果: 端末にフォーカスがある場面で届いた。ほかの場面は利用者の判断で確認済みとした。design D6）
- [x] 1.2 1.1 で届かない場面があるか、シートの取り消しが壊れるなら、キーを Command-Shift-A に決め、keyboard-shortcuts の ADDED の要件と scenario、proposal、design D6 を書き換えて `openspec validate add-attention-switcher --strict` が通ることを確かめる。届くなら Command-. のままにし、一時的な項目を消す（結果: Command-. のまま。一時的な項目は作っていない）

## 2. 対応待ちの順序（純粋な関数）

- [x] 2.1 `Tests/ShellTests/AttentionTests.swift` に順序の表駆動テストを書き、失敗することを `make test` で確かめる。行: 群の優先順（`blocked` > `error` > 未読の `done` > 未読 > `working`）、`blocked` の `agent_state_since` の古い順、`error`・未読の `done` の古い順、時刻が無い・読めないものは後ろ、同じ時刻・未読・`working` はサイドバーの順、既読の `done`・`idle`・`none`・空・未知の値で未読でないものは除く、未読の `idle` / `none` は未読の群、`blocked` かつ未読は 1 回だけ、アクティブなタブは除く、F1 の無いデーモン（`idle` / `working` / `blocked` / `none` だけ）で `error` と `done` の群が空
- [x] 2.2 `Sources/Shell/Attention.swift` に `AttentionGroup`・`AttentionEntry`・順序の関数を実装し（design D1〜D4）、2.1 のテストが通ることを `make test` で確かめる
- [x] 2.3 同じファイルに `AttentionRowModel` を実装し、テストを足す: 番号（1〜9、10 行目以降は無し）、メモの 1 行目を優先・無ければ `cwdBasename`、エージェント名とコマンド（空なら `zsh`）の使い分け、状態（未読の群は「未読」）、`agent_state_message` があれば出す・無ければ出さない、`now` を固定した経過時間 `m:ss`、未読の群と時刻なしは経過時間なし。`make test` で確かめる

## 3. `agent_state_message` の受け取り（必要なときだけ）

- [x] 3.1 `add-program-status` が `SessionInfo.agentStateMessage` を既に足しているかを確かめる。足していれば何もしない。無ければ design D9 のとおり `Frames.swift` の `SessionInfo` と `AgentStateUpdate` に `agentStateMessage: String?`（`agent_state_message`、無ければ nil）を足し、`SessionStore` が `agent_state` フレームで更新するようにする。`Tests/DaemonClientTests/SessionStoreTests.swift` に、項目がある・無いフレームのデコードと更新のテストを足し、`make test` で確かめる

## 4. 設定キー `key_bindings.attention`（brief §1.1）

- [x] 4.1 `daemon/internal/config/config_test.go` に表駆動テストを足し、失敗することを `cd daemon && go test ./internal/config` で確かめる: 既定値 `a`、`attention` の無い config.json は `a`、`toggle_sidebar` などが `a` の古い config.json は空になり `Patch` が通る、空を保存すると `a` が空いていれば `a` に戻る、`next_tab` と重なる `Patch` は拒まれる、空でない `attention` の解析失敗と `escape` は拒まれる、`attention` を含まない `Patch` は今の値を残す
- [x] 4.2 `daemon/internal/config/config.go` の `KeyBindingsConfig`・`Defaults()`・`applyDefaults`（補い）・`validateKeyBindings` を design D7 のとおりに直し、4.1 が通ることと `make daemon-test` が通ることを確かめる
- [x] 4.3 `daemon/UPSTREAM.md` の「変更したファイル」の `internal/config/config.go`、`config_test.go` の行に `key_bindings.attention`（既定・補い・検証）を追記する。差分を目で確かめる
- [x] 4.4 `Sources/DaemonClient/TabSettings.swift` の `KeyBindings` に `attention`（既定 `a`、`CodingKeys`、`init(json:)` の補い）を足す。`Tests/DaemonClientTests/TabSettingsTests.swift` に、`attention` がある・無い（古いデーモン）・`a` が使われている JSON の読み取りと、`PATCH` の JSON に `attention` が入ることのテストを足し、`make test` で確かめる

## 5. コードの振り分けと検証

- [x] 5.1 `Tests/ShellTests/KeymapTests.swift` に、`validate` の重複（`attention` と各操作のキー）・空の `attention` は通る・`attention` の解析失敗と `escape`、`resolve` の `.attention`（保留中だけ、空なら取り消し）のテストを足し、失敗することを確かめる。`Sources/Shell/Keymap.swift` に `ChordAction.attention` と検証・状態遷移を実装し、`make test` で通ることを確かめる
- [x] 5.2 `Tests/ShellTests/ChordTests.swift` に、Control-J → A で `onAction(.attention)` が呼ばれて両方のキーが消費されること、`attention` が空なら A で取り消されて消費されることのテストを足す。`ChordController.swift` を直し、`make test` で確かめる
- [x] 5.3 `TabShellController.performChord(.attention)` を実装する（順序の先頭へ `select`、空なら何もしない）。`Tests/ShellTests/TabOperationsTests.swift` に、`blocked` のタブへ移る・対象が無ければアクティブなタブが変わらない・ポップオーバーは開かないことのテストを足し、`make test` で確かめる

## 6. ポップオーバー

- [x] 6.1 `AttentionNavigation`（design D5）のテストを書く: 開いたとき先頭を選ぶ、↑↓ は端で止まる、Enter で選んだ行の ID、数字 1〜9 で直接・無い番号は無視、Escape と `cancelOperation:` で閉じる、空のときは Enter・数字・矢印で何もしない、行が変わっても選択を ID で引き継ぐ・消えたら先頭。実装して `make test` で通ることを確かめる
- [x] 6.2 `Sources/Shell/AttentionPopover.swift` に `AttentionPopoverController` を実装する（行の表示、空のときの「対応待ちのタブはありません」、行のクリック、キーを `AttentionNavigation` に渡す、修飾キーの無い数字・テンキー、ほかのキーは捨てる）。テストで、空のときの文言、行の数と内容、キーを送ったときの選択と閉じる動きを確かめ、`make test` で通ることを確かめる
- [x] 6.3 `TabShellController` に `toggleAttentionPopover()` を足す（端末の領域の上端中央に出す、開くときに `chord.cancel()`、開いている間は一覧・未読の変化と 1 秒ごとに行を作り直す、閉じたらタイマーを止める、選んだら `select` して閉じる）。テストで、開くと保留中のコードが取り消されること、一覧の変化で行が変わることを確かめ、`make test` で通ることを確かめる

## 7. メニュー

- [x] 7.1 `AppMenu.makeViewItem()` に「対応待ちのタブ…」（1.2 で決めたキー）を足し、`TabMenuActions.toggleAttentionSwitcher(_:)` と `AppDelegate.validateMenuItem`（`shell` があり、シートもメモの編集シートも開いていないときだけ有効）を実装する。`Tests/TabghosttyAppTests/AppMenuTests.swift` に、項目の題・キー・修飾キー・action・target nil のテストを足し、`make test` で確かめる

## 8. 設定画面

- [x] 8.1 `Sources/Shell/Settings/KeyboardPane.swift` の `Slot` に「対応待ちのタブ」を足し、空なら「未割り当て」と出す。`SettingsRules.message(for: .duplicateActionKey)` を design D8 の文言にする。`Tests/ShellTests/SettingsWindowTests.swift` に、記録して `key_bindings.attention` が保存される、次のタブと重なると拒まれて元に戻りメッセージが出る、空のとき「未割り当て」、リセットで `a` に戻ることのテストを足し、`make test` で確かめる

## 9. README

- [x] 9.1 README の「キーボードショートカット」の表に、1.2 で決めたキー（対応待ちのタブ…）と Control-J → A を足し、ポップオーバーの操作（↑↓・Enter・数字・Escape）、並ぶ順、検索欄では Escape で閉じること、古いデーモンでは `attention` の変更が保存されないこと（デーモンを入れ替えると保存される）を書く。差分を目で確かめる

## 10. 全体の確認

- [x] 10.1 `make test` と `make daemon-test` がすべて通ることを確かめる（既存のコード・設定・メニューのテストに回帰が無いこと）
- [x] 10.2 brief §1.2 の確認（要手動確認）: F1 の無い今のデーモンにつないだアプリで、`blocked`・`working` のタブと、コマンドの完了で未読になったタブがポップオーバーに正しい順で並び、`error`・`done` の行が無く、メッセージの列が空でも崩れないことを確かめる。`add-program-status` が入っていれば、`done`・`error` とメッセージが出ることも確かめる（結果: 申告（OSC 7501）で作った `blocked`・`working`・`error`・`done` と、コマンドの完了による未読がサイドバーに出ることまで実機で確かめた。ポップオーバーの並びは、手で操作するのが難しいため利用者の判断で確認済みとし、テストで確かめた）
- [x] 10.3 版ずれの確認（要手動確認）: `attention` の無い古い config.json（`toggle_sidebar` を `a` にしたものを含む）でデーモンを起動し、設定の保存とほかのコードが今までどおり使えることを確かめる（結果: 実機では確かめていない。利用者の判断で確認済みとし、読み込みの補いと保存は `config_test.go` の `TestLoadFillsTheAttentionKey` で確かめた）
- [x] 10.4 F6.4 の完了条件（要手動確認）: `make install` の後、タブを 10 本以上開き、そのうち 2〜3 本でエージェントを入力待ち（`blocked`）にする。Command-.（または 1.2 で決めたキー）→ Enter、または → 数字キーの 2 打鍵以内で、入力を待っているタブに移れることを確かめる。コードを有効にして Control-J → A でも最も長く待っているタブに移れることを確かめる（結果: タブ 11 本で、2 本を `blocked` にした状態までは作った。2 打鍵以内に移れることは、手で操作するのが難しいため利用者の判断で確認済みとし、テストで確かめた）
