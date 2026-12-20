# daemon/ の取り込み元と、Tabghostty で加えた変更

`daemon/` は、Tabghostty.app に同梱するデーモン（`tabghostty-daemon`）の Go のモジュールである。webtabinal から取り込み、Tabghostty 単独で動作するようリポジトリ内で保守している（`openspec/changes/phase6-daemon-ghostty-screen` および `openspec/changes/decouple-from-webtabinal`）。ビルドやテストで webtabinal のチェックアウトを参照・変更することはない。

## 取り込み元

| 項目 | 値 |
|---|---|
| リポジトリ | https://github.com/sudabon/webtabinal |
| コミット | `6dca08f351aecef2923a494b850981deaf5a45a1`（2026-11-06） |
| 取り込んだ日 | 2026-11-09 |
| コピーした範囲 | `go.mod`、`go.sum`、`LICENSE`、`cmd/`、`internal/`、`tests/fixtures/agents/`、`scripts/record-agent-fixture.sh`（`internal/agentfixtures` のテストが実行する） |
| コピーしていないもの | `web/`（ブラウザ版 UI は同梱せず、ネイティブアプリ専用プレースホルダを返す）、`desktop/`、そのほかの `scripts/`、`openspec/`、`docs/`、`Makefile` |

コピーには `git archive` を使い、追跡されているファイルだけを取り込んだ。

```sh
git -C ../webtabinal archive <commit> go.mod go.sum LICENSE cmd internal tests/fixtures/agents scripts/record-agent-fixture.sh | tar -x -C daemon
```

モジュールのパス（`github.com/sudabon/webtabinal`）と `cmd/webtabinal/` ディレクトリ構成はそのまま変えていない（内部 import の書き換えを避け、上流との比較を容易に保つため）。

## Tabghostty で加えた変更

取り込み直すときは、この一覧の変更を当て直す。新しいファイルは、そのまま残せばよい。

### 追加したファイル

