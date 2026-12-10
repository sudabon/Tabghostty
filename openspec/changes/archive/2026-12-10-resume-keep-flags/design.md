# Design

## Context

動機は proposal.md「Why」、要件は `specs/agent-resume/spec.md`、`specs/session-restore/spec.md` を参照。

前提とする作り（`restore-snapshot-v2` と `add-precise-agent-resume` が入った後の形。どちらも未実装なので、名前はそれらの design による）:

- `internal/resume`: `record.go` の `Record`（`Argv`・`Cwd`・`Source`・`OwnerPID`・`ReportedAt`）と `Store`、`rules.go` の信頼ルールの照合（ルールに無い引数は拒否、つないだ 1 行は `config.MaxResumeCommandLen` = 512 まで）、`quote.go` の `Join`（1 要素ずつ POSIX のシングルクォート）。
- `PUT /api/sessions/{id}/resume`（add-precise-agent-resume design D9）: JSON → セッションの有無 → `cwd` → 形 → 信頼ルール → フックの枠の置き換え（204）。形と信頼ルールの失敗は 422。
- `internal/restore/plan.go`（同 D13）: `argv` が信頼ルールに通れば `Command = resume.Join(Argv)`・`FromArgv`。`Autorun` の重複の判定は `resume.Join(Argv)` をキーにする。`Entry` は C2 で `Kind`・`Argv`・`ResumeSource`・`NotificationsMuted` を持ち、版 1 から読んだ項目はそれらを空にする。
- 今のコード:
  - `internal/agentdetect/process.go`（`//go:build unix`）: `foregroundPID` が `TIOCGPGRP` でフォアグラウンドのプロセスグループ ID を読み、`walkAncestry` が `ps` で親をたどる。`process_stub.go`（`!unix`）は何もしない。
  - `internal/config/config.go`: `applyDefaults` は、キーが無くて `nil` になったスライスだけを既定で埋める（`notification.commands` の書き方。明示の `[]` は残す）。`clone` はスライスと map をコピーする。`validateRestore` は `PATCH /api/config` のときだけ走り、`LoadOrCreate` は検証しない。
  - `internal/restore/snapshot.go`: `Load` は `json.Unmarshal` で読み、未知のキーを無視する。
  - `go.mod`: `golang.org/x/sys v0.41.0` が indirect で入っている。
- 手元の Claude Code（ネイティブ版）は、`ps` で `comm` も `argv[0]` も `claude` になる。npm 版は `#!/usr/bin/env node` の起動で `node /opt/homebrew/bin/claude …` になる。

## Goals / Non-Goals

**Goals:**

- `add-precise-agent-resume` の信頼ルール（語単位の完全一致）を一字も変えずに、フラグを足す。フラグの判定は、信頼ルールとは別の、同じく閉じた規則（許可リスト・値の検査・1 行の上限）にする。
- フラグの抜き出しを、記録のときと復元のときで同じ純粋な関数にし、表でテストできるようにする。
- `restore.json` の `argv` は今までどおり信頼ルールに通る形のままにし、この change を戻しても会話を特定した再開が壊れないようにする。

**Non-Goals:**

- フォアグラウンド以外のプロセスの引数を読むこと（入れ子の `claude`。Open Questions）。
- darwin 以外での引数の読み取り（Linux の `/proc/<pid>/cmdline` など）。Tabghostty は macOS 専用。

## Decisions

### D1. 引数を読む時点: フックの報告を受理する直前に 1 回だけ

- `PUT .../resume` の処理で、信頼ルールに通った後、フックの枠を置き換える前に読む（前提 A1）。SessionStart のフックが動いている間、Claude Code は自分のフックの終わりを待っているので、フォアグラウンドにいて生きている。`/clear` や会話の切り替えでフックがもう一度走れば、読み直す。
- 代わりの案:
  - `fallbackLoop`（1 秒ごと）で読み続ける → 引数は起動の後に変わらないので、得るものが無い。`sysctl` を毎秒すべてのセッションで呼ぶことになる。採らない。
  - スナップショットを書くとき（`Recorder` の比較）に読む → そのときにはエージェントが終わっていることがあり（停止のときの最後の比較など）、記録の中身が時刻によって揺れる。採らない。
  - `resume-report` が自分の親の引数を読んで送る → 送られた値を信じることになり、仕様（`argv` をそのまま信じない）に反する。採らない。

