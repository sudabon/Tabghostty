# Tasks

> 対象の spec: undo-close-tab（新規）、tab-operations「Close a tab」「Behavior when the last tab closes」（MODIFIED）、keyboard-shortcuts「Reopen closed tab shortcut」（ADDED）。方針は design D1〜D13。`add-capabilities-handshake`（`capabilities.go`、`hello`、`SessionStore.capabilities`）と `restore-snapshot-v2`（`session-restore`）を先に入れること。`add-precise-agent-resume`（F2）の有無で分岐する箇所は、各タスクに書いてある（design D7）。
> デーモンの作法（指示書 §1.1）: `daemon/` を変えたら `daemon/UPSTREAM.md` の「Tabghostty で加えた変更」の表に、ファイルごとに追記する。新しいファイルの先頭には、`ws_binary.go` と同じく `// Tabghostty:` で始まるコメントで、出どころ（この change と spec の要件名）を書く。モジュールのパスと `cmd/webtabinal/` の構成は変えない。

## 1. 前提の確認

- [x] 1.1 `daemon/internal/server/capabilities.go` と `Sources/DaemonClient/SessionStore.swift` の `capabilities` があり、`hello` が最初のフレームとして届くこと（`cd daemon && go test ./internal/server -run Capabilit`）を確かめる。無ければ `add-capabilities-handshake` を先に入れる
- [x] 1.2 F2 が入っているか（`daemon/internal/resume/` と `PUT /api/sessions/{id}/resume` の有無）を確かめ、design D7 のどちらの順序で進めるかを、このファイルの 6 の見出しの下に 1 行で書き残す

## 2. 設定（`internal/config`）

- [x] 2.1 `config.go` に `UndoCloseConfig{GraceSeconds}`（`undo_close.grace_seconds`）を足し、`Defaults()` で `10`、`validate` で 0〜300 の外を拒否、`applyDefaults` で読み込んだ値を 0〜300 に丸める（design D10）。`config_test.go` に、キーの無い設定ファイルで `10`、明示した `0` が `LoadOrCreate` と `Patch` の後も残る、ファイルの `-1`・`301` が `0`・`300` になる、`PATCH` の `301` と `-1` がエラーになり値が変わらない、を書く。`cd daemon && go test ./internal/config` が通ることを確かめる

## 3. セッションを隠す・覚える・戻す（`internal/session`）