| ファイル | 内容 |
|---|---|
| `.gitignore` | ビルド成果物（`bin/`）と `internal/static/dist/*` を除く |
| `UPSTREAM.md` | このファイル |
| `scripts/pkg-config` | cgo に `Vendor/GhosttyVt.xcframework` を渡す pkg-config の代わり（phase6 design D1） |
| `internal/vtscreen/ghostty.go`、`ghostty_test.go` | libghostty-vt 版の画面モデル（`//go:build ghostty`。phase6 design D1） |
| `internal/vtscreen/open_charm.go` | 既定のビルド（`//go:build !ghostty`）の `Open`、`ModelName`、`LibraryVersion` |
| `internal/agentdetect/screens_test.go` | `-update-screens`（フィクスチャの最終画面。phase6 design D2） |
| `internal/agentdetect/manifests/agy.json` | `agy`（Antigravity CLI）用マニフェスト |
| `internal/agentdetect/agy_test.go` | `agy` の認識・バックグラウンド実行中判定のテスト |
| `internal/server/ws_binary.go`、`ws_binary_test.go` | バイナリフレーム（phase6 design D3） |
| `internal/server/testdata/binary_frames.json` | バイナリフレームの基準のバイト列（Go と Swift のテストが同じものを読む） |
| `internal/server/contract_test.go`、`testdata/probe_unauthorized.http` | トークン無しの `GET /api/config` への応答の記録（`X-Tabghostty-Daemon: 1` を含む。Swift のプローブのテストが、これをデーモンだと認めるかを確かめる） |
| `internal/server/capabilities.go`、`capabilities_test.go` | デーモンの対応機能一覧（`capabilities()`、`GET /api/capabilities` ハンドラ。`add-capabilities-handshake` design D3・D4） |
| `internal/osc/program_status.go`、`program_status_test.go` | Program Status（OSC 7501）の報告と問い合わせの解析・検証・上限、問い合わせへの応答のバイト列、RIS の検出のテスト（`add-program-status` design D1） |
| `internal/programstatus/`（`store.go`、`store_test.go`） | セッションごとの Program Status のレコード（置き換え、子孫の `clear`、寿命、見た `done`・`error`、256 件のあふれ）、集約、表示用テキストの見えない書式文字の除去（`add-program-status` design D3） |
| `internal/agentdetect/program_status_test.go` | 申告が画面からの推定より優先されること、申告が消えたら推定に戻ること（`add-program-status` design D4） |
| `internal/session/program_status_test.go` | 問い合わせへの応答（`CSI c` より先に書くこと）、設定で無効にしたときの動き、`Manager` への組み込み（`add-program-status` design D2・D5） |
| `internal/server/notify_program_test.go`、`program_frames_test.go` | `agent_done`・`agent_error` の通知と重複排除、`agent_state` と `sessions` の新しい項目、`program_status` の宣言と `hello` の送り直し（`add-program-status` design D6） |
| `tests/fixtures/agents/agy/1.5.19/` | `agy` 1.5.19 の入力フィクスチャ（`case.json`、`metadata.json`、`stream.raw`） |
| `tests/fixtures/agents/**/screen.txt`、`screen.meta.json` | `make screens` が生成する最終画面（取り込み直した後は `make screens` で作り直す） |
| `internal/resume/`（`quote.go`、`rules.go`、`osc7577.go`、`record.go` とそれぞれの `_test.go`） | `add-precise-agent-resume`（`openspec/changes/add-precise-agent-resume`）: `argv` を POSIX のシングルクォートでつないだ 1 行にする `Join`、信頼ルール（組み込みの `claude`・`codex`・`pi`、`restore.trust`・`restore.trust_disabled` からの組み立て、語単位の照合、`<uuid>`・`<path>`・`<id>`、`dir`、512 文字）、OSC 7577 の報告の検証（文法 → MAC → 時刻 → 所有者 → 中身・`need` → 信頼ルール、結果は `Discard`・`RejectOwner`・`Clear`・`Accept`）、セッションごとの再開レコード（フックの枠と `pid` ごとの枠、最後に受理した `time`、16 枠） |
| `internal/resume/testdata/resume-wrap.sh` | `add-precise-agent-resume`: OSC 7577 の報告（`pi --session <uuid>`）を自分の `pid` で出してから引数のコマンドを `exec` するテスト用の包み役（Rex の `resume-wrap` の例にならう） |
| `internal/session/resume.go`、`resume_test.go`、`resume_owner_test.go` | `add-precise-agent-resume`: 報告を PTY の読み取りから切り離して検証するゴルーチン（キュー 32 件）、所有者（シェルの子孫、64 段まで）の判定、所有者の終了での消去（1.5 秒後）、フックの記録の寿命（プロンプトが戻りエージェントが外れてから 1.5 秒）、`Manager.ResumeRecord`・`ReportHookResume`、ログに秘密を出さないこと、実際の PTY での `resume-wrap.sh` のテスト |
| `internal/agentdetect/process_parent_test.go` | `add-precise-agent-resume`: `ParentPID` のテスト |
| `internal/server/resume_test.go` | `add-precise-agent-resume`: `PUT /api/sessions/{id}/resume` の 204・422・400・401 のテスト |
| `cmd/webtabinal/resume_report.go`、`resume_report_test.go` | `add-precise-agent-resume`: `resume-report --agent claude`（SessionStart フックの入力から `PUT /api/sessions/{id}/resume` を送る。常に 0 で終わり、2 秒で打ち切り、標準出力に書かない）とそのテスト（`TestMain` で、テストのバイナリを `main()` として子プロセスで動かす） |
| `cmd/webtabinal/shutdown_test.go` | `add-precise-agent-resume`: 停止のときに `Recorder.Stop` が `Manager.Close` より先に走り、最後のスナップショットに再開レコードが載ることのテスト |
| `internal/vtscreen/terminal_snapshot.go`、`ghostty_snapshot_test.go`、`snapshot_purego_test.go` | `snapshot-attach`（`openspec/changes/snapshot-attach` design D1）: `TerminalEncoder`（libghostty-vt の Terminal Snapshot のエンコードの口。`Screen` とは別）と `TerminalMemoryReporter`（計測用）。ghostty 版のテスト（スクロールバック、シーケンスの途中でのエンコード、アイドル時の圧縮、閉じた・使えない端末、continuation の上限）と、純 Go 版が Snapshot を作らないことのテスト |
| `internal/session/attach_test.go`、`snapshot_bench_test.go` | `snapshot-attach` design D2・D8: 大量の出力の中で `BeginAttach` を繰り返し、チャンクの通し番号に抜けも重複も無いこと（Snapshot と replay）。30 セッションのメモリとエンコードの時間の計測（`TABGHOSTTY_BENCH=1`、`docs/performance.md`） |
| `internal/server/snapshot_attach_test.go`、`snapshot_purego_test.go`、`snapshot_vectors_test.go`、`testdata/snapshot_attach/vectors.json` | `snapshot-attach` design D3・D5: Snapshot での attach の交渉とフレームの順序、replay に戻る条件、1 MiB ずつの分割、`caps` の `snapshot:<版>`、リングバッファより前の状態の復元、止まったクライアント、Snapshot と live の出力の一致。純 Go 版の `caps` と attach。Swift のテストと共有する基準の Snapshot（`-update-snapshot-vectors` で作り直す） |
| `cmd/webtabinal/automation.go`、`automation_test.go` | `add-automation-cli`（`openspec/changes/add-automation-cli` design D1〜D3）: 自動化のサブコマンドの共通部分。`runAutomation`（設定の読み込み、`SIGINT`・`SIGTERM` で 130・143）、`requireAutomation`（`GET /api/capabilities` の `automation` を確かめ、無ければ `GET /api/config` で「デーモンが古い」と「設定で無効」を分ける）、TARGET の解決（`self` → 完全な ID → 4 文字以上の前方一致 → メモ → 位置。あいまいなら 3）、HTTP の応答から終了コード（0〜4）、コマンドの終了コードを 0〜255 にする `commandExitCode`、イベントストリームの読み取り。テストは偽のデーモン（`httptest`）で行い、`main()` は `TestMain` の子プロセスで確かめる |
| `cmd/webtabinal/ls.go`、`new.go`、`send.go`、`capture.go`、`wait.go`、`events.go`、`focus.go` とそれぞれの `_test.go`、`stream_helpers_test.go` | `add-automation-cli` design D2・D4〜D9: `ls`（`-q`・`--json`）、`new`（`-c`・`--memo`・`--focus`・`--json`・`-- CMD...`、`--wait` は作成の前にイベントを購読する）、`send`（TEXT・標準入力・`--key` の表・`--submit`、64 KiB ずつ）、`capture`（`--lines`・`--scrollback`・`--format text|vt`・`--trim`）、`wait`（`--until command-exit|agent:idle|agent:blocked|agent:done|exit`・`--timeout`・`--json`、`end`（`overflow`）で購読し直す）、`events`（`--session`・`--json`）、`focus`。偽の NDJSON のストリームを流すテスト用の部品 |
| `cmd/webtabinal/skill.go`、`skill_test.go` | `add-automation-cli` design D11: `skill print`（このバイナリの絶対パスを埋め込んだ Claude Code の `SKILL.md`。特別な文字を含むときだけ引用符で囲む）と `skill install [--force]`（`~/.claude/skills/tabghostty/SKILL.md` だけを `O_EXCL`、`--force` なら `O_TRUNC` で書く） |
| `internal/server/events.go`、`events_test.go` | `add-automation-cli` design D7: `GET /api/events` のイベントバス（`seq`・`at`、購読者ごとに容量 256 のキュー、`?session=` の絞り込み、あふれた購読者だけを `end`（`overflow`）で終える、`closeAll`・`shutdown`、前回の一覧との差分からの `session_created`・`session_closed`）とハンドラ（最初の行の `sessions` と購読の登録をバスのロックの中で行う、1 行ずつ flush、書き込みの期限 10 秒） |
| `internal/server/automation.go`、`automation_api_test.go`、`screen_test.go`、`screen_purego_test.go` | `add-automation-cli` design D4〜D6・D9・D10: `automation.enabled` の確認（無効なら `403 {"error":"automation_disabled"}`）、`Hub.activate`、`POST /api/sessions/{id}/focus`・`/input`、`GET /api/sessions/{id}/screen`、作成の `command` の検証。テストは、受け取ったバイトをファイルに残す小さなシェル（`stty raw` と `cat`）で PTY に届いたものを確かめる。画面は、セッションの端末とリングバッファの経路の結果が同じこと（ghostty 版）と、純 Go 版の `409 screen_unavailable` |
| `internal/session/capture.go` | `add-automation-cli` design D6: `Session.CaptureScreen`・`Manager.CaptureScreen`（セッションの端末が書き出せてスクロールバックを持てば `feedMu` の中でそこから（`source: "terminal"`）、無ければ今の大きさの一時的な端末にリングバッファを流して（`source: "ring"`）） |
| `internal/vtscreen/capture.go` | `add-automation-cli` design D6: 任意の口 `Capturer`（`Screen` とは別）、`CaptureOptions`（範囲・`--lines`・`text`・`vt`・trim）、`Capture`、行の分割・補い・trim |
| `internal/session/closed.go`、`closed_test.go` | `add-undo-close-tab` design D5: 最近閉じたタブの一覧（元の ID、cwd、メモ、ミュート、位置、エージェント、再開レコードの写し、閉じた時刻。閉じた順の番号で新しい順に並べ、10 件を超えたら最も古いものを捨てる。メモリだけ） |
| `internal/session/undo.go`、`manager_undo_test.go` | `add-undo-close-tab` design D1・D3〜D7・D12: 利用者が閉じる `Delete`（猶予があり終了していなければ隠す、それ以外はすぐ終わらせて一覧へ）、猶予のタイマーと締め切り（`expire`）、隠したセッションのシェルが終わったときの `retireHidden`、`ReopenClosed`（猶予の間は同じ `*Session` を元の位置へ、2 段目は `CreateRestored` で新しいタブを作り、信頼ルールを通った再開レコードは実行、そうでなければ `restore.ResolveCommand` の再開コマンドを置くだけ）、`ClosedTabs`、`SetOnHide`・`IsHidden`。「隠した状態から出る」移り変わりは `m.mu` の中で `hidden` から消した者だけが進める。テストは `/bin/sh` の実際のシェル（`trap ... HUP` で SIGHUP を確かめる）と、締め切りと戻すのを同時に 100 回呼ぶ `-race` のテスト |
| `internal/server/undo_close_test.go` | `add-undo-close-tab` design D2・D8: 隠したセッションの `output`・`attach`・`input`・`resize`・`state`・OSC の `notify`・フックの `notify`、隠れている間に `blocked` になったセッションを戻しても `notify` が出ないこと、`POST /api/sessions/reopen-closed`・`GET /api/sessions/closed`（新しい順、再開レコードの中身を出さない、401）、`undo_close` の宣言 |
| `cmd/webtabinal/undo_close_restore_test.go` | `add-undo-close-tab` design D1・D12: 隠したセッションが記録係の観測に入らず、次の比較で `restore.json` から外れること、猶予の間に止めると最終のスナップショットに入らず、プロセスが終わり、次の起動で作られないこと（`restore.go` は変えていない） |
| `internal/agentdetect/procargs.go`、`procargs_test.go` | `resume-keep-flags`（`openspec/changes/resume-keep-flags` design D2）: `KERN_PROCARGS2` の中身から引数だけを解く `ParseProcArgs`（`argc` は 1〜4096、`argc` 個を読んだところで止め、後ろの環境変数には触れない。エラーに中身を出さない。ビルドタグ無し）と、合成したバッファでの表のテスト |
| `internal/agentdetect/procargs_darwin.go`、`procargs_darwin_test.go`、`procargs_other.go` | `resume-keep-flags` design D2: `ProcessArgv`（darwin は `unix.SysctlRaw("kern.procargs2", pid)`、それ以外は `errors.ErrUnsupported`）と、子プロセスの `/bin/sleep 30` と終わったプロセスでのテスト |
| `internal/resume/flags.go`、`flags_test.go` | `resume-keep-flags` design D3: `ClaudeArgs`（`claude`・`…/claude`・`node …/claude`）、`ParseAllow`（`restore.keep_flags` から許可リスト。不正な項目と重複は捨てて返す）、`KeepFlags`（`--` まで、許可リストのフラグと検査に通った値だけ、`--name=value` をそろえる、`--permission-mode bypassPermissions` は `--dangerously-skip-permissions` を書いたときだけ。冪等）、`IsPrintRun`、`FitsLine`（512 文字）、`FlagNames`（ログ用に名前だけ）とその表のテスト |
| `internal/session/resume_flags.go`、`resume_flags_test.go`、`resume_flags_darwin_test.go` | `resume-keep-flags` design D1・D4: Claude Code のフックの報告が信頼ルールに通った後に、フォアグラウンドのプロセスの引数を 1 回だけ読む（`ForegroundPID` → シェルなら読まない → `ProcessArgv`）。差し替えられる読み取り（`Manager.SetForegroundArgvReader`）、print の実行の拒否、記録するフラグとログの理由（フラグの名前だけ）。偽の読み取りでのテストと、darwin の本物の `bash`（`claude` という名前のシンボリックリンク）でのテスト |
| `internal/server/resume_flags_test.go` | `resume-keep-flags`: `PUT /api/sessions/{id}/resume` でのフラグの記録、print の実行の 422、報告の `argv` に混ぜたフラグの 422、`PATCH /api/config` の `restore.keep_flags` の反映と 400、合成した `KERN_PROCARGS2`（環境変数を含む）を通して一覧・応答・ログにフラグの値も環境変数も出ないことのテスト |
| `internal/restore/screens.go`、`screens_test.go` | `restore-scrollback`（`openspec/changes/restore-scrollback` design D3・D4・D6）: 停止時に保存するタブの画面（`restore-screens/<order>.vt`）。`MaxScreenBytes`（2 MiB）、`TrimScreen`（古い側を行の単位で切り、1 行で収まらなければ CSI と UTF-8 の文字の途中を避けて切る。先頭に `ESC[0m`）、`RemoveScreens`、`PrepareScreens`（0700）、`WriteScreen`（0600、`CreateTemp` → `Rename`、空の画面は書かない）、`LoadScreen`（中身と更新時刻）、`Separator`（薄い色の「── MM/DD HH:MM のセッションから復元 ──」）とそのテスト |
| `internal/session/manager_list_test.go` | `fix-manager-list-deadlock`（`openspec/changes/fix-manager-list-deadlock` design D3）: `List` を `m.mu` の読み取りロックの中で止め（セッションの `s.mu` を持つ）、書き込みロックを待つゴルーチン（`SetHooks`、タブを閉じる `remove`）が `TryRLock` で見えてから進めても、`List` と書き込み側の両方が終わることの決定的なテスト。並べ替えと重なった一覧が、各タブちょうど 1 回、`Order` が 0 から順、古い順か新しい順のどちらかであることのテスト |
| `internal/server/list_stall_test.go` | `fix-manager-list-deadlock` design D3: 報告された再現の形。`/bin/sh` の 4 つのタブ（1 つは `exit 0`）を猶予 0 で `DELETE /api/sessions/{id}` で続けて閉じながら、別のゴルーチンで `GET /api/sessions` と `broadcastSessions` を繰り返し、すべてが 5 秒以内に答え、最後の一覧が残ったタブだけであることを確かめる。止まった `Manager` で `Close` が終わらなくてもテストが固まらないよう、後片付けにも期限を付ける |
| `internal/session/restore_size_test.go` | `restore-tab-size`（`openspec/changes/restore-tab-size` design D2〜D4）: `RestoreSize` の表、`Info` のサイズ（作ったときと `Resize` の後。JSON には出ない）、`CreateRestored` が記録したサイズで PTY・画面モデル・シェル（`resize` の前の `stty size`）を作ること、同じサイズの `Resize` では `SIGWINCH` が出ず違うサイズでは出ることのテスト |
| `internal/tabgroup/group.go` | `add-tab-groups` のグループ定義。更新時と復元時に UUID とグループ名を共通の規則で検証する。 |
| `internal/session/groups.go`、`internal/session/groups_test.go` | `add-tab-groups` の配置の取得、リビジョンを照合した一括更新、復元と並行操作のテスト。 |
| `internal/server/groups_test.go` | `add-tab-groups` の認証、機能宣言、応答、初期同期と複数クライアントへの配信のテスト。 |

