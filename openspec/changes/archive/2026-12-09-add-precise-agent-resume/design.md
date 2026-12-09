# Design

## Context

動機は proposal.md「Why」、要件は `specs/agent-resume/spec.md`、`specs/session-restore/spec.md`、`specs/bundled-daemon/spec.md` を参照。

今の作り（この change が触れるところ）:

- `internal/restore/`: `command.go` の組み込みコマンドと `restore.commands` で再開コマンドを決める。`plan.go` の `BuildPlan` は、決まらない・ディレクトリが無い・古い・上限、の順に飛ばし、同じエージェントとディレクトリの 2 本目以降を `Autorun: false` にする。`recorder.go` の `Entries` は `Observed`（`Order`・`Cwd`・`Memo`・`Agent`）から項目を作り、`entriesEqual` は `SeenAt` を除いて `reflect.DeepEqual` で比べる。`restore-snapshot-v2`（C2）で `Entry` に `Kind`・`Argv`・`ResumeSource`・`NotificationsMuted` が入り、`BuildPlan` は `Argv` を読まない。
- `cmd/webtabinal/main.go`: `defer mgr.Close()` を先に、`defer recorder.Stop()` を後に登録しているので、停止のときは `recorder.Stop`（最後の比較）→ `mgr.Close` の順に走る。順序はコメントだけで守られている。
- `internal/session/session.go`: `shellEnv` が `TABGHOSTTY_SESSION_ID` を足し、`dropForeignShellHooks` が `PROMPT_COMMAND`・`WEBTABINAL_*`・`TABGHOSTTY_*` を落とす。`OSC7577_TOKEN` は、どちらの接頭辞にも当たらない。`handleEvents` は PTY を読むゴルーチン（`readLoop`）の上で走る。
- `internal/osc/parser.go`: 接頭辞で振り分ける。終わりの無い OSC は 8192 バイトで捨てる。
- `internal/session/manager.go`: `fallbackLoop` が 1 秒ごとに全セッションを見る。エージェントの検出は `agentdetect.Engine`（`SubscribeAgent` で identity と状態の変化を受け取れる）。
- `internal/agentdetect/process.go`: `psCommPPID` が `ps -o ppid=,comm= -p <pid>` で親をたどる（unix のビルドだけ）。
- `cmd/webtabinal/notify.go`: `sessionFromEnv`、2 秒のタイムアウト、常に 0 で終わる。`client.go` の `daemonClientFromConfig` が loopback API に Bearer トークンでつなぐ。
- `internal/server/api.go`: `handleSessionNotify` は、存在しないセッションへの報告を 204 で受け流す。
- `internal/config/config.go`: `LoadOrCreate` は値を検証しない。検証は `PATCH /api/config`（`Store.Patch`）だけで、ネストした構造体と map には、パッチのキーだけが上書きされる。アプリ（Swift）は `restore` のうち `enabled` だけをパッチするので、`restore.trust` は消されない。
- Claude Code の SessionStart フックは、終了コード 0 のときの標準出力を会話の文脈に足す。`resume-report` は標準出力に何も書いてはならない。

## Goals / Non-Goals

**Goals:**

- 検証のロジック（文法・MAC・時刻・中身・信頼ルール・クォート）を、`session` に依存しない純粋なパッケージ（`internal/resume`）に置き、表で網羅的にテストできるようにする。
- PTY の読み取りを、OSC 7577 の検証（`ps` の実行を含む）で止めない。
- 受理の順序と、セキュリティに関わる規則（MAC の比較、時刻、所有者、信頼ルール、一覧とログに中身を出さないこと）を、それぞれテストで固定する。
- C2 の要件を変えず、ADDED だけで足す。

**Non-Goals:**

- フラグの引き継ぎ（`resume-keep-flags`）。信頼ルールは、ルールに無い引数を一切受け付けない。
- エージェントとして検出されないタブの記録（Open Questions）。
- アプリ（Swift）での `resumable` の利用。

## Decisions

### D1. 新しいパッケージ `internal/resume`

| ファイル | 中身 |
|---|---|
| `record.go` | `Record`（`Argv`・`Cwd`・`Source`・`OwnerPID`・`ReportedAt`・受理の通し番号）、セッションごとの `Store` |
| `osc7577.go` | 本文の文法、MAC、時刻、中身の検査と、検査の結果（下記 D5） |
| `rules.go` | 組み込みのルール、`config.RestoreConfig` からのルールの組み立て、照合 |
| `quote.go` | `argv` を POSIX のシングルクォートでつないだ 1 行にする |

- `session` と `restore` の両方から使う。`restore` は `session` を import しない方針（`snapshot.go` の冒頭）なので、信頼ルールとクォートを `session` に置くと `restore` から使えない。
- 時計、プロセスの親子の確認、ファイルの存在、ホームディレクトリは、関数として外から渡す（テストで差し替える）。
- 代わりの案: `restore` に置く → `session` が `restore` を import することになり、記録と復元の層が逆転する。採らない。

