# Design

## Context

動機は proposal.md「Why」を参照。要件は specs の undo-close-tab（新規）、tab-operations「Close a tab」「Behavior when the last tab closes」、keyboard-shortcuts「Reopen closed tab shortcut」。

今のコードで、この change の前提になること:

- `session.Manager`（`daemon/internal/session/manager.go`）は、`sessions`（ID → `*Session`）と `order`（表示の順の ID）を持つ。`List` は `order` を、`pollFallback`・`Close` は `sessions` を回る。`Delete` は `s.Close()`（シェルに `SIGHUP`、3 秒で `Kill`、PTY を閉じる）→ `dropDetector` → `sessions`・`order` から外す → `onChange`（`sessions` の放送）の順。
- `handleExit` は、`close_tab_on_clean_exit` で閉じるときに `Delete` を呼ぶ。つまり、今は利用者の操作と自動の閉じ方が同じ関数を通る。`Restart` は、新しいセッションを作ってから古いセッションを自前で外す（`Delete` を通らない）。
- サーバー（`internal/server/`）の per-session の処理は、すべて `manager.Get` でセッションを引く（`attach`・`input`・`resize`、`notifyFromHook`、`onAgentSnapshot` の通知、画像）。`notifyFromHook` と `onAgentSnapshot` の通知は、`Get` で見つからなければ捨てる。一方、`broadcastStateFromEvent`（`state` と OSC 9/99/777 の `notify`）と `broadcastAgentState` は `Get` を通らない。`broadcastOutput` は、クライアントごとの `attach[sid]` だけを見る。
- 復元の記録係（`cmd/webtabinal/main.go`）は `Observe: observedFrom(mgr.List())` で観測する。停止のときは `recorder.Stop` が `mgr.Close` より先に走る。
- 設定（`internal/config/config.go`）は、`Defaults()` の上に `json.Unmarshal` するので、無いキーは既定値になり、明示した `0` は残る。読み込みのときは `validate` を通らない（`PATCH /api/config` のときだけ通る）。
- アプリ（Swift）の `SessionCoordinator.syncControllers` は、一覧から消えた ID の端末を手放し、一覧に新しく現れた ID には端末を作って `attach` する。`runActivating` は、返ってきたセッションを、一覧に入った時点でアクティブにする。`RESTError` は HTTP のステータスを持つ。File メニューは `AppMenu.makeFileItem()` に「新規タブ」だけがある。
- `add-capabilities-handshake` の後は、`hello` の `caps` が `SessionStore.capabilities` に入り、値の一覧は `daemon/internal/server/capabilities.go` で作る。
- `add-precise-agent-resume`（F2）は並行して書かれている。proposal の時点で、セッションごとの再開レコード（最後に受理した `argv` 1 件、`Info.resumable`）、`PUT /api/sessions/{id}/resume`（存在しないセッションは `204`）、復元のときの信頼ルールの再確認と POSIX のクォートが決まっている。

## Goals / Non-Goals

**Goals:**

- 利用者が閉じたタブだけを、2 段で戻せるようにする。自動で閉じる経路と `Restart` の動きは変えない。
- 隠したセッションを、クライアントからは「無いもの」として扱う。判定をサーバーの各所に散らさず、`Manager` の 1 か所（`Get`・`List`）で外す。
- F2 の有無にかかわらず動く。F2 が無い間は、2 段目からの戻しはコマンドを置くだけになる。

**Non-Goals:**

- 特定の 1 件を選んで戻すこと（`POST /api/sessions/reopen-closed` は最新の 1 件だけ）。アプリの「最近閉じたタブ」のサブメニューも作らない。`GET /api/sessions/closed` は CLI や後の UI のために用意する。
- 最近閉じたタブをディスクに書くこと、デーモンの再起動を越えて残すこと。
- アプリを起動し直したときに、猶予の間のタブを自動で戻すこと（指示書どおり、戻さないを既定にする）。
- 設定画面に `undo_close.grace_seconds` を出すこと。設定ファイル（と `PATCH /api/config`）だけで変える。
- ペインの Undo Close（Tabghostty にペインは無い）。

## Decisions

### D1. 隠したセッションは `sessions` に残し、`order` から外す

