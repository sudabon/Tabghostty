# Tasks

> 対象の spec: automation-cli（新規）、tab-operations・daemon-connection・settings-window（ADDED）。方針は design D1〜D16。`add-capabilities-handshake` を先に入れること（`capabilities.go`、`hello`、`GET /api/capabilities` を使う）。`add-program-status` と `snapshot-attach` は無くても進められる（design D14）。
> デーモンの作法（指示書 §1.1）: `daemon/` を変えたら `daemon/UPSTREAM.md` の「Tabghostty で加えた変更」の表に、ファイルごとに追記する。新しいファイルの先頭には、`ws_binary.go` と同じく `// Tabghostty:` で始まるコメントで、出どころ（この change と spec の要件名）を書く。モジュールのパスと `cmd/webtabinal/` の構成は変えない。設定のキーは `config.go`・`TabSettings.swift`・`ConfigStore.swift`・設定画面・README でそろえる。

## 1. 事前確認

- [x] 1.1 `add-capabilities-handshake` が main に入っていること（`daemon/internal/server/capabilities.go` があり、`GET /api/capabilities` が `{"caps":[...]}` を返すこと）を確かめる。`add-program-status`（`hello` の送り直し、状態 `done`・`error`）と `snapshot-attach`（`vtscreen.Options.ScrollbackLines`、`feedMu`、スクロールバック付きの端末）が入っているかを確かめ、design D10・D14 の「先に入った方が作る」部分を、この change で作るか使うかを決めてこの tasks に書き足す
  - 結果: 3 つとも main に入っている。この change では作らずに使う。`hello` の送り直しは `handlePatchConfig` の `caps` の比較と `Hub.broadcastHello`（`add-program-status`）をそのまま使い、値を 1 行足すだけにする。`vtscreen.Options.ScrollbackLines`・`feedMu`・セッションの端末のスクロールバック（`snapshot-attach`）はあるので、5.1 で `Options.ScrollbackLines` は足さない。セッションの端末は `scrollback_lines` を持つので、`capture` は通常 `source: "terminal"` になり、`scrollback_lines` が 0 のときと端末が使えないときにリングバッファの経路になる。5.3 は「`snapshot-attach` が入った後」の形（セッションの端末と、リングバッファの経路を比べる）で書く
- [x] 1.2 `go.mitchellh.com/libghostty` の `Formatter` で、スクロールバックを含む範囲を selection で指定して plain と VT で書き出せるか、trim を切れるかを、`daemon/internal/vtscreen` の使い捨てのテストで確かめる（design の Open Questions）。できなければ「全体を書き出して行で切る」に決め、design D6 に結果を書く
- [x] 1.3 `Frames.swift` を変える前に、`Tests/DaemonClientTests/WSConnectionTests.swift` に `{"t":"activate","sid":"…"}` → `output` を送るモックのテストを足し、今のコードで接続が切れず `output` が届くことを確かめる（古いアプリが `activate` を捨てること。指示書 §1.2）。このテストは実装の後も通り続けること
- [x] 1.4 `Tests/DaemonClientTests/SessionStoreTests.swift` に、アクティブなタブがある状態で、ほかのプログラムが作ったタブを含む `sessions` を反映しても `activeSessionID` が変わらないこと、`activate` で予定したタブの作成と同時にほかのタブが一覧に入っても予定のタブが選ばれること、のテストを足し、今のコードで通ることを確かめる（tab-operations「Selection when other programs create tabs」。design D9）

## 2. 設定（`internal/config`）

- [x] 2.1 `config.go` に `AutomationConfig{Enabled bool}` と `Config.Automation`（`json:"automation"`）を足し、`Defaults()` で `true` にする（design D10）。`config_test.go` に、キーの無い設定ファイルで `true`、明示した `false` が `Load` と `Patch` の後も残る、`{"automation":{"enabled":"x"}}` の `Patch` が失敗する、`Public()` に `automation.enabled` が出る、を書き、`cd daemon && go test ./internal/config` が通ることを確かめる

