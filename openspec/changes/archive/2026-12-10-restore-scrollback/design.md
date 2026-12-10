# Design

## Context

動機は proposal.md「Why」、要件は `specs/session-restore/spec.md` と `specs/settings-window/spec.md` を参照。前提とする change の要件と設計は `openspec/changes/restore-snapshot-v2/`、`restore-all-tabs/`、`snapshot-attach/` にある。

3 つの change を入れた後の作り（この change の出発点）:

- `cmd/webtabinal/main.go` の `runServe`: `mgr := session.NewManager` → `defer mgr.Close()` → `runRestore`（`server.NewHub` より前）→ `restore.StartRecorder` → `defer recorder.Stop()` → `srv.Run(ctx)`。`defer` は後に登録したものから動くので、`SIGTERM` で `srv.Run` が戻ると、`recorder.Stop`（最終の比較）がセッションの生きているうちに走り、その後で `mgr.Close`（各シェルに `SIGHUP`、1 つずつ最大 3 秒待つ）が走る。`srv.Run` が戻った時点で HTTP の受け付けは止まっているので、タブを作ったり閉じたりするクライアントはいない。
- `restore.Recorder`: `Stop` は ticker の goroutine を止めてから `Tick` を 1 回呼ぶ。`Tick` は `Observe()` → `Entries` → 前回と同じなら何もしない、違えば `Save`（0600、`CreateTemp` → `Rename` の原子的な置き換え）。`Tick` は結果を返さない。`Observed` は `Order`・`Cwd`・`Memo`・`Agent`・`NotificationsMuted`・`Exited`（`restore-all-tabs` D1）で、セッション ID は持たない。`Order` は `Manager` の並び順の添字で、閉じたタブがあると詰め直される。
- `cmd/webtabinal/restore.go` の `runRestore`: `restore.enabled` が偽、またはセッションがあれば早く戻る。計画の各項目で `CreateRestored(cwd, memo, notificationsMuted)` → エージェントの項目だけ `SendWhenReady`。`PlanItem` は `Order`・`Kind`・`NotificationsMuted` を持つ（`restore-all-tabs` D3）。
- `session.Create(CreateOpts)`: PTY を開いてシェルを起動し、`Session` を作ってから `go s.readLoop()` と `go s.waitLoop()` を始める。シェルが先に出力しても、`readLoop` が読むまでは PTY に溜まる。`readLoop` はチャンクごとに `parser.Feed` / `handleEvents`（OSC 7・133 などで状態を変える）→ `feedMu` の中で `outputSeq++`・`Ring.Write`・`feedScreen`・`onOutput`（`agentdetect` と `Hub.broadcastOutput`）の順（`snapshot-attach` D2）。
- `vtscreen`: `ghostty` タグのビルドでは、各セッションの libghostty-vt の端末が `scrollback_lines`（既定 10,000 行）のスクロールバックと continuation の記録を持ち、アイドル 30 秒で圧縮される。Snapshot のエンコードは `Screen` とは別のインターフェース（`TerminalEncoder`）で、ghostty 版だけが実装する（`snapshot-attach` D1）。純 Go 版（charmbracelet）はスクロールバックを持たない（`SetScrollbackSize(1)`）。
- Go のバインディング（`go.mitchellh.com/libghostty` `b13f277ddcb2`。モジュールのキャッシュを読んだだけ。tasks 1 で確かめ直す）: `NewFormatter(t, WithFormatterFormat(FormatterFormatVT), WithFormatterUnwrap, WithFormatterTrim, WithFormatterExtras(...))`、`Formatter.Format() ([]byte, error)`、`Terminal.ActiveScreen()`。フォーマッタは「端末の active な画面」を対象にし、選択を指定しなければ画面全体を出す。端末へのほかの操作と直列にすること。
- 設定: `RestoreConfig` は `Enabled`・`Commands`・`MaxSessions`・`MaxAgeHours`・`ShellTabs`・`MaxShellTabs`。`Patch` は今の設定の写しの上に JSON を `Unmarshal` するので、型の違う値（`"yes"` を `bool` に）は拒否される。
- アプリ: `GeneralSettings` は `shell`・`restoreEnabled`・`restoreShellTabs: Bool?`。「一般」の「セッションの復元」には、`restore.enabled` と「シェルのタブも復元する」のチェックボックスがある（`restore-all-tabs` D6）。
- `ring_buffer_bytes` の既定は 5 MiB。