### D2. 読み取り（`internal/agentdetect`）

- `process.go` の `foregroundPID` を `ForegroundPID(pty PTYConn) (int, error)` として公開する（`process_stub.go` にも、エラーを返す同名の関数を足す）。フォアグラウンドのプロセスグループ ID を、そのままプロセス ID として扱う（エージェントの検出と同じ。前提 A2）。シェルの pid と同じなら読まない。
- 新規 `procargs_darwin.go`（`//go:build darwin`）の `ProcessArgv(pid int) ([]string, error)` が `unix.SysctlRaw("kern.procargs2", pid)` を呼ぶ。`golang.org/x/sys` はすでにモジュールグラフにあるので、`go.mod` で直接の依存に上げるだけで、新しい版は取らない（前提 A18）。`procargs_other.go`（`!darwin`）は `errors.ErrUnsupported` を返す（前提 A19）。
- 新規 `procargs.go`（ビルドタグ無し）の `ParseProcArgs(buf []byte) ([]string, error)` が中身を解く（`internal/session`・`internal/server` のテストが環境変数を含む合成のバッファを同じパーサーに通せるように公開する）: 先頭 4 バイトの `argc`（リトルエンディアン。macOS の arm64・amd64 はどちらもリトルエンディアン）→ 実行ファイルのパス（NUL で終わる）→ 埋めの NUL → `argc` 個の NUL で終わる文字列。`argc` 個を読んだところで止め、その後ろ（環境変数）には触れない（前提 A17）。`argc` が 1〜4096 でない、途中でバッファが尽きる、のどちらもエラーにする。ビルドタグを付けないので、合成したバッファでどの環境でもテストできる。
- 代わりの案:
  - `ps -o args=` を読む → 空白で区切られた 1 行しか得られず、要素の境目（`"fix the bug"` のような空白を含む要素）が分からない。採らない。
  - `syscall.Syscall6(SYS___SYSCTL, …)` を自分で書く → 低レベルのコードが増える。`x/sys` は `gopsutil` などと同じ呼び方で済む。採らない。

### D3. フラグの抜き出し（新規 `internal/resume/flags.go`）

| 関数 | 中身 |
|---|---|
| `ClaudeArgs(argv []string) ([]string, bool)` | 先頭の要素の basename が `claude`、または先頭が `node` で 2 つ目が `claude` のとき、その後ろを返す（前提 A4） |
| `IsPrintRun(args []string) bool` | `--` より前に `--print`・`--print=…`・`p` を含む短いオプションの塊（`-p`・`-dp`）があるか（前提 A9） |
| `ParseAllow(entries []string) (Allow, []error)` | `restore.keep_flags` を、フラグ名 → 値を取るかの表にする。不正な項目は捨ててエラーを返す（呼び手がログに出す） |
| `KeepFlags(args []string, allow Allow) []string` | spec「Kept resume flags」「Dangerous permission flags need explicit opt-in」の規則で抜き出す。`--name=value` は `--name`・`value` の 2 要素にそろえる |
| `FitsLine(argv, flags []string) bool` | `Join(argv ++ flags)` が `config.MaxResumeCommandLen` 以下か |

