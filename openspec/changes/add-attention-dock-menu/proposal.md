# Proposal: Dock のアイコンのメニューに入力待ちのタブを並べる

## Why

エージェントを動かしたまま別のアプリで作業していると、どのタブが入力を待っているかを知るには Tabghostty を前面に出してサイドバーを見るしかない。`add-attention-switcher` のポップオーバーも、アプリを前面に出してからでないと使えない。Dock のアイコンを右クリックしたメニューに `blocked` のタブを並べれば、ほかのアプリから 1 回の選択でそのタブへ移れる（brief F6.2 の「任意」の項目）。

## What Changes

- **Dock のメニュー**（`AppDelegate.applicationDockMenu(_:)`）
  - `add-attention-switcher` の対応待ちの順序のうち、`blocked` の群だけを同じ順（`agent_state_since` の古い順）で並べる。新しい順序は定義しない。
  - 項目の題は「メモか作業ディレクトリ — エージェント名」。ポップオーバーの行と同じ作り方にする。
  - 項目の上に、無効の見出し「入力待ちのタブ」を置く。`blocked` のタブが無いとき、デーモンにつながっていないときは、独自の項目を出さない（Dock の標準の項目だけになる）。
  - メニューを開くたびに、その時点のセッション一覧と未読から作り直す。
- **選んだとき**: アプリを前面に出し、メインウィンドウを見せ（しまっていれば戻す）、そのタブを選ぶ（サイドバーで選ぶのと同じ）。選ぶまでにタブが閉じられていれば、アプリを前面に出すだけにする。
- メモの編集シートなどを開いている間は、タブの項目を無効にする（View メニューの「対応待ちのタブ…」と同じ条件）。
- README の `add-attention-switcher` の説明の近くに、Dock のメニューのことを 1〜2 行足す。

利用者から見た変更: Dock の Tabghostty のアイコンを右クリック（または長押し）すると、入力待ちのタブが長く待っている順に並び、選ぶとそのタブが前面に出る。

## Non-goals

- `blocked` 以外の群（`error`・未読の `done`・未読・`working`）を Dock のメニューに並べること。
- 項目に経過時間や `agent_state_message` を出すこと（メニューは開いた時点の内容で止まるため）。
- Dock のバッジ（未読の数）を変えること。
- デーモンを変えること。

## Capabilities

### New Capabilities

（無し。`attention-switcher` は `add-attention-switcher` で新しく作る capability で、この change はそれに要件を足す。）

### Modified Capabilities

- `attention-switcher`: Dock のメニューの内容と、選んだときの動きの要件を足す（ADDED のみ。main spec にはまだ無い）。

## Impact

- Swift
  - `Sources/Shell/Attention.swift`（`add-attention-switcher` で作る）に、Dock のメニューの項目を作る純粋な関数を足す。
  - `Sources/TabghosttyApp/AppDelegate.swift`（`applicationDockMenu(_:)`、項目を選んだときの操作、`activate(fromNotificationFor:)` とウィンドウを前面に出す処理を共有する）
  - `Sources/Shell/TabShellController.swift`（Dock のメニューに使う順序とシートの有無を外から読めるようにする。`add-attention-switcher` で既に出していれば使う）
  - テスト: `Tests/ShellTests/AttentionTests.swift`、`Tests/TabghosttyAppTests/`（新規 `DockMenuTests.swift`）
- README（対応待ちのタブの説明）
- デーモン・設定・フレームの変更は無い。`blocked` は今のデーモンの画面からの推定（agentdetect）で届くので、F1（`add-program-status`）が無いデーモンでも同じに動く（brief §1.2）。古いアプリには Dock のメニューが無いだけで、版ずれの扱いは要らない。
- 依存: `add-attention-switcher`（順序の関数・行の題・capability）。**`add-attention-switcher` を archive した後に archive する**（この change の ADDED は、そちらが作る `attention-switcher` の main spec に足す）。実装も `add-attention-switcher` の後に行う。