## Goals / Non-Goals

**Goals:**

- 平文のファイルがディスクにある時間を、正常な停止から次の起動の復元の処理が終わるまでに限る。
- `restore.json` の形式・版、プロトコル、attach の経路を変えない。流し込んだ内容は、今の replay と Snapshot の経路にそのまま乗る。
- `session-restore` のほかの要件（`restore-snapshot-v2`・`restore-all-tabs` の要件）を書き換えず、ADDED だけで済ませる。

**Non-Goals:**

- 端末の状態（モード、パレット、タイトル、カーソル、Kitty Graphics）を戻すこと。libghostty の Terminal Snapshot をディスクに保存する案は D2 で退ける。
- 復元の速さを上げること（タブを並べて作るなど）。

## Decisions

### D1. 書き出しのきっかけ: `Recorder.Stop` の最終の比較の直後に、同じ観測から書く

- `Observed` に `ID string`（セッション ID）を足し、`observedFrom` が埋める。`Entries` の判定は変えない（ID は項目に入れず、ファイルにも書かない）。
- `RecorderOpts` に `Final func([]Recorded)` を足す。`Recorded` は `Entry` と、その項目を作ったセッションの `SessionID`。`Tick` の中身を「記録した項目と ID の組を返し、ディスクの記録と一致しているか（書いた、または変わっていない）を返す」関数に分け、`Stop` は最終の比較が一致したときだけ `Final` を呼ぶ。書き込みに失敗したら呼ばない（spec「Final snapshot write fails」）。定期の `Tick` は `Final` を呼ばない。
- `Final` は `Stop` の中で同期して呼ぶので、`mgr.Close` より前、セッションが生きているうちに終わる。`main.go` の `defer` の順序は変えない。
- ファイル名の `<order>` は項目の `Order`、書き出すセッションは `SessionID` で選ぶ。`Order` で `Manager` を引き直さないのは、最終の比較の後でタブが消えると `Order` が詰め直され、別のタブの画面を書いてしまうため。
- 代わりの案:
  - `main.go` で `recorder.Stop()` の後に別の手順として書く → 項目をもう一度作ることになり、`restore.json` と画面の組がずれうる（最終の記録の書き込みに失敗したときも分からない）。採らない。
  - 定期の比較（5 秒ごと）でも画面を書く → クラッシュでも戻せるが、平文のファイルが動いている間ずっとディスクにあり、書く量も大きい。プライバシーの目標に反する。採らない。
  - `Entry` に `SessionID`（`json:"-"`）を足す → `entriesEqual` の比較に ID が入り、保存する構造体にメモリの中だけの値が混ざる。採らない。

### D2. 画面の書き出し（`internal/vtscreen`）: VT のフォーマッタ、文字とスタイルだけ

- `TerminalEncoder` と同じく、`Screen` には足さず、ghostty 版だけが実装する別のインターフェース（例: `FinalExporter` の `ExportFinalVT() ([]byte, error)`）にする。純 Go 版は実装しないので、型の確認で「書き出せない」と分かる（spec「Builds without the libghostty terminal save no screens」）。
- 中では `s.mu` を取り（`Feed` と直列）、閉じた・使えない端末なら `ErrUnavailable`、panic は `markUnavailableLocked` にする（今の `Feed` と同じ）。
- フォーマッタの設定:
  - 形式は `FormatterFormatVT`、extras は `FormatterExtrasNone`。出るのは文字と SGR（色・スタイル）と行の区切りだけで、モード・カーソル・パレット・作業ディレクトリ（OSC 7）・キーボードのモードは出ない（spec「Colors kept, terminal state not carried」）。ハイパーリンク（OSC 8）も持ち越さない（**前提**）。
  - `Unwrap(true)`: 端末が折り返した行を 1 行につなぐ。新しいセッションは 120×40 で作られ、アプリの `resize` で大きさが変わるので、つないでおけば新しい端末が折り返し直せる。
  - `Trim(true)`: 行末の空白と末尾の空行を削る。背景色だけの空白は失われるが、大きさを抑える方を採る（**前提**）。
  - 選択は指定しない（画面全体）。スクロールバックが含まれることを tasks 1 で確かめる。含まれなければ、スクロールバックの先頭から画面の末尾までの選択を作って渡す。
  - 行の区切りは CRLF にそろえる。PTY を通らずに端末に入れるので、LF だけだと次の行が左端に戻らない。フォーマッタが LF だけを出すなら CR を足す（tasks 1 で確かめる）。
  - スタイルの後始末（末尾の `ESC [ 0 m`）と末尾の改行の扱いは、流し込むときの区切りの行（D6）が受け持つ。書き出しでは足さない。
