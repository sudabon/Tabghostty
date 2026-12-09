# Proposal: タブごとに、そのタブの会話を再開する（SessionStart フック＋OSC 7577）

## Why

今の復元は、組み込みのコマンド（`claude --continue`、`codex resume --last`、`cursor-agent resume`）を打つだけである。どれも「そのディレクトリで最後に使った会話」に戻るので、同じディレクトリで Claude Code を 2 本動かしていると、2 本目は入力行にコマンドを置くだけになり（`restore/plan.go` の `Autorun`）、しかも 1 本目と同じ会話に戻りうる。`restore-snapshot-v2` で `restore.json` の項目に `argv`・`resume_source` を足したので、タブごとに「そのタブで動いていた会話の ID」を記録し、それで再開できるようにする。

Rex にならい、Claude Code はフック（SessionStart）が会話の ID を申告する経路を主とし、プログラム自身が申告する OSC 7577（Rex Program Resume Protocol）を汎用の予備として受け取る。

## What Changes

- **再開レコード**: デーモンがセッションごとに、最後に受理した再開コマンド（`argv`）を 1 件持つ。中身はセッションの一覧に出さず、`resumable`（真偽）だけを足す。
- **フックの経路（Claude Code）**
  - 新しいサブコマンド `tabghostty-daemon resume-report --agent claude` を足す。SessionStart フックの入力（標準入力の JSON）から会話の ID を読み、`TABGHOSTTY_SESSION_ID` のセッションに報告する。どんな失敗でも終了コード 0 で、2 秒以内に終わり、標準出力には何も書かない。
  - `hooks print claude` の断片に、SessionStart（matcher は空。`startup`・`resume`・`clear`・`compact`・`fork` のすべて）を足す。`/clear` で会話の ID が変わっても、毎回上書きする。
  - 新しい API `PUT /api/sessions/{id}/resume` を足す（受理 204、信頼ルールに通らなければ 422、存在しないセッションは 204）。
  - フックの記録は、エージェントが外れてシェルのプロンプトに戻ってから 1.5 秒後に消す。
- **OSC 7577 の経路（汎用）**
  - セッションごとにトークンを作り、シェルに `OSC7577_TOKEN` として渡す（親の環境から引き継いだものは落とす）。
  - 報告 `ESC ] 7577 ; <body> ST` を、文法 → MAC（SHA-256、トークンを末尾に連結）→ 時刻（±60 秒、`pid` ごとに単調）→ 所有者（セッションのシェルの子孫）→ 中身 → 信頼ルールの順に検証する。MAC と時刻を通った報告を後段で拒否したら、その `pid` のレコードを消す。`clear=1` と所有者の終了でも消す。
  - `need`（受理に要るキーの一覧）が、デーモンの実装していないキーを挙げていれば拒否する（Rex の原文どおり）。デーモンが root で動いているときは受け付けない。
- **信頼ルール**: 届いた `argv` をそのまま信じず、組み込みのルール（`claude --resume <uuid>`、`codex resume <uuid>`、`pi --session <uuid>`）と、利用者が `config.json` に書くルール（`restore.trust`、`restore.trust_disabled`）に語単位で完全に一致するものだけを受け付ける。余分な引数は拒否する。両方の経路と、復元のときの再確認に同じルールを使う。設定画面には出さない。
- **復元での使い方**
  - 再開レコードのあるエージェントのタブは、`restore.json` の項目に `argv` と `resume_source` を書く。
  - 復元のとき、`argv` が今の信頼ルールにも通れば、それを POSIX のシングルクォートで 1 要素ずつ囲んで打つ。通らなければ従来の `ResolveCommand` に戻る。
  - `argv` を持つ項目どうしは、`argv` がまったく同じときだけ重複とみなす。会話の ID が違えば、同じディレクトリでもすべて自動で実行する。
- **デーモンの停止でレコードを失わない**: 最終のスナップショットをセッションを閉じる前に取る今の順序（`recorder.Stop` → `mgr.Close`）を、テストで固定する。

利用者から見た変更: フックの断片を入れると、同じディレクトリで動かしていた Claude Code のタブが、デーモンを起動し直したあと、それぞれの会話に戻る。`/clear` の後に止めれば `/clear` の後の会話に戻る。フックを入れていなければ、今までどおり `claude --continue` で戻る。