- `Manager` に `hidden map[string]*hiddenSession`（閉じた時刻、締め切り、閉じたときの位置、タイマー）を足す。隠すときは、`order` から外して並びを詰め（`reindexLocked`）、`sessions` には残す。
- 公開の `Get` と `List` は、隠したセッションを返さない。`Manager` の中だけで使う引き方（例: `lookup`）は隠したセッションも返す。
  - こうすると、`attach`・`input`・`resize`・`PATCH`・`duplicate`・`restart`・`DELETE`・`state-snapshot`・画像・フックの通知・`PUT /api/sessions/order`（数と ID の照合）が、何も書き換えずに「知らない ID」と同じ応答になる（spec「Hidden sessions are invisible to clients」）。
  - 記録係は `List` を観測しているので、隠したセッションは次の比較で記録から外れる（spec「Hidden sessions are not recorded for restore」）。`cmd/webtabinal/restore.go` のコードは変えず、テストで固定する。
  - `pollFallback`・`Close`・状態の検出（`engine`）は `sessions` を見るので、隠したセッションの状態の追跡も、停止のときの後始末も続く（spec「Hidden sessions keep running」）。
- 代わりの案: 隠したセッションを別の map に移す → `pollFallback`・`Close`・検出器の付け直しで 2 つの map を回る必要があり、漏れると隠したセッションの状態が止まる。採らない。
- 代わりの案: `Session` に隠したかどうかの印を持たせ、サーバーの各所で確かめる → 確かめる場所が 10 か所を超え、F2 などの後の API で漏れやすい。採らない。

### D2. フレームと通知の抑止（`internal/server/ws.go`）

- 隠すときに、`Manager` の新しいフック（例: `SetOnHide(func(id string))`）を呼ぶ。Hub は、すべてのクライアントの `attach`・`replaying`・`pending`・`binary` からその ID を消す（クライアントが `attach` を解いたのと同じ状態）。これで `broadcastOutput` は何も送らない。出力ごとに可視性を確かめる処理は足さない（出力は頻度が高いため）。
- `broadcastStateFromEvent`（`state` と OSC の `notify`）と `broadcastAgentState` の前に、`manager.Get` で見えるかを確かめ、見えなければ送らない。頻度は低いので、ロックの費用は問題にならない。
- `onAgentSnapshot` は、隠したセッションでも `lastAgent` を今までどおり更新してから、放送と通知をやめる。こうすると、隠れていた間の遷移（`working` → `blocked` など）が、戻した後に遅れて通知されることが無い（spec のシナリオ「No late notification after reopening」）。
- `notifyFromHook` は、今の `Get` の確認で自然に捨てる（応答は今と同じ `204`）。
- 戻したときは `onChange` で `sessions` を放送する。アプリは一覧に現れた ID に端末を作って `attach` するので、replay（リングバッファ）に、隠れていた間の出力も入る。

### D3. 閉じる経路を分ける

- 公開の `Delete(id)` を「利用者が閉じる」経路にする（`DELETE /api/sessions/{id}` だけが呼ぶ）。
  - 終了済み、または `grace_seconds` が `0` → すぐに終わらせ（今の `Delete` と同じ処理）、最近閉じたタブに入れる。
  - それ以外 → 隠す（D1）。締め切りは、閉じた時点の `grace_seconds` で決め、後で設定を変えても変えない（**前提**。spec「Undo close grace period setting」）。
- 今の `Delete` の中身は、内部の `remove(id)`（覚えない）にする。`handleExit` の自動で閉じる経路は `remove` を呼ぶ（spec「Which closes are remembered」）。`Restart` は今のまま、古いセッションを覚えない。
- `handleExit` は、隠したセッションのシェルが終わったときに、最近閉じたタブへ移す（D4）。このときは `onExit`・`onChange` を呼ばない（一覧は変わらず、`state` も送らない）。

### D4. 猶予のタイマーと、最近閉じたタブへの移動

- 隠すときに `time.AfterFunc(grace, func() { m.expire(id) })` を張る。
- 「隠した状態から出る」移り変わり（締め切り、シェルの終了、戻す、デーモンの停止）は、すべて `m.mu` の中で `hidden` から ID を消した者だけが進める。後から来た者は何もしない。これで、締め切りと戻すのが同時に起きても、二重に閉じたり、閉じたセッションを戻したりしない。
- 最近閉じたタブへ移すときの順序:
  1. `m.mu` の中で `hidden` と `sessions` から外す。
  2. 項目を作る: cwd・メモ・ミュートは `s.Info()`、エージェントは `AgentSnapshot`、再開レコードは F2 のレコード（D7）。**検出器を落とす前に**取る（`dropDetector` の後は `AgentSnapshot` が無い）。
  3. `dropDetector`、`s.Close()`（シェルに `SIGHUP`。最大 3 秒待つので、ロックの外で、タイマーのゴルーチンの上で行う）。
  4. 最近閉じたタブに足す。