### D2. レコードの持ち方（`Store`）

- `Store` は、フックの枠 1 つと、`pid` ごとの OSC 7577 の枠（map）を持つ。受理のたびに通し番号を振り、セッションの再開レコードは「残っているもののうち通し番号が最大のもの」とする（spec「Session resume record」。前提 A1）。時刻ではなく通し番号にするのは、同じ時刻の受理を順序づけるため。
- `pid` ごとの「最後に受理した `time`」（単調性の判定に使う）は、レコードとは別の map に持つ。後段での拒否でレコードを消しても残し、所有者の終了で消す（前提 A2）。
- OSC 7577 の `pid` の枠は、1 セッションで 16 個までとし、あふれたら通し番号の最も古いものを捨てる（前提 A18）。
- `Session` が `Store` を持つ。`Info()` は `Resumable: store.Has()` だけを入れる。`Manager.ResumeRecord(id)` は、`Argv` をコピーした値を返す。
- `resumable` が変わったときは `onChange` を呼び、WebSocket の `sessions` も新しくする（前提 A20）。

### D3. トークン

- `Create` で `crypto/rand` の 32 バイトを `base64.RawURLEncoding`（43 文字）にし、`Session` の非公開のフィールドに持つ。`Info`・ログ・エラーの文言には決して入れない。
- `shellEnv(id, palette, token)` が、トークンが空でなければ `OSC7577_TOKEN=<token>` を足す。`dropForeignShellHooks` は、キーが `OSC7577_TOKEN` のものも落とす（接頭辞ではなく完全一致）。
- デーモンが root（`os.Geteuid() == 0`）なら、トークンを作らず、環境変数も渡さず、報告も受け付けない（前提 A10）。機能の検出は環境変数の有無だけで行う仕様なので、渡さないことが「対応しない」の表明になる。テストのため、実効ユーザー ID を返す関数はパッケージ変数にする。
- トークンを作れなければ、トークン無しでセッションを作る（前提 A11）。Go 1.24 以降の `crypto/rand.Read` は失敗しないが、分岐は残す。
- 代わりの案: デーモン全体で 1 つのトークン → 別のタブのプロセスが署名できてしまう（所有者の確認で止まるが、防御が 1 段減る）。仕様もセッションごとを求める。採らない。

### D4. パーサとイベントの流れ

- `osc.Parser` は、`7577;` で始まるものを `EventProgramResume`（本文を `Raw` に入れる）にする。検証はしない。`EventKind` の値は末尾に足す（`add-program-status` も足すので、先に入った側に合わせる）。
- `Session.handleEvents` は、読み取った時刻を付けて `onEvent` に渡す。`applyEvent` では何もしない。
- `Manager.observeEvent` は、`EventProgramResume` をセッションごとの検証用のゴルーチンのキュー（容量 32）に積む。検証（D5）と適用は、このゴルーチンが到着順に 1 件ずつ行う。キューがあふれたら、その報告を捨ててログに残す（文法で落ちたのと同じく、レコードは変えない）。ゴルーチンはセッションの終了・削除で止める。
- 代わりの案:
  - `readLoop` の上で同期に検証する → 所有者の確認で `ps` を何度も実行するので、その間の出力が止まる。採らない。
  - 報告ごとにゴルーチンを立てる → 到着順が崩れ、単調性の判定と「最新」が壊れる。採らない。

### D5. 検証の手順と結果

`resume.Check(body, receivedAt, deps)` が spec「Program resume report acceptance order」の順に調べ、次のどれかを返す。`Store` が結果を適用する。

| 結果 | 起きること |
|---|---|
| `Discard`（1〜3 で落ちた） | 何も変えない |
| `RejectOwner`（4〜6 で落ちた。`need` が実装していないキーを挙げたときを含む） | その `pid` のレコードを消す。最後に受理した `time` は残す |
| `Clear` | その `pid` のレコードを消し、最後に受理した `time` を進める |
| `Accept` | その `pid` のレコードを置き換え、最後に受理した `time` を進める |