- **代替画面**: フォーマッタは active な画面しか出さない。`ActiveScreen()` が代替画面なら、端末に `ESC [ ? 1049 l` を入れて主画面に戻してから書き出す。戻った後も代替画面なら（`?47h` で入った場合など）、そのタブは書き出さない（spec「Full-screen program at shutdown」）。端末を書き換えるので、書き出した後はその画面モデルを使えない状態にする（以後の `Feed`・Snapshot・検出の読み取りは `ErrUnavailable`）。停止の途中でしか呼ばないので、attach も検出の結果も、もう使われない。
- 圧縮した端末（アイドル 30 秒）でもフォーマッタが動くことを tasks 1 で確かめる。
- **tasks 1 で確かめた結果**（libghostty-vt 1.0.0、Go のバインディング `b13f277ddcb2`、`FormatterFormatVT`・`FormatterExtrasNone`・`Unwrap(true)`・`Trim(true)`・選択無し）:
  - (a) スクロールバック 10,000 行・24 行の端末に 500 行を出すと、出力は押し出された行（`line 001`）から画面の末尾までを古い順に含む。選択を作る手は要らない。
  - (b) 行の区切りは CRLF（LF はすべて CR の後）。CR を足す処理は要らない。末尾に改行は付かない（最後の行 `$ ` で終わる）。スタイルの付いた行は `ESC [ 0 m` に続けて SGR を出す（例: `ESC[0m ESC[38;5;1m FAIL ESC[0m`）。80 桁で折り返した 105 文字の行は 1 行につながる。
  - (c) `?1049h`・`?1047h`・`?47h` のどれで入った代替画面も、`ESC [ ? 1049 l` を入れると `ActiveScreen()` が主画面に戻り、出力は代替画面に入る前の主画面の中身（`ls output` / `$ vim`）になる。解除のシーケンスを足す必要は無い。戻らなかった場合に書かない扱い（`ErrUnavailable`）は、念のため残す。
  - (d) `Compress(TerminalCompressionFull)`（結果 `2`）の後も、フォーマッタの出力は圧縮前と同じ。
  - (e) 200 桁の端末で 10,000 行（1 行 200 文字、色付き）の書き出しは約 5 ms、約 2.1 MB。3 秒の上限（A2）は、40 タブでも十分に余る。
- `Session.ExportFinalScreen() ([]byte, error)` と `Manager.ExportFinalScreen(id string)` で呼べるようにする。
- 代わりの案:
  - libghostty の Terminal Snapshot（`snapshot-attach` のエンコード）をディスクに保存し、復元で端末ごとデコードする → 端末の状態（モード、代替画面）も戻るが、新しいシェルの端末の状態とぶつかる。形式は ABI の約束の外で、デーモンを新しくする（libghostty-vt の版が変わりうる）ときにこそ使う機能なので、読めなくなる。リングバッファ（replay の経路）にも入れられない。採らない。
  - 代替画面のときは代替画面の中身（`vim` の画面）を書く → スクロールバックが無く、復元の後は動かない `vim` の絵が残るだけで役に立たない。採らない。
  - `FormatterExtrasAll` で書き出す → モードやパレットが新しいシェルの端末に入り、spec の「ほかの状態を変えない」に反する。採らない。

### D3. 2 MiB の切り詰め（`internal/restore`、純 Go の関数）