- すでに終了したタブを閉じたときは、検出器はシェルの終了のときに落ちているので、エージェントは空になる（**前提**。終了済みのタブを戻すと、cwd とメモだけのシェルになる。spec「Recently closed list」の「the agent ID detected for it at that moment」）。

### D5. 最近閉じたタブ（新規 `internal/session/closed.go`）

- 項目: 元のセッション ID、cwd、メモ、通知のミュート、閉じたときの位置、エージェント ID、再開レコード（F2 があれば）、閉じた時刻（`DELETE` を受けた時刻）。
  - 通知のミュートは指示書の一覧に無いが、`Restart` がメモとミュートを引き継ぐのに合わせて覚える（**前提**）。
  - 位置は、閉じたときの `order` の添字。戻すときは `min(位置, 今のタブの数)` に入れる。
- 上限は 10 件。11 件目を足すときは、閉じた時刻の最も古い項目を捨てる。隠したセッションは数えない（猶予の長さで自然に限られるため。**前提**）。
- メモリだけに持つ。`restore.json` にも、ほかのファイルにも書かない（再開レコードには会話の ID やフラグが入るため）。

### D6. 戻す（`Manager.ReopenClosed`）

- 隠したセッションと最近閉じたタブの両方から、閉じた時刻が最も新しいものを選ぶ。どちらも無ければ `ErrNothingToReopen`（API は `404`）。
- 隠したセッション: タイマーを止め、`hidden` から外し、閉じたときの位置（`min(位置, len(order))`）に ID を入れて `reindexLocked`、`onChange`。同じ `*Session` を返す。
- 最近閉じたタブ: `CreateRestored(cwd, memo)`（cwd が無ければホーム）→ ミュートを `Patch` → 位置へ移す → コマンドを決めて `SendWhenReady`。項目は一覧から消す。
  - 位置へ移す処理は、`Restart` の「新しいセッションを古い位置へ移す」部分と同じなので、共通の関数（例: `moveToLocked(id, pos)`）に切り出し、`Restart` もそれを使う。
- コマンドの決め方（spec「Reopening from the recently closed list」）:
  1. 再開レコードがあり、F2 が復元のときに行う信頼ルールの再確認を通れば、F2 の復元と同じクォートで組み立て、改行を付けて送る（実行する）。
  2. そうでなければ `restore.ResolveCommand(agent, cfg.Restore.Commands)` が通れば、改行を付けずに送る（置くだけ）。
  3. どちらでもなければ何も送らない。cwd が無くてホームで開いたときも何も送らない（再開コマンドはディレクトリで会話を選ぶので、別の場所では別の会話を開くため。**前提**）。
  - `restore.enabled` は見ない。復元を切っていても、利用者が明示した戻しは働く（**前提**）。
  - `internal/session` から `internal/restore` を import する。`restore` は `config` しか import していないので循環しない。代わりの案: コマンドの決定を `cmd/webtabinal` から関数で渡す → 起動の配線が増えるだけで利点が無い。採らない。
- 「同じエージェントとディレクトリの 2 本目以降は置くだけ」（session-restore）は当てはめない。戻すのは 1 件ずつで、レコードの無いときは常に置くだけなので、二重に同じ会話を開くことが無い。

### D7. F2（`add-precise-agent-resume`）との関係

- F2 の再開レコードは、`Session` か `Manager` が ID ごとに持つ（F2 の design で決まる）。この change は、項目を作るとき（D4 の 2）にそれを写し、戻すとき（D6）に F2 の「復元のときの再確認とクォート」の関数を使う。`GET /api/sessions/closed` の `resumable` は、写したレコードの有無で決め、中身は出さない。
- 隠したセッションへの報告: F2 の `PUT /api/sessions/{id}/resume` と OSC 7577 は、隠したセッションのレコードも更新・消去できなければならない（spec「Hidden sessions keep running」）。F2 の proposal では、存在しないセッションへの `PUT` は `204` で捨てるので、F2 の実装がセッションを公開の `Get` で引くと、隠れている間の `/clear` などが失われる。F2 の実装は `Manager` の内部の引き方（D1 の `lookup`）を使うこと（**前提**。F2 の tasks と突き合わせる）。
- 実装の順序:
  - F2 が先に入っているとき: 上のとおり使う。
  - この change が先に入るとき: 項目の再開レコードの欄は作らず、`resumable` は常に `false`、戻すときは 2 か 3 だけになる。F2 を入れるときに、F2 の tasks で「項目への写し」「戻すときの 1」「隠したセッションへの報告」を足す。この change の tasks では、F2 の有無で分岐する箇所を明記する。