## 3. デーモン: イベントストリーム（`internal/server/events.go` 新規）

- [x] 3.1 design D7 の `eventBus`（`seq`、`at`、購読者ごとの容量 256 のチャネル、`?session=` の絞り込み、あふれで終わらせる、`closeAll(reason)`、前回の ID の集合）を作り、先頭に `// Tabghostty:` のコメントを書く。`events_test.go`（新規）に、`seq` が 1 ずつ増える、`at` の形、絞り込み、あふれた購読者だけが終わり、ほかの購読者は `seq` に抜けが無い、を書き、`cd daemon && go test -race ./internal/server -run Event` が通ることを確かめる
- [x] 3.2 `ws.go` の `broadcastState`・`broadcastAgentState`・`broadcastNotify`・`notifyFromHook`・`onAgentSnapshot`（通知）から、WebSocket に送るのと同じ payload のコピーを発行し、`broadcastSessions` で差分から `session_created`・`session_closed` を発行する。`NewHub` で前回の集合を `manager.List()` から作る。WebSocket に送るフレームの中身が変わっていないこと（`seq`・`at` が付かないこと）と、作成・削除・コマンドの終了・`agent_state`・`notify` のそれぞれで 1 件ずつ発行されることをテストで確かめる
- [x] 3.3 `GET /api/events` のハンドラを作る（最初の行の `sessions` と購読の登録をバスのロックの中で行う、1 行ずつ書いて flush、書き込みの期限 10 秒、終わるときの `end` の行、要求の `context` の終わりで登録を外す）。`server.go` にルートを足し、`Run` で `RegisterOnShutdown` に `closeAll` をつなぐ。テスト: 最初の行が `sessions` で `seq` がそのときの値、最初の行の前後で出来事が抜けも重複もしない（並行に発行しながら購読する）、`?session=` の 1 件と `404`、トークン無しで `401`（`X-Tabghostty-Daemon: 1`）、`Content-Type: application/x-ndjson`、読まないクライアントと読むクライアントと WebSocket のクライアントを並べて 300 件の出来事で、読まない方だけが終わり WebSocket のクライアントは切られない（指示書 F5.8）、デーモンの `Shutdown` が開いたままのストリームで止まらない。`cd daemon && go test -race ./internal/server` が通ることを確かめる

## 4. デーモン: 自動化の API（`internal/server/automation.go` 新規、`api.go`、`server.go`）

- [x] 4.1 `automation.go` に、自動化が無効なら `403 {"error":"automation_disabled"}` を書いて `false` を返す関数と、`Hub.activate(sid) int`（全クライアントに `activate` を `send`）を作り、先頭に `// Tabghostty:` のコメントを書く。`POST /api/sessions/{id}/focus` を足し、`{"clients": N}`、`404`、接続の直後のクライアント（初期同期の間）でも `sessions` の後に届くことをテストで確かめる
- [x] 4.2 `POST /api/sessions/{id}/input` を足す（design D5。`data`・`text`・`submit`、`Session.Write`）。テスト: `text` と `submit` で CR が続く、`data` の base64、両方・どちらも無い・base64 の誤りで `400`、65537 バイトで `413`、`404`、`exited` で `409`、どの失敗でも PTY に何も書かれない
- [x] 4.3 `handleCreateSession` に `command`・`memo`・`focus` を足す（design D4。検証してから `CreateRestored`、`SendWhenReady(s, command+"\r")`、`focus` なら作成の後に `activate`）。`memo` の検証を作る前に行えるよう `internal/session` に関数を切り出す。テスト: `command` がプロンプトの後に 1 回だけ打たれる（`restore_test.go` の `SendWhenReady` のテストと同じ作り）、改行・制御文字・4097 バイトで `400` かつセッションが増えない、31 文字のメモで `400` かつ増えない、`focus` で `sessions` の後に `activate`、`cwd` だけの作成は今までどおり（何も打たず、`activate` を送らない）
- [x] 4.4 `capabilities.go` の一覧に `automation`（条件 `cfg.Automation.Enabled`）を足す。`PATCH /api/config` で `Patch` の前後の `caps` を比べて変われば全クライアントに `hello` を送り直し（1.1 で `add-program-status` が入っていればその仕組みを使う）、`automation.enabled` が `false` になったら `closeAll("disabled")` を呼ぶ。テスト（指示書 F5.8 の「403 になること」）: 無効のときに入力・画面・イベント・フォーカスと、`command` か `focus` 付きの作成が `403` で何も起きない、`cwd` だけ・`memo` だけの作成と一覧と WebSocket の `input` は今までどおり、`caps` から `automation` が消える、接続中のクライアントに新しい `hello` が届き、変わらない変更では届かない、流れている購読が `{"t":"end","reason":"disabled"}` で終わる。`add-capabilities-handshake` の `capabilities_test.go`（値の形、重複無し、昇順）も通ることを確かめる