- `TrimScreen(content []byte, limit int) []byte` を `restore` パッケージに置き、cgo 無しでテストする。`limit` は定数 `MaxScreenBytes = 2 << 20`。
- 規則: 長さが `limit` 以下ならそのまま。超えたら、先頭に足す `ESC [ 0 m`（4 バイト）を含めて `limit` に収まる最初の位置 `b` から後ろを見て、
  1. `b` 以降で最初の LF の直後で切る（行の頭から始まる）。
  2. LF が無ければ（最後の行だけで `limit` を超える）、`b` 以降で最初の ESC の位置で切る。ただし `b` が CSI の途中（直前に終わっていない `ESC [` がある）なら、その終端のバイト（`0x40`〜`0x7E`）の後ろまで進める。
  3. ESC も無ければ、`b` 以降の UTF-8 の文字の頭で切る（2 と同じく CSI の途中なら先に抜ける）。
  - extras を付けないフォーマッタの出力には CSI（SGR）以外のエスケープシーケンスが無いので、CSI だけを見ればよい。
- 切った後の先頭に `ESC [ 0 m` を足し、捨てた側の色を持ち込まない（spec「Saved screen size limit」）。
- 読み込むときも、`limit` を超えるファイル（手で置いたものなど）に同じ関数を当てる（**前提**）。
- 代わりの案: フォーマッタの選択で、収まる行数を二分探索して書き出す → フォーマッタを何度も呼び、選択の作り方（grid ref）も要る。1 回書き出してバイトで切るほうが単純で、停止時の 1 回だけなので大きさ（最大でもスクロールバック 10,000 行分）も問題にならない。採らない。

### D4. ファイルの置き場所と書き方（`internal/restore/screens.go`、新規）

- `paths.RestoreScreensDir()` → `~/Library/Application Support/Tabghostty/restore-screens`。
- 書き出し（cgo）と書き込みを 1 タブずつ交互に行い、期限をタブごとに確かめるため、全タブをまとめて書く関数は作らない。`restore` パッケージには次を置く。
  - `RemoveScreens(dir) error`: `RemoveAll`。無くても失敗しない。
  - `PrepareScreens(dir) error`: `MkdirAll(0700)` → `Chmod(0700)`（umask と、前から有った場合に備える）。
  - `WriteScreen(dir string, order int, content []byte) error`: 1 ファイルを書く。
  - `LoadScreen(dir string, order int) (content []byte, savedAt time.Time, ok bool, err error)`。
- `WriteScreen` は `Save` と同じ作り: 同じディレクトリに `CreateTemp`（`.screen-*.vt`）→ `Chmod(0600)` → 書く → `Close` → `Rename` で `<order>.vt`。途中で失敗したら一時ファイルを消す。強制終了で残った一時ファイルは、次の起動の `RemoveScreens` で消える（spec「Interrupted write」）。
- 中身が空（CR・LF・空白と `ESC [ 0 m` だけ）なら、ファイルを作らない（**前提**）。
- `main.go` の `Final` は次の順に動く（`cmd/webtabinal/restore.go` に `saveScreens` として置き、テストできるようにする）:
  1. `RemoveScreens(dir)` で前のファイルを消す（書く条件を満たさなくても消す）。
  2. `restore.enabled && restore.scrollback` でなければ終わる。`vtscreen` がこのビルドで書き出せなければ（純 Go）、ログに 1 行出して終わる。どちらでもディレクトリは作らない。
  3. `PrepareScreens(dir)`。期限 = 今 + `ScreenSaveTimeout`（3 秒）。各 `Recorded` について、`restore.shell_tabs` が偽のシェルの項目は飛ばす。期限を過ぎていたら、残りのタブを `Order` と作業ディレクトリでログに出して終わる。そうでなければ `ExportFinalScreen(SessionID)` → `TrimScreen` → `WriteScreen`。失敗はタブごとにログに出し、次に進む。
  - 1 タブの書き出し（cgo の呼び出し）は途中で止められないので、期限は各タブの前に確かめる。
- 区切りの時刻は、ファイルの更新時刻（`Rename` でも変わらない）を使う。別のヘッダーやファイルは作らない（**前提**）。
- 代わりの案:
  - すべてのタブを 1 つのファイル（アーカイブ）に書く → 1 タブの失敗や期限で全体を失う。指示書の置き場所（`<order>.vt`）とも違う。採らない。
  - セッション ID でファイルに名前を付ける → 復元の計画は項目の `Order` しか持たない。採らない。
  - `restore.json` に画面を入れる → 5 秒ごとに書くファイルが大きくなり、平文が動いている間も残る。採らない。

### D5. 流し込み（`internal/session`）: `CreateOpts.Preamble`、`readLoop` の前

