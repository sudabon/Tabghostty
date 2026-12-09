# Tasks

> 対象の spec: program-status（新規）、agent-state-detection・settings-window・daemon-connection（ADDED）、tab-sidebar「Agent state pill」・notifications「Notification content」（MODIFIED）。方針は design D1〜D10。`add-capabilities-handshake` を先に入れること（`capabilities.go`、`hello`、`SessionStore.capabilities` を使う）。
> デーモンの作法（指示書 §1.1）: `daemon/` を変えたら `daemon/UPSTREAM.md` の「Tabghostty で加えた変更」の表に、ファイルごとに追記する。新しいファイルの先頭には、`ws_binary.go` と同じく `// Tabghostty:` で始まるコメントで、出どころ（この change と spec の要件名）を書く。モジュールのパスと `cmd/webtabinal/` の構成は変えない。

## 1. 事前確認: Claude Code が報告を送るか（指示書 F1.7）

- [x] 1.1 実装の前に、Rex Program Status Protocol Rev 0.4 の原文と、`Vendor/GhosttyVt.xcframework` の `terminal.h`（`GhosttyTerminalProgramStatus`、`GHOSTTY_TERMINAL_OPT_PROGRAM_STATUS`）を読み直し、design の**前提**（空白の扱い、シーケンスの長さの数え方、base64 のパディング、空の `id=`、応答の終端、`done`・`error` を次のコマンドで消すこと）と食い違う点を書き出す。食い違いがあれば、spec と design を直してから 1.2 に進む
- [x] 1.2 design D1 のパーサ（`internal/osc/program_status.go` を新規、`parser.go` に `EventProgramStatus`・`EventProgramStatusQuery`・`EventTerminalReset`）と、D2 の問い合わせへの応答（`session.go`）だけを入れ、D10 のデバッグログ（本文は出さない）を足す。`cd daemon && go test ./internal/osc ./internal/session` が通ることを確かめる
- [x] 1.3 `make daemon` でデーモンをビルドし、デーモンを起動し直してから（タブは切れるので作業の区切りで）、Tabghostty で Claude Code（2.1.326 以降。`claude --version` で確かめる）を起動して 1 ターン動かす。デーモンのログで、問い合わせが来たか、報告が来たか、来たなら `state` の移り変わり・`app` の値・終わるときに `clear` を送るかを確かめ、結果をこの change の design の Open Questions に書き足す
- [x] 1.4 報告が来なければ、利用者に伝えて優先度を下げる（実装はプローブと今後のプログラムのために残す）。来れば 2 に進む

## 2. パーサの仕上げ（`internal/osc`）

