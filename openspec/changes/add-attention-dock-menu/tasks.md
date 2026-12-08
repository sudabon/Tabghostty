# Tasks

> 対象の spec: attention-switcher「Attention Dock menu」「Attention Dock menu selection」（ADDED）。方針は design D1〜D4。`add-attention-switcher` の実装（`Sources/Shell/Attention.swift` の順序の関数と `AttentionRowModel`）が入った後に始める。

## 1. 項目の一覧（純粋な関数）

- [ ] 1.1 `Tests/ShellTests/AttentionTests.swift` に Dock の項目の表駆動テストを足し、失敗することを `make test` で確かめる。行: `blocked` だけが並ぶ（`working`・未読・`error`・未読の `done` は出ない）、`agent_state_since` の古い順・時刻が無い・読めないものは後ろ・同じ時刻はサイドバーの順、アクティブなタブは出ない、題はメモの 1 行目（前後の空白を削る）を優先し無ければ `cwdBasename(cwd)`、` — ` の後にエージェント名（`claude` → `Claude Code`、`codex` → `Codex`、未知の ID はそのまま）、`blocked` が無ければ空、F1 の無いデーモン（`idle` / `working` / `blocked` / `none` だけ）でも `blocked` が並ぶ（brief §1.2）
- [ ] 1.2 `Sources/Shell/Attention.swift` に `AttentionDockItem` と項目を返す関数を実装する（design D1。順序の関数を `blocked` で絞るだけで、並びの規則を書き直さない。題とエージェント名は `AttentionRowModel` と共有する）。1.1 と既存の `AttentionTests` が通ることを `make test` で確かめる

## 2. メニューの組み立てと選んだときの動き

- [ ] 2.1 `Tests/TabghosttyAppTests/DockMenuTests.swift`（新規）に `DockMenu.make(items:isEnabled:target:)` のテストを書き、失敗することを確かめる: 空なら nil、空でなければ先頭が無効の「入力待ちのタブ」で、その後に項目が同じ順で並ぶ、各項目の題・`action`（`selectTabFromDockMenu(_:)`）・`target`・`representedObject`（セッション ID）、`autoenablesItems` が false、`isEnabled: false` なら項目がすべて無効
- [ ] 2.2 `Sources/TabghosttyApp/AppDelegate.swift` に `DockMenu` を実装し、2.1 が通ることを `make test` で確かめる
- [ ] 2.3 `TabShellController` から D1 の項目と「シートが開いているか」を読めるようにする（`add-attention-switcher` が既に出していればそれを使う）。`Tests/ShellTests/TabOperationsTests.swift` に、`blocked` のタブが項目に出る・アクティブにすると消える・メモの編集シートを開いている間は「シートが開いている」が true になることのテストを足し、`make test` で確かめる
- [ ] 2.4 `AppDelegate` に `applicationDockMenu(_:)`（`shell` が nil なら nil）、`selectTabFromDockMenu(_:)`、`activate(fromNotificationFor:)` から切り出した `showMainWindow()` を実装する（design D2・D3。シートが開いていればタブを選ばずウィンドウを前面に出すだけ）。通知のクリックの既存のテストと 2.1〜2.3 が通ることを `make test` で確かめる

## 3. README

- [ ] 3.1 README の対応待ちのタブ（`add-attention-switcher` で足した節）に、Dock のアイコンのメニューに入力待ちのタブが長く待っている順に並び、選ぶとそのタブへ移ること、アクティブなタブと入力待ち以外は出ないことを 1〜2 行で足す。差分を目で確かめる

## 4. 全体の確認

- [ ] 4.1 `make test` がすべて通ることを確かめる（既存のメニュー・通知・未読のテストに回帰が無いこと）
- [ ] 4.2 手動の確認（要手動確認）: `make install` の後、タブを 3 本以上開き、2 本でエージェントを入力待ち（`blocked`）にして、ほかのアプリを前面にする。Dock のアイコンを右クリックし、(1) 見出し「入力待ちのタブ」の下に 2 本が長く待っている順に並び、題が「メモか作業ディレクトリ — エージェント名」であること、(2) 1 本を選ぶとアプリが前面に出てそのタブがアクティブになり、端末に入力できること、(3) ウィンドウをしまった状態から選んでも戻ること、(4) 入力待ちを解消してからもう一度開くと消えていること、(5) 入力待ちが無いと Dock の標準の項目だけになること、(6) メモの編集シートを開いている間は項目が無効なことを確かめる。見出しの見え方が崩れていれば design の Open Questions のとおり `sectionHeader` に替える
- [ ] 4.3 brief §1.2 の確認（要手動確認）: F1（`add-program-status`）の無いデーモンにつないだアプリで、画面からの推定で `blocked` になったタブが 4.2 と同じく Dock のメニューに並び、選べることを確かめる