- `CreateOpts` に `Preamble []byte` を足す。`Create` は `Session` を作った後、`go s.readLoop()` より前に、`Preamble` が空でなければ `s.Ring.Write(preamble)` と `s.feedScreen(preamble)` を行う。
  - `readLoop` がまだ動いていないので、シェルの出力（PTY に溜まっている）より必ず前に入る。ロックの順序の問題も無い。
  - `parser.Feed`・`handleEvents` を通さないので、中の OSC 7・133 などで作業ディレクトリや状態が変わらない（spec「Saved content does not change the session」）。
  - `onOutput` を呼ばないので、`agentdetect` の出力の観測、`Hub` への送信、`outputSeq` は進まない（**前提**）。attach は `BeginAttach` でリング（replay）か端末（Snapshot）を読むので、どちらの経路にも流し込んだ内容が入る（spec「Visible through a replay」）。
  - 純 Go の画面モデルにも同じく入れる（害は無く、分ける理由が無い）。
- `Manager.Create(cwd)` の中身を `m.create(cwd string, preamble []byte)` にし、`Create` は `preamble` 無しで呼ぶ。`CreateRestored(cwd, memo string, notificationsMuted bool, preamble []byte)` が `m.create(cwd, preamble)` を呼ぶ。
  - 実装の注: `add-automation-cli` が既に `m.create(cwd, memo string)`（`CreateWithMemo` 用）を作っていたので、引数を足して `m.create(cwd, memo string, preamble []byte)` にした。`Create`・`CreateWithMemo` は `nil`、`CreateRestored` は `m.create(cwd, "", preamble)` を呼ぶ（メモは今までどおり作った後に付ける）。
- 代わりの案:
  - `readLoop` の最初のチャンクの前に差し込む（`readLoop` の中で 1 回だけ）→ `Create` で入れるのと同じだが、`readLoop` に分岐が増え、`onOutput` を通すかどうかの扱いも要る。採らない。
  - PTY のマスターに書く → シェルへの入力になる。論外。

### D6. 復元（`cmd/webtabinal/restore.go`）

- `runRestore(mgr, cfg, path, screensDir, logger)`。関数の先頭で `defer restore.RemoveScreens(screensDir)`（失敗はログ）を置き、早く戻る道（`restore.enabled` が偽、セッションがある）でも消す（spec「Saved screens are removed after use」）。
- 各項目で、`cfg.Scrollback` が真なら `LoadScreen(screensDir, item.Order)`。あれば `preamble = TrimScreen(content) の末尾の CR・LF を落としたもの + Separator(savedAt)`。無い・読めない（ログに出す）なら `nil`。`CreateRestored(..., preamble)` に渡す。エージェントの項目の `SendWhenReady` は今のまま（新しいシェルのプロンプトを待つので、区切りの下で動く）。
- `Separator(t time.Time) []byte` = `ESC[0m` + CRLF + `ESC[2m` + `── ` + `t.Local().Format("01/02 15:04")` + ` のセッションから復元 ──` + `ESC[0m` + CRLF。薄い色は SGR 2（faint）にする（**前提**）。年は出さない（指示書の例のとおり）。
- ログ: 流し込んだタブは `restore: %s at %s restored %d bytes of saved screen`、設定がオフでファイルが残っていたら `restore: restore.scrollback is false, discarding saved screens`、最後に消したことを 1 行。
- `restoreSessions` インターフェースの `CreateRestored` の形を合わせ、テストの `fakeManager` も `preamble` を記録する。

### D7. 設定

- `RestoreConfig.Scrollback bool`（`json:"scrollback"`）。`Defaults()` は `false`。`applyDefaults` では補わない（キーが無ければ `Defaults()` の `false` が残る）。値の検証は JSON の型で足りる（`bool` 以外は `Unmarshal` が失敗し、`PATCH` は拒否される）。
- アプリ（`restore-all-tabs` D6 と同じ作り）:
  - `GeneralSettings.restoreScrollback: Bool?`（`GET /api/config` に `restore.scrollback` が無ければ `nil`）、`ConfigPatch.Restore.scrollback`（キーは `scrollback`、`nil` なら書かない）、`ConfigKey.restoreScrollback`。
  - `GeneralPaneController`: 「シェルのタブも復元する」の下に「画面とスクロールバックも復元する」。選べるのは `restoreEnabled` が真で `restoreScrollback` が `nil` でないときだけ。`nil` なら「デーモンを更新すると使えます」のヒント。下に説明文（「オンにすると、デーモンの停止時に各タブの画面とスクロールバック（1 タブ 2 MiB まで）を `~/Library/Application Support/Tabghostty/restore-screens` に平文で保存し、次の起動で区切りの行の上に表示します。表示した後に削除します。」の趣旨）。