- MAC: 本文の最後の `:mac=` より前のバイト列に `":" + token` を足して `sha256.Sum256`、`hex.EncodeToString`、`subtle.ConstantTimeCompare`。文法で `mac` が最後の組であることを確かめてあるので、最後の `:mac=` が区切りである。
- 時刻: 比べる「今」は、処理した時刻ではなく読み取った時刻（`receivedAt`）にする（前提 A5）。キューで待った分で窓を外れないようにするため。
- 文法（1。落ちたら `Discard`）の細目（前提 A4）: 組が 1 つでも壊れていれば報告ごと捨てる、値は 0 文字以上、`pid`・`time` はちょうど 1 回、`mac` は最後の組だけ、本文（`7577;` の後）は 2048 バイトまで。原文の「2048 バイト」は `ESC ]` から終端までの列全体の最小の大きさなので、本文で 2048 バイトまで受け付ければ、最小の大きさの列はすべて通る（原文は大きいものを受け付けてもよいとする）。原文どおり、本文が `?` だけのもの（将来のための予約）も、組の形でないので捨てる。
- 中身（5。落ちたら `RejectOwner`）: `pid`・`time`・`mac` 以外のキーの重複、`argv` と `clear` のちょうど一方、`clear` の値は `1` だけ、`argv` は 1〜64 要素、`need`（下記）。原文は「`mac` と `time` を確かめる前に、ほかのキーを解釈しない」「それより後の拒否では、その所有者のレコードをすべて消す」とするので、これらは MAC と時刻の後で判定し、落ちたら `RejectOwner` にする。`pid`・`time`・`mac` の形と重複だけは、MAC と時刻の判定そのものに要るので 1 に置く。知らないキーは無視する。`clear` と一緒の `cwd` は確かめずに無視する（原文に定めが無い）。
- 中身のデコード: `base64.StdEncoding` でデコードし（原文は「パディングは任意」なので、パディングの無い値は `RawStdEncoding` で読む）、`utf8.Valid` と制御文字（C0・DEL・C1）を確かめる。`cwd` は絶対パスに限る（前提 A7）。
- `need`: 原文では「この報告を受理するために端末が実装していなければならないキー」を `,` でつないだもの。実装していないキーが 1 つでもあれば、端末はその報告を拒否しなければならない（将来のキーを古い端末が無視しないための仕組み）。デーモンが実装するキーは `pid`・`time`・`mac`・`argv`・`cwd`・`clear`・`need`。すべてがこの中にあれば `need` が無いものとして扱い、そうでなければ（キー名の並びでないものも含めて）中身の検査で落とし、実装していない名前をログに出す（前提 A3）。

### D6. 所有者の確認

- `pid` から `ps -o ppid= -p <pid>` で親をたどり、シェルの pid（`CmdProcessPID`）に着けば子孫とする。最大 64 段。シェル自身は子孫に数えない（前提 A6）。`ps` が失敗したら子孫ではないとする。
- `ps` の出力の読み方は `psCommPPID` と同じにする。`agentdetect` に `ParentPID(pid int) (int, error)` を公開して使い、`ps` を読むコードを 1 か所にする（`process_stub.go` にも足す）。
- 代わりの案: `sysctl(KERN_PROC_PID)` で親を読む（`fork` が要らない）→ 速いが、新しい低レベルのコードが増える。指示書のとおり `ps` にし、遅さは D4 のキューで PTY から切り離す。

### D7. 所有者の終了

- `pollFallback`（1 秒ごと）で、各セッションの OSC 7577 の枠の `pid` を `syscall.Kill(pid, 0)` で確かめる。`ESRCH` なら、その `pid` の消去を 1.5 秒後に予約する（`time.AfterFunc`）。`EPERM` は生きているとみなす（前提 A19）。消すときは、最後に受理した `time` も消す。
- 終了から消えるまでは、最長でおよそ 1 秒＋1.5 秒（spec は「約 3 秒以内」）。

### D8. フックの記録の寿命

- セッションごとに「フックの記録を受理した後にプロンプト（OSC 133 `A`）を見たか」を持ち、`observeEvent` の `EventPrompt` で立てる。identity の変化は `SubscribeAgent` で受け取る。
- 「プロンプトを見た」かつ「identity が空」になった時点で 1.5 秒のタイマーを始める。identity が戻ればタイマーを止める。満了のときに identity がまだ空なら、その時点のフックの記録を消す（満了までの間に受理したものも含む。前提 A17）。指示書の「猶予は、プロセスが終わる直前に届く報告を拾うため」を、「終わりぎわに届いた報告も、満了の消去で確実に消す」と読んだ。
- シェルの統合が無いセッション（OSC 133 が来ない）では、フックの記録はセッションが終わるまで残る。そうしたタブは、エージェントが外れた時点で記録の対象から外れる（`Recording agent tabs`）ので、スナップショットには出ない。

### D9. `PUT /api/sessions/{id}/resume`

- 順序: JSON の読み取り（失敗は 400。本文は `http.MaxBytesReader` で 64 KiB まで）→ セッションが無い・`exited` なら 204 → `cwd` が空ならセッションの `cwd` → 形の確認（`agent` が空でない、`source == "hook:" + agent`、`argv` が空でない、`cwd` が絶対パス）→ 信頼ルール（その時点の設定）→ フックの枠を置き換えて 204。形と信頼ルールの失敗は 422（前提 A8）。
- `source` を `hook:<agent>` に限るのは、API の利用者が `osc7577` を名乗れないようにするため。`osc7577` のレコードには所有者の終了による消去が付くが、API から来たものには所有者が無い。
- 未知のフィールドは無視する（将来 D6 の `resume-keep-flags` などが足せるように）。

