# Proposal: 閉じたタブを戻す（猶予の間の非表示と、最近閉じたタブ）

## Why

今は、タブを閉じると `DELETE /api/sessions/{id}` がすぐに PTY を閉じ、シェルとその中のプロセスに SIGHUP が届く。Claude Code などのエージェントが作業している最中のタブを誤って閉じると、プロセスも画面も失われ、同じ会話に戻る手段は、同じディレクトリで `claude --continue` などを打ち直すことしか無い（それも、同じディレクトリの別の会話を開くことがある）。Rex は閉じたタブを戻せる（Undo Close）。Tabghostty でも、閉じてすぐなら作業中のまま、時間が経っても同じ場所と会話に戻せるようにする。

`add-capabilities-handshake` で、アプリがデーモンの対応を知る仕組み（`hello` の `caps`）ができたので、古いデーモンにつながったときにメニューを無効にできるようになった。

## What Changes

- **猶予の間は隠す（1 段目、デーモン）**
  - 利用者がタブを閉じても、新しい設定 `undo_close.grace_seconds`（既定 10 秒、`0` で猶予なし）の間は PTY を閉じず、セッションを隠す。猶予の間に戻すと、同じ ID・同じ PTY のまま、プロセスも画面も戻る。
  - 隠したセッションは、`GET /api/sessions` の一覧と `sessions` フレームに出さない。出力はリングバッファと画面モデルに流し続ける（戻したとき、隠れていた間の出力も見える）。状態の検出は続けるが、通知（`notify` フレーム）は出さない。復元の記録係は記録しない。
  - 猶予が過ぎたら PTY を閉じ（SIGHUP）、2 段目に移す。猶予の間にシェルが終わったときも 2 段目に移す。
- **最近閉じたタブ（2 段目、デーモン）**
  - 閉じたタブの cwd・メモ・位置・エージェント・再開レコード（`add-precise-agent-resume` の `agent-resume`）と通知のミュートを、最大 10 件、メモリの中だけに覚える（ディスクには書かない。デーモンを止めると消える）。
  - 2 段目から戻すときは新しいタブを作る。再開レコードがあれば、その会話を自動で再開する。無ければ、エージェントの再開コマンド（`session-restore` の解決の規則）を入力行に置くだけにし、実行しない（別の会話を開くおそれがあるため）。
  - 終了済みのタブを閉じたときは、猶予を経ずに 2 段目だけに入れる。`grace_seconds: 0` のときも、すぐに閉じて 2 段目に入れる。
- **対象**: 利用者が閉じたタブだけ。`close_tab_on_clean_exit` で自動的に閉じたタブは、どちらの段にも入れない。`confirm_close_running` の確認は今のまま（確認してから隠す）。
- **API**
  - `DELETE /api/sessions/{id}`: 隠す動き（または 2 段目に入れる動き）に変わる。応答は今と同じ（`204`）。
  - `POST /api/sessions/reopen-closed`（新規）: 最も新しく閉じた 1 件を戻し、`SessionInfo` を返す。猶予の間なら同じ ID。
  - `GET /api/sessions/closed`（新規）: 戻せるタブの一覧。再開レコードの中身は出さない。
  - `hello` と `GET /api/capabilities` の `caps` に `undo_close` を載せる（`grace_seconds` が `0` でも、2 段目から戻せるので載せる）。
- **アプリ（Swift）**
  - File メニューに「閉じたタブを開く」（Command-Shift-T）を足す。戻したタブを選ぶ。`caps` に `undo_close` が無い接続では、項目を無効にする。
  - 最後のタブを閉じてアプリが終わった（`quit_when_no_tabs`）後に起動し直しても、猶予の間のタブを自動では戻さない。メニューから戻せる。
- **副作用**: 開発サーバーなどを止めるつもりで閉じても、猶予の間はプロセスが動き続け、ポートを使い続ける。README に書き、気になる人には `grace_seconds: 0` を案内する。