- いずれの場合も、spec の文言は F2 の有無で変わらない（レコードが無ければ、要件の 2 と 3 だけが当てはまる）。

### D8. API（`internal/server/api.go`、`server.go`）

| メソッドとパス | 応答 |
|---|---|
| `DELETE /api/sessions/{id}` | 今と同じ（成功は `204`、知らない ID と隠した ID は今の「not found」の応答） |
| `POST /api/sessions/reopen-closed` | `200` と `SessionInfo`（`manager.SessionInfo`）。戻すものが無ければ `404` |
| `GET /api/sessions/closed` | `200` と `{"closed": [{"id","cwd","memo","agent","closed_at","hidden","resumable"}]}`。新しい順 |

- ルートは `server.go` の `routes` に足す。Go 1.22 の `ServeMux` では、`POST /api/sessions/reopen-closed` と `POST /api/sessions/{id}/duplicate`、`GET /api/sessions/closed` と `GET /api/sessions/{id}/state-snapshot` は段の数が違うので衝突しない。`PATCH /api/sessions/{id}` とはメソッドが違う。セッション ID は UUID（`uuid.NewString()`）なので、`closed`・`reopen-closed` と重ならない。
- 戻したときの状態コードは、新しいタブを作ったときも `200` にそろえる（アプリは本文だけを使う。**前提**）。
- `closed_at` は RFC 3339（UTC）。`agent` は空文字を許す。`hidden` の項目の `cwd` は、隠れている間に変わった最新の値。

### D9. 版ずれ（指示書 §1.2）

| アプリ | デーモン | 動き |
|---|---|---|
| 新 | 新 | `hello` に `undo_close` があり、メニューが使える |
| 新 | 旧 | `caps` に `undo_close` が無いので、メニューは無効。`DELETE` は今までどおりすぐ閉じる |
| 旧 | 新 | `DELETE` は隠す動きになる。古いアプリにはメニューが無く、閉じたタブは猶予の間だけ裏で動き続けてから閉じる（ポートもその間は使われる）。応答は同じなので、古いアプリの動きは壊れない。**受け入れる**（README に書く） |
| CLI・`curl` | 新 | `DELETE` の後に `POST /api/sessions/reopen-closed` で戻せる |

- `undo_close` は、`grace_seconds` が `0` でも載せる（2 段目から戻せるため。`add-capabilities-handshake` の design D4 で、この change に委ねられた判断）。設定で外れることは無いので、`hello` の送り直しは要らない。

### D10. 設定（`internal/config/config.go`）

- `UndoCloseConfig{GraceSeconds int \`json:"grace_seconds"\`}` を `Config.UndoClose`（`json:"undo_close"`）として足し、`Defaults()` で `10` にする。
- `validate` に `undo_close.grace_seconds must be between 0 and 300` を足す（`PATCH /api/config` は `400`）。上限の 300 秒は指示書に無い（**前提**。猶予の間はプロセスとポートが残るので、長すぎる値を拒む）。
- 読み込みのときは `validate` を通らないので、`applyDefaults` で範囲の外の値を `0`・`300` に丸める（**前提**。負の値は「猶予なし」の意図とみなす）。
- アプリの設定画面には出さない。`ConfigPatch` は部分的な更新なので、Swift の `TabSettings`・`ConfigStore` は変えなくてよい。

### D11. アプリ（Swift）

- `RESTClient`: `reopenClosedSession() async throws -> SessionInfo`（`POST /api/sessions/reopen-closed`）。`SessionAPI` プロトコルにも足し、テストのモックで差し替えられるようにする。
- `SessionCoordinator.reopenClosedSession()`: `runActivating` と同じく、返ってきたセッションを一覧に入った時点でアクティブにする。`RESTError.status == 404` のときは、エラーではなく「戻せる閉じたタブはありません」を `onTransientMessage` で出す（文言は実装で決める）。`caps` に `undo_close` が無ければ何も送らない。
- `TabShellController.reopenClosedTab()` と `canReopenClosedTab`: `caps` に `undo_close` があり、メモの編集シートと確認のシートが開いていない（既存の `isModalOpen` が偽）ときだけ真。戻したら端末にフォーカスを移す。
- `AppDelegate`: `AppMenu.makeFileItem()` に「閉じたタブを開く」（`keyEquivalent: "t"`、`[.command, .shift]`、`TabMenuActions.reopenClosedTab(_:)`）を足し、`validateMenuItem` で `shell?.canReopenClosedTab ?? false` を返す（起動中・起動失敗の画面では `shell` が無いので無効）。メニューの有効・無効は開くたびに `validateMenuItem` で決まるので、`caps` の変化の通知は要らない。
- 戻せるものが無いかどうかは、メニューを開いた時点では分からない（`validateMenuItem` は同期で、デーモンに問い合わせられない）。そのため、`undo_close` があれば有効にし、`404` のときにメッセージを出す（**前提**）。
- 最後のタブを閉じて終了した後の起動は、今の bootstrap（一覧が空なら新しいタブを作る）のままにする。隠したセッションは一覧に出ないので、自動で戻ることは無い（tab-operations「Behavior when the last tab closes」）。