### D10. `resume-report`

- `cmd/webtabinal/resume_report.go` に置き、`main.go` の `switch` と `usage()` に足す。
- 関数の形は `runResumeReport(stdin io.Reader, wErr io.Writer, cfg *config.Store, client *http.Client, args []string, getenv func(string) string) int` とし、標準出力を引数に持たない（書けない形にする。前提 A9）。
- コマンド全体で 2 秒の期限を 1 つ持ち、標準入力の読み取り（別のゴルーチン、1 MiB まで）と HTTP の両方に効かせる。標準入力が閉じられないままでも 2 秒で 0 を返す。
- `--agent` が無い・`claude` 以外・余分な引数は、標準エラーに 1 行書いて 0 で終わる（`notify` は使い方の誤りで 1 を返すが、指示書は「どんな失敗でも 0」）。`config.LoadOrCreate` の失敗も 0。
- `session_id` の UUID の形は、`resume` の `<uuid>` と同じ判定を使う。`source`（`startup`・`resume`・`clear`・`compact`・`fork` など）は読むだけで、送る中身を変えない。`fork` は tasks 1.2 で確かめた 5 つ目の値で、分かれた新しい会話の ID が届くので、そのまま上書きすればよい。

### D11. `hooks print claude`

- `SessionStart`（matcher `""`、`<bin> resume-report --agent claude`）を `Stop` の前に足す。コマンドは今と同じく `jsonString` でクォートする。
- `note` を「SessionStart で会話の ID を、Stop でターンの完了を、loopback API 経由で届ける。`resume-report` は何も出力しない」という内容に直す。

### D12. 信頼ルール

- `config` に `TrustRule{Command []string; Dir string}` と、1 つのルールの形を確かめる `ValidateTrustRule(name, rule) error` を置く。`Store.Patch` の検証（400）と、`resume` がルールを組み立てるときの確認（不正なルールはログに出して無視する）の両方がこれを使う。`LoadOrCreate` は今までどおり検証しないので、手で書いた誤りがデーモンの起動を止めることはない（前提 A12）。
- 組み立ての順: 組み込み → 同じ名前の利用者のルールで置き換え → 利用者だけのルールを足す → `trust_disabled` の名前を外す。
- 照合（spec「Resume trust rules」）: 要素の数が同じ、`argv[0]` は先頭の語と同じか、絶対パスで basename が同じ（相対パスは受け付けない。前提 A12）、残りは語が同じか記号を満たす、`dir` は `~` を展開して `filepath.Clean` し、パスの要素の単位で比べる（シンボリックリンクは解決しない）、制御文字を含まない、`quote.go` でつないだ 1 行が `config.MaxResumeCommandLen`（512）以下。
- ルールの先頭の語は、記号でも `/` を含んでもならない（先頭を記号にすると、任意のコマンドが通るため）。
- 代わりの案: `argv[0]` の basename だけを比べる（指示書の文言どおり）→ `bin/claude` のような相対パスが、プロジェクトの中のファイルを指して自動で実行されうる。絶対パスか、ただの名前に限る。

### D13. 復元での使い方

- `Observed` に `Argv`・`ResumeSource` を足す。`observedFrom` は `session.Info` に加えて `ResumeRecord(id)` を引く（`restoreSessions` のインターフェースに足し、`main.go` は `mgr` を渡す）。
- `Entries` は、記録の条件（C2）を満たすタブにだけ、レコードの `Argv`・`Source` を写す（前提 A14）。`Cwd` は、今までどおりタブの作業ディレクトリ（前提 A13）。レコードが無いときの `Argv` は必ず `nil` にし、`entriesEqual`（`reflect.DeepEqual`）で `nil` と空のスライスが別物にならないようにする（C2 design D4 の申し送り）。
- `BuildPlan` は、今の順（`ResolveCommand` → ディレクトリ → 古さ → 上限）で飛ばす判定をした後に、`Argv` があれば `PlanOpts.Trust`（`runRestore` が設定から組み立てる）で照合する。通れば `Command` を `resume.Join(Argv)` にし、`FromArgv` を立てる。通らなければ理由を `PlanItem` に残し、`resolution.Command` を使う（前提 A15）。照合のための `FileExists` と `HomeDir` も `PlanOpts` で差し替えられるようにする（`DirExists` と同じ）。
- `Autorun`: `FromArgv` の項目は `resume.Join(Argv)` をキーにした map で、それ以外は今の `Agent + "\x00" + Cwd` の map で判定する。2 つの map は互いに影響しない。
- `runRestore` のログ: `FromArgv` の項目は「エージェント・ディレクトリ・記録したコマンドを使ったこと」だけを書き、コマンドの文字列は書かない（前提 A16）。信頼ルールに通らなかった項目は、その理由を書く。

