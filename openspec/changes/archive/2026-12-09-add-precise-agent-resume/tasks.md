# Tasks

> 対象の spec: `agent-resume`（新規）、`session-restore`（ADDED。`restore-snapshot-v2` が先に入っていること）、`bundled-daemon`（「Standalone runtime identity」）。方針は design D1〜D18、指示書に無い判断は design「前提」A1〜A20。テストは先に書き、今のコードで失敗することを確かめてから実装する。テストのコマンドは `cd daemon && go test ./<パッケージ> -run <名前>`。

## 1. 事前の確認

- [x] 1.1 OSC 7577 の `need` キーの意味を、Rex Program Resume Protocol の原文（指示書の付録 B: https://www.superlogical.com/rex/docs/build/program-resume ）で確かめ、扱いを決める。あわせて design 前提 A4 の文法の細目（「全体で 2048 バイト」が本文か列全体か、知らないキー・重複したキーの扱い、`argv` と `clear` の関係、`clear` と `cwd`）と、MAC の組み立て（`pid=74877:time=1795543200:clear=1` の例）を原文と照らす。「記録せずにログに残す」で足りるならそのまま、違う扱いが要るなら、実装の前に `specs/agent-resume/spec.md`「Program resume reports with need」（と「Program resume report syntax」）と design の A3・A4・Open Questions を直す。決めた内容を design に書き、`openspec validate add-precise-agent-resume --strict` が通ることを確かめる
- [x] 1.2 Claude Code の現行の文書で、SessionStart フックの入力（`session_id`・`cwd`・`source` と、`source` の値 `startup`・`resume`・`clear`・`compact`）、matcher `""` がすべての `source` に当たること、終了コード 0 のときの標準出力が会話の文脈に足されることを確かめる。違いがあれば design D10・D11 と spec「Claude Code resume report command」を直す
- [x] 1.3 `add-program-status` がすでに入っているかを `git log` で確かめ、入っていれば `internal/osc/parser.go` の `EventKind` と `internal/session/session.go` のレコードの持ち方をその形に合わせて、以降の作業を当て直す（design D4）

## 2. `internal/resume`（純粋な部分）

- [x] 2.1 `internal/resume/quote_test.go` に、空白・`'`・日本語・空文字列を含む要素を `Join` でつなぎ、`sh -c 'printf "%s\n" "$@"' _ <行>`（`sh -c "printf … $LINE"` ではなく、行をシェルに読ませる形）で元の要素に戻るテストと、`["claude", "--resume", "<uuid>"]` が `'claude' '--resume' '<uuid>'` になるテストを書く。`internal/resume/quote.go` を実装し、`go test ./internal/resume -run Quote` が通ることを確かめる（spec「Typing a recorded argv」）
- [x] 2.2 `internal/config/config.go` に `TrustRule`、`RestoreConfig.Trust`・`TrustDisabled`、`Defaults()`・`applyDefaults`・`clone`（map と `Command` のコピー）、`ValidateTrustRule` と `validateRestore` での検証を足す（design D12・D15）。`config_test.go` で、`PATCH` の 400（空の名前、空の `command`、先頭の語が記号・`/` を含む、未知の `<name>`、制御文字、相対の `dir`、空の `trust_disabled`）、不正なルールを含む `config.json` でも `LoadOrCreate` が失敗しないこと、`Get()` の結果を書き換えても `Store` に響かないこと、キーが無ければ空になることを確かめ、`go test ./internal/config` が通ることを確かめる
- [x] 2.3 `internal/resume/rules_test.go` に、組み込みの 3 つ、余分な引数・`--continue`・UUID でない値の拒否、絶対パスの `argv[0]` の受理、相対パス（`bin/claude`）・似た名前（`claude-dev`）の拒否、`<path>`（存在するファイル／無いファイル／ディレクトリ）、`<id>` の文字と長さ、`dir`（中・ちょうど・外・`~/src` と `/Users/me/srcold`）、`trust_disabled`、同じ名前の利用者のルールでの置き換え、不正なルールの無視とログ、制御文字、つないだ 1 行の 512 文字の上限の表のテストを書く。`internal/resume/rules.go` を実装し、`go test ./internal/resume -run Rule` が通ることを確かめる（spec「Resume trust rules」「User resume trust configuration」）
- [x] 2.4 `internal/resume/osc7577_test.go` に次を書き、`internal/resume/osc7577.go` を実装して `go test ./internal/resume -run OSC7577` が通ることを確かめる（spec「Program resume report syntax」〜「Program resume reports with need」、design D5）
  - MAC: 固定のトークンで `pid=74877:time=1795543200:clear=1` の MAC を Go で計算し、`printf '%s' 'pid=74877:time=1795543200:clear=1:<トークン>' | shasum -a 256` の出力（先頭の 64 桁）と一致すること（`shasum` が無ければ skip）。1 桁違いの MAC と、別のトークンで計算した MAC は `Discard`
  - 文法: 2048 バイトは通り 2049 バイトは `Discard`、`mac` が最後でない、`pid` の重複、大文字の `mac`、`pid=0` は `Discard`。知らないキーは無視（MAC には含める）
  - 時刻: 時計を差し替え、±59 秒は通り ±61 秒は `Discard`、判定に `receivedAt` を使うこと
  - 中身: 改行を含む要素、不正な UTF-8、不正な base64、相対の `cwd`、`pid`・`time`・`mac` 以外のキーの重複、`argv` と `clear` の両方・どちらも無し、`clear=2`、65 要素の `argv` は `RejectOwner`（後段の拒否）。パディングの無い base64 は通る
  - 順序: MAC と所有者の両方で落ちる報告は `Discard`。`need=later` は `RejectOwner`（理由に `later`）、`need=argv,cwd` は `Accept`
