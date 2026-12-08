# Proposal: 会話の再開で、許可したフラグ（`--model` など）を引き継ぐ

## Why

`add-precise-agent-resume` で、Claude Code のタブは `claude --resume <uuid>` でそれぞれの会話に戻るようになった。しかし、起動のときに付けた `--model opus` や `--permission-mode plan` は失われ、再開した会話は既定のモデル・既定の権限モードで動く。同じ change の信頼ルールは、ルールに無い引数を含む `argv` をすべて拒否するので、フラグを `argv` に混ぜて申告させる方法も取れない。指示書 F2 の D6（任意）にならい、デーモン自身がフォアグラウンドの `claude` の引数を読み、許可したフラグだけを信頼ルールの判定の外側で足す。Rex も `--model` と `--permission-mode` を残し、`--continue` を落とし、`--print` 付きの実行は再開しない。

## What Changes

- **引数の読み取り**: Claude Code のフック（`hook:claude`）の報告を受理するとき、デーモンがセッションのフォアグラウンドのプロセスの引数を `sysctl(KERN_PROCARGS2)` で 1 回だけ読む。読むのは引数の並びだけで、環境変数の部分は保持もログもしない。読めないとき・フォアグラウンドが `claude` でないときは、フラグ無しで今までどおり受理する。
- **引き継ぐフラグ**: 読んだ引数のうち、許可リスト（`restore.keep_flags`）にあるフラグとその値だけを、フックの記録に `argv` とは別に持つ。既定の許可リストは `--model <value>`・`--permission-mode <value>`・`--add-dir <value>`。`--continue`・`--resume`・短い形のオプション・位置引数（プロンプトなど）・`--` より後ろは、決して引き継がない。値は文字と大きさの検査（制御文字なし、`-` で始まらない、256 バイトまで）に通ったものだけ。
- **危険なフラグは利用者が明示したときだけ**: `--dangerously-skip-permissions` は既定の許可リストに入れず、`restore.keep_flags` に書いたときだけ引き継ぐ。同じ効果を持つ `--permission-mode bypassPermissions` も、`--dangerously-skip-permissions` を書いたときだけ引き継ぐ。
- **`--print` の実行は再開しない**: 読んだ引数が `-p`／`--print` を含めば、そのフックの報告は信頼ルールに通らないものと同じく扱う（`422`、記録は変えない）。
- **信頼ルールは弱めない**: `argv` の照合（ルールに無い引数は拒否）はそのまま。フラグは `argv` が信頼ルールに通った後で、別の検査（今の許可リストでの読み直し、1 行 512 文字の上限）を通ったものだけを末尾に足す。
- **復元**: `restore.json` の項目に `resume_flags` を足す（`argv` と `resume_source: "hook:claude"` を持つ項目だけ）。復元のとき、`argv` が信頼ルールに通れば、今の `restore.keep_flags` で `resume_flags` を読み直して残ったものを `argv` の後ろに足し、「Typing a recorded argv」と同じく 1 要素ずつシングルクォートで囲んで打つ。従来のコマンド（`claude --continue` など）には足さない。重複の判定は今までどおり `argv` だけで行う。
- **設定**: `restore.keep_flags`（文字列の並び。`--name` か `--name <value>`）を足す。キーが無ければ既定の並び、`[]` なら何も引き継がない。設定画面には出さない。

利用者から見た変更: `claude --model opus --permission-mode plan` で動かしていたタブは、デーモンを起動し直した後も `--model opus --permission-mode plan` 付きでその会話に戻る。`claude -p "..."` の実行は再開の対象にならない。フラグを付けていなければ、今までどおり `claude --resume <uuid>` で戻る。

## Non-goals

- 従来のコマンド（`claude --continue`、`restore.commands` の上書き）へのフラグの付け足し。`argv` から戻す項目だけに足す。
- Claude Code 以外のエージェント（`codex`・`pi` など）、OSC 7577 の経路の記録。OSC 7577 はプログラムが自分の完全な `argv` を申告し、信頼ルールにそのまま照合されるので、フラグの付け足しは要らない。
- 可変長の値（`--add-dir /a /b`）の 2 つ目以降の値。1 回の指定につき値は 1 つとして扱う（README で `--add-dir /a --add-dir /b` の形を案内する）。
- フックを呼んだ `claude` を、フォアグラウンドではなくプロセスの親子関係から特定すること（入れ子の `claude` の件。design の Open Questions）。
- アプリ（Swift）・設定画面・API の形の変更。

## Capabilities

### New Capabilities

（なし）

### Modified Capabilities

- `agent-resume`（`add-precise-agent-resume` が作る capability。要件は ADDED だけ）: フックの報告を受理するときのフォアグラウンドの `claude` の引数の読み取り、許可リストによるフラグの抜き出しと値の検査、危険なフラグの明示的な許可、`--print` の実行の拒否、`restore.keep_flags` の形と検証、フラグの値を一覧・ログに出さないこと。
- `session-restore`（`restore-snapshot-v2` が作り、`add-precise-agent-resume` が要件を足す capability。要件は ADDED だけ）: 項目の `resume_flags` の記録、復元のときの読み直しと `argv` の後ろへの付け足し、1 行の上限、重複の判定に使わないこと。

## Impact

- デーモン（`daemon/`）
  - 新規 `internal/agentdetect/procargs.go`（`KERN_PROCARGS2` の中身の解析。ビルドタグ無し）、`procargs_darwin.go`（`sysctl` の呼び出し）、`procargs_other.go`（darwin 以外は読めない）とテスト
  - `internal/agentdetect/process.go`・`process_stub.go`（フォアグラウンドのプロセス ID を読む関数の公開）
  - 新規 `internal/resume/flags.go` とテスト（`claude` の要素の特定、許可リストでの抜き出し、値の検査、`--print` の判定、1 行の上限）
  - `internal/resume/record.go`（フックの記録に `Flags`）
  - `internal/session/`（フックの報告の受理で引数を読む。`manager.go` ほか）、`internal/server/api.go`（`--print` の実行の `422`）
  - `internal/restore/`（`snapshot.go` の `Entry.ResumeFlags`、`recorder.go`、`plan.go`）、`cmd/webtabinal/restore.go`
  - `internal/config/config.go`（`restore.keep_flags`）
  - `go.mod`（`golang.org/x/sys` を indirect から直接の依存へ。すでにモジュールグラフにある版を使う）
  - `daemon/UPSTREAM.md`（「Tabghostty で加えた変更」の表）
- README（`restore.keep_flags`、既定の許可リスト、危険なフラグの明示、`--print` の実行、`--add-dir` の書き方）
- API: 形は変えない。`PUT /api/sessions/{id}/resume` は、`--print` の実行の報告に `422` を返すようになる（`resume-report` は応答を見ないので影響しない）。
- 版ずれ: `restore.json` の項目に `resume_flags` が無ければ（版 1、この change より前の版 2）、`argv` だけで戻る。この change を戻したデーモンは `resume_flags` を未知のキーとして読み飛ばし、`argv` だけで戻る（`argv` は今までどおり信頼ルールに通る）。
- 依存: `add-precise-agent-resume`（再開レコード、`PUT .../resume`、信頼ルール、`argv` からの復元とクォート）と、その依存の `restore-snapshot-v2`。**archive after add-precise-agent-resume**。
- 移行は不要。`restore.keep_flags` は、無ければ既定の並び。