### D14. 停止の順序をテストで固定する

- `runServe` の 2 つの `defer` を、`mgr` を作った直後に登録する 1 つの `defer func() { stopRestoreAndSessions(recorder, mgr) }()` にまとめる。`stopRestoreAndSessions` は、`recorder` が `nil` でなければ `Stop` し、その後に `mgr.Close` を呼ぶ。`RestorePath` の失敗などで早く戻るときも、`mgr.Close` は今までどおり走る。
- テスト: (a) `Stop` と `Close` の呼ばれた順を記録する偽物で順序を確かめる、(b) 本物の `Manager`（`/bin/bash`）と `Recorder` で、エージェントが検出されたセッションにフックの記録を入れ、`stopRestoreAndSessions` の後の `restore.json` に `argv` があることを確かめる。
- 代わりの案: `defer` の並びはそのままにしてコメントで守る → 並べ替えてもテストが落ちない。採らない。

### D15. 設定

- `RestoreConfig` に `Trust map[string]TrustRule`（JSON のキーは `trust`）と `TrustDisabled []string`（`trust_disabled`）を足す。`Defaults()` は空の map と空のスライス、`applyDefaults` は `nil` を空にする、`clone` は map と各ルールの `Command` をコピーする。
- `PATCH /api/config` で `restore.trust` を送ると、今の `restore.commands` と同じく、キーごとに足し・上書きする（消すには `config.json` を編集する）。設定画面（Swift）には出さない。

### D16. 版ずれ（指示書 §1.2）

| 組み合わせ | 動き |
|---|---|
| フックを入れていない | レコードができないので、項目に `argv` が無く、`claude --continue` で戻る（今までどおり） |
| 新しいバイナリのフック＋古いデーモン（`make install` の直後） | `PUT .../resume` が 404/405 になり、`resume-report` は何もせずに 0 で終わる。古いデーモンは `claude --continue` で戻す |
| 古いデーモンが書いた版 1 の `restore.json` | `argv` が無いので、従来のコマンドで戻る（C2） |
| この change の後のデーモンが書いた `argv` 付きの版 2 を、C2 だけのデーモンが読む（戻したとき） | C2 の `BuildPlan` は `argv` を読まない（「Recorded argv requires a trust check」）ので、従来のコマンドで戻る |
| 古いアプリ／新しいアプリ | `resumable` は未知のフィールドとして無視される。フレームとメニューは変えない |
| フックの断片が指すバイナリが `resume-report` を知らない（アプリを戻したとき） | 使い方の誤りで終了コード 2 になる。SessionStart では、終了コード 2 は会話を止めない（Risks） |

### D17. テスト（指示書 F2.5 との対応）

| 指示書 | テスト |
|---|---|
| MAC | `resume/osc7577_test.go`: 固定のトークンで `pid=74877:time=1795543200:clear=1` の MAC を Go で計算し、`printf '%s' … \| shasum -a 256` の出力と一致すること（`shasum` が無ければ skip）。1 文字違いの MAC・別のトークンで捨てること |
| 時刻の窓、単調性、後段での拒否 | `resume/osc7577_test.go`・`record_test.go`: ±59 秒は通り ±61 秒は捨てる、同じ `pid` で古い `time` は捨て同じ `time` は通る、別の `pid` は独立、1〜3 の失敗でレコードが残り 4〜6 の失敗でその `pid` だけ消える |
| `resume-wrap` 相当、実際の PTY | `resume/testdata/resume-wrap.sh`（`$$`・`date +%s`・`base64`・`shasum` で報告を作って出力し、引数のコマンドを `exec` する。所有者の確認は非同期なので、報告した `pid` が包んだプログラムとして生き続ける形にする）を、本物の `Manager` のセッションで `resume-wrap.sh sleep 5` として動かし、`ResumeRecord` が `pi --session <uuid>` になり、`sleep` の終了の後に消えること |
| `need`、トークンの違い | 実装していないキーを挙げた `need` は拒否し、その `pid` のレコードを消し、ログに `need` の名前が出る。実装しているキーだけの `need` は受理する。別のセッションのトークンで署名した報告を捨てる |
| フックの経路 | `cmd/webtabinal/resume_report_test.go`: SessionStart の JSON で `PUT` の本文が期待どおり、`source: "clear"` で ID が置き換わる（`httptest` で受けたものを確かめ、API のテストで置き換えを確かめる）、デーモンが止まっている・セッションの外・UUID でない・標準入力が閉じない、のどれでも 0 で 2 秒ほどで終わる、標準出力が空 |
| 信頼ルール | `resume/rules_test.go`: 組み込みの 3 つ、余分な引数、`--continue`、`trust_disabled`、`dir` の外、`<path>` の無いファイル、`<id>` の文字、利用者のルールでの置き換え、絶対パスの `argv[0]`、相対パス・似た名前の拒否、制御文字、512 文字 |
| 復元 | `restore/plan_test.go`・`cmd/webtabinal/restore_test.go`: 同じディレクトリで会話 ID の違う `claude` の 2 項目が両方 `'claude' '--resume' '<ID>'\n` を受け取る、まったく同じ `argv` の 2 本目は改行なし、信頼ルールに通らない項目は `claude --continue`、版 1 の `restore.json` から戻る |
| クォートの往復 | `resume/quote_test.go`: 空白・`'`・日本語・空文字列を含む要素を `sh -c 'printf "%s\n" "$@"' _ <行>` に通して元に戻る |
| （この design で足すもの） | トークンの形と一意性・引き継いだ `OSC7577_TOKEN` の除去・root のとき（`session/shellenv_test.go`）、`Info` の JSON に `argv`・トークンが出ない、`resumable` の切り替わり、フックの記録の寿命（1.5 秒、identity の復帰）、所有者の終了、API の 204/422/400、設定の検証、停止の順序（D14） |