- [x] 2.5 `internal/resume/record_test.go` に、フックの枠と `pid` の枠の置き換え、最新のレコードと、それが消えたときに 1 つ前に戻ること、`clear` で他の `pid` が残ること、`RejectOwner` でその `pid` だけ消え最後に受理した `time` は残ること、同じ `time` は通り古い `time` は `Discard`、別の `pid` は独立、所有者の終了で `time` も消えること、17 個目の `pid` で最も古い枠が消えることを書く。`internal/resume/record.go` を実装し、`go test ./internal/resume` 全体が通ることを確かめる（design D2、前提 A1・A2・A18）

## 3. セッションとマネージャ

- [x] 3.1 `internal/osc/parser_test.go` に、`7577;` で始まる OSC が `BEL` と `ESC \` のどちらで終わっても `EventProgramResume`（本文がそのまま `Raw` に入る）になり、`7;` などの既存の判定を乱さないテストを足す。`parser.go` を直し、`go test ./internal/osc` が通ることを確かめる（design D4）
- [x] 3.2 `internal/session/shellenv_test.go` に、`OSC7577_TOKEN` が 43 文字の base64url であること、2 つのセッションで値が違うこと、`OSC7577_TOKEN=parent-token` を持つ環境から作ったセッションの環境に `OSC7577_TOKEN` がちょうど 1 つあって `parent-token` でないこと、実効ユーザー ID を 0 に差し替えると `OSC7577_TOKEN` が無いことのテストを足す。`session.go`（トークンの生成、`shellEnv`、`dropForeignShellHooks`）を直し、`go test ./internal/session -run 'ShellEnv|Token'` が通ることを確かめる（spec `bundled-daemon`「Standalone runtime identity」、`agent-resume`「Program resume token」、design D3）
- [x] 3.3 `internal/agentdetect/process.go` と `process_stub.go` に `ParentPID` を公開し、`internal/resume` の子孫の判定（64 段まで、シェル自身は除く）に使う関数を `session` 側に作る。本物の子プロセス（シェル → `sh -c 'sleep 30'` → `sleep`）で、孫は子孫、シェル自身・別のプロセス（テストのプロセスの親など）は子孫でないことを確かめ、`go test ./internal/agentdetect ./internal/session -run 'ParentPID|Descendant'` が通ることを確かめる（spec「Program resume report ownership」、design D6）
- [x] 3.4 `Session` に `resume.Store` と検証用のキュー（容量 32）とゴルーチンを持たせ、`Manager.observeEvent` から `EventProgramResume` を積み、`Info.Resumable`、`resumable` が変わったときの `onChange`、`Manager.ResumeRecord(id)` を足す。テスト: `Info` を JSON にしたものに `resumable` があり、`argv` の要素・トークン・MAC を含まないこと。所有者の判定を止めておいても、報告の後の出力がリングバッファに届くこと。キューがあふれた報告はログに出て捨てられること。`go test ./internal/session -run Resume` が通ることを確かめる（spec「Resume record contents stay private」、design D2・D4）
- [x] 3.5 `pollFallback` に所有者の確認（`kill(pid, 0)`、`ESRCH` で 1.5 秒後に消去、`EPERM` は生存）を足す。本物の子プロセスを所有者にしたレコードが、プロセスの終了から 3 秒以内に消え、別の `pid` のレコードが残ることを確かめ、`go test ./internal/session -run OwnerExit` が通ることを確かめる（spec「Program resume record clearing」、design D7）
- [x] 3.6 フックの記録の寿命（design D8）を実装する。テスト（エンジンと時計を差し替える）: エージェントが外れてプロンプトが来ると、1.5 秒の直前にはまだあり、1.5 秒で消えて `resumable` が偽になる。猶予の間に受理した記録も消える。猶予の間に identity が戻れば残る。OSC 7577 のレコードは残る。`go test ./internal/session -run HookRecord` が通ることを確かめる（spec「Hook resume record lifetime」）
- [x] 3.7 ログに秘密を出さないことのテストを足す: ロガーの出力を集め、受理・`Discard`・`RejectOwner`（`need` による拒否を含む）・API の 422 のどの経路でも、トークン・MAC・本文・`argv` の要素（UUID を含む）が出ず、セッション ID・`pid`・理由が出ることを確かめる（spec「Resume record contents stay private」、前提 A3）
- [x] 3.8 `internal/resume/testdata/resume-wrap.sh`（先頭に `# Tabghostty:` の見出し）を置く。`$$` を `pid` にし、`date +%s`・`base64`・`shasum -a 256` で `pi --session <uuid>` の報告を組み立てて出力した後、引数のコマンドを `exec` する（包み役のプロセスが、包んだプログラムとして生き続ける形。所有者の確認が終わる前に `pid` が消えないようにする）。本物の `Manager`（`/bin/bash`）のセッションで `resume-wrap.sh sleep 5` を実行し、`ResumeRecord` が `pi --session <uuid>`（`source` は `osc7577`）になること、`sleep` が終わって約 3 秒で消えること、`OSC7577_TOKEN` を別の値にして実行すると記録されないこと、`need=x` を足すと記録されず（その `pid` のレコードが消え）ログに出ることを確かめる（`shasum`・`base64` が無ければ skip）。`go test ./internal/session -run ResumeWrap` が通ることを確かめる

