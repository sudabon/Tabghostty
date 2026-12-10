# Tasks

> 対象の spec: `agent-resume`（ADDED）、`session-restore`（ADDED）。どちらも `add-precise-agent-resume`（と `restore-snapshot-v2`）が先に入っていること。方針は design D1〜D8、指示書に無い判断は design「前提」A1〜A20。テストは先に書き、今のコードで失敗することを確かめてから実装する。テストのコマンドは `cd daemon && go test ./<パッケージ> -run <名前>`。

## 1. 事前の確認

- [x] 1.1 `restore-snapshot-v2` と `add-precise-agent-resume` が入っていること（`internal/resume/` の `record.go`・`rules.go`・`quote.go`、`restore.Entry` の `Argv`・`ResumeSource`、`PUT /api/sessions/{id}/resume`）を `git log` とコードで確かめる。入っていなければここで止める。名前や形が design の「Context」と違えば、design D4・D6 をその形に合わせて直す
- [x] 1.2 今の Claude Code の `claude --help` と公式の CLI の文書で、`--model`・`--permission-mode`（取りうる値と、`bypassPermissions` と同等の値がほかに無いか）・`--add-dir`（可変長であること）・`-p`／`--print`・`--session-id`・`--dangerously-skip-permissions` の形を確かめる。違いがあれば、実装の前に `specs/agent-resume/spec.md`（「Dangerous permission flags need explicit opt-in」「Print runs are not resumed」「Resume flag configuration」）と design A5・A6・A8 を直し、`openspec validate resume-keep-flags --strict` が通ることを確かめる

## 2. 引数の読み取り（`internal/agentdetect`）

- [x] 2.1 `procargs_test.go` に、合成した `KERN_PROCARGS2` のバッファ（`argc`、実行ファイルのパス、埋めの NUL、引数、`SECRET=xyz` を含む環境変数）から引数だけが返り、`SECRET=xyz` が結果に無いこと、`argc` が 0・4097、途中で尽きるバッファ、NUL の無い末尾がエラーになることの表のテストを書く。`procargs.go`（`parseProcArgs`）を実装し、`go test ./internal/agentdetect -run ProcArgs` が通ることを確かめる（spec「Reading the foreground Claude Code arguments」、design D2、前提 A17）
- [x] 2.2 `procargs_darwin.go`（`unix.SysctlRaw("kern.procargs2", pid)`）と `procargs_other.go`（`errors.ErrUnsupported`）を足し、`go.mod` の `golang.org/x/sys` を直接の依存にする（版は変えない）。darwin のテストで、`/bin/sleep 30` を子プロセスで動かして `ProcessArgv` が `["/bin/sleep", "30"]` を返すこと、終わったプロセスの pid でエラーになることを確かめる。`GOOS=linux go vet ./internal/agentdetect` が通ること（stub のビルド）を確かめる
- [x] 2.3 `process.go` の `foregroundPID` を `ForegroundPID` として公開し、`process_stub.go` にエラーを返す同名の関数を足す。既存の `go test ./internal/agentdetect` 全体が通ることを確かめる

## 3. 設定（`internal/config/config.go`）

- [x] 3.1 `RestoreConfig.KeepFlags`（`keep_flags`）、`DefaultKeepFlags()`、`Defaults()`、`applyDefaults`（`nil` だけを既定で埋める）、`clone`（スライスのコピー）、`ValidateKeepFlags` と `validateRestore` での検証を足す（design D5、前提 A13）。`config_test.go` で、キーが無い・`null` なら既定の 3 つ、明示の `[]` は空のまま残ること、`PATCH` の 400（`--resume <value>`・`--continue`・`--print`・`--session-id`・`-m <value>`・`--model <id>`・`--Model`・65 文字の名前・同じ名前の重複）で設定が変わらないこと、正しい並び（`--dangerously-skip-permissions` を含む）は通ること、不正な項目を含む `config.json` でも `LoadOrCreate` が失敗しないこと、`Get()` の結果を書き換えても `Store` に響かないことを確かめ、`go test ./internal/config` が通ることを確かめる

## 4. フラグの抜き出し（`internal/resume/flags.go`）