- 値を取るフラグは、次の要素を必ず値として取る（Claude Code の CLI の引数の解き方と同じ。前提 A5）。値の検査に落ちたら、フラグと値の両方を捨て、値として取った要素はフラグとして見ない。`--model --dangerously-skip-permissions` の並びでは、Claude Code 自身も後ろを `--model` の値と読むので、危険なフラグとして拾わないことが実際の動きと一致する。
- 危険なフラグ（前提 A8）: `--dangerously-skip-permissions` は、`Allow` に入っていなければ他のフラグと同じく捨てる（既定の並びに入れないことで決まる）。`--permission-mode` の値が `strings.EqualFold(v, "bypassPermissions")` のときは、`Allow` に `--dangerously-skip-permissions` が無ければ捨てる。
- 記録のとき（`args` は `ClaudeArgs` の結果）と復元のとき（`args` は `resume_flags`）で、同じ `KeepFlags` を使う。`resume_flags` は `KeepFlags` の出力そのものなので、設定が同じなら読み直しても同じ並びに戻る（冪等）。

### D4. 受理の流れ（`internal/session`、`internal/server/api.go`）

- フックの報告を受け付ける `Manager` の口（add-precise-agent-resume の D9 が置くもの）で、`agent == "claude"` かつ信頼ルールに通った報告について、セッションの `ForegroundPID` → シェルの pid と違えば `ProcessArgv` → `ClaudeArgs` の順に読む。読み取りは `Manager` の差し替えられる関数（`readForegroundArgv func(*Session) ([]string, error)`）にし、テストで偽物を入れる。
- `IsPrintRun` なら、信頼ルールの失敗と同じエラーの種類を返し、`api.go` は 422 にする（前提 A10）。ログは「print run」とセッション ID だけ。
- そうでなければ `KeepFlags`、`FitsLine` に通らなければ空にし、`Record.Flags` に入れて枠を置き換える。読み取りに失敗したら `Flags` を空にして今までどおり受理し、理由（「foreground is the shell」「not claude」「read failed」）だけをログに出す（前提 A3）。
- `Record` の `Flags` は、`Manager.ResumeRecord(id)` がコピーして返す。`Info` には何も足さない（`resumable` は今までどおり）。OSC 7577 の枠は `Flags` を持たない。
- 一覧の `command`（`Info.Command`）は、シェル統合がコマンドの開始時に送るコマンド行で、取り込み元の webtabinal からある。利用者が `claude --model sonnet` と打てば、そこには `sonnet` が出る。これは再開レコードとは別の経路で、アプリの表示に使われているので、この change では変えない。spec「Kept resume flags stay private」は、記録したフラグと読んだ引数から一覧に何も出さないことを求め、`command` はその外に置く（9.3 の実機の確認で、`command` に起動のフラグが出ることが分かった）。

### D5. 設定（`internal/config/config.go`）

- `RestoreConfig.KeepFlags []string`（`keep_flags`）。`Defaults()` は `DefaultKeepFlags()`（`--model <value>`・`--permission-mode <value>`・`--add-dir <value>`）。`applyDefaults` は `nil` だけを既定で埋め、明示の `[]` は残す（`notification.commands` と同じ。前提 A13）。`clone` はスライスをコピーする。
- `validateRestore` に `ValidateKeepFlags(entries []string) error` を足す: 形（`^--[a-z0-9][a-z0-9-]*( <value>)?$`、名前は 64 文字まで）、禁止の名前（`--continue`・`--resume`・`--print`・`--session-id`）、同じ名前の重複。`ParseAllow` も同じ検査を項目ごとに使い、`config.json` の不正な項目はログに出して捨てる（起動は止めない。add-precise-agent-resume の前提 A12 と同じ考え方）。
- `--session-id` を禁止に入れるのは、`--resume <uuid>` と同時に別の会話 ID を指定することになり、再開の意味を壊すため。
- 設定画面（Swift）には出さない。アプリは `restore.enabled` だけをパッチするので、`keep_flags` は消されない。
- 代わりの案: `keep_flags` を既定の並びへの「追加」にする → 既定のフラグを外す手段が無くなり、`[]` で止めることもできない。採らない。値を取るかどうかをフラグ名から推測する（`--name` の次が `-` で始まらなければ値）→ `claude --verbose "fix the bug"` でプロンプトを値として拾い、位置引数を引き継がない規則が崩れる。採らない。

### D6. 記録と復元（`internal/restore`、`cmd/webtabinal/restore.go`）