## 4. API と CLI

- [x] 4.1 `internal/server/server.go` に `PUT /api/sessions/{id}/resume` のルート、`api.go` にハンドラ（design D9）を足す。`internal/server` のテストで、受理（204、`resumable` が真）、余分な引数・`--continue`・`source` の不一致・相対の `cwd`・空の `argv` の 422（レコードは変わらない）、壊れた JSON の 400、存在しない・`exited` のセッションの 204（何も記録しない）、空の `cwd` がセッションの `cwd` になり `dir` の判定に使われること、Bearer トークン無しの 401 を確かめ、`go test ./internal/server -run Resume` が通ることを確かめる（spec「Resume report API」）
- [x] 4.2 `cmd/webtabinal/resume_report.go`（先頭に `// Tabghostty:`）、`main.go` の `switch` と `usage()` を足す（design D10）。`resume_report_test.go` で、`httptest` のサーバーに対して、SessionStart の JSON から期待どおりの本文の `PUT` が届くこと、`source: "clear"` と新しい ID で 2 回目の本文が新しい ID になること、UUID でない `session_id`・`TABGHOSTTY_SESSION_ID` が無い・`WEBTABINAL_SESSION_ID` がある・`--agent` が無い／`codex` のときは何も送らず 0、デーモンが止まっているときと標準入力が閉じないときに 0 を約 2 秒で返すこと、テストのバイナリを子プロセスとして `resume-report --agent claude` で動かしたとき標準出力が空であることを確かめ、`go test ./cmd/webtabinal -run ResumeReport` が通ることを確かめる（spec「Claude Code resume report command」）
- [x] 4.3 `cmd/webtabinal/hooks.go` の `claude` の断片に `SessionStart`（matcher `""`、`<bin> resume-report --agent claude`）を足し、`note` を直す（design D11）。`hooks_test.go` で、出力が正しい JSON で `SessionStart` と `Stop` の両方があること、引用符とバックスラッシュを含むパスでも JSON として読めること、既存の `TestHooksPrintNeverTouchesAgentConfig` が通ることを確かめ、`go test ./cmd/webtabinal -run HooksPrint` が通ることを確かめる（spec「Claude Code hook snippet reports the session」）