利用者から見た変更: 誤って閉じたタブを Command-Shift-T で戻せる。10 秒以内なら作業中のまま、それ以降でも（10 件まで、デーモンを止めるまで）同じ場所に戻り、再開レコードがあれば同じ会話に戻る。閉じたタブのプロセスは、既定で 10 秒間は終わらない。

## Capabilities

### New Capabilities

- `undo-close-tab`: 利用者が閉じたタブの猶予（隠したセッションの扱い: 一覧・フレーム・通知・記録・状態の検出・入出力）、猶予の終わりとシェルの終了での 2 段目への移動、最近閉じたタブ（覚える項目・上限・メモリだけ）、戻す動き（猶予の間は同じ ID と PTY、2 段目は新しいタブと再開・置くだけ）、対象外（自動で閉じたタブ）、`undo_close.grace_seconds`、3 つの API、`undo_close` の機能の宣言、アプリの「閉じたタブを開く」の動き。

### Modified Capabilities

- `tab-operations`:「Close a tab」を変える（閉じたタブは、デーモンが対応していれば戻せること。確認の後に閉じること）。「Behavior when the last tab closes」を変える（終了した後の起動では、猶予の間のタブを自動で戻さず、メニューから戻せること）。
- `keyboard-shortcuts`: 要件「Reopen closed tab shortcut」を足す（File メニューの「閉じたタブを開く」、Command-Shift-T、`undo_close` が無ければ無効）。「Command shortcuts」は変えない（ADDED）。
（`session-restore`〔`restore-snapshot-v2` が作る〕は変えない。隠したセッションを記録しないことは、`undo-close-tab` の要件の中で定める。記録係は `List` を見ているので、隠したセッションは自然に外れる。）

## Impact

- デーモン（`daemon/`）
  - `internal/session/manager.go`（隠す・戻す・最近閉じたタブ・猶予のタイマー、`List`・`Get` から隠したセッションを外す、`handleExit` の分岐）と、新規 `internal/session/closed.go`（最近閉じたタブの一覧）
  - `internal/server/api.go`、`server.go`（3 つの API）、`ws.go`（隠したセッションのフレームと通知の抑止）、`capabilities.go`（`undo_close`）
  - `cmd/webtabinal/restore.go`（隠したセッションを記録しないことのテスト。実装は `List` に従う）
  - `internal/config/config.go`（`undo_close.grace_seconds`）
  - `daemon/UPSTREAM.md`
- アプリ（Swift）
  - `Sources/DaemonClient/RESTClient.swift`（`reopenClosedSession()`）、`SessionCoordinator.swift`
  - `Sources/Shell/TabShellController.swift`、`Sources/TabghosttyApp/AppDelegate.swift`（File メニューと有効・無効）
- README（タブ、キーボードショートカット、設定ファイルだけで変える `undo_close.grace_seconds`、ポートの副作用）
- API の互換性: 新しいルートを 2 つ足す。`DELETE /api/sessions/{id}` の応答は変えないが、意味が「すぐ閉じる」から「隠す」に変わる。古いアプリと新しいデーモンの組み合わせでは、閉じたタブが猶予の間だけ裏で動き続ける（戻す手段は古いアプリには無い）。これは受け入れる（design D9）。
- 依存: `add-capabilities-handshake`（`hello` と `caps`）。`restore-snapshot-v2`（`session-restore` の「Resume command resolution」と記録係）。`add-precise-agent-resume`（`agent-resume` の再開レコード）が無い間は、2 段目からの自動の再開は起きず、コマンドを置くだけになる。**archive after add-capabilities-handshake (and add-precise-agent-resume for auto-resume)**。`restore-snapshot-v2` も先に archive すること。
- 共有する要件: `tab-operations` の 2 つの要件は MODIFIED で全文を写している。今のところ、ほかの change はこの 2 つに触れていないが、archive の直前に、最新の main の spec に合わせて delta を当て直す。`keyboard-shortcuts` は ADDED だけにし、`add-attention-switcher` が触れる要件とは衝突させない。
- 移行は不要。設定のキーは、無ければ既定値（10 秒）になる。