- [x] 3.1 新規 `closed.go`（先頭に `// Tabghostty:`）に、最近閉じたタブの一覧（項目: 元の ID、cwd、メモ、ミュート、位置、エージェント、閉じた時刻、F2 があれば再開レコード）を作る（design D5）。`closed_test.go` に、新しい順で返る、11 件目で閉じた時刻の最も古い項目が落ちる、取り出した項目が一覧から消える、を書く。`cd daemon && go test ./internal/session -run Closed` が通ることを確かめる
- [x] 3.2 `manager.go` に `hidden` を足し、公開の `Get`・`List` から隠したセッションを外し、内部の引き方を足す（design D1）。今の `Delete` の中身を内部の `remove` に移し、`handleExit` の自動で閉じる経路を `remove` にする。公開の `Delete` は、猶予があり終了していなければ隠し（`order` から外して詰める、`onChange`、新しいフック `onHide`）、締め切りのタイマーを張る（design D3）。`manager_undo_test.go`（新規）に、隠したセッションが `List`・`Get` に出ない、シェルのプロセスが生きている（`kill -0`）、隠した ID を含む `Reorder` が拒否される、隠した ID の 2 回目の `Delete` が「not found」になる、`close_tab_on_clean_exit` で閉じたタブと `Restart` で置き換えたタブが一覧（3.1）に入らない、を書く。既存の `manager_test.go`（`TestHandleExit*`、`TestRestart*`）も通ることを、`cd daemon && go test -race ./internal/session` で確かめる
- [x] 3.3 締め切りとシェルの終了で、最近閉じたタブへ移す処理を入れる（design D4。`hidden` から消した者だけが進める、検出器を落とす前に項目を作る、`s.Close()` はロックの外）。テスト: `grace_seconds: 1` で閉じたシェル（`trap 'echo hup > $F' HUP` を仕込む）に、2 秒以内に SIGHUP が届いて終わり、一覧に `hidden: false` で入る。猶予の間にシェルが `exit` したら、締め切りを待たずに一覧へ移る。締め切りと戻す操作を同時に 100 回呼んでも、二重に閉じず、パニックせず、どちらか一方の結果になる（`-race`）。`cd daemon && go test -race ./internal/session` が通ることを確かめる
- [x] 3.4 終了済みのタブと `grace_seconds: 0` の `Delete` で、すぐに終わらせて一覧に入れる。テスト: `grace_seconds: 0` で閉じると、今までどおりその場で SIGHUP が届き（`Delete` が戻った時点でプロセスが終わっている）、一覧に `hidden: false` で入る。終了済みのタブを閉じると、エージェントが空の項目になる。`go test -race ./internal/session` が通ることを確かめる
- [x] 3.5 `ReopenClosed` を作る（design D6）。`Restart` の位置の移動を共通の関数に切り出して、両方から使う。テスト:
  - 猶予の中で戻すと、同じ ID・同じ `*Session`・同じシェルの PID で、閉じたときの位置に戻る（A・B・C の B を閉じて戻すと A・B・C）。隠れていた間に出力した `during` が、`Ring.Bytes()` に `before` とともに入っている
  - B、C の順に閉じて 2 回戻すと、C、B の順に戻る。何も無ければ `ErrNothingToReopen` で、一覧は変わらない
  - 2 段目から戻すと、新しい ID で、cwd・メモ・ミュート・位置が項目どおりになる（項目は 3.1 の一覧に直接入れて作る）
  - エージェントが `claude` で再開レコードが無い項目は、入力行に `claude --continue` が改行なしで届く（`SendWhenReady` の書き込みを差し替えて確かめる）。`restore.commands` で `claude` を空にした項目と、エージェントの無い項目は、何も届かない。cwd を消した項目はホームで開き、何も届かない。`restore.enabled: false` でも同じ動きになる
  - 既存の `TestRestart*` が通る
  `cd daemon && go test -race ./internal/session` が通ることを確かめる
- [x] 3.6 `Manager.Close` で、タイマーを止めて `hidden` を空にし、隠したセッションも閉じる（design D12）。テスト: 隠したセッションがある状態で `Close` すると、そのシェルも終わり、`Close` の後に締め切りの処理が走らない。`go test -race ./internal/session` が通ることを確かめる

## 4. フレーム・通知・API（`internal/server`）

- [x] 4.1 `ws.go` に、`onHide` でクライアントの `attach`・`replaying`・`pending`・`binary` からその ID を消す処理と、`broadcastStateFromEvent`・`broadcastAgentState` の可視性の確認を足す。`onAgentSnapshot` は `lastAgent` を更新してから、隠したセッションの放送と通知をやめる（design D2）。`undo_close_test.go`（新規、先頭に `// Tabghostty:`）に、隠した後に `attach` していたクライアントへ `output` が届かない、隠したセッションへの `attach`・`input`・`resize` が無視される、隠したセッションの OSC 9 で `notify` が出ない、`POST /api/sessions/{id}/notify` が `204` で `notify` を出さない、隠れている間に `blocked` になり `blocked` のまま戻しても `notify` が出ず `sessions` の `agent_state` が `blocked`、を書く。既存の `notify_*_test.go` と `server_test.go` も通ることを、`cd daemon && go test -race ./internal/server` で確かめる
- [x] 4.2 `api.go`・`server.go` に `POST /api/sessions/reopen-closed` と `GET /api/sessions/closed` を足し、`DELETE` は公開の `Delete` を呼ぶ（design D8）。`capabilities.go` の一覧に `undo_close`（常に出す）を足す。テスト: `DELETE` が今までどおり `204`、戻すと `200` で同じ `id` の `SessionInfo`、無ければ `404`、`GET /api/sessions/closed` が新しい順で `hidden`・`resumable`・`closed_at` を持ち、本文に再開レコードの `argv` が含まれない、トークン無しで `401`、`hello` と `GET /api/capabilities` に `undo_close` があり `grace_seconds: 0` でも残る。C1 の `capabilities_test.go`（値の形、重複無し、昇順）も通ることを、`cd daemon && go test ./internal/server` で確かめる

