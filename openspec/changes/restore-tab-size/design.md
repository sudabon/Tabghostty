# Design

## Context

動機は proposal.md「Why」、要件は `specs/session-restore/spec.md` と `specs/undo-close-tab/spec.md` を参照。

この change の出発点（`restore-scrollback` を main に入れた後）:

- `session.Create(CreateOpts)`: `opts.Cols`・`Rows` が 0 なら 120・40 にして、`pty.StartWithSize` で PTY を、`openScreen` で画面モデルを同じ大きさで作る。`Session.Resize` は `pty.Setsize` と画面モデルの `Resize` を行い、`s.Cols`・`s.Rows` を更新する（`s.mu` の中）。
- `Manager.create(cwd, memo, preamble)` → `CreateOpts`（`Cols`・`Rows` は渡していない）。`CreateRestored(cwd, memo, notificationsMuted, preamble)` はこれを呼ぶ。呼ぶのは `cmd/webtabinal/restore.go` の `runRestore`（起動時の復元）と `session/undo.go` の `reopenEntry`（最近閉じたタブの一覧から開き直す）。
- 再開コマンドは `SendWhenReady` が送る。シェルのプロンプト（OSC 133）が見えたら、無ければ 2 秒で送る。起動時の復元はクライアントが接続する前に走るので、claude は 120×40 の PTY で起動する。
- `session.Info` にサイズは無い。`Info` はクライアントへの `sessions`・`state` のメッセージと自動操作の `ls --json` にそのまま JSON で出る。
- `restore.Entry` は JSON で保存する構造体。`Recorder` は 5 秒ごとに `Observe()` → `Entries` → 前回の項目と比べて（`seen_at` を除く）違えば `Save`。`Observed` は `observedFrom`（`cmd/webtabinal/restore.go`）が `session.Info` から作る。
- `closedEntry`（`session/closed.go`）は、閉じたタブのセッションが終わったときに作る。猶予中の隠れたセッションにクライアントの `resize` は届かない（`undo-close-tab`「Hidden sessions are invisible to clients」）ので、閉じたときのサイズと終わったときのサイズは同じ。
- アプリは、セッションが live になると、表示している窓のグリッドサイズで `resize` を送る（`terminal-session`「All sessions share the window's grid size」）。macOS の tty は、`TIOCSWINSZ` でサイズが変わったときだけフォアグラウンドのプロセスグループに `SIGWINCH` を送る。

`restore-scrollback` の手動確認で観察したこと（2026-12-10）:

- 復元した claude（2.1.341）のタブ 2 つは、PTY とデーモンの画面モデルが 176×63 なのに、代替画面に 120×40 で描いたまま止まっていた。`SIGWINCH` を送っても、PTY の幅を 1 桁変えて戻しても、入力しても描き直さない。PTY の出力の詰まりは無く、claude のメインスレッドは `kevent` で待機していた。
- リングバッファでは、claude は起動時の問い合わせ（XTVERSION・DA1・kitty）に返事を受けて新しい描画方式で描き、その後 `CSI 16 t`（セルのピクセルサイズ）と DA1 を送ったところで描画が止まっていた。アプリはその後の DA1 にも返事をしている。
- スクラッチの PTY で同じ claude を 120×40 で起動し、問い合わせに返事をしないまま 4 秒後に 176×63 にすると、すぐ描き直した。フォーカスアウト（`ESC [ O`）を送った後でも描き直した。
- `restore.scrollback` をオフにして復元しても同じ症状だった。
- 結論: claude がアプリの環境でサイズの変更に追従しない原因は突き止めていない。Tabghostty 側で確実にできるのは、claude を最初から正しいサイズで起動すること。

## Goals / Non-Goals

**Goals:**

- 窓のサイズが前回と同じなら、復元したタブの中のプログラムがサイズの変更を一度も受け取らないようにする。
- `restore.json` の `version`、WebSocket のプロトコル、アプリを変えない。古いデーモンが新しいファイルを読んでも、新しいデーモンが古いファイルを読んでも壊れない。

**Non-Goals:**

- 前回と窓のサイズが違うときの claude の追従（proposal「Non-goals」）。
- 新しいタブと自動操作の `new` の初期サイズ。

## Decisions

### D1. 記録の形: 項目ごとの `cols`・`rows`、JSON では `int`

- `restore.Entry` に `Cols int \`json:"cols,omitempty"\``・`Rows int \`json:"rows,omitempty"\`` を足す。`Observed` にも `Cols`・`Rows` を足し、`Entries` がエージェントの項目にもシェルの項目にも写す。前回との比較（`entriesEqual`）は `SeenAt` だけを消して `reflect.DeepEqual` で比べるので、足すだけでサイズの変化が「違い」に数えられる（spec「A resize alone rewrites the snapshot」）。
- 型を `uint16` にしない。`uint16` だと、手で書き換えたファイルの `70000` や `-1` で `json.Unmarshal` が失敗し、スナップショット全体が読めなくなる（spec「Unusable file」で全部の復元を失う）。`int` で読み、範囲は復元のときに確かめる（D3）。
- `version: 1` の読み込み（`Load` の `case 1`。今は `Argv`・`ResumeFlags` などを捨てている）で、`Cols`・`Rows` も 0 にする。`version` は 2 のまま（`kind`・`resume_flags` を足したときと同じ。古いデーモンは知らないキーを読み飛ばす）。
- 代わりの案:
  - スナップショットに窓のサイズを 1 つだけ持つ → Tabghostty のタブは同じ窓のサイズを共有するので足りるが、Web 版など別のクライアントが別のサイズにしたタブもある。項目ごとに持っても大きさは数バイトで、`Observed` は元々セッションごと。項目ごとを採る。

