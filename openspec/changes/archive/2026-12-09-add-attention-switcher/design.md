# Design

## Context

動機は proposal.md「Why」、振る舞いは specs（attention-switcher、keyboard-shortcuts、settings-window）を参照。実装の前提になる今のコード:

- タブの一覧は `SessionStore.sessions`（サイドバーの順）。各 `SessionInfo` に `agent`・`agentState`・`agentStateSince`（RFC 3339、UTC、秒まで。`ws.go` の `snap.Since.UTC().Format(time.RFC3339)`）・`memo`・`cwd`・`command` がある。`agent_state_message` はまだ無い（`add-program-status` の D6 で足す予定）。
- 未読は `UnreadTracker.unreadIDs`（ID の集合だけで、時刻は持たない）。アクティブなタブは未読にならず、選ぶと消える（tab-sidebar「Unread dots and Dock badge」）。
- タブの選択は `TabShellController.select(_:)`（アクティブにする・未読を消す・端末にフォーカス）。
- コードは `Keymap.resolve`（純粋な状態遷移）→ `ChordController.handle` → `TabShellController.performChord`。`ChordController.isEnabled` は `Keymap.validate` が nil のときだけ true で、検証に落ちる設定ではコード全体が無効になる。
- デーモンの `config.Store` は `Defaults()` の上に config.json を `json.Unmarshal` する。`Patch` は「clone に上書き → `validate`（設定全体）→ `applyDefaults`」の順。Go の JSON は未知のフィールドを捨て、構造体の欠けたフィールドは元の値を残す。
- メニューの Command 付きのキーは、`TerminalView.performKeyEquivalent` が super に渡し、`classifyKey` も `.systemShortcut` として端末に送らない。ただし Command-. は macOS の標準のキー割り当てで `cancelOperation:` に結び付いている。

## Goals / Non-Goals

**Goals:**

- 順序の規則を UI から切り離した純粋な関数にし、表駆動テストで固める。
- ポップオーバーのキー操作も、AppKit から切り離した小さな状態遷移にしてテストする。
- F1 の無いデーモン、`attention` を知らないデーモン・設定でも、黙って従来の動きに戻る（brief §1.2）。

**Non-Goals:**

- ポップオーバーの見た目（色・幅・フォント）を細かく決めること。サイドバーの `ChromePalette` に合わせる。
- 未読に時刻を持たせること（`UnreadTracker` は変えない）。
- Dock のメニュー（後続の `add-attention-dock-menu`）。

## Decisions

### D1. 順序は `Sources/Shell/Attention.swift` の純粋な関数にする

- 入力: `sessions: [SessionInfo]`（サイドバーの順）、`unread: Set<String>`、`activeID: String?`。出力: `[AttentionEntry]`（`sessionID` と群 `AttentionGroup`: `blocked` / `error` / `doneUnread` / `unread` / `working`）。
- 群の判定は spec の 1〜5 の順に最初に当たったもの。どれにも当たらなければ除く。
- 並びは「群の順 → 群の中の並び → サイドバーでの位置」の安定ソートにする。`agent_state_since` は `ISO8601DateFormatter`（`.withInternetDateTime`）で読み、読めなければ「時刻なし」として時刻のあるものの後ろに置く。
- 行の内容（番号・題・エージェント名・状態・メッセージ・経過時間）も、`AttentionRowModel(entry:session:position:now:)` として同じファイルに置き、`now` を引数にしてテストできるようにする。題は `cwdBasename`、経過時間は `formatElapsed`、名前は `agentDisplayName` を使い、サイドバーの表示とそろえる。
- 代案: `TabShellController` の中で並べる。テストに AppKit とストアが要るので採らない。

### D2. 「未読の `done`」は `agent_state == "done"` かつ `UnreadTracker` に入っていること（仮定）

- brief は「`done` で未読」としか書いていない。F1 の D6 は「`done` のタブを選んだら pill を `idle` と同じ見た目に戻す」としており、既読になる契機（タブを選ぶ）は `UnreadTracker` と同じなので、未読の集合をそのまま使う。
- `agent_done` の `notify` フレームが届くと、既存の規則（tab-sidebar）で未読になる。`notification.enabled` が false なら未読にならないので、`done` のタブは並ばない。これは「未読のドットが無いものは出さない」と一貫している。
- `add-program-status` が別に「`done` を見た」という状態を持つ設計になった場合は、rebase のときにそちらに合わせる（spec の振る舞いは同じ: 選ぶと消える）。

### D3. アクティブなタブは並べない（仮定）

- brief に記述は無い。Control-J → A で先頭がアクティブなタブだと何も起きず、同じタブで止まってしまう。ポップオーバーでも、今見ているタブを出す意味は薄い。
- アクティブなタブは未読にならないので、影響するのは `blocked`・`error`・`working` のときだけ。
- 代案: 含めて「現在のタブ」と印を付け、コードでは 2 番目へ移る。規則が 2 つに分かれるので採らない。

### D4. 群の中の並び（仮定）