- `Entry.ResumeFlags []string`（`resume_flags,omitempty`）。版 1 から読んだ項目では、C2 が `Argv`・`ResumeSource` を空にするところで `ResumeFlags` も `nil` にする。
- `Observed.Flags` を足し、`observedFrom` が `ResumeRecord(id)` の `Flags` を写す。`Entries` は、`Argv` があり `ResumeSource == "hook:claude"` で `Flags` が空でないときだけ `ResumeFlags` に写し、それ以外は必ず `nil`（`entriesEqual` の `reflect.DeepEqual` で `nil` と空のスライスが別物にならないように）。
- `BuildPlan`: `FromArgv` が決まった後、`ResumeSource == "hook:claude"` なら `KeepFlags(ResumeFlags, opts.KeepFlags)` を計算し、`FitsLine` に通れば `Command = Join(Argv ++ flags)`、通らなければ `Join(Argv)`。捨てた要素があれば `PlanItem` にその数とフラグ名だけを残す（前提 A12・A15）。`FromArgv` でない項目には何も足さない（前提 A14）。
- `Autorun` の重複の判定のキーは、今までどおり `Join(Argv)`（`Command` ではない）。フラグだけが違う項目は重複になる（前提 A16）。
- `runRestore` は、設定の `KeepFlags` から `ParseAllow` で `PlanOpts.KeepFlags` を組み立てる。ログはエージェント・ディレクトリ・「記録したコマンドを使った」・捨てたフラグの名前と数だけ。
- 代わりの案: フラグを `argv` に混ぜて記録し、信頼ルールの照合を「ルールの語のあとに、許可したフラグが続いてよい」に広げる → 信頼ルールそのものが緩み、OSC 7577 の経路にも効いてしまう。この change を戻したデーモンは、フラグ付きの `argv` を信頼ルールで拒否し `claude --continue` に落ちる。採らない。

### D7. 版ずれ（指示書 §1.2）

| 組み合わせ | 動き |
|---|---|
| 版 1 の `restore.json`、またはこの change より前の版 2 | `resume_flags` が無いので、`argv` だけ（`'claude' '--resume' '<ID>'`）か従来のコマンドで戻る |
| フラグを付けずに起動した Claude Code | 抜き出す要素が無いので、`resume_flags` を書かない。打つ行は add-precise-agent-resume のときと 1 字も変わらない |
| `config.json` に `restore.keep_flags` が無い | 既定の並び（`--dangerously-skip-permissions` は入らない） |
| この change を戻したデーモンが `resume_flags` 付きの版 2 を読む | 未知のキーとして読み飛ばす。`argv` は信頼ルールに通る形のままなので、`argv` だけで戻る |
| 古いアプリ／新しいアプリ | API の形もフレームも変えないので影響しない |
| フックが古いデーモンに報告する | `PUT .../resume` を知らないデーモンでは何も起きない（add-precise-agent-resume D16 のまま） |
| darwin 以外のビルド | 引数を読めないので、フラグ無し・`--print` の判定無しで、今までどおり受理する |

### D8. 作法（指示書 §1.1）

- 新しいファイル（`internal/agentdetect/procargs.go`・`procargs_darwin.go`・`procargs_other.go` とテスト、`internal/resume/flags.go` とテスト）の先頭に、`ws_binary.go` と同じ形の `// Tabghostty:` の見出しで、出どころと `openspec/changes/resume-keep-flags` を書く。
- `daemon/UPSTREAM.md` の「追加したファイル」「変更したファイル」（`go.mod` を含む）に追記する。モジュールのパスと `cmd/webtabinal/` の構成は変えない。
- `restore.keep_flags` は `config.go` の構造体・`Defaults()`・検証と README をそろえる。設定画面には出さないので、Swift の `TabSettings.swift`・`ConfigStore.swift`・`Sources/Shell/Settings/` は変えない。

## 指示書に無い判断（前提）