### D18. 作法（指示書 §1.1）

- 新しいファイル（`internal/resume/*.go` とテスト、`testdata/resume-wrap.sh`、`cmd/webtabinal/resume_report.go` とテスト）の先頭に、`// Tabghostty:` で始まる出どころと change 名のコメントを書く（シェルスクリプトは `# Tabghostty:`）。
- `daemon/UPSTREAM.md` の「追加したファイル」「変更したファイル」の表に追記する。モジュールのパスと `cmd/webtabinal/` の構成は変えない。
- 設定キー（`restore.trust`、`restore.trust_disabled`）は `config.go` の構造体・`Defaults()`・検証と README をそろえる。設定画面には出さないので、Swift の `TabSettings.swift`・`ConfigStore.swift`・`Sources/Shell/Settings/` は変えない。

## C2（`restore-snapshot-v2`）との関係

C2 の design D6 が用意した拡張点に沿って、すべて ADDED で足した。C2 の要件の文言と食い違うものは無い。

| C2 の要件 | この change |
|---|---|
| Recording agent tabs | 変えない。記録の条件はそのままで、「Recording resume commands」が、記録するタブの項目に `argv`・`resume_source` を足す。項目の `cwd` も「タブの作業ディレクトリ」のまま（前提 A13）。C2 の D6 が MODIFIED を見込んだ「組み込みのコマンドの無いエージェントも記録する」は、この change では行わない（前提 A14） |
| Restoring agent entries | 「`argv` から戻さない項目」に限ってあるので、そのまま。`argv` から戻す項目は「Restoring entries from recorded argv」が、同じ飛ばし方と上限の数え方を定める |
| Same agent in the same directory runs once | 「解決したコマンドで戻す項目」に限ってあるので、そのまま。`argv` の項目は「Entries with the same recorded argv run once」 |
| Recorded argv requires a trust check | 「Restoring entries from recorded argv」が、判定を `agent-resume` の信頼ルールと定める |
| Snapshot follows live tabs | そのまま。レコードの変化が「違い」に数えられることと、停止のときの最後の比較にレコードが載ることを「Recording resume commands」で定める |

## 原文との照合（tasks 1.1〜1.3）

- Rex Program Resume Protocol（Revision 0.6）と照らした結果:
  - `need`: 「この報告を受理するために端末が実装していなければならないキー」の一覧。実装していないキーがあれば拒否する（拒否はその所有者のレコードを消す）。spec「Program resume reports with need」と D5・前提 A3 を、この扱いに直した。
  - 大きさ: 2048 バイトは列全体（`ESC ]` から終端まで）の最小の大きさ、`argv` は 64 要素が最小。どちらも「最小を超えるものを受け付けてもよい」。本文 2048 バイト・64 要素を上限とし、超えた本文は無視（Rex も「保持できない長さの報告は無視し、前のレコードを残す」）、65 要素以上は拒否とした。
  - 受理の順: 「`mac` と `time` を、ほかのキーを解釈する前に確かめる」「`mac`・`time` で落ちた報告は完全に無視する」「それより後で拒否したら、その所有者のレコードをすべて消す」。これに合わせ、`pid`・`time`・`mac` 以外の構造の検査（重複したキー、`argv` と `clear`、要素の数、`need`）を MAC と時刻の後（中身の検査）へ移した。値は原文の文法どおり 0 文字以上とした。
  - 知らないキーは無視する（`need` が挙げたもの以外）。`argv` と `clear` はちょうど一方。`clear` と一緒の `cwd` には定めが無いので、無視のままにした。
  - MAC: 原文の例（トークン `dummy-token-replace-me`、`pid=74877:time=1795543200:clear=1`）の値 `c30603369f98fef581a4098be889175b0c74f0641e49f8b25f4326cb38f97c93` を `shasum -a 256` で再現できた。テストの固定値に使う。
  - 原文の推奨のうち採らないもの: 所有者のプロセスの開始時刻を覚えて `pid` の再利用を見分けること（SHOULD。Risks の「`pid` の再利用」のとおり、影響は限られる）。原文の包み役の例は `/dev/tty` に書き、`exec` の前に `OSC7577_TOKEN` を消す。`resume-wrap.sh` もこれにならう。