## Non-goals

- フラグの引き継ぎ（指示書 F2 の D6。`--model`・`--permission-mode` などを再開のときにも残すこと、`restore.keep_flags`）。**後続: `resume-keep-flags`**。この change の信頼ルールは、ルールに無い引数を含む `argv` をすべて拒否する。
- Codex・cursor-agent・agy の会話を特定した再開。会話の ID を外へ出す仕組みが見つかるまで、今の組み込みコマンドのままにする（見つかれば同じ API に載せる）。
- エージェントとして検出されないタブ（Pi、利用者のルールの `nvim` など）の記録。記録の条件は `restore-snapshot-v2` の「Recording agent tabs」のまま変えない（design の Open Questions）。
- アプリ（Swift）・設定画面の変更。`resumable` はアプリでは使わない。

## Capabilities

### New Capabilities

- `agent-resume`: セッションごとの再開レコード（中身を一覧に出さないこと、フックの記録の寿命）、`resume-report` サブコマンドと `hooks print claude` の SessionStart、`PUT /api/sessions/{id}/resume`、OSC 7577（トークン、文法、MAC、時刻、受理の順序、所有者、中身、`clear`、所有者の終了、`need`、root のとき）、信頼ルール（組み込み、照合の規則、`restore.trust`、`restore.trust_disabled`）。

### Modified Capabilities

- `session-restore`（`restore-snapshot-v2` が作る capability。要件は ADDED だけ）: 再開レコードを項目の `argv`・`resume_source` に記録すること、`argv` から復元すること（信頼ルールの再確認、通らなければ従来のコマンド）、`argv` を入力行に打つときのクォート、`argv` を持つ項目どうしの重複の判定。
- `bundled-daemon`: 「Standalone runtime identity」のセッションの環境変数に、`OSC7577_TOKEN` を渡すことと、親の環境から引き継いだ `OSC7577_TOKEN` を落とすことを足す。

## Impact

- デーモン（`daemon/`）
  - 新規 `internal/resume/`（レコード、OSC 7577 の検証、信頼ルール、`argv` のクォート）とテスト、テスト用の `resume-wrap` 相当のシェルスクリプト
  - `internal/osc/parser.go`（`7577;` を `EventProgramResume` にする）
  - `internal/session/session.go`（トークンの生成、`shellEnv`、`dropForeignShellHooks`、レコードの保持、`Info.Resumable`）、`manager.go`（`ResumeRecord`、報告の受け付け、`fallbackLoop` での所有者の確認、フックの記録の消去）
  - `internal/agentdetect/process.go`、`process_stub.go`（親のプロセス ID を読む関数の公開）
  - `internal/server/api.go`、`server.go`（`PUT /api/sessions/{id}/resume`）
  - `internal/restore/`（`recorder.go`、`plan.go`）
  - `internal/config/config.go`（`restore.trust`、`restore.trust_disabled`）
  - `cmd/webtabinal/`（新規 `resume_report.go`、`main.go`、`hooks.go`、`restore.go`）
  - `daemon/UPSTREAM.md`（「Tabghostty で加えた変更」の表）
- README（フックの設定手順、`restore.trust`・`restore.trust_disabled`、OSC 7577）
- API: `PUT /api/sessions/{id}/resume` を足す。セッションの一覧（REST と WebSocket の `sessions`）に `resumable` を足す。既存のフィールドの意味は変えない。古いアプリは未知のフィールドを無視する。
- 版ずれ: 古いデーモンは新しい API を知らないので、`resume-report` は何もせずに 0 で終わり、復元は今までどおり `claude --continue` になる。フックを入れていない環境も同じ。
- 依存: `restore-snapshot-v2`（`Entry` の `argv`・`resume_source`、`session-restore` の要件）。**archive after restore-snapshot-v2**。
- 同じファイルに触れる change: `add-program-status`（`internal/osc/parser.go` の `EventKind`、`session.go` のレコードの保持）。先に入った側に合わせて当て直す。
- 移行は不要。設定のキーは、無ければ空（組み込みのルールだけを使う）。