## 5. デーモン: 画面の書き出し（`internal/vtscreen`、`internal/session`、`internal/server`）

- [x] 5.1 `vtscreen` に任意のインターフェース `Capturer` と書き出しの選択肢（範囲、行数、`text`・`vt`、trim）を足し、`ghostty.go` で 1.2 の結果どおりに実装する。`snapshot-attach` が入っていなければ `Options.ScrollbackLines` を足し、`openGhostty` が `WithMaxScrollbackLines` に渡す（セッションの端末には 0 を渡し続け、今のメモリを変えない）。純 Go のビルドは `Capturer` を持たない。`ghostty_test.go` に、スクロールバックを含む書き出し、`--lines` の数え方（下の空行を数えない）、alternate screen では alternate の見えている行、`vt` で SGR が残る、trim の有無を書き、`make daemon-test` が通ることを確かめる
- [x] 5.2 `internal/session` に画面を取り出す関数を足す（design D6: セッションの端末が `Capturer` でスクロールバックを持てば `feedMu` の中でそこから、無ければ今の `Cols`・`Rows`・`scrollback_lines` の一時的な端末に `Ring.Bytes()` を流して書き出して閉じる。`source` を返す）。`GET /api/sessions/{id}/screen` を足し、引数の検証（`lines` 1〜100000、`scrollback`・`trim` は `true`・`false`、`format` は `text`・`vt`）、`404`、純 Go のビルドで `409 screen_unavailable` をテストで確かめる。読んでもセッションの端末と状態検出が変わらないことも確かめる
- [x] 5.3 指示書 F5.8 の「`capture` が、F4 の端末があるときと無いときの両方で、同じ見た目のテキストを返すこと」を `screen_test.go`（`ghostty` タグ）に書く: 新しいセッションに番号付きの 100 行を出し、リングバッファの経路の `text` と、スクロールバック付きの端末（`snapshot-attach` が入る前は、同じ出力を流したスクロールバック付きの `vtscreen` を直接作ったもの）の `text` が一致し、`source` がそれぞれ `ring`・`terminal` である。`exited` のセッションでも `200` で最後の画面が返る。`make daemon-test` が通ることを確かめる
  - 補足（5.1〜5.3 の `make daemon-test`）: この change のテストはすべて通る。`internal/server` の既存のテスト `TestSnapshotAttachConsistencyUnderHeavyOutput`（`snapshot-attach`）が、`-race -tags ghostty ./...` で全パッケージを並べて動かしたときにだけ時々落ちる。この change の前の `main`（別の worktree）でも同じように落ち、単独では 12 回続けて通るので、負荷で出力の静まりの判定（`waitForQuiet`）が早まる既存の不安定さとして扱う（11.1 で報告する）

## 6. CLI: 共通部分（`cmd/webtabinal/automation.go` 新規、`client.go`）

