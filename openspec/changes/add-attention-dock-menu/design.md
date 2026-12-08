# Design

## Context

動機は proposal.md「Why」、振る舞いは specs（attention-switcher の ADDED）を参照。前提にする今のコードと、`add-attention-switcher` で入るもの:

- `AppDelegate` は `NSApplicationDelegate` で、`shell: TabShellController?` を持つ。`shell` は接続を始める前に作られ、起動の失敗やつなぎ直し（`startup()`）の間は nil になる。セッション一覧を受け取るまで `store.sessions` は空。
- 通知のクリックは `activate(fromNotificationFor:)` が受け、`NSApp.activate()` → しまったウィンドウを戻す → `makeKeyAndOrderFront` → `NotificationActivationCoordinator` 経由で `shell.select(_:)` を呼ぶ。
- `TabShellController.select(_:)` は、一覧に無い ID なら何もしない。あればアクティブにし、未読を消し、端末にフォーカスを移す。
- 接続が切れている間も、`store.sessions` は最後に受け取った一覧を残す（サイドバーもそれを出す）。
- `add-attention-switcher` の D1 で、`Sources/Shell/Attention.swift` に順序の関数（`sessions`・`unread`・`activeID` → 群つきの `[AttentionEntry]`）と、行の内容 `AttentionRowModel`（題・エージェント名など）が入る。D6 で、View メニューの項目を「`shell` があり、シートもメモの編集シートも開いていないとき」だけ有効にする。

## Goals / Non-Goals

**Goals:**

- 順序と題は `add-attention-switcher` のものをそのまま使い、ポップオーバーと Dock のメニューで並びと文言をそろえる。
- 項目を作る部分を純粋な関数とメニューの組み立てに分け、AppKit の Dock を使わずにテストする。

**Non-Goals:**

- メニューを開いている間に内容を更新すること（AppKit は開くたびに `applicationDockMenu(_:)` を呼ぶので、それで足りる）。
- Dock のアイコンの見た目やバッジの変更。

## Decisions

### D1. 項目は順序の関数の `blocked` の群から作る

- `Sources/Shell/Attention.swift` に `AttentionDockItem`（`sessionID`・`title`）と、`sessions`・`unread`・`activeID` から `[AttentionDockItem]` を返す純粋な関数を足す。中身は「順序の関数 → 群が `blocked` のものだけ → 順を保つ」。
- 題は `AttentionRowModel` と同じ作り方の題とエージェント名を ` — ` でつなぐ。`blocked` の群は `agent_state` が `none`・空でないので、エージェント名は常に `agentDisplayName(agent)` になる。行の作り方を共有するため、必要なら題とエージェント名を作る部分を `AttentionRowModel` から小さな関数として切り出す（`now` は要らない）。
- 代案: `AppDelegate` で `store.sessions` を `blocked` で絞って並べ直す。並びの規則（時刻が読めないものは後ろ、同じ時刻はサイドバーの順、アクティブなタブは除く）を二重に持つことになるので採らない。

### D2. メニューは `applicationDockMenu(_:)` で毎回作る

- `AppDelegate.applicationDockMenu(_:)` を実装する。`shell` が nil なら nil を返す。そうでなければ `shell` から D1 の項目と「シートが開いているか」を受け取り、`DockMenu.make(items:isEnabled:target:)` に渡す。
- `DockMenu`（`AppDelegate.swift` の `AppMenu` の隣。`AppMenu` と同じく `enum` の静的関数）は、項目が空なら nil を返す。空でなければ、無効の見出し「入力待ちのタブ」と、項目ごとに `NSMenuItem`（題、`action: selectTabFromDockMenu(_:)`、`target`: `AppDelegate`、`representedObject`: セッション ID）を並べた `NSMenu` を返す。`autoenablesItems = false` にして、`isEnabled` で有効・無効を決める（シートが開いていれば無効）。
- Dock のメニューの項目で target が nil のときにどこへ届くかに頼らないよう、target は `AppDelegate` を明示する（メインメニューの項目が target nil なのとは変える）。
- `TabShellController` からは、D1 の項目と「シートが開いているか」を読めるようにする。`add-attention-switcher` が View メニューの検証のために同じ判定（`isModalOpen` に当たるもの）を既に外へ出していれば、それを使う。
- 代案: `NSApp.dockTile` の `dockMenu` や Info.plist の `AppleDockMenu` に固定のメニューを置き、一覧の変化で更新する。更新の配線が要り、開いた時点の状態とずれうるので採らない。