## 5. 復元の記録（`cmd/webtabinal`）

- [x] 5.1 `restore.go` のコードは変えず（design D1）、テストを足す: `restore_live_test.go` と同じ作りで、隠したセッションが `observedFrom(mgr.List())` に入らない、隠した直後の `Tick` でスナップショットから項目が消える、隠したセッションがある状態で `recorder.Stop` → `mgr.Close` の順に止めると、最終のスナップショットに入らず、プロセスが終わり、次の `runRestore` でタブが作られない。`cd daemon && go test ./cmd/webtabinal` が通ることを確かめる

## 6. F2（`add-precise-agent-resume`）とのつなぎ

F2 は入っている（`daemon/internal/resume/` と `PUT /api/sessions/{id}/resume` があり、`2026-12-09-add-precise-agent-resume` は archive 済み）。6.1 を行い、6.2 は対象外。

- [x] 6.1 F2 が入っているとき: 3.3・3.4 の項目に再開レコードを写し、`GET /api/sessions/closed` の `resumable` に出し、3.5 の戻しに「信頼ルールの再確認を通ったレコードを実行する」を足す（design D6 の 1）。F2 の `PUT /api/sessions/{id}/resume` と OSC 7577 の受け付けが、隠したセッションを内部の引き方で見つけるようにする（design D7）。テスト: 再開レコードのある項目を戻すと、F2 のクォートで組み立てたコマンドが改行付きで届く。信頼ルールから外した後に戻すと、`claude --continue` を置くだけになる。隠れている間の `PUT .../resume` でレコードが更新され、締め切りの後に戻すと新しいレコードで再開する。`cd daemon && go test -race ./...` が通ることを確かめる
- [x] 6.2 （対象外: F2 は入っているので 6.1 を行った。上の記録を参照）F2 がまだ入っていないとき: 項目に再開レコードの欄を作らず、`resumable` は常に `false` にする。F2 の `tasks.md` に、6.1 の内容（項目への写し、戻すときの実行、隠したセッションへの報告）を追記したことを確かめる

## 7. アプリ（Swift）

- [x] 7.1 `RESTClient.swift` に `reopenClosedSession()`（`POST /api/sessions/reopen-closed`、`SessionInfo` を返す）を足し、`SessionAPI` プロトコルにも足す。`Tests/DaemonClientTests` に、メソッドとパス、本文の読み取り、`404` で `RESTError.status` が `404` になる、を書く
- [x] 7.2 `SessionCoordinator.swift` に `reopenClosedSession()` を足す（design D11。返ったセッションを一覧に入った時点でアクティブにする、`404` は「戻せる閉じたタブはありません」のメッセージ、`caps` に `undo_close` が無ければ送らない）。`MockDaemon` のテストで、戻したタブが `sessions` の後にアクティブになる、`404` でアクティブが変わらずメッセージが出る、`hello` の無いデーモンでは要求を送らない、を確かめる
- [x] 7.3 `TabShellController.swift` に `reopenClosedTab()` と `canReopenClosedTab`（`undo_close` があり `isModalOpen` が偽）を、`AppDelegate.swift` の `AppMenu.makeFileItem()` に「閉じたタブを開く」（Command-Shift-T）と `validateMenuItem` の分岐を足す。`Tests/TabghosttyAppTests/AppMenuTests.swift` に、File メニューに項目があり、キーが `t` と Command・Shift、`shell` が無いと無効、を書く。`Tests/ShellTests/TabOperationsTests.swift` に、`caps` が空なら無効、`undo_close` があれば有効、メモの編集シートを開いていると無効、`quit_when_no_tabs` が `false` で空の画面から戻すと空の画面が消える、を書く
- [x] 7.4 `make test` がすべて通ることを確かめる