- `blocked`（brief どおり）に加えて、`error` と未読の `done` も `agent_state_since` の古い順にする。どれも「長く待たせているものから」という同じ考え方で説明できる。
- 未読の群は、未読になった時刻を持っていないので、サイドバーの順にする。
- `working` は時刻で並べると状態が変わるたびに行が入れ替わって目で追いにくいので、サイドバーの順にする。
- 代案: `UnreadTracker` に時刻を持たせる。未読・Dock のバッジの既存のコードとテストに触るので、この change では採らない。

### D5. ポップオーバーは `NSPopover`（`.transient`）を端末の領域の上端中央に出す

- 新規 `Sources/Shell/AttentionPopover.swift` に `AttentionPopoverController`（`NSViewController`）を置く。`TabShellController` が持ち、`toggleAttentionPopover()` で開閉する。アンカーは `terminalArea.view` の上端中央にする（サイドバーを隠していても出せる）。
- 行が 10 本を超えたらスクロールさせ、高さは端末の領域に収まる範囲に抑える。
- キー操作は `AttentionNavigation`（純粋な構造体。行の ID の配列と選択位置を持ち、`handle(_ key:) -> .moved / .choose(id) / .close / .ignored` を返す）に任せ、ビューは `keyDown` を変換して渡すだけにする。数字は修飾キー無しの `1`〜`9`（テンキーを含む）。Escape と `cancelOperation:` は `.close`。そのほかのキーは捨てる（ポップオーバーが first responder なので端末には届かない）。
- 開いている間は、`storeDidChange` と `unread.onChange` で行を作り直し、選択は ID で引き継ぐ。経過時間が古くならないよう、開いている間だけ 1 秒ごとに行を作り直す（閉じたらタイマーを止める）。
- 開くときに `chord.cancel()` を呼ぶ（spec「Pending chord」）。
- 選んだら `select(_:)` を呼び、ポップオーバーを閉じる。`select` は端末にフォーカスを戻すので、閉じた後のフォーカスもそろう。
- 代案: シートや独立したパネル。Rex に合わせ、外をクリックすれば閉じる軽い UI にしたいので `NSPopover` にする。

### D6. メニューの項目と、Command-. の事前確認

- `AppMenu.makeViewItem()` に「対応待ちのタブ…」（`keyEquivalent: "."`、Command のみ）を足し、`TabMenuActions.toggleAttentionSwitcher(_:)` を target nil で送る。`AppDelegate.validateMenuItem` で、`shell` があり、メインウィンドウにシートが付いておらず、メモの編集シートを開いていないときだけ有効にする。
- AppKit は Command 付きのキーを `performKeyEquivalent`（キーウィンドウのビュー → メインメニュー）で先に配り、どこも受けなかったときだけ `keyDown` に回す。理屈の上ではメニューが受けるが、`cancelOperation:` への結び付けや、メモの編集シート・検索欄のテキストフィールドがどう振る舞うかは実機で確かめる（tasks 1.1）。
- 確かめる場面: 端末にフォーカス、検索欄にフォーカス、メモの編集シート（Escape と取り消しボタンで閉じられること、ポップオーバーが開かないこと）、設定画面が前面。
- メニューに届かない、または既存の取り消し（シートの Escape）が壊れるなら、Command-Shift-A にする。アプリのメニューで Command-Shift-A は使っていない（Edit の Select All は Command-A）。そのときは keyboard-shortcuts の ADDED の要件、proposal、README を実装の前に書き換える。
- 検索欄にフォーカスがあるとき、Command-. はポップオーバーを開く（検索欄は Escape で閉じられるので、取り消しの手段は残る）。
- 確認の結果（tasks 1.1、2026-12-09。一時的な項目は作らず、本物の項目を入れた `make install` のビルドで確かめた）:
  - 端末にフォーカスがあるとき: Command-. がメニューに届き、ポップオーバーが開いた。
  - 検索欄にフォーカスがあるとき、メモの編集シートを開いているとき、設定画面が前面のとき: 実機では確かめていない。手で操作するのが難しいため、利用者の判断で確認済みとして扱った。メモの編集シートを開いている間に項目が無効になることと、開かないことはテスト（`AttentionPopoverShellTests.memoEditorBlocksThePopover`）で確かめた。
  - 届かない場面は見つかっていないので、Command-. のままにする（tasks 1.2）。

### D7. `key_bindings.attention` の追加と、古い設定の補い