## 5. 復元

- [x] 5.1 `internal/restore/recorder.go` の `Observed` に `Argv`・`ResumeSource` を足し、`Entries` が記録するタブにだけ写す（design D13、前提 A13・A14）。`recorder_test.go` で、項目に `argv`・`resume_source` が入り `cwd` はタブのものであること、レコードの変化と消去で次の比較が書き直すこと、エージェントの無いタブはレコードがあっても記録されないこと、`nil` と空のスライスで余計な書き込みが起きないことを確かめ、`go test ./internal/restore -run 'Entries|Recorder'` が通ることを確かめる（spec「Recording resume commands」）
- [x] 5.2 `cmd/webtabinal/restore.go` の `restoreSessions` に `ResumeRecord(id)` を足し、`observedFrom` がレコードを `Observed` に写す。`TestObservedFromCarriesTheRecorderFields` を広げて通ることを確かめる
- [x] 5.3 `internal/restore/plan.go` に `PlanOpts.Trust`・`FileExists`・`HomeDir`、`PlanItem.FromArgv` と信頼ルールに通らなかった理由、`argv` をキーにした `Autorun` の判定を足す（design D13）。`plan_test.go` で、同じディレクトリで会話 ID の違う `claude` の 2 項目が両方 `'claude' '--resume' '<それぞれの ID>'` を `Autorun: true` で受け取ること、まったく同じ `argv` の 2 本目は `Autorun: false`、`argv` のある項目と無い項目が同じディレクトリで両方実行されること、信頼ルールに通らない `argv` の項目が `claude --continue` で C2 の重複の判定に加わること、`trust_disabled: ["claude"]` で `claude --continue` に戻ること、`restore.commands` で空にしたエージェントは `argv` があっても飛ばすこと、`argv` の項目も `max_sessions` に数えること、版 1 から読んだ項目が `claude --continue` になることを確かめ、`go test ./internal/restore -run Plan` が通ることを確かめる（spec「Restoring entries from recorded argv」「Entries with the same recorded argv run once」）
- [x] 5.4 `runRestore` で設定から信頼ルールを組み立てて `BuildPlan` に渡し、`FromArgv` の項目のログからコマンドを除き、信頼ルールに通らなかった理由をログに出す。`cmd/webtabinal/restore_test.go` で、会話 ID の違う `claude` の 2 項目（同じディレクトリ）を持つ版 2 の `restore.json` から、2 つのタブがそれぞれ `'claude' '--resume' '<ID>'\n` を受け取り、ログに UUID が出ないこと、版 1 の `restore.json` からも `claude --continue\n` で戻ることを確かめ、`go test ./cmd/webtabinal -run RunRestore` が通ることを確かめる
- [x] 5.5 `runServe` の停止を `stopRestoreAndSessions(recorder, mgr)` にまとめる（design D14）。(a) 偽物で `Recorder.Stop` が `Manager.Close` より先に呼ばれること、`recorder` が `nil` でも `Close` が呼ばれること、(b) 本物の `Manager`（`/bin/bash`）と `Recorder` で、エージェントを検出したセッション（エンジンを差し替える）にフックの記録を入れてから `stopRestoreAndSessions` を呼ぶと、`restore.json` の項目に `argv` があることを確かめ、`go test ./cmd/webtabinal -run Shutdown` が通ることを確かめる（spec「Recording resume commands」の「Shutdown keeps the record」）

## 6. 作法と文書（指示書 §1.1）