- Claude Code の hooks の文書（code.claude.com/docs/en/hooks）と照らした結果: SessionStart の入力に `session_id`・`cwd`・`source` がある。`source` は `startup`・`resume`・`clear`・`compact` に加えて `fork` がある（D10 と spec に足した。送る中身は変えない）。matcher の `""` はすべてに当たる。終了コード 0 の標準出力は会話の文脈に足される（D10 の前提どおり）。SessionStart で終了コード 2 を返しても会話は止まらず、標準エラーが表示されるだけ（D16 のとおり）。
- `add-program-status` と `restore-all-tabs` はすでに入っている。`EventKind` は `EventTerminalReset` の後に `EventProgramResume` を足す。`Session` は `programs *programstatus.Store` と同じ形で再開レコードの `Store` を持つ。`Entries` は `shell` の項目も作るようになっているので、`argv` を写すのは `agent` の項目だけにする（`shell` の項目は `argv` を持たない、`restore-all-tabs`「Recording shell tabs」）。

## 指示書に無い判断（前提）

- A1. セッションの再開レコードは「残っているうちで最後に受理したもの」。最新のものが消えたら、1 つ前のものに戻る。D2。
- A2. `pid` ごとの「最後に受理した `time`」は受理したときだけ進め、同じ `time` は通す。後段での拒否でレコードを消しても残し、所有者の終了で消す。D2、D5。
- A3. `need` は原文（tasks 1.1 で確認）のとおり、実装していないキーを挙げた報告を拒否する（中身の検査で落とし、その `pid` のレコードを消す）。実装しているキーだけなら `need` が無いものとして扱う。ログには `pid` と実装していない名前（キー名の文字に限られる）だけを出し、`argv` の中身は出さない。D5。
- A4. 文法の細目（壊れた組、`pid`・`time`・`mac` の形と重複、本文 2048 バイトは 1 の文法で捨てる。ほかのキーの重複、`argv` と `clear` はちょうど一方、`clear` は `1` だけ、`argv` は 64 要素まで、`need` は 5 の中身の検査で拒否する。知らないキーは無視、`clear` と一緒の `cwd` は無視）。D5。
- A5. 時刻の窓は、PTY から読み取った時刻で判定する。D5。
- A6. シェル自身は所有者になれない。親をたどるのは 64 段まで。D6。
- A7. `cwd` は絶対パスに限る（OSC 7577 と API の両方）。D5、D9。
- A8. API の `source` は `hook:<agent>` に限る。`exited` のセッションは存在しないものと同じく 204。JSON の誤りは 400、本文は 64 KiB まで。D9。
- A9. `resume-report` は標準出力に何も書かない。標準入力の読み取りも 2 秒の期限に含め、1 MiB までにする。D10。
- A10. デーモンが root のときは、報告を受け付けないだけでなく、`OSC7577_TOKEN` も渡さない。D3。
- A11. トークンを作れなければ、トークン無しでセッションを作り、報告をすべて無視する。D3。
- A12. 信頼ルール: `argv[0]` はただの名前か絶対パス、ルールの先頭の語は記号でも `/` を含んでもならない、すべての要素で制御文字を拒否、つないだ 1 行は 512 文字まで、`dir` は `~` を展開して字句で比べる、利用者のルールは同じ名前の組み込みを置き換える、`config.json` の不正なルールはログに出して無視する（起動は止めない）、`PATCH` では 400。D12。
- A13. 項目の `cwd` はタブの作業ディレクトリのままにし、レコードの `cwd` は受理のときの `dir` の判定にだけ使う。Claude Code は会話を起動したディレクトリで管理し、フックの `cwd` は Bash ツールの `cd` に引きずられうるため。D13。
- A14. エージェントとして検出されない（または再開コマンドの決まらない）タブは、レコードがあっても記録しない（C2 の条件のまま）。D13。
- A15. `argv` から戻すのは、その項目のエージェントの再開コマンドが決まるとき（`restore.commands` で空にしたエージェントは `argv` があっても戻さない）。`restore.commands` の上書きより、信頼ルールに通った `argv` を優先する（指示書のとおり）。D13。
- A16. 復元のログに `argv` の中身を出さない。D13。
- A17. フックの記録の消去は、満了の時点のフックの記録を消す（猶予の間に受理したものも消す）。シェルの統合が無いセッションでは、セッションが終わるまで残る。D8。
- A18. 1 セッションの OSC 7577 の `pid` の枠は 16 個まで、検証のキューは 32 件まで。あふれは捨ててログに出す。D2、D4。
- A19. 所有者の確認で `kill(pid, 0)` が `EPERM` なら、生きているとみなす。D7。
- A20. `resumable` が変わったら `onChange` で一覧を送り直す。D2。