- [x] 4.1 `flags_test.go` に、`ClaudeArgs`（`claude`・`/opt/homebrew/bin/claude`・`node /opt/homebrew/bin/claude` は認め、`npx`・`sudo claude`・`claude-dev`・`bun …/claude` は認めない）と `ParseAllow`（不正な項目は捨ててエラーを返し、残りは効く）の表のテストを書き、実装して `go test ./internal/resume -run 'ClaudeArgs|ParseAllow'` が通ることを確かめる（前提 A4・A13）
- [x] 4.2 `KeepFlags` の表のテストを書く: 既定の並びで `--model opus --permission-mode plan --add-dir /Users/me/lib` を残す、`--model=opus` を `--model`・`opus` にそろえる、`--continue`・`--resume <uuid>`・`-c`・`-r` を落とす、位置引数（`"fix the login bug"`）を落とす、`--` より後ろを見ない、許可リストに無い `--verbose` を落とす、`--add-dir /a /b` で `/a` だけ、値の検査（空、257 バイト、改行・DEL・C1 を含む、不正な UTF-8、`-` で始まる、`--model --verbose` で両方落ちる、値の無い末尾の `--model`）、値を取らないフラグの `--name=value` を落とす、`restore.keep_flags` が `[]` なら何も残らない、結果を同じ `Allow` でもう一度 `KeepFlags` に通しても変わらない（冪等）こと。実装して `go test ./internal/resume -run KeepFlags` が通ることを確かめる（spec「Kept resume flags」、前提 A5〜A7・A12）
- [x] 4.3 危険なフラグの表のテストを書く: 既定の並びでは `--dangerously-skip-permissions` を落とす、`restore.keep_flags` に書けば残す、`--permission-mode bypassPermissions`・`BYPASSPERMISSIONS`・`BypassPermissions` は `--dangerously-skip-permissions` が無ければ `--permission-mode` ごと落とし、あれば残す、`--permission-mode=bypassPermissions` も同じ。実装して `go test ./internal/resume -run Dangerous` が通ることを確かめる（spec「Dangerous permission flags need explicit opt-in」、前提 A8）
- [x] 4.4 `IsPrintRun` の表のテストを書く: `-p`・`--print`・`--print=x`・`-dp` は真、`-- -p`・`--model opus`・`"-p is great"`（空白を含む要素）は偽。あわせて `FitsLine` で、`Join(argv ++ flags)` がちょうど 512 文字なら通り 513 文字なら通らないことを確かめる。実装して `go test ./internal/resume -run 'PrintRun|FitsLine'` が通ることを確かめる（spec「Print runs are not resumed」、前提 A9・A15）

## 5. 受理（`internal/resume/record.go`、`internal/session`、`internal/server`）

- [x] 5.1 `Record` に `Flags` を足し、`Store` と `Manager.ResumeRecord(id)` がコピーを返すようにする。`record_test.go` で、返したスライスを書き換えても `Store` に響かないこと、OSC 7577 の枠は `Flags` を持たないことを確かめ、`go test ./internal/resume -run Record` が通ることを確かめる
- [x] 5.2 フックの報告の受理（design D4）に、差し替えられる `readForegroundArgv` を使った読み取りと `ClaudeArgs`・`IsPrintRun`・`KeepFlags`・`FitsLine` を足す。偽の読み取りで、次を `internal/session` と `internal/server` のテストで確かめ、`go test ./internal/session ./internal/server -run 'Resume.*Flags|PrintRun'` が通ることを確かめる
  - `claude --model opus` → 204、フックの記録の `Flags` が `--model opus`
  - `claude -p "x"`・`claude --print` → 422、記録は変わらない（既存のフックの記録も残る）、`resumable` は変わらない、ログに `print run` とセッション ID があり引数が無い
  - 読み取りの失敗・フォアグラウンドがシェル・`npx` → 204、`Flags` は空
  - `agent` が `claude` でない報告では読み取りを呼ばない
  - 報告の `argv` 自体に `--model opus` を含めると、今までどおり 422
  - `Flags` が 512 文字を超える行になるなら、記録は受理し `Flags` は空
  - `restore.keep_flags` を `PATCH` で変えた直後の報告に、新しい並びが効く
- [x] 5.3 秘密を出さないことのテストを足す: 読み取りが `--add-dir /Users/me/secret-project` を含む引数と `ANTHROPIC_API_KEY=sk-test-123` を含む環境を返すように偽物を作り（環境は 2.1 の合成バッファを通す）、`GET /api/sessions` の JSON とロガーの出力に `/Users/me/secret-project` と `sk-test-123` が出ないことを確かめる（spec「Kept resume flags stay private」）
- [x] 5.4 （darwin だけ）本物の `Manager`（`/bin/bash`）のセッションで、一時ディレクトリに置いた `/bin/bash` へのシンボリックリンク `claude` を `claude -c 'sleep 30; true' --model opus` として動かし、フォアグラウンドになったところでフックの報告を送ると、記録の `Flags` が `--model opus` になることを確かめる（`-c` と `'sleep 30; true'` は落ちる）。`go test ./internal/session -run ForegroundArgv` が通ることを確かめる