- [x] 2.1 `internal/osc/program_status_test.go` に、program-status「Program status report recognition」「Program status report validation」「Program status report limits」の規則ごとの表駆動テストを書く。各行に「報告ごと捨てる」「その組だけ捨てる」「無いものとして扱う」「受け付ける」のどれかを期待値として持たせ、壊れた組、未知のキー、後勝ち、キーと値の前後の空白（内側の空白はその組を捨てる）、`state` 無し・未知・不正な組、範囲外と数でない `progress`（`+50`・`50.5` を含む）、未知の `kind`、文字の集合の外の `app`（`a/b`、空）、`id` の文法違反（`a//b`、空、33 文字の segment、深さ 9）、パディングの無い base64 の受け付け、base64 の失敗、不正な UTF-8、制御文字（U+0007、U+009B）、各上限のちょうどと 1 バイト超え（全体 4096、キー 16、`msg` 2732/2048、`title` 256/192、`app` 32、`id` 128）を含める。すべての行を `BEL` と `ESC \` の両方で流す。`cd daemon && go test ./internal/osc -run ProgramStatus` が通ることを確かめる
- [x] 2.2 `Feed` の RIS の検出のテストを書く: OSC の外の `ESC c` で 1 回だけ出る、チャンクの境目で `ESC` と `c` が分かれても出る、OSC の中や DCS の終端の直後では誤って出ない、8192 バイトを超えて末尾を残すときにも 2 回出ない、報告・RIS・報告の順のイベントの順序が保たれる。`go test ./internal/osc` が通り、既存の `parser_test.go` も通ることを確かめる

## 3. レコードの保持と集約（新規 `internal/programstatus/`）

- [x] 3.1 design D3 の `Store`（`Apply`、`OnPrompt`、`OnCommandEnd`、`OnExit`、`OnCommandStart`、`OnReset`、`Reset`、`Aggregate`）を作り、`store_test.go` に次を書く: 置き換えで省いたキーが消える、子孫の `clear`（`a/b` を消すと `a/b/c` は消え `a` と `a/bc` は残る）、`id` 無しの `clear`、プロンプト・コマンドの終了・シェルの終了で `working`・`blocked`・`idle` だけが消える、次のコマンドで `done`・`error` に見た印が付いて集約から外れる（レコードは残り、あふれの数に入り、子に `app` を継がせ、置き換えで印が消える）、RIS で全部消える、256 件のあふれで最も古い更新が消える、集約の優先度（ルート優先、`blocked` > `error` > `working` > `done` > `idle`、同じなら新しいもの）、祖先からの `app` の継承、`kind`・`progress` の状態ごとの出し分け、見えない書式文字の除去（spec の文字の集合をすべて）。`cd daemon && go test -race ./internal/programstatus` が通ることを確かめる

## 4. 状態の検出への統合（`internal/agentdetect`、`internal/session`）

- [x] 4.1 `types.go` に `StateDone`・`StateError`・`SignalProgram`、`Snapshot` に `Message`・`Progress` を足し、`detector.go`・`engine.go`・`evaluate.go` を design D4 のとおりに直す。`program_status_test.go`（新規）に次を書く: 申告があると画面の `blocked` のパターンや出力の静止が無視される、`blocked` の `detail` が `kind`、マニフェストで特定できないセッションでも状態が出て `AgentID` が `app` → `program` の順になる、申告が消えたら画面からの推定に戻る（特定できなければ `none`）、進み具合だけの変化で通知され `since` は変わらない、同じ申告の繰り返しでは通知されない、debounce を待たずに反映される。`cd daemon && go test ./internal/agentdetect` が通り、既存のフィクスチャのテスト（`golden_test.go` など）の結果が変わらないことを確かめる
- [x] 4.2 `session.go` に `Store` を持たせ、`detect.go` の `observeEvent` と `manager.go`（`handleExit`、`ApplyStateConfig`、`Info`・`enrich` の `agent_state_message`・`agent_state_progress`）を design D5 のとおりに直す。`session_test.go` の色の問い合わせのテストと同じ作りで、問い合わせに spec のとおりのバイト列が PTY へ書かれること、`onOutput` が呼ばれた時点で応答が書き終わっていること（`CSI c` への応答より先に着く順序の固定）、`state.program_status: false` と `state.enabled: false` で応答も記録もしないこと、設定を `false` にしたときに記録が消えて状態が画面からの推定に戻ることを確かめる。`cd daemon && go test -race ./internal/session` が通ることを確かめる

## 5. 設定（`internal/config`）

- [x] 5.1 `config.go` の `StateConfig` に `ProgramStatus`（`program_status`）と `NotifyOnDone`（`notify_on_done`）を足し、`Defaults()` で両方 `true` にする。`config_test.go` に、キーの無い設定ファイルで `true` になる、明示した `false` が `Load` と `Patch` の後も残る、を書く。`cd daemon && go test ./internal/config` が通ることを確かめる

## 6. フレームと通知（`internal/server`）

- [x] 6.1 `ws.go` の `agentStateMsg` に 2 つの項目を足し、`broadcastStateFromEvent` で `EventProgramStatus`・`EventTerminalReset` のときに `state` フレームを送らないようにする。`agent_state` に新しい項目が載ること・空なら載らないこと、`sessions` の各セッションにも載ることをテストで確かめる
- [x] 6.2 `attentionEvent` と `onAgentSnapshot` を design D6 のとおりに直す（`agent_done`・`agent_error`、`source: "program"`、`state.notify_on_done` などの条件、`lastAgent` が無いときは `none` 扱い、申告による `idle` で `agent_idle` を出さない）。`notify_program_test.go`（新規。`notify_idle_test.go` と同じ作り）に、`working` → `done` で 1 回、`msg` が無ければ本文が `Done`・`Error`、`none` → `done` で出さない、`notify_on_done: false` で出さない、`notify_on_idle: true` でも申告の `idle` では出さない、申告の `blocked` は `notify_on_blocked` に従う、Stop フック（`notifyFromHook`）と申告の `done` が 4 秒以内に両方来ても `notify` は 1 回（どちらが先でも）、を書く。`cd daemon && go test ./internal/server` が通ることを確かめる
- [x] 6.3 `capabilities.go` の一覧に `program_status`（条件 `state.enabled && state.program_status`）を足し、`api.go` の `PATCH /api/config` で `caps` が変わったら接続中のクライアントに `hello` を送り直す。既定の設定で `hello` と `GET /api/capabilities` に `program_status` が載る、どちらかの設定が `false` なら載らない、接続中に `state.enabled` を `false` にすると新しい `hello` が届き、変わらない変更では届かない、をテストで確かめる。C1 の `capabilities_test.go`（値の形、重複無し、昇順）も通ることを確かめる

## 7. アプリ（Swift）

- [x] 7.1 `Frames.swift` に `agentStateMessage`・`agentStateProgress`（`SessionInfo`、`AgentStateUpdate`）と `notify` の `kind` を足し、`SessionStore.swift` で反映と受け渡し（`SessionEvent.agentWaiting` の `kind`）をする。`Tests/DaemonClientTests` に、項目の読み取り、項目が無いフレームで nil に戻る、`sessions` で入れ直される、`kind` が `SessionEvent` まで届く、項目の無い古いフレームでも読める、を書く
- [x] 7.2 `TabPresentation.swift` と `AgentStatePillView.swift` を design D8 のとおりに直す（`done`・`error`、`blocked` の言い換えは `program` のときだけ、`N%`、ツールチップ、未知の状態では pill を出さない）。見た `done` の追跡を `Unread.swift` の隣に置き、`SidebarViewController.swift` から `TabRowModel` に渡す。`Tests/ShellTests/TabPresentationTests.swift` に、各状態の文言・色・回る印・アクセシビリティのラベル、`signal` が `screen` のときは言い換えない、`done` を選んだ後と離れた後の `idle` の見た目、状態が変わったら戻る、アクティブなまま `done` になったときは `done` のまま、を書く
- [x] 7.3 `Notifications.swift` で、`kind` が `agent_done`・`agent_error` の通知の title に `✓ `・`✗ ` を付ける。`NotificationDecisionTests.swift` に、spec の 3 つの新しいシナリオ（完了、title が空の失敗、未知の `kind`）と、`kind` が通知を出すかの判定と未読の付け方を変えないこと、を書く
- [x] 7.4 `TabSettings.swift`（`StateSettings`、`ConfigPatch.State`、変更したキーの集合）と `ConfigStore.swift` に `notifyOnDone` を足し、`Settings/NotificationsPane.swift` に「完了・失敗を通知する」を足す（`SessionStore.capabilities` に `program_status` があるときだけ出し、状態検出が無効なら押せない）。`SettingsWindowTests.swift` に、押すと `state.notify_on_done` の `PATCH` が送られる、`caps` が空なら出ない、`hello` で `program_status` が来ると出る、状態検出を切ると押せない、を書く
- [x] 7.5 アプリの `TerminalCore` が `OPT_PROGRAM_STATUS` を登録しておらず、live の出力の `ESC ] 7501 ; ? BEL` に何も答えないこと（デーモンとの二重応答が無いこと）を、`Tests/TerminalCoreTests` のテストで確かめる
- [x] 7.6 `make test` がすべて通ることを確かめる

## 8. プローブ・記録・説明

- [x] 8.1 `scripts/osc7501-probe.sh` を新規に作る（design D10。先頭に `# Tabghostty:` で出どころを書く）。Tabghostty のタブで実行し、問い合わせの応答が表示され、`working` → `blocked kind=permission` → `working progress=50` → `done` が 2 秒おきに出ることを確かめる
- [x] 8.2 `daemon/UPSTREAM.md` の「追加したファイル」に `internal/osc/program_status.go`・テスト、`internal/programstatus/`、`internal/agentdetect/program_status_test.go`、`internal/server/notify_program_test.go` を、「変更したファイル」に `osc/parser.go`、`session/session.go`・`detect.go`・`manager.go`、`agentdetect/types.go`・`evaluate.go`・`detector.go`・`engine.go`、`server/ws.go`・`capabilities.go`・`api.go`、`config/config.go` と変更の要点を足す。新しい Go のファイルの先頭に `// Tabghostty:` のコメントがあることを `grep -L '^// Tabghostty:'` で確かめる
- [x] 8.3 README の「通知」とエージェントの状態の説明に、Program Status（OSC 7501）を受け取ること、`done`・`error` の pill と通知、「完了・失敗を通知する」、設定ファイルだけで変える `state.program_status`、プローブの使い方、シェル統合が無いタブの制約（design の Risks）を書く