- 設定画面に出す理由（**前提**）: 既定がオフで、利用者が自分で選ぶ機能なので、`config.json` を書き換えないと使えないのでは見つからない。平文で残ることを、選ぶ場所で説明できる。上限（2 MiB、3 秒）は出さない。
- 純 Go のデーモンにつないでいるかは、設定画面では見分けない（**前提**）。純 Go のデーモンは `TABGHOSTTY_DAEMON` で差し替えたときだけで、そのときは停止時のログに「このビルドでは保存できない」と出る。

### D8. 版ずれ（指示書 §1.2）

- フレームと API の形は変えない。流し込んだ内容は、セッションの出力の先頭として今の replay / Snapshot に乗るので、古いアプリでもそのまま表示される。
- 古いアプリ + 新しいデーモン: 古いアプリは `restore.scrollback` を読まず、送らない。既定は `false` なので何も変わらない。古いアプリの `restore.enabled` の変更は一部だけの `PATCH` なので、`restore.scrollback` を消さない。
- 新しいアプリ + 古いデーモン: キーが無いので、チェックボックスを選べなくし、何も送らない（D7）。
- デーモンの入れ替え:
  1. この change より前のデーモン → この change のデーモン: `restore-screens` は無い。動きは変わらない。
  2. この change のデーモンどうし（設定がオン）: 停止で書き、起動で流し込んで消す。F3.4 の確認はこの形で行う。
  3. この change のデーモン（設定がオン）→ この change より前のデーモン（戻したとき）: 古いデーモンは `restore-screens` を知らないので、ファイルが消えずに残る。README に、戻すときは手で消すことを書く（Risks）。
- 純 Go のデーモン: 書かない。起動時に残っていたファイル（`ghostty` のデーモンが書いたもの）は、設定がオンなら流し込み、どちらでも消す（読み込みはビルドに依らない。**前提**）。

### D9. テスト

- `internal/restore/screens_test.go`（新規）: `TrimScreen`（2 MiB を超える番号付きの行 → 2 MiB 以下・行の頭から・最後の行まで連続、小さい中身はそのまま、2 MiB を超える 1 行 → CSI と UTF-8 の途中で切らない、`ESC[0m` で始まる）、`WriteScreen` の権限（ファイル 0600、ディレクトリ 0700）と一時ファイルが残らないこと、`LoadScreen`（無い・ある・更新時刻）、`RemoveScreens`（一時ファイルも含めて消える、無くても失敗しない）、`Separator` の文言と SGR 2。
- `internal/restore/recorder_test.go`: `Stop` が `Final` を最終の記録の項目と ID の組で 1 回呼ぶ（書いたとき・変わっていないとき）、書き込みに失敗したら呼ばない、定期の `Tick` は呼ばない、`Final` が無くても今のとおり動く。
- `internal/vtscreen/ghostty_test.go`（`ghostty` タグ）: スクロールバックを含む全体が出る、赤い文字が SGR で出る、モード（ブラケットペースト、マウス）・OSC 7・タイトルが出ない、折り返した行がつながる、行の区切りが CRLF、代替画面のときは主画面の中身が出る、書き出した後は `Feed` と `Snapshot` が `ErrUnavailable`、圧縮した端末でも書き出せる、純 Go 版は書き出しのインターフェースを実装しない（既定のビルドのテスト）。
- `internal/session`: `Preamble` がリングと画面モデルに、シェルの最初の出力より前に入る（リングの先頭が `Preamble`、画面のスナップショットで区切りの下にプロンプト）、`Preamble` の OSC 7 で `Cwd` が変わらず、`onOutput` が呼ばれない、`CreateRestored` が `preamble` を渡す。
- `internal/config`: `restore.scrollback` の既定 `false`、キーが無い古い設定で `false`、`"yes"` の `PATCH` を拒否、一部だけの `PATCH` でほかの `restore.*` が残る。
- `cmd/webtabinal/restore_test.go`: 流し込み（ファイルのある項目だけ `preamble` が付き、区切りが最後）、設定がオフなら流し込まず消す、`restore.enabled` が偽・セッションがあるときも消す、使わなかったファイル（飛ばした項目、対応する項目の無い `7.vt`）も消す。`saveScreens`: 条件（`enabled`・`scrollback`・`shell_tabs`・書き出せないビルド）、期限（時計を差し替え、2 タブ目の後で期限切れ → 2 ファイルとログ）、書く前に前のファイルを消す。
- `cmd/webtabinal/restore_live_test.go`（`ghostty` タグ、実際の `/bin/bash`）: 色付きの行を出したセッションの画面を `saveScreens` で書き、それを流し込んで作ったセッションの画面（`ScreenSnapshot`）とリングで、保存した行 → 区切り → 新しいプロンプトの順になる。
- Swift: `TabSettingsTests`（`scrollback` の有無、`ConfigPatch` の JSON とキー）、`ConfigEditorTests`（`restore.scrollback` だけの `PATCH`、失敗で戻る）、`SettingsWindowTests`（表示・保存・失敗で戻る、`restore.enabled` がオフで無効、古いデーモンで無効と何も送らない、説明文に平文の保存が書いてある）。

