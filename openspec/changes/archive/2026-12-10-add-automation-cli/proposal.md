# Proposal: 自動化 CLI とイベントストリームで、エージェントやスクリプトがほかのタブを操作できるようにする

## Why

Claude Code などのエージェントは、開発サーバーやテストを別の端末で動かし、その出力を読んで判断したいことが多い。今の Tabghostty では、エージェントがタブを作る・入力を送る・画面を読む・終わるのを待つ手段が無い。そのため、開発サーバーをエージェント自身のタブの中でバックグラウンドに起動し、ログが見えないまま進めるか、利用者が手でタブを開いてコマンドを打つしかない。Rex（Superlogical）は `rex new` / `send` / `capture` / `wait` / `events` と、エージェントに使い方を教えるスキル（`rex skill setup`）でこれを解いている。

デーモンはすでに、`notify` のために `config.json` のトークンで認証した loopback の API を CLI から呼んでおり、`add-capabilities-handshake` で対応機能を CLI に知らせる土台（`GET /api/capabilities`）もできた。この上に、同じ信頼の範囲のままで、タブを操作する CLI と API を足す。

## What Changes

- **自動化の CLI**（`tabghostty-daemon` のサブコマンド）
  - `ls`（一覧）、`new [-- CMD...]`（タブを作り、プロンプトが出てから CMD を打つ）、`send`（文字列・標準入力・小さなキーの表）、`capture`（画面とスクロールバック、`text` / `vt`）、`wait`（コマンドの終了、エージェントの状態、タブの終了を待つ）、`events`（イベントを流し続ける）、`focus`（アプリでそのタブを選ぶ）。
  - TARGET は `self` → 完全な ID → ID の前方一致 → メモ（大文字と小文字を区別しない）→ サイドバーの位置（1 始まり）の順に解決し、あいまいなら止める。
  - 終了コードを `0`（成功）・`1`（失敗・タイムアウト）・`2`（使い方の誤り）・`3`（対象が無い・あいまい）・`4`（デーモンにつながらない）にそろえる。`new --wait` と `wait --until command-exit` は、コマンドの終了コード（256 で割った余り）を返す。
  - 接続は `notify` と同じく `config.json` のポートとトークンを使い、デーモンを起動しない。デーモンが `automation` を宣言していなければ、古いデーモンか、設定で無効かを伝えて止める。
- **デーモンの API**
  - `POST /api/sessions` に `command`・`memo`・`focus` を足す。`command` は、シェルのプロンプトが出てから打つ。
  - `POST /api/sessions/{id}/input`（終了したセッションには `409`）、`GET /api/sessions/{id}/screen`、`GET /api/events`（1 行 1 件の JSON、`seq` と `at`、`?session=` で絞る、最初に今の状態を 1 件）、`POST /api/sessions/{id}/focus` を足す。
  - イベントの購読者は WebSocket のクライアントとは別に持ち、送信が追いつかない購読者だけを切る。ほかの購読者とアプリへの配信には影響させない。
  - 画面は、`snapshot-attach` のスクロールバック付きの端末があればそこから、無ければリングバッファを一時的な画面モデルに流して作る。
- **`activate` フレーム**: `focus` のときだけ、デーモンがアプリへ `{"t": "activate", "sid": …}` を送り、アプリはそのタブを選ぶ。CLI で作ったタブは、既定ではアプリの選択を動かさない（作業中のタブを奪わない）。
- **安全**
  - 新しい API も、今の `/api` と同じトークン・Host・Origin の検査を通す。新しい資格情報は作らない。
  - 設定 `automation.enabled`（既定 `true`）を足す。`false` のときは、入力・画面・イベント・フォーカスと、`command` か `focus` 付きの作成を `403` にし、`caps` から `automation` を外し、流れているイベントの購読を終わらせる。
  - 設定画面の「一般」に「外部のプログラムからのタブの操作を許可する」を足す。
- **Claude Code のスキルの配布**
  - `skill print` で `SKILL.md` を標準出力に出す（`hooks print` と同じく、このバイナリの絶対パスを埋め込む）。
  - `skill install` は `~/.claude/skills/tabghostty/SKILL.md` だけを書き、すでにあれば `--force` が無い限り上書きしない。
  - スキルには、自分のタブは `self`、開発サーバーは `new --memo dev -- …` で別のタブに起動し `capture` でログを読むこと、ほかのタブへの入力とフォーカスは利用者に頼まれたときだけにすること、を書く。

利用者から見た変更: Claude Code にスキルを入れると、「別のタブで `npm run dev` を起動してログを確かめて」と頼めるようになる。そのとき、アプリで選んでいるタブは変わらない。`tabghostty-daemon new --wait -- make test` のように、スクリプトからタブでコマンドを動かして終了コードを受け取れる。設定画面で、外部のプログラムからの操作を止められる。