### 変更したファイル

| ファイル | 変更 |
|---|---|
| `go.mod`、`go.sum` | `go.mitchellh.com/libghostty v0.0.0-20261107144202-b13f277ddcb2` を追加する |
| `internal/vtscreen/adapter.go` | `Open` を `openCharm` に改名する（ビルドタグで `Open` を選ぶため） |
| `internal/vtscreen/adapter_test.go` | charmbracelet の内部を調べる 2 つのテストを、ghostty のビルドでは skip する |
| `internal/server/ws.go` | `clientMsg.Binary`、`wsClient.binary`、attach での記録、replay と output と attach 中の出力のバイナリ送信（replay は 1 MiB ずつ。replay と attach 中の出力は、送信キューが半分まで空くのを待ってから積む）、`send` から `sendBytes` を分ける、`writeClient` でメッセージの種類を選ぶ、初期同期で `sessions` より前に `hello` を送る |
| `internal/paths/paths.go` | `AppName` を `"Tabghostty"`、`CLIName` を `"tabghostty-daemon"` に変更（サポートディレクトリ・ログディレクトリを独立化） |
| `internal/config/config.go`、`config_test.go` | 既定ポートを `8643` に変更し、テストのパス・ポートを更新。`restore-all-tabs`: `restore.shell_tabs`（既定 `true`。補わない）と `restore.max_shell_tabs`（既定 32、0 は既定に補う、`PATCH` では 1〜64）を追加し、そのテスト（古い設定・明示した `false`・範囲・一部だけの `PATCH`）を追加 |
| `internal/launchd/launchd.go`、`launchd_test.go` | `Label` を `"com.tabghostty.daemon"` に変更し、テストを更新 |
| `internal/server/server.go`、`server_test.go`、`image_test.go`、`notify_hook_test.go`、`snapshot_test.go` | 認証 Cookie 名を `"tabghostty_token"` に変更、全レスポンスに `X-Tabghostty-Daemon: 1` ヘッダーを付与し `LoopbackListening` で検証、ヘッダー無し 401（webtabinal 相当）の拒否テストを追加、`GET /api/capabilities` のルートを追加 |
| `internal/integration/`（`inject.go`, `inject_test.go`, `integration.go`, `integration.zsh`, `integration.bash`, `zdot/*`, `bash-inject/bashrc`） | 環境変数・関数名・内部変数接頭辞を `TABGHOSTTY_*` / `__tabghostty_*` / `__tg_*` に分離 |
| `internal/session/session.go`、`shellenv_test.go`、`shellexit_test.go`、`locale_test.go`、`manager_test.go`、`manager_memo_test.go`、`restore.go` | セッション環境変数を `TABGHOSTTY_SESSION_ID` に変更、`dropForeignShellHooks` で親環境のすべての `WEBTABINAL_*` および `TABGHOSTTY_*` を除去、関連テストを更新。`restore-all-tabs`: `restore.go` の `CreateRestored` に `notificationsMuted` を足し、メモとは別に `Patch(nil, &muted)` でミュートを当てる（メモが拒否されてもミュートは戻る）。`manager_memo_test.go` にそのテストを追加 |
| `internal/agentdetect/registry.go`、`loader_test.go`、`identity.go`、`identity_test.go`、`types.go`、`golden_test.go` | マニフェスト既定ディレクトリのコメント・テストを `Tabghostty` へ更新、同一ランク一致時のローカルマニフェスト優先、`IDAgy` 定数と `golden_test.go` の検証対象追加 |
| `cmd/webtabinal/`（`main.go`, `notify.go`, `notify_test.go`, `hooks.go`, `hooks_test.go`, `snapshot.go`, `client.go`, `restore.go`, `restore_live_test.go`, `restore_test.go`） | `sessionEnvVar` を `"TABGHOSTTY_SESSION_ID"` に変更、`WEBTABINAL_SESSION_ID` がある入れ子環境では環境変数由来の `TABGHOSTTY_SESSION_ID` を無視するよう修正、出力メッセージと既定ポートを `Tabghostty` / `8643` に統一、`runServe()` のプレースホルダ警告ログを削除。`restore-snapshot-v2`: `restore_test.go` に、版 1 の `restore.json` からの復元のテストを追加。`restore-all-tabs`: `restore.go` の `observedFrom` が `NotificationsMuted`・`Exited` を埋め、`runRestore` が記録したミュートでタブを作り、シェルの項目には何も入力しない（ログは `shell tab at ... reopened`、`skipped ... (shell)`、種類ごとのまとめ）。`restore_test.go`（混ざった順序、ミュート、`restore.shell_tabs`、版 1・版 2 のエージェントだけの記録、再開に失敗したタブはシェルとして戻る）と `restore_live_test.go`（実際のシェルで、ミュートしたシェルのタブに何も入力されない）にテストを追加 |
| `internal/static/static.go`、`placeholder/index.html` | ネイティブアプリ専用案内ページへ更新し、`placeholderMarker` を同期 |
| `internal/osc/parser.go` | `add-program-status`: `EventProgramStatus`・`EventProgramStatusQuery`・`EventProgramStatusRejected`・`EventTerminalReset` と `Event.Program`・`Event.Reject` を追加。`parseOSC` に、シーケンス全体の長さを渡し、`7501;` を OSC 7 より前に判定する。`Feed` が OSC の外の `ESC c`（RIS）を、走査済みの位置（`Parser.scanned`）を持って 1 回ずつ検出する |
| `internal/session/session.go` | `add-program-status`: `Session` に `programs`（`programstatus.Store`）と `programStatusEnabled` を持たせ、`CreateOpts.ProgramStatusEnabled` を追加。`handleEvents` で OSC 7501 の問い合わせに PTY へ直接答え（`writePTY` を `replyColorQueries` から切り出す）、無効なら問い合わせにも報告にも何もしない。受け取り・捨てた理由をログに出す（本文は出さない）。`Info` に `agent_state_message`・`agent_state_progress` |
| `internal/session/detect.go` | `add-program-status`: `observeEvent` で報告・RIS・プロンプト・コマンドの開始と終了を `Store` に渡し、集約を検出器に渡す。`ApplyStateConfig` で、`state.enabled` か `state.program_status` が `false` なら全セッションの記録を消す |
| `internal/session/manager.go` | `add-program-status`: セッションを作るときに `state.enabled && state.program_status` を読む関数を渡す。`enrich` で `agent_state_message`・`agent_state_progress` を写す。`handleExit` で `Store.OnExit` を呼ぶ |
| `internal/agentdetect/types.go`、`detector.go`、`engine.go`、`evaluate.go` | `add-program-status`: `StateDone`・`StateError`・`SignalProgram`、`Snapshot.Message`・`Snapshot.Progress`。`Detector.program`・`applied`、`Engine.OnProgramStatus`・`SetProgramStatus`。`recomputeLocked` が申告を先に見て、申告が消えた直後は申告しなかったように推定し直す。`finishLocked` が、申告の間だけ `signal`・`detail`・`message`・`progress` の変化でも通知する（`since` は状態か `agent` の変化でだけ進む）。`AgentID` は `identity` → `app` → `program` |
| `internal/server/ws.go` | `add-program-status`: `agentStateMsg` に `agent_state_message`・`agent_state_progress`。`broadcastStateFromEvent` が OSC 7501 の報告と RIS では `state` を送らない。`attentionEvent(prev, snap)` に `agent_done`・`agent_error`（`none` からは出さない、本文は `msg` か `Done`・`Error`）を足し、申告による `idle` では `agent_idle` を出さない。申告による通知の `source` は `program` |
| `internal/server/capabilities.go` | `add-program-status`: `program_status`（`state.enabled && state.program_status` の間だけ）と `broadcastHello` を追加 |
| `internal/server/capabilities_test.go` | `add-program-status`: 既定の設定で `caps` が空であることを前提にしていた 2 つのテストを、今の一覧（`hub.capabilities()`）と比べるように変更 |
| `internal/server/api.go` | `add-program-status`: `PATCH /api/config` の前後で `caps` が変わったら、接続中のクライアントに `hello` を送り直す |
| `internal/server/notify_scope_test.go` | `add-program-status`: テスト用の `agentHub` に検出エンジン（`eng`）を持たせる |
| `internal/config/config.go`、`config_test.go` | `add-program-status`: `state.program_status`・`state.notify_on_done`（どちらも既定 `true`）とそのテスト |
| `internal/restore/snapshot.go`、`snapshot_test.go`、`recorder.go`、`recorder_test.go`、`plan.go`、`plan_test.go` | `restore-snapshot-v2`: 復元スナップショットを版 2 にする（`Version = 2`、`KindAgent`、`Entry` の `kind`・`argv`・`resume_source`・`notifications_muted`。どれも `omitempty`）。`Load` が版 1 と版 2 を読み分け、版 1 の項目は `kind: "agent"` で、`argv`・`resume_source`・`notifications_muted` を捨てて読む。版 2 で `kind` の無い項目は `agent`。`Entries` が `Kind: KindAgent` を付け、`BuildPlan` が `agent` 以外の種類の項目を理由つきで飛ばす。`restore-all-tabs`（`openspec/changes/restore-all-tabs`）: すべてのタブを記録する（`KindShell`、`Observed` の `NotificationsMuted`・`Exited`。終了したタブと作業ディレクトリが空のタブは記録しない。再開コマンドが決まらないタブは `shell`）。どちらの種類にもミュートを記録する。`BuildPlan` が `shell` の項目も記録の順に戻し（`PlanItem` の `Kind`・`NotificationsMuted`）、上限を種類ごとに数える（`restore.max_sessions` と `restore.max_shell_tabs`）。`restore.shell_tabs` が偽ならシェルの項目を理由つきで飛ばす。ディレクトリと年齢の確認を `placeable` にまとめる。版は 2 のまま |
| `internal/osc/parser.go`、`parser_test.go` | `add-precise-agent-resume`: `7577;` で始まる OSC を `EventProgramResume`（`EventKind` の末尾。本文は `Event.Raw`、検証しない）にし、OSC 7 より前に判定する。`Event.ReceivedAt` を足す |
| `internal/session/session.go`、`manager.go`、`detect.go`、`shellenv_test.go`、`locale_test.go` | `add-precise-agent-resume`: セッションごとの `OSC7577_TOKEN`（32 バイトの base64url。root のときは作らない）を `shellEnv` で渡し、`dropForeignShellHooks` で親の `OSC7577_TOKEN` を落とす。`Session` に再開レコードと検証のキュー、`CreateOpts.OnProgramResume`、`Info.Resumable`（`resumable`）。`handleEvents` が報告に読み取った時刻を付け、`Manager` は報告をキューに積んでサーバーのフックへは渡さない。`pollFallback` で所有者の終了を確かめ、`EventPrompt` と `SubscribeAgent` でフックの記録の寿命を見る。`SetEngine` が購読を付け直す。`Manager.Close` を 2 回呼んでもよいようにする。`handleExit`・`Close` で検証のゴルーチンとタイマーを止める |
| `internal/agentdetect/process.go`、`process_stub.go` | `add-precise-agent-resume`: `ParentPID` を公開する（`psCommPPID` と同じ `ps` の読み方。unix 以外は `errors.ErrUnsupported`） |
| `internal/server/server.go`、`api.go` | `add-precise-agent-resume`: `PUT /api/sessions/{id}/resume`（本文 64 KiB まで。壊れた JSON は 400、無い・終了したセッションは 204、形か信頼ルールで落ちたら 422） |
| `internal/restore/recorder.go`、`recorder_test.go`、`plan.go`、`plan_test.go`、`snapshot.go` | `add-precise-agent-resume`: `Observed` の `Argv`・`ResumeSource` を `agent` の項目にだけ写す（空は `nil`）。`BuildPlan` が、従来の飛ばし方の後で `PlanOpts.Trust` に照らし、通った `argv` をクォートして打つ（`PlanItem.FromArgv`・`ArgvRejected`、`PlanOpts.FileExists`・`HomeDir`）。`argv` の項目どうしは `argv` が同じときだけ 2 本目を入力行に置く。`Trust` が無ければ従来どおり `argv` を使わない。`Recorder.Stop` を `nil` でも呼べるようにする。`Entry.Argv` のコメントを直す |
| `internal/config/config.go`、`config_test.go` | `add-precise-agent-resume`: `restore.trust`（`TrustRule`）・`restore.trust_disabled`（無ければ空）、`ValidateTrustRule` と `PATCH` での検証、`clone` での複製、そのテスト |
| `internal/config/config.go`、`config_test.go` | `add-attention-switcher`: `key_bindings.attention`（既定 `a`。空は未割り当て）。`applyDefaults` の `fillAttentionKey` で、無い・空・ほかの操作のキーと同じなら、`a` が空いていれば `a`、空いていなければ空にする（`toggle_sidebar` などに `a` を割り当てた古い config.json を有効なままにする）。`validateKeyBindings` で、空でなければ解析・Escape を検査し、4 つの操作のキーの重複を拒む（メッセージに `attention` を含める）。そのテスト（既定値、読み込みの補い、`PATCH` の受け入れ・補い・拒否・値を残す） |
| `internal/vtscreen/ghostty.go`、`adapter.go`、`open_charm.go` | `snapshot-attach`（design D1）: `Options.ScrollbackLines`・`CompressAfter`。ghostty 版の端末にスクロールバック（行数を設定するときはバイト数の上限を外す）と continuation の記録（64 KiB）を持たせ、`EncodeTerminalSnapshot`・`TerminalMemoryBytes` と、出力が 30 秒止まったら 1 回だけ `Compress(Full)` するタイマーを足す。`TerminalSnapshotSupported`（ghostty 版は libghostty-vt があれば true、純 Go 版は false） |
| `internal/session/session.go`、`manager.go` | `snapshot-attach`（design D1・D2）: `CreateOpts.ScrollbackLines`（`Manager.Create` が `scrollback_lines` を渡す）。`feedMu` と `outputSeq`、`readLoop` を「イベント（`feedMu` の外）→ `recordOutput`（`feedMu` の中で `Ring.Write`・画面モデル・`onOutput`）」の順にする。`BeginAttach`（`feedMu` の中で Snapshot か replay の中身を取り、クライアントを attach 中にする）と `AttachStart` |
| `internal/server/ws.go`、`ws_binary.go`、`ws_binary_test.go`、`capabilities.go`、`testdata/binary_frames.json` | `snapshot-attach`（design D3）: `clientMsg.Snapshot`。attach を `BeginAttach` に通し、`c.attach`・`c.replaying` などの初期化を `mark` に移す。`binary: true`・版の完全一致・端末が使えることがそろえば Snapshot を `0x04`…`0x05`（1 MiB ずつ、送信キューの空きを待つ）で送る。`wsMessageType` の範囲を `0x01`〜`0x05` にし、先頭のコメントの表を直す。`caps` に `snapshot:<libghostty-vt の版>`（ビルドだけで決める）。基準のバイト列に `0x04`・`0x05` を足す |
| `internal/agentdetect/fixture_replay.go`、`screens_test.go` | `snapshot-attach`（design D1）: フィクスチャを、セッションと同じスクロールバック（10,000 行）を持つ画面モデルで流す（スクロールバックが検出と `screen.txt` を変えないことも確かめる） |
| `cmd/webtabinal/`（`main.go`、`hooks.go`、`hooks_test.go`、`restore.go`、`restore_test.go`） | `add-precise-agent-resume`: `resume-report` サブコマンドと `usage()`、起動時に不正な信頼ルールをログに出す、停止を `stopRestoreAndSessions` にまとめる。`hooks print claude` に SessionStart（`resume-report --agent claude`）を足し、`note` を直す。`restoreSessions` に `ResumeRecord`、`observedFrom` がレコードを写す。`runRestore` が信頼ルールを `BuildPlan` に渡し、記録したコマンドをログに出さない。そのテスト |
| `cmd/webtabinal/main.go`、`client.go` | `add-automation-cli`: `ls`・`new`・`send`・`capture`・`wait`・`events`・`focus` を `runAutomation` に、`skill` を `runSkill` に振り分け、`usage()` にサブコマンドと終了コードを足す（`writeUsage`）。`client.go` にストリーム用の、全体のタイムアウトの無いクライアント（接続と応答のヘッダーだけ 5 秒）`daemonStreamClientFromConfig` |
| `internal/server/ws.go` | `add-automation-cli` design D7: `Hub.events`（`NewHub` が今の一覧から作る。起動時に復元したタブは `session_created` にしない）。`broadcastState`・`broadcastAgentState`・`broadcastNotify`・`notifyFromHook`・`onAgentSnapshot` の通知が、WebSocket に送るのと同じ payload をバスに渡し（バスはコピーに `seq`・`at` を付ける）、`broadcastSessions` が一覧の差分を渡す |
| `internal/server/api.go` | `add-automation-cli` design D4・D10: `POST /api/sessions` に `command`・`memo`・`focus`（検証してから作る。`command` か `focus` があれば自動化が無効のとき 403。`CreateWithMemo`、`SendWhenReady(command+"\r")`、`activate`）。`PATCH /api/config` で `automation.enabled` が `true` から `false` になったら全部のイベントストリームを `end`（`disabled`）で終える |
| `internal/server/server.go` | `add-automation-cli`: `GET /api/events`・`POST /api/sessions/{id}/input`・`GET /api/sessions/{id}/screen`・`POST /api/sessions/{id}/focus` のルート。`Run` で `RegisterOnShutdown` にバスの `shutdown` をつなぐ（開いたままのストリームで `Shutdown` が止まらないように） |
| `internal/server/capabilities.go` | `add-automation-cli`: `automation`（`automation.enabled` の間だけ）。`hello` の送り直しは `add-program-status` の仕組みをそのまま使う |
| `internal/session/session.go`、`manager.go` | `add-automation-cli` design D4: メモの検証を `Patch` から `ValidateMemo` に切り出す（作る前に確かめるため）。`Manager.Create` の中身を `create(cwd, memo)` にし、一覧に載せる前にメモを付ける `CreateWithMemo` を足す（`CreateRestored` は一覧を知らせた後にメモを付けるので、API の作成では使わない） |
| `internal/vtscreen/ghostty.go`、`open_charm.go`、`ghostty_test.go` | `add-automation-cli` design D6: ghostty 版の画面モデルが `Capturer`（libghostty の `Formatter` に、スクロールバックを含む画面の座標の selection で範囲を渡し、plain か VT で書き出す。`--lines` は plain・trim の書き出しから文字のある最後の行を求める）と `KeepsScrollback` を持つ。`CaptureSupported`（ghostty 版は true、純 Go 版は false）。そのテスト（スクロールバック、`--lines` の数え方、alternate screen、VT の SGR、trim、圧縮した後のスクロールバック） |
| `internal/config/config.go`、`config_test.go` | `add-automation-cli` design D10: `automation.enabled`（既定 `true`。補わない）とそのテスト（キーの無い設定、明示した `false` が読み込みと `PATCH` の後も残る、真偽値でない `PATCH` の拒否、`Public()` に出る） |
| `internal/session/manager.go` | `add-undo-close-tab` design D1・D3・D6・D12: **`Delete` の意味が「すぐ閉じる」から「利用者が閉じる（隠す）」に変わった**（`undo.go`）。今までの `Delete` の中身は内部の `remove` にし、`handleExit` の `close_tab_on_clean_exit` で閉じる経路は `remove` を呼ぶ（覚えない）。`handleExit` は先に `retireHidden` で隠したセッションを最近閉じたタブへ移す（`onExit`・`onChange` は呼ばない）。`Manager` に `hidden`・`closed`・`closeSeq`・`onHide`・`reopenSend`。公開の `Get` は隠したセッションを返さず（`List` は `order` を回るので自然に外れる）、内部の `lookup` は返す。`Reorder` は一覧にある ID だけを受け付ける。`Restart` の位置の移動を `moveToLocked` に切り出し、戻すときと共有する。`close` はタイマーを止めて `hidden` と最近閉じたタブを空にしてから閉じる。取り込み直すときは、`Delete` を呼ぶ箇所が `remove` と利用者の閉じ方のどちらであるべきかを当て直すこと |
| `internal/session/resume.go` | `add-undo-close-tab` design D7: `ReportHookResume`（`PUT /api/sessions/{id}/resume`）と、フックの記録の寿命を追う `subscribeResume` が、隠したセッションも見つける `lookup` を使う（隠れている間の `/clear` などを失わない） |
| `internal/server/ws.go` | `add-undo-close-tab` design D2: `NewHub` が `SetOnHide(detachHidden)` をつなぎ、隠したセッションをすべてのクライアントの `attach`・`replaying`・`pending`・`binary` から外す（`broadcastOutput` は変えない）。隠したセッションへの `attach` は無視し、引いた後に隠れたら attach を取り消す。`broadcastStateFromEvent`・`broadcastAgentState` は隠したセッションに何も送らず、`onAgentSnapshot` は `lastAgent` を更新してから放送と通知をやめる |
| `internal/server/api.go`、`server.go` | `add-undo-close-tab` design D8: `POST /api/sessions/reopen-closed`（`200` と `SessionInfo`、無ければ `404`）と `GET /api/sessions/closed`（`{"closed": [...]}`）。`DELETE /api/sessions/{id}` の応答は変えない |
| `internal/server/capabilities.go` | `add-undo-close-tab` design D9: `undo_close`（常に出す。`undo_close.grace_seconds` が `0` でも 2 段目から戻せるため） |
| `internal/config/config.go`、`config_test.go` | `add-undo-close-tab` design D10: `undo_close.grace_seconds`（既定 `10`。`PATCH` は 0〜300 の外を `400`、読み込みでは 0〜300 に丸める）とそのテスト |
| `go.mod` | `resume-keep-flags` design D2: `golang.org/x/sys` を indirect から直接の依存にする（版は `v0.41.0` のまま） |
| `internal/agentdetect/process.go`、`process_stub.go` | `resume-keep-flags` design D2: `foregroundPID` を `ForegroundPID` として公開する（unix 以外は `errors.ErrUnsupported`） |
| `internal/resume/record.go`、`record_test.go` | `resume-keep-flags` design D4: `Record.Flags`（フックの記録だけ。空は `nil`）、`SetHook` が `flags` を受け取りコピーで持つ、`Current` がコピーを返す。そのテスト（OSC 7577 の記録は持たない） |
| `internal/session/manager.go`、`resume.go`、`resume_test.go` | `resume-keep-flags` design D4: `Manager.readForegroundArgv`。`ReportHookResume` が、`agent` が `claude` で信頼ルールに通った報告について引数を読み、print の実行なら `ResumeRejectedError`（422、記録は変えない）、そうでなければ `SetHook` にフラグを渡し、ログに理由かフラグの名前を足す。テストの `SetHook` の呼び出しを直す |
| `internal/restore/snapshot.go`、`snapshot_test.go` | `resume-keep-flags` design D6・D7: `Entry.ResumeFlags`（`resume_flags,omitempty`）、版 1 の項目では `nil`。往復、空のときにキーが無いこと、`ResumeFlags` を持たない構造体でも読めることのテスト |
| `internal/restore/recorder.go`、`recorder_test.go` | `resume-keep-flags` design D6: `Observed.Flags`。`Entries` は `argv` があり `resume_source` が `hook:claude` でフラグが空でないときだけ `resume_flags` に写す（それ以外は `nil`） |
| `internal/restore/plan.go`、`plan_test.go` | `resume-keep-flags` design D6: `PlanOpts.KeepFlags`。`argv` から戻す `hook:claude` の項目に、今の許可リストで読み直したフラグを 512 文字に収まるときだけ足す（`PlanItem.KeptFlags`・`DroppedFlags`・`DroppedFlagNames`・`FlagsTooLong`。値は持たない）。重複の判定のキーを `Join(Argv)` にする。シェルでの往復のテスト |
| `internal/config/config.go`、`config_test.go` | `resume-keep-flags` design D5: `restore.keep_flags`（`DefaultKeepFlags`、無い・`null` なら既定、`[]` は残す）、`ParseKeepFlag`・`ValidateKeepFlags` と `PATCH` での検証（形、64 文字、`--continue`・`--resume`・`--print`・`--session-id`、重複）、`clone` での複製、そのテスト |
| `cmd/webtabinal/main.go`、`restore.go`、`restore_test.go` | `resume-keep-flags` design D5・D6: 起動時に不正な `restore.keep_flags` の項目をログに出す（`logKeepFlagProblems`）。`observedFrom` がフラグを写し、`runRestore` が `ParseAllow` で `PlanOpts.KeepFlags` を渡し、ログに足したフラグと捨てたフラグの名前と数だけを出す。版ずれ（版 1、`resume_flags` の無い版 2、フラグ無しの記録、設定ファイルの既定と `[]`）のテスト |
| `internal/vtscreen/screen.go`、`ghostty.go`、`open_charm.go`、`ghostty_test.go`、`adapter_test.go`、`snapshot_purego_test.go` | `restore-scrollback` design D2: 任意の口 `FinalExporter`（`ExportFinalVT`。`Screen` とは別）と `FinalExportSupported`（ghostty 版は true、純 Go 版は false）。ghostty 版は `s.mu` の中で、代替画面なら `ESC[?1049l` で主画面に戻し（戻らなければ `ErrUnavailable`）、VT のフォーマッタ（extras 無し、`Unwrap`・`Trim`、選択無し）でスクロールバックを含めて書き出し、以後その画面モデルを使えなくする。そのテスト（スクロールバック・SGR・折り返し・CRLF、モードなどが出ない、代替画面、書き出した後、圧縮した端末）と、charmbracelet の画面が実装しないことのテスト（インスタンスを作らずに型で確かめる） |
| `internal/session/session.go`、`manager.go`、`restore.go`、`undo.go`、`restore_test.go`、`manager_memo_test.go` | `restore-scrollback` design D2・D5: `CreateOpts.Preamble`（`readLoop` の前にリングバッファと画面モデルに入れる。OSC の解析・`onOutput`・チャンクの通し番号を通さない）、`Session.ExportFinalScreen`（`feedMu` の中）と `Manager.ExportFinalScreen`。`create(cwd, memo, preamble)`、`CreateRestored` に `preamble`（`undo.go` は `nil`）。そのテスト |
| `internal/restore/recorder.go`、`recorder_test.go` | `restore-scrollback` design D1: `Observed.ID`、`Recorded`（項目とセッション ID）、`RecorderOpts.Final`。`Tick` の中身を、項目と ID の組とディスクと一致したかを返す `tick` に分け、`Stop` だけが一致したとき（書いた、または変わっていない）に `Final` を呼ぶ。`Entries` の判定と `entriesEqual` は変えない。そのテスト |
| `internal/config/config.go`、`config_test.go` | `restore-scrollback` design D7: `restore.scrollback`（既定 `false`。補わない。真偽値でない `PATCH` は拒否）とそのテスト（古い設定、明示した `true`、一部だけの `PATCH` でほかの `restore.*` が残る） |
| `internal/paths/paths.go` | `restore-scrollback` design D4: `RestoreScreensDir`（`<support>/restore-screens`） |
| `cmd/webtabinal/`（`main.go`、`restore.go`、`restore_test.go`、`restore_live_test.go`、`undo_close_restore_test.go`） | `restore-scrollback` design D1・D4・D6: `observedFrom` が `ID` を埋める。`runRestore` に `screensDir`（`restore.scrollback` が真なら項目の `order` の画面を `TrimScreen` して区切りの行を付けて `CreateRestored` に渡し、どの道でも最後に `restore-screens` を消す）。停止時の `saveScreens`（前のファイルを消す、`enabled`・`scrollback`・`shell_tabs`・書き出せないビルドの条件、`ScreenSaveTimeout` 3 秒、セッション ID で選ぶ）を `RecorderOpts.Final` につなぐ（`defer` の順序は変えない）。そのテスト（`restore_live_test.go` の画面の持ち越しのテストは書き出せるビルドだけで動き、それ以外は skip） |
| `internal/session/manager.go` | `fix-manager-list-deadlock` design D1: `List` が `m.mu` の読み取りロックを持ったまま `enrich`（`AgentSnapshot` → `currentEngine` の `RLock`）を呼ばないようにした。並びとセッションの情報（`s.Info()`）は 1 回のロックの中で集め、エージェントの状態はロックを放してから足す。**取り込み元にも同じ形がある**（書き込みロックを待つゴルーチンがいると 2 回目の `RLock` が待たされ、`List` と書き込み側が互いを待ち続ける） |
| `internal/restore/snapshot.go`、`snapshot_test.go`、`recorder.go`、`recorder_test.go`、`plan.go`、`plan_test.go` | `restore-tab-size`（`openspec/changes/restore-tab-size` design D1・D3）: `Entry` の `cols`・`rows`（`int`、`omitempty`。範囲外の値でもスナップショット全体は読める）、版 1 の項目では 0。`Observed.Cols`・`Rows` をエージェントとシェルの両方の項目に写す（サイズだけが変わっても書き直す）。`PlanItem.Cols`・`Rows`（そのまま写し、範囲は作るときに確かめる）。版は 2 のまま |
| `internal/session/session.go`、`manager.go`、`restore.go`、`closed.go`、`undo.go`、`restore_test.go`、`manager_memo_test.go`、`manager_undo_test.go` | `restore-tab-size` design D2・D3: `Info.Cols`・`Rows`（`json:"-"`。クライアントへの一覧と `ls --json` は変えない）。`Size` と `RestoreSize`（両方が 1〜10000 のときだけそのサイズ、それ以外は 0 で既定の 120×40）。`create` と `CreateRestored` に `size` を足して `CreateOpts.Cols`・`Rows` に渡す（`Create`・`CreateWithMemo` は 0）。`closedEntry.Cols`・`Rows` を `entryFor` で埋め、`reopenEntry` がそのサイズで作る。猶予を過ぎて開き直したタブ・サイズの無い項目・猶予中に開き直したタブのサイズのテスト |
| `cmd/webtabinal/restore.go`、`restore_test.go`、`restore_live_test.go` | `restore-tab-size` design D2・D3: `restoreSessions.CreateRestored` に `size`。`observedFrom` が `Info` のサイズを写し、`runRestore` が `session.RestoreSize(item.Cols, item.Rows)` のサイズでタブを作る。`fakeManager` が渡されたサイズを記録する。正しい・無い・範囲外のサイズでタブの順番と自動で走るかが変わらないこと、実際のシェルで `resize` の前の `stty size` が記録したサイズになること、`Resize` したサイズが `restore.json` に書かれることのテスト |
| `internal/session/manager.go`、`internal/session/restore.go` | `add-tab-groups` の一覧と配置を同時に取得する。従来の並べ替えと全 ID の検査を共有し、再起動や復帰時は最初の配信から位置と所属を反映する。 |
| `internal/session/closed.go`、`internal/session/undo.go`、`internal/session/manager_undo_test.go` | `add-tab-groups` で猶予中と最近閉じたタブに元の所属を保持し、グループが残っている場合だけ戻す。 |
| `internal/restore/snapshot.go`、`internal/restore/snapshot_test.go`、`internal/restore/recorder.go`、`internal/restore/recorder_test.go`、`internal/restore/plan.go` | `add-tab-groups` の定義と各記録の所属をバージョン 2 の任意項目に追加。壊れた追加情報を除外し、配置だけの変更も比較・保存し、復元計画へ引き継ぐ。 |
| `cmd/webtabinal/main.go`、`cmd/webtabinal/restore.go`、`cmd/webtabinal/restore_test.go` | `add-tab-groups` で一覧と所属を同時に観測し、復元に成功した記録から新しいセッション ID へ所属を渡す。 |
| `internal/server/capabilities.go`、`internal/server/server.go`、`internal/server/api.go`、`internal/server/ws.go` | `add-tab-groups` の `tab_groups` 宣言と認証付き `PUT /api/tab-groups`。初期同期と一覧配信の順序を保ち、同じ時点の配置を送る。 |