### D2. サイズの取り出し: `session.Info` に `json:"-"` で足す

- `session.Info` に `Cols`・`Rows uint16` を `json:"-"` で足し、`Info()` が `s.mu` の中で `s.Cols`・`s.Rows` を写す。`observedFrom` が `Observed` に渡す。
- `json:"-"` にするのは、`Info` がそのままクライアントへのメッセージと `ls --json` に出るため。プロトコルと自動操作の出力を変えない。
- 代わりの案: `Manager` にサイズを引くメソッドを足して `observedFrom` から ID で引く → `List()` とは別にロックを取るので、一覧とサイズの組がずれうる。採らない。

### D3. 記録したサイズでタブを作る: `CreateRestored` にサイズを渡す

- `session` に `type Size struct{ Cols, Rows uint16 }` と `func RestoreSize(cols, rows int) Size` を足す。`RestoreSize` は、両方が 1〜10000 なら `Size` を、それ以外（片方だけ範囲外・片方が 0 を含む）なら 0 の `Size` を返す。範囲は WebSocket の `resize` が受け付ける範囲（`server/ws.go`）と同じ。`int` から `uint16` への変換は範囲を確かめた後なので、桁あふれしない。
- `Manager.create(cwd, memo, preamble, size Size)` が `CreateOpts.Cols`・`Rows` に渡す。0 なら `Create` の今の既定（120×40）が効くので、「範囲外なら両方とも既定」が `RestoreSize` と既定の組み合わせだけで決まる。`Create` と `CreateWithMemo`（アプリと自動操作の新しいタブ）は 0 の `Size` を渡し、振る舞いを変えない。
- `CreateRestored(cwd, memo, notificationsMuted, preamble, size Size)` に引数を足す。呼ぶ側:
  - `runRestore`: 計画の項目（`restore.PlanItem`）に `Cols`・`Rows` を持たせ（`BuildPlan` が `Entry` から写す）、`session.RestoreSize(item.Cols, item.Rows)` を渡す。`restoreSessions` のインターフェースとテストの `fakeManager` も引数を足す。
  - `reopenEntry`: `closedEntry` に `Cols`・`Rows uint16` を足し、`closedEntry` を作る `entryFor` で `s.Info()` のサイズ（D2）を写し、`RestoreSize(int(e.Cols), int(e.Rows))` を渡す。
- PTY と画面モデルは `Create` の中で同じ `opts.Cols`・`Rows` から作られるので、シェルが起動した時点で両方とも記録したサイズになる。`restore.scrollback` で流し込む画面も、このサイズの画面モデルに入る（折り返しが窓の幅と合う）。
- 代わりの案: 引数の多さを嫌って `CreateRestored(cwd string, opts RestoreOpts)` に作り直す → 呼ぶ側とテストの書き換えが広がる。引数を 1 つ足すだけにする。

### D4. アプリの最初の `resize` は何もしない

- アプリは live になると `resize` を送る。窓のサイズが前回と同じなら、`Session.Resize` は同じサイズで `pty.Setsize` を呼び、tty はサイズが変わらないので `SIGWINCH` を送らない。画面モデルの `Resize` も同じサイズになる。デーモン側で「同じサイズなら何もしない」の分岐を足す必要は無いが、spec「The app's first resize changes nothing」をテストで確かめる（同じサイズの `resize` の後、PTY のサイズが変わらず、`Info` のサイズも同じ）。

## Risks / Trade-offs

- [前回と窓のサイズが違う（別のディスプレイ、窓を動かした）] → 記録したサイズで起動した後にアプリが広げるので、claude が追従しない問題は残る。この change では扱わない。直すなら「再開コマンドを、最初の `resize` が届くまで（上限つきで）待つ」を別に足す。
- [窓を動かし続けると `restore.json` が何度も書かれる] → 書くのは 5 秒ごとの比較で違ったときだけで、1 回の書き込みは数 KB。許容する。
- [別のクライアント（Web 版）が別のサイズにしていた] → 記録するのは最後に届いた `resize` のサイズ。次の起動でアプリが attach すれば、アプリのサイズに直る（その場合は D4 の「何もしない」にならない）。
- [手で書き換えた `restore.json` の大きすぎる値・負の値] → `int` で読んで範囲外なら既定にする（D1・D3）。スナップショット全体が読めなくなることはない。
- [古いデーモンに戻す] → 古いデーモンは `cols`・`rows` を読み飛ばし、120×40 で作る（今と同じ）。

## Migration Plan

- 移行の手順は無い。更新した直後の起動は、古いデーモンが書いた `restore.json`（サイズ無し）を読むので、その回の復元は今までどおり 120×40 で作られる。次の記録からサイズが入り、その次の起動から効く。
- 戻すときも、古いデーモンが新しいキーを読み飛ばすだけで済む。