## Risks / Trade-offs

- [`restore.commands` で `claude --continue --model opus` のようにフラグを足している利用者は、信頼ルールに通った `argv`（フラグ無し）が優先され、フラグを失う] → README に書き、当面は `restore.trust_disabled: ["claude"]` で従来のコマンドに戻せることを案内する。根本は後続の `resume-keep-flags`。
- [デーモンの起動直後、復元した Claude Code の SessionStart が届く前に `Recorder` が書くと、その項目は `argv` 無しになる。この数秒の間に再び止めると、`claude --continue` に戻る] → 起動直後にまた止めることはまれで、戻り先も今までどおり。受け入れる。
- [同じディレクトリに `argv` のある `claude` の項目と無い項目があると、無い方の `claude --continue` が、ある方と同じ会話を開きうる] → 指示書は「`Argv` を持たない項目は今までどおり」としている。フックを入れた環境では、すべての `claude` のタブが報告するので起こりにくい。Open Questions。
- [`cd sub && claude` のように、プロンプトの作業ディレクトリと違う場所で起動した Claude Code は、`claude --resume <ID>` を親のディレクトリで打たれ、会話が見つからないことがある] → まれな使い方。前提 A13 の理由（フックの `cwd` の方が当てにならない）を優先する。
- [`pid` の再利用で、終わったプロセスのレコードが残る] → レコードは受理のときに信頼ルールを通っており、復元のときにも再確認する。影響は「古い会話に戻る」に限られる。
- [サンドボックスや `sudo` に包まれて動いたプログラムの `argv` を、包みの外で再開してしまう（Rex は信頼しない）] → 指示書の D3 は所有者の確認を「シェルの子孫」に限っている。`sudo` は既定で環境変数を引き継がないのでトークンが渡らない。包みの検出は Open Questions。
- [フックの断片が指すバイナリが `resume-report` を知らない版に戻ると、SessionStart のたびにフックが失敗として表示される] → 会話は止まらない。README に、アプリを戻したら断片の SessionStart も外すよう書く。
- [Claude Code の SessionStart の入力の形が変わる] → `session_id` が UUID でなければ何も送らないので、従来の `claude --continue` に戻るだけで済む。
- [`ps` を報告ごとに数回実行する] → D4 のキューで PTY から切り離し、キューの容量で上限を付ける。報告は会話の開始や切り替えのときにしか来ない。
- [`add-program-status` と同じファイル（`parser.go`、`session.go`、`manager.go`）を変える] → 後から入る側が当て直す。`EventKind` は末尾に足す。

## Migration Plan

- 移行の手順は不要。`restore.trust`・`restore.trust_disabled` は無ければ空で、組み込みのルールだけを使う。
- 利用者は、`hooks print claude` の断片の `SessionStart` を `~/.claude/settings.json` に足す（README）。足さなければ今までどおり。
- 元に戻すときは、この change のコミットを戻す。戻したデーモンは、`argv` 付きの `restore.json` を C2 の動き（従来のコマンド）で読む。フックの断片の `SessionStart` は外す（Risks）。

## Open Questions

- エージェントとして検出されないタブ（Pi、利用者のルールの `nvim` など）も、信頼ルールに通るレコードがあれば `argv` 付きで記録するか。行うなら `session-restore`「Recording agent tabs」（と、`restore-all-tabs` の「Recording shell tabs」の「`shell` の項目は `argv` を持たない」）を MODIFIED にする必要があり、F3 と合わせて別の change で決めるのがよい。それまでは、この change の OSC 7577 の経路は、検出されたエージェントのタブ（今は `claude`・`codex`・`cursor-agent` と、`restore.commands` で足したもの）でだけ復元に効く。
- 同じディレクトリで、`argv` のある項目と無い項目が同じ会話を開きうる件（Risks）。`argv` の項目と同じエージェント・ディレクトリの、`argv` の無い項目を入力行に置くだけにするか。
- サンドボックスや `sudo` に包まれたプロセスからの報告を拒むか（親をたどる途中にシェル以外のプログラムがあれば拒む、など）。