- A1. 引数は、フックの報告を受理する直前に 1 回だけ読む。定期的には読まず、スナップショットを書くときにも読まない。D1。
- A2. 「フォアグラウンドの `claude`」は、PTY のフォアグラウンドのプロセスグループ ID を pid とするプロセス。子孫をたどって `claude` を探すことはしない。`npx`・スクリプト・`sudo` に包まれた `claude` は、先頭の要素が `claude` でないので、フラグ無しになる。D2。
- A3. プロセスが既に無い・読めない・解けない・`claude` でない・フォアグラウンドがシェル、のどれでも、フラグ無しで今までどおり受理する（再開は守り、フラグは安全側に倒す）。このとき `--print` の判定もできないので、記録する。D4。
- A4. `claude` の要素は、先頭の要素の basename が `claude` か、先頭が `node` で 2 つ目の basename が `claude`（npm 版の `#!/usr/bin/env node`）。`bun` や `node` のオプション付きの起動（`node --inspect …/claude`）は扱わない。D3。
- A5. 値を取るかどうかは `restore.keep_flags` の書き方（`--name` か `--name <value>`）で決める。値を取るフラグは次の要素を必ず値として取る。`--name=value` も受け付け、`--name`・`value` の 2 要素にそろえて記録する。D3、D5。
- A6. `--add-dir /a /b` のような可変長の値は、1 つ目だけを引き継ぐ。2 つ目以降は位置引数と区別できないので捨てる。README で `--add-dir /a --add-dir /b` の形を案内する。
- A7. 値の検査は「1〜256 バイトの正しい UTF-8、制御文字なし、`-` で始まらない」。文字の種類は絞らない。`--add-dir` に日本語や空白を含むパスが来うるうえ、打つときは 1 要素ずつシングルクォートで囲むので、シェルの特殊文字は効かない。`-` で始まる値を拒むのは、Claude Code がそれを別のオプションと読みうるため。
- A8. `--permission-mode bypassPermissions` は `--dangerously-skip-permissions` と同じ権限を与えるので、`--dangerously-skip-permissions` を書いたときだけ引き継ぐ。値は大文字と小文字を区別せずに比べる。値の許可リスト（`default`・`acceptEdits`・`plan`・`auto`・`dontAsk`・`manual` だけ）にはしない。新しいモードが足されるたびに引き継げなくなるのを避け、危険と分かっている値だけを止める。tasks の 1.2 で確かめた結果（Claude Code 2.1.341 の `claude --help` と公式の CLI の文書）: `--permission-mode` の値は `default`・`acceptEdits`・`plan`・`auto`・`dontAsk`・`bypassPermissions`・`manual`（`default` の別名）で、`--dangerously-skip-permissions` と同等と書かれているのは `bypassPermissions` だけ。`--allow-dangerously-skip-permissions` は `bypassPermissions` を Shift+Tab の切り替えに加えるだけで、起動のときには確認を飛ばさない。既定の並びに無いので、利用者が書かない限り引き継がない。
- A9. `--print` の判定は広めにとる（`p` を含む短いオプションの塊、たとえば `-dp` も print とみなす）。誤って print とみなしても、記録しないだけで `claude --continue` に戻るので安全側である。`--` より後ろは見ない。
- A10. print の実行の報告は、信頼ルールに通らなかった報告と同じく 422 にし、記録は変えない（既存のフックの記録も消さない）。add-precise-agent-resume の「Resume report API」（形と信頼ルールを通れば 204、そうでなければ 422）と食い違わないように、「信頼ルールに通らないものとして扱う」と定めた。`resume-report` は応答を見ないので、利用者からは見えない。D4。
- A11. フラグは `argv` に混ぜず、`Record.Flags` と `resume_flags` に別に持つ。D6。
- A12. 復元のときは、今の `restore.keep_flags` で `resume_flags` を読み直し、残ったものだけを足す（全部か無しか、ではない）。利用者が `--dangerously-skip-permissions` を外せば、次の復元から外れる。D6。
- A13. `restore.keep_flags` は、あれば既定の並びを置き換える。`[]` で何も引き継がない。`--continue`・`--resume`・`--print`・`--session-id` は書けない。短い形（`-m`）は書けない。`config.json` の不正な項目はログに出して捨てる。D5。
- A14. フラグを足すのは、`argv` から戻す項目で `resume_source` が `hook:claude` のときだけ。従来のコマンド（`claude --continue`、`restore.commands`）には足さない。D6。
- A15. `argv` とフラグをつないだ 1 行が 512 文字（`config.MaxResumeCommandLen`。既存のコードと同じくバイト数で比べる）を超えるなら、フラグを足さない。記録のときと復元のときの両方で確かめる。D3、D6。
- A16. `argv` がまったく同じ項目どうしは、フラグが違っても重複とみなす（同じ会話を 2 つのタブで開かない）。D6。
- A17. `KERN_PROCARGS2` の中身は `argc` 個の引数までしか解かず、環境変数の部分は保持もログもしない（`OSC7577_TOKEN` や API キーが入っている）。D2。
- A18. `golang.org/x/sys/unix` を直接の依存にする（版は今のまま）。D2。
- A19. darwin 以外では引数を読まない。D2、D7。
- A20. デーモンが root のときの特別扱いは設けない。root でないデーモンは自分のユーザーのプロセスしか読めず、読む対象は自分のセッションの PTY のフォアグラウンドに限られる。`sudo claude` は先頭の要素が `sudo` なのでフラグ無しになる。