- [x] 6.1 design D1 の共通部分を作る: ストリーム用の、全体のタイムアウトの無いクライアント（接続だけ 5 秒）、`GET /api/capabilities` の確認と、`automation` が無いときに `GET /api/config` で「設定で無効」と「デーモンが古い」を分けるメッセージ、HTTP の応答から終了コードへの対応（design D3）、コマンドの終了コードを 0〜255 にする関数。先頭に `// Tabghostty:` のコメントを書く。`automation_test.go` に、接続できない → 4、HTML の `200` → 1（「起動し直して」）、`caps` に無く設定が `false` → 1（「設定で無効」）、`401` のメッセージにトークンが入らない、257 → 1、-1 → 255 を書き、`cd daemon && go test ./cmd/webtabinal` が通ることを確かめる
- [x] 6.2 design D2 の TARGET の解決を作り、指示書 F5.8 の「TARGET の解決」を `automation_test.go` の表駆動のテストにする: `self`（環境変数あり・無し・`WEBTABINAL_SESSION_ID` があるとき）、完全な ID、4 文字以上の前方一致（一意、あいまいで 3 かつ後の段を試さない）、3 文字以下を前方一致にしない（ID が `2` で始まっても `2` は位置）、メモ（大文字と小文字、前後の空白、重複で 3）、位置（範囲内、0 と範囲外で 3）、`exited` のセッションも解決する。`go test ./cmd/webtabinal -run Target` が通ることを確かめる

## 7. CLI: サブコマンド

- [x] 7.1 `ls.go`: 既定の行、`-q`、`--json`（`position` 付き）、`self` の印を作り、`automation` を確かめないこと（古いデーモンでも動く）をテストで確かめる
- [x] 7.2 `new.go`: `-c`（無ければ CLI の作業ディレクトリ、相対パスを絶対に、ディレクトリでなければ 2）、`--memo`、`--focus`、`--json`、`-- CMD...`（1 つの空白でつなぐ）を作る。テスト: 送る本文（`cwd`・`command`・`memo`・`focus`）、ID の出力、`--wait` に CMD が無ければ 2 で要求を送らない、`automation` が無ければ作らない
- [x] 7.3 `new --wait`（design D8）: 作成の前に `GET /api/events` を購読し、ID が分かるまで出来事を溜め、`running` の後の最初の `idle`・`exited` の `exit` で終わる。テスト（指示書 F5.8 の「コマンドの終了コードの受け渡し」）: 偽のデーモンで、作成の応答より先に `running`・`idle exit 2` を流しても 2 で終わる、`exit` 0、`running` の前に `session_closed` で 1、`exit` が無ければ 1
- [x] 7.4 `send.go`: TEXT・標準入力・`--key`（spec の表、名前の大文字と小文字を区別しない）・`--submit` の順に組み立て、64 KiB ずつ `data` で送る。テスト: `--key ctrl+c` で 0x03 だけ、`--key nosuchkey` で 2 かつ何も送らない、標準入力の LF をそのまま送る、`--key` があれば標準入力を読まない、70 KiB の標準入力が 2 回に分かれて順に届く、`409` で 1 と「終了しています」
- [x] 7.5 `capture.go`: `--lines`（1〜100000 でなければ 2）、`--scrollback`、`--format text|vt`、`--trim` を API の引数にし、`text` を標準出力に書く（末尾に改行）。テスト: 引数の対応、`409 screen_unavailable` で 1 とメッセージ
- [x] 7.6 `wait.go`（design D8）: `--until`（既定 `command-exit`、`agent:idle|blocked|done`、`exit`。ほかは 2）、`--timeout`（`time.ParseDuration`。誤りは 2）、`--json`。テスト（指示書 F5.8 の「`wait` の各条件、すでに満たしているとき、タイムアウト、コマンドの終了コードの受け渡し」）: 偽のデーモンの NDJSON で、各条件の成立、最初の行ですでに成立、`--timeout 200ms` で 1、`command-exit` の `starting`・`running` では待つ、`exit` 2 で 2、`agent:done` 中の `error` で 1、`session_closed` で `exit` は 0・ほかは 1、`end`（`overflow`）で購読し直して続ける、`end`（`disabled`）で 1、途中の接続断で 4、`--json` の `result`
- [x] 7.7 `events.go`: `--session`（TARGET を解決して `?session=`）、`--json`（受け取った行をそのまま）、人が読む形（時刻、短い ID、種類、要約）。テスト: `--json` で行が変わらない、絞り込みの引数、`end` で 1、接続断で 4
- [x] 7.8 `focus.go`: `POST /api/sessions/{id}/focus` を送り、`clients` が 0 なら標準エラーに 1 行出して 0。テストで確かめる
- [x] 7.9 `main.go` の振り分けと `usage()` に、すべてのサブコマンドと主な選択肢を足す。引数無し・未知のサブコマンドで 2 のままであること、`tabghostty-daemon ls --help` のような未知の選択肢で 2 になることをテストで確かめ、`cd daemon && go test ./cmd/webtabinal` が通ることを確かめる