- デーモン: `KeyBindingsConfig.Attention string \`json:"attention"\``、`Defaults()` は `"a"`。`validateKeyBindings` で、`attention` が空なら許し、空でなければ解析・Escape の検査をし、空でない 4 つの操作のキーの重複を拒む（メッセージに `attention` を含める）。予約の検査（`meta+n` など）はプレフィックスだけのまま（ほかの操作のキーと同じ扱い。brief の「予約されたキー」は既存の検査にそろえると解釈した: 仮定）。
- `applyDefaults` の補い: `attention` が空、またはほかの操作のキーと同じなら、`a` が空いていれば `a`、空いていなければ空にする。`Patch` は `validate` の後に `applyDefaults` を呼ぶので、利用者の変更による重複は補われる前に拒まれる。補いが効くのは、読み込んだ config.json（`attention` が無い古いファイルは `Defaults()` の `a` が残る）と、空を `a` に戻すときだけ。
- 補いが要る理由: 利用者が `toggle_sidebar` などに `a` を割り当てていると、`Defaults()` の `a` と重なり、(1) デーモンでは以後の `PATCH` がすべて `validate` で落ちる（設定全体を検証するため）、(2) アプリでは `Keymap.validate` が落ちてコード全体が無効になる。
- 代案: 重なったら別の空いているキーを自動で選ぶ。どのキーになるか利用者に分からないので採らない。読み込み時に拒む案は、起動できなくなるので採らない。
- Swift: `KeyBindings.attention`（既定 `"a"`、`CodingKeys` に `attention`）。`init(json:)` で同じ補いをする（古いデーモンは `attention` を返さない）。`Keymap.validate` と `Keymap.resolve`（`attention` が空でなく一致したら `.attention`）に入れ、`ChordAction.attention` を足す。`ChordController.handle` は `.attention` を `.next` などと同じく取り消してから `onAction` に渡す。`performChord(.attention)` は D1 の先頭の ID で `select(_:)` を呼び、空なら何もしない。

### D8. 設定画面

- `KeyboardPaneController.Slot` に `attention`（「対応待ちのタブ」）を足し、記録ボタンを 5 つにする。値が空なら「未割り当て」と出す。
- `SettingsRules.message(for: .duplicateActionKey)` を「移動・サイドバー開閉・対応待ちのキーに同じキーは使えません」にする。
- 「キー割り当てをリセット」は `KeyBindings.default`（`attention: "a"`）に戻すので、変更は要らない。

### D9. `agent_state_message` の受け取り

- 行のメッセージは `SessionInfo.agentStateMessage`（`String?`）を使う。実装の時点で `add-program-status` が入っていなければ、この change で `SessionInfo` と `AgentStateUpdate` に同じ名前と型（`agent_state_message`、無ければ nil）で足し、`SessionStore` が `agent_state` フレームで更新する。デーモンは変えない。
- 後から入る方が、もう一方の追加に合わせる（重複して足さない）。

### D10. 行の内容（仮定）

- 番号は「サイドバーでの位置」ではなく「ポップオーバーの行の位置」にする。数字キーで先頭 9 行のどれにでも 1 打で届き、F6.4（2 打鍵以内）を満たすため。
- 題はメモの 1 行目（前後の空白を削る）、無ければ `cwdBasename(cwd)`。エージェント名は `agent_state` が `none`・空でなければ `agentDisplayName(agent)`、そうでなければコマンド（空なら `zsh`）。
- 状態は `agent_state` の値（`blocked` の種類の言い分けは、`add-program-status` の pill の文言が決まってから後続で合わせる）。未読の群は「未読」。
- 経過時間は `formatElapsed(now - since)`。未読の群と、時刻が無い・読めないときは出さない。

## Risks / Trade-offs

- [Command-. がメニューに届かない、またはシートの取り消しを壊す] → tasks 1.1 で最初に確かめ、Command-Shift-A に替えて spec を直してから実装する。
- [検索欄で Command-. が検索の取り消しではなくポップオーバーになる] → Escape で検索欄を閉じられる。README に書く。
- [新しいアプリ + 古いデーモンでは `attention` を記録しても保存されない（応答に無いので既定値に戻る）] → コードとポップオーバーは既定の `a` で使える。README の「更新の手順」どおりデーモンを入れ替えれば保存される。設定画面に特別な表示は出さない（仮定）。
- [古いアプリ + 新しいデーモンでは、古いアプリが `attention` と重なるキーを保存しようとするとデーモンに拒まれる] → 古いアプリは既存の「保存に失敗したら戻してエラーを出す」で扱える。古いアプリの `PATCH` に `attention` が無くても、デーモンは今の値を残す。
- [`add-program-status` と `done` の既読の考え方、`Frames.swift` の項目が食い違う] → D2・D9 のとおり、後から入る方が合わせる。archive の前に spec の差分を最新の main spec の上に当て直す。
- [タブがとても多いと 1 秒ごとの作り直しが重い] → 開いている間だけで、行は数十本程度。問題が出たら経過時間の列だけを更新する。

## Migration Plan

- データの移行は無い。デーモンは読み込み時に D7 の補いをするので、既存の config.json はそのまま有効。
- 配布は `make install`。デーモンは止まらないので、`attention` の保存はデーモンを入れ替えた後から効く（それまでは既定の `a`）。
- 戻すとき: 古いアプリは `attention` を無視し、古いデーモンは未知のフィールドとして捨てる。config.json に残った `attention` は害が無い。

## Open Questions

- ポップオーバーの幅と、メッセージが長いときの切り詰め方（1 行で末尾を `…` にするか）。spec を変えずに実装時に決められる。