## Risks / Trade-offs

- [会話の途中で `/model` などで変えた設定は、引数に現れないので引き継がれない] → 起動のときのフラグを引き継ぐ機能として README に書く。Rex も同じく起動の引数を残す。
- [許可リストに無い、値を取るフラグの値が、許可したフラグの名前に見える（`--append-system-prompt --model x`）と、実際には使われていない `--model x` を引き継ぐ] → 引き継ぐのは許可リストのフラグと検査に通った値だけなので、害は「そのモデルで開く」に限られる。受け入れる。
- [プロセスは自分の引数の領域を書き換えられるので、`KERN_PROCARGS2` が起動時の引数と違うことがある] → 書き換えられていれば `claude` の要素が見つからないか、許可リストに当たらず、フラグ無しになるだけ。
- [`--dangerously-skip-permissions` を書いた利用者は、デーモンを起動し直すと、権限の確認無しのエージェントが自動で動き出す] → 既定では引き継がない。README に、書いたときに起きることをはっきり書く。
- [`--add-dir` の相対パスは、復元したタブの作業ディレクトリ（add-precise-agent-resume の前提 A13 で、タブの作業ディレクトリ）から解かれる] → 多くは起動したディレクトリと同じ。README で絶対パスを勧める。
- [Claude Code の Bash ツールの中で動いた別の `claude`（`claude -p` など）のフックが、外側の `claude` がフォアグラウンドのまま報告すると、外側のフラグが付き、外側の記録が内側の会話で置き換わる] → 置き換わるのは add-precise-agent-resume からある性質で、この change は悪くしない。内側が `-p` でも、読むのは外側の引数なので、print の判定には掛からない。Open Questions。
- [print の判定の誤り（`--add-dir -personal` のような値）] → 記録しないだけで、従来のコマンドで戻る。

## Migration Plan

- 移行の手順は不要。`restore.keep_flags` が無ければ既定の並びを使う。
- 元に戻すときは、この change のコミットを戻す。戻したデーモンは `resume_flags` を読み飛ばし、`argv` だけで戻る（D7）。`config.json` に残った `restore.keep_flags` は、未知のキーとして無視される。

## Open Questions

- 入れ子の `claude` の件（Risks）。`resume-report` が自分の親の pid を送り、デーモンがそれをセッションのシェルの子孫と確かめた上で、その祖先の `claude` の引数を読む形にすれば、フックを呼んだ `claude` を正確に特定できる。`PUT .../resume` の本文が変わるので、この change ではなく後続で扱う。