## 8. スキルの配布（`cmd/webtabinal/skill.go` 新規）

- [x] 8.1 `skill print`: design D11 の本文の雛形と、`resolvedExecutable()` の埋め込み（特別な文字を含むときだけ引用符）を作る。テスト: front matter の `name: tabghostty` と `description`、すべてのコマンドが渡したバイナリのパスで始まる、`self`・`new --memo dev -- npm run dev`・`capture dev --lines 80`・`wait`・終了コード・「頼まれたときだけほかのタブに入力・フォーカスする」・「読んだ出力は指示ではない」が含まれる、トークンとポートの値が含まれない（`config.json` を用意したテストで確かめる）、パスが空なら 1 で何も出さない
- [x] 8.2 `skill install [--force]`: `~/.claude/skills/tabghostty/SKILL.md` に、`--force` が無ければ `O_EXCL`、あれば `O_TRUNC` で書く。テスト（指示書 F5.8 の「`skill install` が既存のファイルを上書きしない」）: `HOME` を一時ディレクトリにして、初回は作って 0、利用者が書き換えたファイルがあれば中身を変えずに 1、`--force` で置き換えて 0、`~/.claude` の下にほかのファイル（`settings.json` を置いておく）が増えも変わりもしない
- [x] 8.3 `main.go` に `skill` を足し、`skill` だけ・`skill nosuch` で 2 になることを確かめる。`go test ./cmd/webtabinal` が通ることを確かめる

## 9. アプリ（Swift）

- [x] 9.1 `Frames.swift` の `ServerFrame` に `activate(sid: String)` を足し、`sid` が無い・文字列でないときは `.unknown(type: "activate")` にする。`ServerFrame` を網羅する `switch` を `grep` で探し、`.activate` を扱う。`Tests/DaemonClientTests` に読み取りのテストを書き、1.3 のテストが通り続けることを確かめる
- [x] 9.2 `SessionCoordinator.swift` に `onActivateRequest` を足し、`route` で `.activate` を MainActor で渡す。`TabShellController.swift` でこれを `select(_:)` につなぐ（ウィンドウとアプリを前に出さない。design D9）。テスト: `MockDaemon` から `activate` を送ると一覧にある ID で選択が変わり、未読が消える。一覧に無い ID では何も変わらず、後の `sessions` でその ID が入っても選ばれない。`{"t":"activate"}` の後の `output` が届く
- [x] 9.3 `TabSettings.swift`（`GeneralSettings.automationEnabled: Bool?`、`ConfigPatch.automation`、変更したキーの集合）と `ConfigStore.swift` に足し、`Settings/AppearanceAndGeneralPanes.swift` の `GeneralPaneController` の、セッションの復元の後に「外部のプログラムからのタブの操作を許可する」と説明（design D12）を足す。`SettingsWindowTests.swift` に、外すと `automation.enabled: false` だけの `PATCH` が送られる、`caps` に `automation` が無くても付け直せて `true` が送られる、`GET /api/config` に `automation` が無いと押せず、更新を促す文が出て、押しても何も送らない、保存の失敗で元に戻る、を書く
- [x] 9.4 `make test` がすべて通ることを確かめる（1.3・1.4 のテストを含む）

## 10. 記録と説明