## 6. 記録と復元（`internal/restore`、`cmd/webtabinal`）

- [x] 6.1 `snapshot.go` の `Entry` に `ResumeFlags`（`resume_flags,omitempty`）を足し、版 1 から読んだ項目では `nil` にする。`snapshot_test.go` で、書いて読み直すと `resume_flags` がそのまま戻ること、空なら `resume_flags` のキーが無いこと、版 1 の項目の `resume_flags` が読まれないことを確かめ、`go test ./internal/restore -run Snapshot` が通ることを確かめる（spec「Recording kept resume flags」）
- [x] 6.2 `recorder.go` の `Observed` に `Flags` を足し、`Entries` が `Argv` あり・`ResumeSource == "hook:claude"`・`Flags` が空でないときだけ写す（それ以外は `nil`）。`cmd/webtabinal/restore.go` の `observedFrom` が `ResumeRecord(id)` の `Flags` を写す。`recorder_test.go` で、項目に `resume_flags` が入ること、`Flags` の変化で次の比較が書き直すこと、`osc7577` の項目には入らないこと、`nil` と空のスライスで余計な書き込みが起きないことを確かめ、`TestObservedFromCarriesTheRecorderFields` を広げて、`go test ./internal/restore ./cmd/webtabinal -run 'Entries|Recorder|ObservedFrom'` が通ることを確かめる
- [x] 6.3 `plan.go` に `PlanOpts.KeepFlags` と、`FromArgv` の項目への付け足し（design D6）を足す。`plan_test.go` で次を確かめ、`go test ./internal/restore -run Plan` が通ることを確かめる（spec「Restoring with kept resume flags」）
  - `resume_flags: ["--model", "opus", "--permission-mode", "plan"]` の項目の `Input()` が `'claude' '--resume' '<ID>' '--model' 'opus' '--permission-mode' 'plan'` と改行
  - 復元のときに `--dangerously-skip-permissions` を `keep_flags` から外していれば、それだけが落ち、捨てた数とフラグの名前が `PlanItem` に残る
  - 手で書き足した `--resume <uuid>`・`/tmp/run.sh` は落ちる
  - 信頼ルールに通らない `argv`（`trust_disabled: ["claude"]`）は `claude --continue` で、フラグは付かない
  - `resume_source: "osc7577"` の項目には付かない
  - 512 文字を超えるなら `argv` だけ
  - `argv` が同じでフラグだけ違う 2 項目は、2 本目が `Autorun: false`
- [x] 6.4 `resume/quote_test.go`（または `plan_test.go`）に、`argv` の後ろに `--add-dir` と `/Users/me/my proj`・`/Users/me/it's`・`/Users/me/日本語` を足した `Input()` の行を `sh -c 'printf "%s\n" "$@"' _ <行>`（行をシェルに読ませる形）に通すと、9 つの要素が 1 行ずつそのまま戻る往復のテストを足し、通ることを確かめる（spec「Typing a recorded argv」と「Round trip with flag values」）
- [x] 6.5 `runRestore` で設定の `KeepFlags` から `ParseAllow` で `PlanOpts.KeepFlags` を組み立て、ログをエージェント・ディレクトリ・捨てたフラグの名前と数だけにする。`cmd/webtabinal/restore_test.go` で、`resume_flags` 付きの版 2 の `restore.json` から、タブが `'claude' '--resume' '<ID>' '--model' 'opus'\n` を受け取り、ログに UUID も `opus` も出ないことを確かめ、`go test ./cmd/webtabinal -run RunRestore` が通ることを確かめる

## 7. 版ずれの確認（指示書 §1.2）