- [x] 6.1 新しいファイル（`internal/resume/*.go` とテスト、`internal/resume/testdata/resume-wrap.sh`、`cmd/webtabinal/resume_report.go` とテスト）の先頭に、`ws_binary.go` と同じ形の `// Tabghostty:`（スクリプトは `# Tabghostty:`）の見出しで、出どころと `openspec/changes/add-precise-agent-resume` を書く。`grep -L 'Tabghostty:'` で漏れが無いことを確かめる
- [x] 6.2 `daemon/UPSTREAM.md`「Tabghostty で加えた変更」の「追加したファイル」に 6.1 のファイルを、「変更したファイル」に `internal/osc/parser.go`・`parser_test.go`、`internal/session/session.go`・`manager.go`・`detect.go` とテスト、`internal/agentdetect/process.go`・`process_stub.go`、`internal/server/server.go`・`api.go` とテスト、`internal/restore/recorder.go`・`plan.go` とテスト、`internal/config/config.go`・`config_test.go`、`cmd/webtabinal/`（`main.go`・`hooks.go`・`hooks_test.go`・`restore.go`・`restore_test.go`）を、内容と change 名つきで足す。モジュールのパスと `cmd/webtabinal/` の構成を変えていないことを `git diff --stat` で確かめる
- [x] 6.3 README を直す: 「エージェント通知フックの設定」に SessionStart の役割（タブごとの会話の再開）、`hooks print claude` の新しい断片、`resume-report` が何も出力しないこと、フックを入れなければ今までどおり `claude --continue` であること、アプリを戻したら SessionStart を外すことを書く。「セッションの復元」の説明に、`restore.trust`（`command`・`dir`、`<uuid>`・`<path>`・`<id>`、組み込みの 3 つ、同じ名前での置き換え）と `restore.trust_disabled`、`restore.commands` の上書きより信頼された会話 ID が優先されること（従来に戻すなら `trust_disabled`）、設定画面には出ないことを書く。プログラムの作者向けに、`OSC7577_TOKEN` と OSC 7577 の受け付け方（root のときは無効）を短く書く。`hooks print claude` の実際の出力と README の例が一致することを確かめる

## 7. 版ずれの確認（指示書 §1.2）

- [x] 7.1 フックを入れていない場合のテストを足す: エージェント（`claude`）を検出したがレコードの無いセッションを記録すると、項目に `argv` が無く、その `restore.json` から `runRestore` が `claude --continue\n` を送ることを、`cmd/webtabinal` のテストで確かめる（design D16）
- [x] 7.2 `resume-report` を、`PUT /api/sessions/{id}/resume` に 404 と 405 を返すサーバー（古いデーモンの代わり）に向けて動かし、0 で終わることを確かめる
- [x] 7.3 `PlanOpts.Trust` を渡さない `BuildPlan` は、`argv` のある項目でも従来のコマンドを使う（C2「Recorded argv requires a trust check」の「Untrusted argv falls back」が、信頼の判定の無い呼び出しで成り立ち続ける）ことを `plan_test.go` で確かめる。この change を戻したデーモン（C2 だけ）が `argv` 付きの版 2 を読んでも、従来のコマンドで戻ることの裏づけにする（design D16）

## 8. 検証（指示書 F2.6）

- [x] 8.1 `make daemon-test`（既定のビルドと `-race -tags ghostty` のビルド）がすべて通ることを確かめる（`ghostty-vt not found` で古い `/private/tmp` のパスが出るときは、Go のキャッシュが古い。`GOCACHE` を分けて実行し直す）
- [x] 8.2 `make test`（Swift）が通ることを確かめる（アプリは変えていない。`resumable` を無視することの回帰の確認）
- [x] 8.3 `openspec validate add-precise-agent-resume --strict` が通ることを確かめる
- [x] 8.4 （要手動確認）`make install` の後、README「更新の手順」でデーモンを入れ替え、`hooks print claude` の断片を `~/.claude/settings.json` に入れる。同じディレクトリで Claude Code を 2 本動かし、それぞれで別の話をする。`curl -s -H "Authorization: Bearer <config.json の auth_token>" http://127.0.0.1:8643/api/sessions` で 2 本とも `resumable: true` で、出力に会話 ID が無いことを確かめる。5 秒ほど待って `restore.json` の 2 項目の `argv` が別々の ID であることを確かめ、デーモンを止めて Tabghostty を起動し直すと、2 本ともそれぞれの会話に戻ることを確かめる
- [x] 8.5 （要手動確認）片方のタブで `/clear` して何か話し、5 秒ほど待ってからデーモンを止めて起動し直すと、`/clear` の後の会話に戻ることを確かめる
- [x] 8.6 （要手動確認）`~/.claude/settings.json` から SessionStart を外し、Claude Code を起動し直してから同じ手順を行うと、今までどおり `claude --continue` で戻る（`restore.json` の項目に `argv` が無い）ことを確かめる
- [x] 8.7 （要手動確認）Tabghostty のタブで `env | grep OSC7577_TOKEN` に 43 文字の値が出ること、`OSC7577_TOKEN=parent` を付けた端末から `tabghostty-daemon serve` を起動したときのタブでは値が `parent` でないことを確かめる。タブで `daemon/internal/resume/testdata/resume-wrap.sh sleep 10` を動かすと、そのタブの `resumable` が真になり、`sleep` が終わって約 3 秒で偽に戻ることを確かめる