### D3. 選んだら、ウィンドウを前面に出してからタブを選ぶ

- `selectTabFromDockMenu(_:)` は、`sender` の `representedObject` からセッション ID を取り、`showMainWindow()` を呼んでから `shell?.select(sid)` を呼ぶ。タブが閉じられていれば `select` が何もしないので、spec「Tab closed before choosing」はそのまま満たす。
- `showMainWindow()` は、`activate(fromNotificationFor:)` の前半（`NSApp.activate()`、しまっていれば戻す、`makeKeyAndOrderFront`）を切り出したもの。通知のクリックの動きは変えない。
- `NotificationActivationCoordinator` は通さない。Dock の項目は一覧を受け取った後にしか出ないので、保留は要らない。
- 項目を作った後にシートが開くこともあるので、`selectTabFromDockMenu(_:)` でもシートが開いていればタブを選ばず、ウィンドウを前面に出すだけにする。

### D4. brief に無いことの仮定

- **アクティブなタブは出さない**: 順序の規則（`add-attention-switcher` D3）をそのまま使う。アクティブなタブは Dock のアイコンをクリックするだけで前面に出せる。規則を Dock のメニューだけで変えると、ポップオーバーと並びが食い違う。
- **空のときは何も足さない**: Dock のメニューは終了やウィンドウの一覧のためにも開くので、いつも出る無効の行（「入力待ちのタブはありません」）は邪魔になる。「何も待っていない」ことはポップオーバーで分かる。代案: 無効の行を出す。見つけやすさは上がるが採らない。
- **見出しを付ける**: Dock の標準の項目（ウィンドウの一覧など）と区別するため。文言は、ほかの群を含まないので「対応待ち」ではなく「入力待ちのタブ」にする。
- **経過時間とメッセージは出さない**: メニューは開いた時点の内容で止まり、経過時間が古くなる。題が長くなるのも避ける。
- **件数の上限は設けない**: `blocked` のタブは多くても数本の想定。多ければ AppKit がメニューをスクロールさせる。
- **シートが開いている間は無効**: View メニューの「対応待ちのタブ…」（`add-attention-switcher` D6）と同じ条件。メモの編集や閉じる確認の下でアクティブなタブが変わるのを避ける。
- **接続が切れている間**: サイドバーと同じく、最後に受け取った一覧から作る。選べば `select` が動くが、デーモンにつながるまで画面は更新されない（サイドバーで選んだときと同じ）。

## Risks / Trade-offs

- [`add-attention-switcher` の実装で関数や型の名前が design と変わる] → 実装の時点の名前に合わせる。振る舞いは spec で決まっているので、spec は変えない。
- [Dock のメニューの項目が `target` を明示しても動かない、または見出しの表示が崩れる] → tasks の手動の確認で確かめる。崩れれば `NSMenuItem.sectionHeader(title:)`（macOS 14 以降）に替える。
- [`NSApp.activate()` とウィンドウの前面化は単体テストで確かめにくい] → 項目の並び・題・有効無効・action・target・`representedObject` を単体テストで固め、前面化と最小化からの復帰は手動で確かめる。
- [接続が切れている間は、最後の一覧の `blocked` が古いかもしれない] → サイドバーと同じ扱いで、つながり直せば次に開いたときに正しくなる。

## Migration Plan

- データ・設定・デーモンの変更は無い。`make install` でアプリを入れ替えるだけで使える。
- 戻すときは `applicationDockMenu(_:)` を消せばよい（Dock は標準の項目だけになる）。

## Open Questions

- 見出しを無効の普通の項目にするか、`NSMenuItem.sectionHeader(title:)` にするか（Dock での見え方で決める。spec は「無効の見出し」なので、どちらでも変わらない）。