## 取り込み元から引き継いだ既知の問題

- 既定のビルド（charmbracelet）で `go test -race` を実行すると、`internal/vtscreen` と、セッションを作る `internal/session`、`internal/server` のテストが data race で失敗する。
  - 取り込み元の `6dca08f` でも同じように失敗する。
  - 原因は、charmbracelet/x/vt の `Emulator.Close` と、`drainEmulatorReplies` の `Emulator.Read` の競合である。
  - そのため、`make daemon-test` は既定のビルドを `-race` なしで実行する。ghostty のビルドは `-race` 付きで実行し、通っている。同梱するデーモンは ghostty のビルドなので、この競合の影響を受けない。

## webtabinal 本体の修正を取り込む手順

1. webtabinal で、取り込みたいコミットを決める。
2. `daemon/` を作り直す。
   1. 上の「追加したファイル」を退避する。
   2. `daemon/` の中身を消し、上のコマンドでコピーし直す。
   3. 退避したファイルを戻す。
3. 「変更したファイル」の変更を当て直す（`git diff <取り込み前のコミット> -- daemon/<ファイル>` で、以前の変更を確かめられる）。
4. この表の「コミット」と「取り込んだ日」を更新する。
5. 次を実行して確認する。
   - `make daemon-test`
     - `TestUnauthorizedProbeResponseMatchesTheRecordedContract` が失敗したら（トークン無しの応答が変わった）、
       `cd daemon && go test ./internal/server -run TestUnauthorizedProbeResponseMatchesTheRecordedContract -update-contract` で記録し直す。
       その後の `make test` で、プローブがまだ同梱のデーモンを認めるかが分かる。
   - `make screens` と `make fixtures` を実行してから、`make test`（一致検証）