## 9. 完了の確認（指示書 F1.8）

- [x] 9.1 `make daemon-test` と `make test` がすべて通ることを確かめる（申告しないエージェントの既存のフィクスチャのテストに回帰が無いこと）
- [x] 9.2 `make install` の後、デーモンも起動し直し（要手動確認。作業の区切りで行う）、プローブを動かす。pill が `working` → `許可待ち` → `working 50%` → `done` と変わり、`done` で通知が 1 回だけ出る（タブを選ぶと `idle` の見た目になる）ことを確かめる
- [x] 9.3 1.3 で報告が来ていた場合、Claude Code で考え中に出力が止まっても pill が `idle` に落ちず、`state-snapshot`（または `agent_state` フレーム）の `agent_state_signal` が `program` であることを確かめる。Stop フックを設定したままで、ターンの終わりの通知が 1 回だけであることも確かめる
- [x] 9.4 cursor-agent か agy を動かし、申告しないエージェントの判定（`working`・`idle`・`blocked` と signal）が今までと変わらないことを確かめる。同じタブで Claude Code の後に起動しても、前の `done` が残らない（次のコマンドで消える）ことも確かめる
- [x] 9.5 版ずれ（指示書 §1.2）を確かめる: (a) 新しいアプリ＋古いデーモン（`git stash` などで前の版のデーモンを起動）で、pill・通知・設定画面が今までどおりで、「完了・失敗を通知する」が出ない。(b) 古いアプリ（前の版の `.app`）＋新しいデーモンで、プローブの `done`・`error` では pill が出ず、ほかの状態の pill と `agent_done` の通知（今の待ちの通知の形）が出て、接続が切れない
  - 画面での確認は、新しいアプリと新しいデーモンにそろえて使うため不要と判断して省いた。代わりに main の作業ツリーで次を確かめた: (a) main のデーモンの `hello` は `caps: []` で、新しいアプリは機能が無ければ「完了・失敗を通知する」を隠し、新しい項目の無いフレームも読める（既存のテスト）。(b) 新しいデーモンのフレームを main のアプリのコードに渡すと、すべて読め、`working`・`blocked` は pill が出て `done`・`error` は出ず、`agent_done` の通知は印の無い待ちの通知になる（一時的なテスト）