## 8. 記録と説明

- [x] 8.1 `daemon/UPSTREAM.md` の「追加したファイル」に `internal/session/closed.go`・`closed_test.go`・`manager_undo_test.go`、`internal/server/undo_close_test.go` を、「変更したファイル」に `session/manager.go`（`Delete` が隠す動きになったこと、`remove` と `handleExit` の分岐、`Get`・`List` が隠したセッションを外すこと）、`server/ws.go`・`api.go`・`server.go`・`capabilities.go`、`config/config.go`、`cmd/webtabinal` のテストと、変更の要点を足す。`grep -L '^// Tabghostty:'` で、新しい Go のファイルすべてに先頭のコメントがあることを確かめる
- [x] 8.2 README の「タブ」に、閉じたタブを戻せること（10 秒以内なら作業中のまま、それ以降は 10 件まで新しいタブとして。デーモンを止めると消える）、猶予の間はプロセスが動き続けてポートを使い続けること、気になるなら設定ファイルで `undo_close.grace_seconds: 0` にすること、古いアプリと新しいデーモンの組み合わせでは閉じたタブが猶予の間だけ裏で動くこと、を書く。「キーボードショートカット」の表に Command-Shift-T を足す。README の記述と `config.go` の既定値・範囲が一致することを確かめる

## 9. 版ずれの確認（指示書 §1.2）

- [x] 9.1 新しいアプリ＋古いデーモン（前の版のデーモンを起動）で、「閉じたタブを開く」が無効で、Command-Shift-T で何も起きず、タブを閉じると今までどおりすぐにプロセスが終わることを確かめる
- [x] 9.2 古いアプリ（前の版の `.app`）＋新しいデーモンで、タブを閉じるとサイドバーから消え（`DELETE` の応答は同じでエラーが出ない）、猶予の間はプロセスが生きていて、10 秒後に終わることを確かめる。猶予の間に `curl -X POST -H "Authorization: Bearer <token>" http://127.0.0.1:8643/api/sessions/reopen-closed` で戻せることも確かめる（古いアプリから戻す手段が無いことは、受け入れる動きとして README に書いてあること）

## 10. 完了の確認（指示書 F7.4・F7.5）

- [x] 10.1 `make daemon-test` と `make test` がすべて通ることを確かめる（F7.4 のテスト: 猶予の中で戻すと同じ ID・同じ PTY で隠れていた間の出力も見える〔3.5〕、猶予を過ぎると SIGHUP が届き 2 段目に移る〔3.3〕、2 段目から戻すとレコードがあれば自動で再開し無ければ置くだけ〔3.5・6.1〕、隠したセッションで通知が出ず記録されない〔4.1・5.1〕、`grace_seconds: 0` で今までどおりすぐ閉じる〔3.4〕）
- [x] 10.2 `make install` の後、デーモンも起動し直し（要手動確認。作業の区切りで行う）、Claude Code のタブで 1 ターン動かしている最中に、右クリック →「閉じる」→ 確認で閉じる。10 秒以内に Command-Shift-T を押し、同じタブが元の位置に戻ってアクティブになり、Claude Code が作業中のまま、隠れていた間の出力も見えることを確かめる。隠れている間に通知が出ず、`~/Library/Application Support/Tabghostty/restore.json` にそのタブが無いことも確かめる
- [x] 10.3 Claude Code のタブを閉じて 10 秒以上待ち、Command-Shift-T を押す。新しいタブが同じディレクトリ・同じメモで元の位置に開き、F2 のフックを入れていれば同じ会話が自動で再開する（`claude --resume <id>` が走る）こと、入れていなければ入力行に `claude --continue` が置かれるだけで、Enter で同じディレクトリの会話に戻ることを確かめる（指示書 F7.5）
- [x] 10.4 設定ファイルで `undo_close.grace_seconds: 0` にし、`npm run dev` などポートを使うタブを閉じると、その場でプロセスが終わってポートが空く（`lsof -i :<port>` で確かめる）こと、Command-Shift-T では新しいタブとして戻ることを確かめる。確かめた後、既定値に戻す