### D10. 作法（指示書 §1.1）

- 新しいファイル（`internal/restore/screens.go`、`screens_test.go`）の先頭に `// Tabghostty:` で始まるコメントで、出どころ（この change）と spec の要件名を書く。
- `daemon/UPSTREAM.md` の「追加したファイル」に `internal/restore/screens.go`・`screens_test.go` を、「変更したファイル」の `internal/vtscreen/`・`internal/session/`・`internal/restore/`・`internal/config/`・`internal/paths/`・`cmd/webtabinal/` の行に、この change の変更（`openspec/changes/restore-scrollback`）を書き足す。
- モジュールのパスと `cmd/webtabinal/` の構成は変えない。
- 設定キーは §1.1 のとおり、`config.go`（構造体・`Defaults()`・検証）、`TabSettings.swift`・`ConfigStore.swift`・`Sources/Shell/Settings/`、README をそろえる。

## 指示書に無い判断（前提）

- A1. 画面を書くのは正常な停止のときだけ。クラッシュや `SIGKILL` では書かず、定期的にも書かない。D1。
- A2. 書き出しの時間の上限は合わせて 3 秒（定数、設定に出さない）。launchd の停止の待ち（既定 20 秒）から、`mgr.Close`（シェルごとに最大 3 秒）の分を残すため。期限は各タブの前に確かめる。D4。
- A3. 最終の記録がディスクにあるとき（書いた、または変わっていない）だけ書く。D1。
- A4. 画面とセッションの対応は、項目を作った観測のセッション ID で取る（`Observed.ID`、`Recorded`）。D1。
- A5. 代替画面にいるタブは、端末を主画面に戻して書き出す。戻せなければ書かない。書き出した画面モデルは以後使わない。D2。
- A6. フォーマッタは extras 無し（文字と SGR だけ）、`Unwrap` と `Trim` を有効にする。ハイパーリンク（OSC 8）は持ち越さない。行の区切りは CRLF。D2。
- A7. 切り詰めは、書き出した VT のバイト列を古い側から行の単位で切る。読み込むときも同じ関数を当てる。D3。
- A8. 中身が空の画面はファイルを作らない。D4。
- A9. 区切りの時刻は、ファイルの更新時刻をデーモンのローカル時刻で `MM/DD HH:MM` にする。薄い色は SGR 2。区切りの後に改行し、新しいシェルのプロンプトは次の行から始まる。D6。
- A10. `restore.enabled` が偽なら書かない。`restore.shell_tabs` が偽ならシェルの項目は書かない（次の起動で戻さないタブの中身を残さない）。上限（`max_sessions` など）と年齢は書くときに見ない（計画は起動時に決まる）。D4。
- A11. 起動時は、復元の結果に関係なく `restore-screens` を消す。停止時も書く前に消す。ディレクトリは 0700。D4、D6。
- A12. `Preamble` は `parser`・`handleEvents`・`onOutput` を通さず、チャンクの通し番号を進めない。D5。
- A13. 読み込みと削除はビルドに依らない（純 Go のデーモンも、残っていたファイルは設定がオンなら流し込み、どちらでも消す）。書くのは `ghostty` のビルドだけ。D8。
- A14. 設定は設定画面に出す。純 Go のデーモンかどうかは画面で見分けない。D7。
- A15. `restore.scrollback` は `restore.shell_tabs` と独立で、エージェントとシェルの両方の項目に効く。