## Non-goals

- `send` の kitty keyboard protocol での符号化、アプリケーションカーソルキーモードへの追従、bracketed paste での送信。
- ほかのマシンからの操作や、トークン以外の認証。
- アプリ（Swift）が自動化 API や `automation` の値を使うこと（アプリが使うのは `activate` フレームだけ）。
- `~/.claude/settings.json` などのほかの設定ファイルの変更。

## Capabilities

### New Capabilities

- `automation-cli`: 自動化のサブコマンド（`ls` / `new` / `send` / `capture` / `wait` / `events` / `focus` / `skill`）、TARGET の解決、終了コード、デーモンへの接続と版ずれの扱い、自動化の API（作成の拡張、入力、画面、イベントストリーム、フォーカス）、`automation.enabled` と `automation` の値の宣言、信頼の範囲、スキルの配布。

### Modified Capabilities

- `tab-operations`: 要件「Selection when other programs create tabs」を足す（ADDED）。ほかのプログラムが作ったタブは選択を動かさず、`activate` フレームのときだけ、タブを選んだときと同じに選ぶ。今の「Active session selection」の文言はそのまま成り立つので変えない。
- `daemon-connection`: 要件「Activate frame」を足す（ADDED。`activate` の受け取り、一覧に無いセッションと形の合わないフレームは無視する）。「Session list synchronization」は変えない（`add-capabilities-handshake`・`add-program-status` も触れるため。未知のフレームを無視する今の文言が、古いアプリでの `activate` の扱いをすでに定めている）。
- `settings-window`: 要件「Automation permission in the General category」を足す（ADDED。`restore-all-tabs` も「一般」に足すので、「General category」は MODIFIED にしない）。

## Impact

- デーモン（`daemon/`）
  - `cmd/webtabinal/`: 新規 `automation.go`（共通: 接続、`caps` の確認、TARGET の解決、終了コード）、`ls.go`、`new.go`、`send.go`、`capture.go`、`wait.go`、`events.go`、`focus.go`、`skill.go` とテスト。`main.go`（振り分けと使い方）、`client.go`（ストリーム用のタイムアウトの無いクライアント）
  - `internal/server/`: 新規 `events.go`（購読者、`seq`・`at`、差分からの `session_created`・`session_closed`）、新規 `automation.go`（入力・画面・フォーカスのハンドラ、`automation.enabled` の確認）とテスト。`api.go`（作成の拡張、`PATCH /api/config` での `hello` の送り直しと購読の終了）、`server.go`（ルート）、`ws.go`（broadcast からイベントへの発行、`activate` の送信）、`capabilities.go`（`automation` を足す）
  - `internal/session/`: `manager.go`（作成時のコマンドとメモ、画面の取り出し）、`session.go`（画面の取り出しの口）
  - `internal/vtscreen/`: 画面を `text` / `vt` で書き出す口（`ghostty` タグのビルド）、一時的な画面モデルのスクロールバック
  - `internal/config/config.go`: `automation.enabled`
  - `daemon/UPSTREAM.md`
- アプリ（Swift）
  - `Sources/DaemonClient/Frames.swift`（`ServerFrame.activate(sid:)`）、`SessionCoordinator.swift`（`activate` の振り分け）、`SessionStore.swift`（一覧に無いセッションの `activate` を無視する経路）
  - `Sources/DaemonClient/TabSettings.swift`・`ConfigStore.swift`、`Sources/Shell/Settings/AppearanceAndGeneralPanes.swift`
  - `Tests/DaemonClientTests/`、`Tests/ShellTests/`
- 文書: README（CLI の説明、スキルの入れ方、`automation.enabled`、信頼の範囲）
- プロトコル: 新しいフレーム `activate`、新しい REST（入力・画面・イベント・フォーカス）、`POST /api/sessions` の新しい項目、`caps` の値 `automation` を足す。既存のフレームと API の意味は変えない。古いアプリは `activate` を未知のフレームとして捨てる。古いデーモンでは、CLI が `automation` の無いことを伝えて止まる（`ls` は使える）。
- 依存: `add-capabilities-handshake`（`hello`、`GET /api/capabilities`、`capabilities.go`）。**archive after add-capabilities-handshake**。弱い依存: `add-program-status`（`wait --until agent:done` が使う状態 `done` / `error`、`PATCH /api/config` での `hello` の送り直し）、`snapshot-attach`（`capture` がスクロールバック付きの端末を使う、`vtscreen.Options` のスクロールバック）。どちらが先に入っても動くように作る（design D10）。
- 移行は不要。`automation` のキーが無い設定ファイルは既定値（`true`）になる。