### D12. デーモンの停止

- 隠したセッションは `sessions` に残っているので、`mgr.Close` が見えるセッションと一緒に閉じる。`Close` の最初でタイマーをすべて止め、`hidden` を空にする（停止中に締め切りが来ても、最近閉じたタブへ移さない）。最近閉じたタブはメモリと一緒に消える（**前提**。指示書に記述なし）。
- 停止のときの最終のスナップショット（`recorder.Stop`）は `List` を見るので、隠したセッションは入らない。閉じたばかりのタブがデーモンの再起動で戻ってくることは無い（利用者が閉じたため）。

### D13. 同梱のデーモンの作法（指示書 §1.1）

- 新しいファイル（`internal/session/closed.go`、そのテスト、`internal/server/undo_close_test.go` など）の先頭に、`ws_binary.go` と同じく `// Tabghostty:` で始まるコメントで、出どころ（この change と spec の要件名）を書く。
- `daemon/UPSTREAM.md`「Tabghostty で加えた変更」の「追加したファイル」「変更したファイル」に、ファイルごとに追記する（`session/manager.go` の `Delete` の意味の変化と `handleExit` の分岐は、取り込み直しで当て直しを忘れやすいので、要点を書く）。
- モジュールのパスと `cmd/webtabinal/` の構成は変えない。

## Risks / Trade-offs

- [開発サーバーなどを止めるつもりで閉じても、猶予の間はポートを使い続ける] → README の「タブ」に書き、`undo_close.grace_seconds: 0` を案内する。すぐに作り直すと「ポートが使用中」になりうることも書く。
- [隠したセッションのリングバッファ（既定 5 MiB）がメモリに残る] → 猶予の長さ（既定 10 秒、最大 300 秒）で自然に限られる。短い時間に大量に閉じる使い方は想定しない。
- [古いアプリと新しいデーモンの組み合わせで、閉じたタブが見えないまま動き続ける] → 猶予が過ぎれば今までどおり閉じる。応答は同じなので壊れない（D9）。
- [締め切りと戻す、シェルの終了と締め切りが同時に起きる] → D4 の「`hidden` から消した者だけが進める」で 1 回にする。`-race` 付きのテストで、同時に呼ぶ場合を確かめる。
- [`s.Close()` が最大 3 秒ブロックする] → タイマーのゴルーチンの上で、ロックの外で行う。`DELETE` の応答は、猶予があれば待たない（今より速くなる）。
- [F2 の実装が隠したセッションを公開の `Get` で引くと、隠れている間のレコードの更新が失われる] → D7 のとおり、F2 の tasks と突き合わせる。
- [戻したタブで、置いたコマンドを利用者が気づかずに残す] → 実行はしないので害は無い。復元の「置くだけ」と同じ動き。
- [キーボードのプレフィックスに `shift+meta+t` を設定すると、メニューが先に取るので和音にならない] → 今の Command-Shift-G などと同じ既存の制約。予約の一覧への追加は Open Questions。

## Migration Plan

- 移行は不要。設定のキーは、無ければ既定値（10 秒）になる。最近閉じたタブはメモリだけなので、保存の形式は変わらない。
- 元に戻すときは、この change のコミットを戻す。古いデーモンは `undo_close` のキーを無視する（`PATCH /api/config` で保存し直すと、キーは消える）。新しいアプリは `caps` に `undo_close` が無いので、メニューを無効にする。

## Open Questions

- キーボードのプレフィックスの予約（keyboard-shortcuts「Key binding notation and validation」の `meta+1`…`meta+9`、`meta+n` など）に `shift+meta+t` を足すか。`add-attention-switcher` が同じ要件を MODIFIED にしているので、足すならその archive の後に別の change で行う。
- アプリに「最近閉じたタブ」のサブメニュー（`GET /api/sessions/closed` の一覧から選ぶ）を足すか。使われ方を見てから決める。