## Risks / Trade-offs

- [停止から次の起動までの間、端末の中身（秘密の値を含みうる）が平文でディスクに残る。その間に Time Machine などのバックアップが走ると写される] → 既定はオフ、0600 / 0700、次の起動で必ず消す（使わなかった分も）。説明文と README に書く。暗号化はしない（Non-goals）。
- [この change のデーモンから古いデーモンに戻すと、`restore-screens` が消えずに残る] → README の「更新の手順」に、戻すときは `rm -rf ~/Library/Application\ Support/Tabghostty/restore-screens` で消すことを書く。この change のデーモンを次に起動すれば消える。
- [フォーマッタが、選択無しではスクロールバックを出さない、または LF だけを出す] → tasks 1 で確かめ、D2 の代わりの手（選択を作る、CR を足す）を当てる。spec は変わらない。
- [代替画面から戻す `ESC [ ? 1049 l` で主画面に戻らないプログラム（`?47h` / `?1047h` で入ったもの）がある] → 戻らなければ、そのタブは書かない（spec のとおり）。tasks 1 で `?47` / `?1047` の場合も確かめ、戻せるなら対応する解除のシーケンスも入れる。
- [流し込んだ古いエージェントの画面（許可を求める枠など）を、状態検出が読む] → 区切りの行と新しいプロンプトが下に来るので、検出が読む下端の行は新しいシェルのものになる。エージェントの ID はプロセスから決まり、エージェントが動くまでは検出しない。`restore_live_test.go` と手動の確認で、復元した直後に `blocked` の通知が出ないことを確かめる（spec「Saved content does not change the session」）。
- [起動時に、最大でタブの数 × 2 MiB を libghostty の端末に入れるので、クライアントがつながるまでの時間が延びる] → ADR 0001 の計測では 5 MiB の解析が数 ms。40 タブ（80 MiB）でも 1 秒を大きく下回る見込み。手動の確認で測る。
- [`ring_buffer_bytes` を 2 MiB より小さくしている利用者では、replay の経路で流し込んだ内容の先頭が欠ける] → 同梱のデーモンとアプリでは Snapshot の経路で attach するので、全体が見える。replay は予備の経路で、欠けても今の replay と同じ見え方（先頭の崩れ）になるだけ。
- [流し込んだ行は、デーモンの端末とアプリのスクロールバックの行数に数えられる] → 新しいシェルの出力が増えれば、今までどおり古い側から消える。
- [停止に 3 秒以上かかるタブがあると、そのタブの画面は残らない] → ログに出す。タブ自体は戻る。
- [既にデーモンが動いているときに 2 つ目の `serve` を起動すると、2 つ目は復元してから `ErrAlreadyRunning` で終わり、その `Recorder.Stop` が `restore.json` と `restore-screens` を書く（`restore.json` については今もある動き）] → 2 つ目のデーモンのタブは作ったばかりで、書く画面はプロンプトだけ。1 つ目のデーモンが止まるときに、書く前に消す（D4）。この change では直さない。

## Migration Plan

- 移行の手順は不要。既定がオフなので、更新しただけでは動きもディスクも変わらない。
- 元に戻すときは、この change のコミットを戻す。設定をオンにしてデーモンを止めた後に戻した場合は、`restore-screens` を手で消す（Risks）。`config.json` に残った `restore.scrollback` は、戻したデーモンが読み捨てる。

## Open Questions

- ハイパーリンク（OSC 8）も持ち越すか（`FormatterExtraHyperlink`）。切り詰めで OSC の途中を避ける処理が増える。持ち越さなくても spec は満たすので、使ってみてから決める。
- 区切りの時刻が前の年のとき（年をまたいで止めていたとき）に年を出すか。文言だけの変更で済む。