- [x] 7.1 版 1 の `restore.json` と、`resume_flags` の無い版 2 の `restore.json` から、`runRestore` が add-precise-agent-resume のときと同じ行（`claude --continue\n`、`'claude' '--resume' '<ID>'\n`）を送ることを `cmd/webtabinal` のテストで確かめる（design D7）
- [x] 7.2 フラグ無しで起動した `claude` の記録（偽の読み取りが `["claude"]` を返す）から書いた項目に `resume_flags` のキーが無く、復元の行が `'claude' '--resume' '<ID>'\n` と 1 字も違わないことを確かめる
- [x] 7.3 `restore.keep_flags` の無い `config.json` で既定の 3 つが効き、`[]` で何も付かないことを、`cmd/webtabinal` の復元のテストで確かめる
- [x] 7.4 この change を戻したデーモンの代わりに、`ResumeFlags` を持たない構造体（C2 と add-precise-agent-resume の `Entry` の形）で `resume_flags` 付きの版 2 を `json.Unmarshal` してもエラーにならず、`Argv` がそのまま読めることをテストで確かめる（`Load` が未知のキーを無視することの裏づけ）

## 8. 作法と文書（指示書 §1.1）

- [x] 8.1 新しいファイル（`internal/agentdetect/procargs.go`・`procargs_darwin.go`・`procargs_other.go`・`procargs_test.go`、`internal/resume/flags.go`・`flags_test.go`）の先頭に、`ws_binary.go` と同じ形の `// Tabghostty:` の見出しで、出どころと `openspec/changes/resume-keep-flags` を書く。`grep -L 'Tabghostty:'` で漏れが無いことを確かめる
- [x] 8.2 `daemon/UPSTREAM.md`「Tabghostty で加えた変更」の「追加したファイル」に 8.1 のファイルを、「変更したファイル」に `go.mod`、`internal/agentdetect/process.go`・`process_stub.go`、`internal/resume/record.go` とテスト、`internal/session/`・`internal/server/` の変えたファイルとテスト、`internal/restore/snapshot.go`・`recorder.go`・`plan.go` とテスト、`internal/config/config.go`・`config_test.go`、`cmd/webtabinal/restore.go`・`restore_test.go` を、内容と change 名つきで足す。モジュールのパスと `cmd/webtabinal/` の構成を変えていないことを `git diff --stat` で確かめる
- [x] 8.3 README の「セッションの復元」に、`restore.keep_flags`（`--name` と `--name <value>` の書き方、既定の 3 つ、あれば置き換え、`[]` で止める、書けない名前）、`--dangerously-skip-permissions` と `--permission-mode bypassPermissions` は書いたときだけ引き継ぎ、そのときは起動し直すと確認無しのエージェントが自動で動くこと、`--continue`・`--resume`・プロンプトは引き継がないこと、`-p`／`--print` の実行は再開しないこと、`--add-dir` は 1 回に 1 つの絶対パスで書くこと（`--add-dir /a --add-dir /b`）、会話の途中で変えた設定は引き継がないこと、設定画面には出ないことを書く。`git diff --stat` で Swift（`Sources/`）に変更が無いことを確かめる

## 9. 検証

- [x] 9.1 `make daemon-test`（既定のビルドと `-race -tags ghostty` のビルド）がすべて通ることを確かめる（`ghostty-vt not found` で古い `/private/tmp` のパスが出るときは、Go のキャッシュが古い。`GOCACHE` を分けて実行し直す）
- [x] 9.2 `openspec validate resume-keep-flags --strict` が通ることを確かめる
- [x] 9.3 （要手動確認）`make install` の後、README「更新の手順」でデーモンを入れ替える。タブで `claude --model sonnet --permission-mode plan` を起動して話し、5 秒ほど待って `restore.json` の項目の `resume_flags` が `["--model", "sonnet", "--permission-mode", "plan"]` であること、`curl -s -H "Authorization: Bearer <config.json の auth_token>" http://127.0.0.1:8643/api/sessions`（または `tabghostty-daemon ls --json`）の出力で、`command`（シェル統合が送る、打たれたコマンド行。この change より前からあり、変えない）以外の項目に `sonnet` が無く、デーモンのログにも `sonnet` が無いことを確かめる。デーモンを止めて Tabghostty を起動し直すと、タブに `'claude' '--resume' '<ID>' '--model' 'sonnet' '--permission-mode' 'plan'` が打たれ、同じ会話がそのモデルで戻ることを確かめる
- [x] 9.4 （要手動確認）`claude -p "hello"` を動かしたタブの `resumable` が真にならないこと、`claude --dangerously-skip-permissions` で起動したタブの `resume_flags` にそのフラグが無いこと、`restore.keep_flags` に足してから起動し直すと入ることを確かめる