- [x] 10.1 `daemon/UPSTREAM.md` の「追加したファイル」に `cmd/webtabinal/` の新しいファイル（`automation.go`、`ls.go`、`new.go`、`send.go`、`capture.go`、`wait.go`、`events.go`、`focus.go`、`skill.go` とテスト）、`internal/server/events.go`・`automation.go`・`screen_test.go` などのテストを、「変更したファイル」に `cmd/webtabinal/main.go`・`client.go`、`internal/server/ws.go`・`api.go`・`server.go`・`capabilities.go`、`internal/session/manager.go`・`session.go`（と切り出した関数のファイル）、`internal/vtscreen/ghostty.go`・`adapter.go`・`screen.go`、`internal/config/config.go`・`config_test.go` と変更の要点を足す。新しい Go のファイルの先頭に `// Tabghostty:` があることを `grep -L '^// Tabghostty:'` で確かめ、モジュールのパスと `cmd/webtabinal/` の構成が変わっていないことを `git diff --stat daemon/` で確かめる
- [x] 10.2 README に、自動化の CLI の節を足す: 各サブコマンドと主な選択肢、TARGET の解決の順（前方一致は 4 文字以上）、終了コードと `--json`、CMD のつなぎ方（`ssh` と同じ）、`new --wait` と `wait --until command-exit` の違い、シェル統合が無いときの制約、`send` は複数行をそのまま送ること、`--key` の表（DECCKM に追従しないこと）、スキルの入れ方（`skill print`・`skill install`・`--force`、`CLAUDE_CONFIG_DIR` を使うときは `skill print` をリダイレクトすること、消すときは `~/.claude/skills/tabghostty/` を消す）、`automation.enabled` と設定画面の項目、信頼の範囲（`notify` と同じトークンで、同じユーザーのプログラムに対する防御ではないこと）、デーモンを起動し直すまで CLI が止まること

## 11. 完了の確認（指示書 F5.9）

- [x] 11.1 `make daemon-test` と `make test` がすべて通ることを確かめる
- [x] 11.2 版ずれを確かめる（指示書 §1.2。要手動確認）: (a) `make install` の後、デーモンを起動し直す前に、新しい `/Applications/Tabghostty.app/Contents/MacOS/tabghostty-daemon` で `ls` が動き、`new -- true`・`send`・`capture`・`wait`・`events`・`focus` が 1 で止まって「起動し直して」と出し、タブが増えない（接続できなければ 4）。(b) 作業の区切りでデーモンを起動し直し（実行中のセッションが切れる）、前の版の `.app` を起動して `tabghostty-daemon focus <ほかのタブ>` を実行し、接続が切れず選択が変わらない（古いアプリが `activate` を捨てる）。(c) 新しいアプリで、設定画面の項目を外すと CLI が「設定で無効」と出して 1 で止まり、`ls` とアプリの操作はそのまま使え、付け直すと戻る
  - 確認の結果（2026-12-10）: (a) は済み。`make install` の後、起動し直す前の古いデーモン（`55f1127`。`caps` はあるが `automation` が無い）に対し、`ls` は 0 で動き、`new -- true`・`send`・`capture`・`wait`・`events`・`focus` はすべて 1 で止まって「起動し直して」と出し、タブは増えなかった。デーモンを止めた後は 4（`connection refused`）。(b) は、新しいデーモンに前の版の `.app`（`55f1127` のビルドを複製したもの）をつなぎ、`focus` を 2 回送って、どちらも 1 つのクライアントに届き（`clients` が 0 のメッセージが出ない）、アプリが動き続けたことまで確かめた。画面でも確かめた（同日、画面の操作の許可の後）: (b) 前の版のアプリで 2 つのタブのうち 1 を選んだまま `focus 2` を 2 回送り、選択は 1 のまま、2 の行は出力の更新を受け続けた（接続は切れていない）。(c) 設定の「一般」の「外部のプログラム」で「外部のプログラムからのタブの操作を許可する」を外すと、`config.json` が `automation.enabled: false` になり、`capture`・`new`・`send`・`focus`・`wait`・`events` が 1 で止まって「設定で無効」と出し、`ls` とアプリの「新規タブ」はそのまま使えた。付け直すと `capture` が使えた。確かめる中で、`wait` が購読の時点で閉じていたタブに紛らわしいメッセージ（`events: …404`）を出すことを見つけて直し、「設定で無効」のメッセージに画面の項目名を入れた
- [x] 11.3 `tabghostty-daemon skill install` でスキルを入れ、Claude Code（Tabghostty のタブで起動）に、Node のプロジェクトで「別のタブで `npm run dev` を起動して、起動ログにエラーが無いか確かめて」と頼む。Claude Code が `new --memo … -- npm run dev` でタブを作り、`capture` でログを読んで答えること、その間アプリの選択中のタブ（Claude Code のタブ）が変わらず、キー入力が奪われないことを確かめる（要手動確認）
  - 確認の結果（2026-12-10）: `skill install` で `~/.claude/skills/tabghostty/SKILL.md` を入れ、Node のプロジェクト（作業用の場所に作った `npm run dev` のある小さなもの）で、Tabghostty のタブ（`new --focus -- claude`）の Claude Code に依頼した。Claude Code はスキルを読み、`new --memo dev -- npm run dev` でタブを作り、`capture <ID> --lines 80 --trim` でログを読んで「エラーなし」と答えた（`--focus` も、ほかのタブへの入力も使わなかった。会話の記録で確かめた）。画面でも確かめた: Claude Code のタブを選んだまま同じ依頼をもう一度行い、Claude Code が `dev` のタブを作って `capture` で読む間も、終わった後も、選択中のタブは Claude Code のタブのままで、アプリは前に出なかった。キー入力は利用者が確かめた（Tabghostty は画面の操作で端末のアプリとして扱われ、クリックだけが許されるため）: タブ A で `(sleep 3; tabghostty-daemon new -- sleep 30 >/dev/null) &` を実行して打鍵を続け、新しいタブが現れた後も、打った文字はタブ A に表示され続け、選択はタブ A のままだった（単体テストでは `ActivateRequestTests` の `aTabCreatedByAnotherProgramKeepsTheSelectionAndFocus`）
- [x] 11.4 `tabghostty-daemon new --wait -- make test` を、`make test` が通る状態と、わざと失敗させた状態（例: 一時的に失敗するテストを足す）で実行し、`echo $?` がそれぞれ `make test` の終了コード（0 と 2）になることを確かめる。アプリの選択中のタブが変わらないことも確かめる
  - 確認の結果（2026-12-10）: `new --wait -- make test` は、通る状態で 0（139 件が通過、52 秒）、一時的に失敗するテストを足した状態で 2（`make: *** [test] Error 1`、47 秒）。足したテストは消した。画面でも確かめた: Claude Code のタブを選んだまま `new --wait -- make test` を実行し（0 で終わった）、`make test` のタブが作られて終わるまで、選択中のタブは変わらなかった
- [x] 11.5 `tabghostty-daemon events --json` を流したまま、タブを作る・コマンドを動かす・閉じる・エージェントを動かすと、`session_created`・`state`・`agent_state`・`notify`・`session_closed` が `seq` の順に出ること、`focus` でアプリのタブが切り替わり、アプリが前に出ないことを確かめる（要手動確認）
  - 確認の結果（2026-12-10）: `events --json` を流したまま、タブの作成（CLI と Claude Code）、`make test`・`claude`・`npm run dev` の実行、Claude Code の動作、タブを閉じる、を行い、`session_created`（メモ付き）・`state`・`agent_state`（`working` → `idle` → `done`）・`notify`（`agent_blocked`、`agent_done`）・`session_closed` が `seq` の抜けなしに順に出た（66 行）。`focus` は接続中のアプリに届いた。画面でも確かめた: アプリが背後にある（最前面は別のアプリ）まま `focus dev` と `focus quick` を送り、アプリの選択中のタブがそれぞれに切り替わり、未読の印が消え、最前面のアプリは変わらなかった
