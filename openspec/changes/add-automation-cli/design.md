# Design

## Context

動機は proposal.md「Why」を参照。要件は specs の automation-cli（新規）、tab-operations「Selection when other programs create tabs」、daemon-connection「Activate frame」、settings-window「Automation permission in the General category」。

今のコードで、この change の前提になること:

- **CLI**（`daemon/cmd/webtabinal/`）: `main.go` が `os.Args[1]` で振り分ける。`notify`・`state snapshot` は `client.go` の `daemonClientFromConfig` で `config.json` のポートとトークンを読み、`http.Client{Timeout: 5s}` で loopback の API を呼ぶ。デーモンは起動しない。`notify.go` の `sessionFromEnv` は `TABGHOSTTY_SESSION_ID` を読み、`WEBTABINAL_SESSION_ID` があれば空にする。`hooks.go` の `runHooksPrint` は `resolvedExecutable()`（シンボリックリンクを解いた絶対パス）を埋め込む。オプションは `flag` パッケージを使わず手で解析している。
- **REST**（`internal/server/server.go`）: `/api` は `withSecurity` が Host・Origin・Bearer トークン（または Cookie）を確かめる。`http.Server` に `WriteTimeout` は無い。`Run` は `ctx` の終わりで `Shutdown(context.Background())` を呼ぶので、開いたままの応答があると終わらない。
- **WebSocket**（`internal/server/ws.go`）: `Hub` は `broadcastSessions`・`broadcastState`・`broadcastAgentState`・`broadcastNotify`・`notifyFromHook`・`onAgentSnapshot`（通知）で、全クライアントに `send` する。`send` は初期同期の間は `deferred` に積み、それ以外は `enqueue` で 256 件のチャネルに入れ、あふれたらそのクライアントを切る。セッションの作成・削除を個別に知らせるフレームは無く、`sessions`（一覧の全体）だけがある。
- **セッション**（`internal/session/`）: `Manager.Create(cwd)` は作ってから `onChange`（`broadcastSessions`）を呼ぶ。`SendWhenReady(s, input)` は、`PromptSeen`（OSC 133;A）か 2 秒の待ちの後に 1 回だけ書き、先にシェルが終われば書かない。`Session.Write` は WebSocket の `input` と同じ経路（色の問い合わせへの応答の除去を含む）。`Session.Resize` は `Cols`・`Rows` を更新する。ID は UUID（16 進数とハイフン）。`state` は `starting`・`idle`・`running`・`exited` で、`exit` はコマンドの終了（シェル統合の OSC）かシェルの終了のときに入る。
- **画面モデル**（`internal/vtscreen/`）: `ghostty` タグのビルドは libghostty-vt の端末を `WithMaxScrollbackLines(0)` で持ち、状態検出のための正規化した行だけを返す。`go.mitchellh.com/libghostty` には `Formatter`（plain / VT、trim、unwrap、selection）がある。純 Go のビルドは charmbracelet の端末で、スクロールバックは 1 行。
- **設定**（`internal/config/config.go`）: `Defaults()` の上に `config.json` を `json.Unmarshal` するので、無いキーは既定値になる。`config.json` は 0600。`PATCH /api/config` は `Store.Patch` の後に `ApplyStateConfig` を呼ぶ。
- **アプリ**: `Frames.swift` の `ServerFrame.decode` は未知の `t` を `.unknown` にし、`WSConnection` が捨てる。`SessionStore.activate(_:)` は一覧に無い ID を `pendingActivationID` に取っておき、一覧に入ったときにアクティブにする（自分で作ったタブのため）。`selectActiveAfterListChange` は、予定のものが無ければ今のアクティブを保つので、ほかのプログラムが作ったタブで選択は動かない。タブのクリックは `TabShellController.select(_:)`（一覧にあるかを確かめ、`coordinator.activate`、`unread.markRead`、`focusTerminal`）。設定画面の「一般」は `GeneralPaneController`。
- **土台**: `add-capabilities-handshake` が `capabilities.go` の値の一覧、`hello`、`GET /api/capabilities` を用意する（その design D4 の手順で値を足す）。`add-program-status` は `PATCH /api/config` で `caps` が変わったら `hello` を送り直す仕組みを予定している。`snapshot-attach` は、デーモンの端末にスクロールバック（`vtscreen.Options.ScrollbackLines`）と出力のロック（`feedMu`）を持たせる。

## Goals / Non-Goals

**Goals:**

- エージェントとスクリプトが、TARGET を名前（メモ）で指して、タブを作る・入力する・読む・待つを、1 行のコマンドでできる。
- 新しい API とイベントの購読者が、アプリへの配信（WebSocket）の遅れや切断の原因にならない。
- 版ずれのどの組み合わせでも、黙って違う動きをしない（古いデーモンでは CLI がはっきり止まり、古いアプリは何も変わらない）。
- 1 つの設定で、外部からのタブの操作をまとめて止められる。

**Non-Goals:**

- 入力の送り方の高度化（kitty keyboard protocol、アプリケーションカーソルキーモードへの追従、bracketed paste）。
- アプリ（Swift）から自動化 API を使うこと。アプリが新しく扱うのは `activate` フレームと設定の 1 項目だけ。
- イベントの永続化や、切れた購読の再開（`seq` からの続き）。購読し直すと、その時点の状態から始まる。
- タブを閉じる・並べ替える・メモを変えるサブコマンド（今の REST で足りる。必要になれば後で足す）。

## Decisions

### D1. CLI の構成と共通部分

- サブコマンドごとにファイルを分ける（`ls.go`、`new.go`、`send.go`、`capture.go`、`wait.go`、`events.go`、`focus.go`、`skill.go`）。共通部分は新規 `automation.go` に置く: 接続、`caps` の確認、TARGET の解決（D2）、HTTP の応答から終了コードへの対応（D3）、エラーの書き方。
- 各サブコマンドは、今の `notify`・`state` と同じく `parseXxxArgs(args) (opts, error)` と `runXxxClient(wOut, wErr, client, opts) int` に分け、テストは `httptest.Server` を `daemonClient` に渡して行う（`notify_test.go` と同じ形）。オプションは手で解析する（既存の作法。`--` の後は CMD）。
- 普通の要求は `daemonClientFromConfig(cfg, nil, daemonHTTPTimeout)`（5 秒）を使う。ストリーム（`events`・`wait`・`new --wait`）は、全体のタイムアウトの無い `http.Client` を使い、`context` で止める（`SIGINT`・`SIGTERM`、`--timeout`）。接続を張るまでの時間だけは 5 秒で切る（`net.Dialer`）。
- `caps` の確認（spec「Automation command connection」）: `GET /api/capabilities` が `200`、`Content-Type: application/json`、`caps` が文字列の配列のときだけ値として使う（`add-capabilities-handshake` design D6 の約束）。`automation` が無いときだけ `GET /api/config` を読み、`automation.enabled` が `false` なら「設定で無効」、キーが無ければ「デーモンが古い」と伝える。成功する普通の経路は要求が 1 回増えるだけで、loopback なので問題にしない。
- `config.LoadOrCreate()` は、`notify` と同じく、`config.json` が無ければ作る。そのとき作られたトークンは動いているデーモンと合わないが、その場合はそもそもデーモンが動いていない（4 で終わる）か `401`（1 で終わる）になる。
- 代わりの案: `cobra` などでサブコマンドを組む → 依存が増え、既存のサブコマンドと作法が分かれる。採らない。

### D2. TARGET の解決

- CLI の側で、`GET /api/sessions` の一覧に対して spec の順に解決する（どのデーモンにもある API なので、古いデーモンでも同じ結果になる）。解決と操作の間に一覧が変わることはあるが、ID を確定した後の操作は ID で行うので、別のタブに当たることは無い（消えていれば `404` → 3）。
- **前方一致は 4 文字以上のときだけ試す**（**前提**。指示書は長さに触れていない）。ID は 16 進数なので、`2` のような短い数字が ID の先頭に一致すると、位置（5 番目の規則）に届かない。4 文字にすると、位置 1〜999 とは衝突せず、`cafe` のような 16 進数だけのメモが ID の先頭に一致する確率は 1 セッションあたり 1/65536 になる。
- どの段でも、2 つ以上に一致したらそこで 3 で止め、候補（短い ID とメモ）を標準エラーに出す。あいまいなものを後の段で救わない（意図しないタブへの入力を避ける）。
- メモは前後の空白を除いて、`strings.EqualFold` で比べる（Unicode の大文字と小文字）。
- `self` は `sessionFromEnv(os.Getenv)` を使う（`notify` と同じ。webtabinal の中で動くときは空になり、3 で止まる）。`self` という名前は、同じメモのタブより先に解決する。
- 終了したセッション（`exited`）も解決する。`capture` や `wait --until exit` で使えるようにし、入力だけを API が `409` で断る。

### D3. 終了コードと HTTP の応答

| 状況 | 終了コード |
|---|---|
| オプションの誤り、値の誤り、引数の過不足、`-c` のディレクトリが無い、`--wait` に CMD が無い | 2（要求を送る前に判断する） |
| TARGET が無い・あいまい、`404` | 3 |
| 接続できない（拒否、接続のタイムアウト）、ストリームの途中で接続が切れた | 4 |
| `401`・`403`・`409`・`413`・`5xx`、`caps` に `automation` が無い、タイムアウト、条件が成り立たなくなった | 1 |
| `new --wait`・`wait --until command-exit` でコマンドが終わった | コマンドの終了コードを 256 で割った余り（負の値も 0〜255 に丸める） |
| `SIGINT`・`SIGTERM` で止めた | 130・143（シェルの慣習。**前提**） |

- コマンドの終了コードが 1〜4 のとき、CLI 自身の失敗と区別できない。Rex と同じく受け入れ、区別が要る呼び手には `--json`（`result` と `exit`）を使ってもらう（README とスキルに書く）。
- メッセージは標準エラーに出し、トークンを含めない（`state snapshot` と同じく、URL とステータスだけを書く）。

### D4. `new` と作成の API

- **作業ディレクトリ**: `-c` が無ければ、CLI を実行したディレクトリにする（**前提**。アプリの「新規タブ」はホームだが、エージェントは自分のプロジェクトで開発サーバーを起動したいことがほとんど）。相対パスは CLI の側で絶対パスにし、ディレクトリでなければ 2 で止める（デーモンは別のプロセスなので、相対パスを解けない）。
- **CMD の組み立て**: `--` の後の語を 1 つの空白でつなぎ、そのままシェルに打つ（**前提**。`ssh host cmd args` と同じ規則）。`new -- npm run dev` も、`new -- 'npm run dev 2>&1 | tee dev.log'` も書ける。引数ごとのクォートはしない（`new -- echo 'a b'` は `echo a b` になる。README に書く）。
- **作成の API**（spec「Session creation with a command」）: `handleCreateSession` の本文に `command`・`memo`・`focus` を足す。
  - 検証を先に済ませ、失敗なら作らない: `command` は 4096 バイト以下で制御文字（U+0000〜U+001F、U+007F）を含まない（改行で 2 つ目のコマンドが走ることを防ぐ）。`memo` は `SetMemo` と同じ規則（前後の空白を除いて 30 文字以下）を、作る前に確かめる関数に切り出す。
  - 作成は `Manager.CreateRestored(cwd, memo)` を使う（restore と同じ。メモ付きで作る）。→ **実装の結果**: `CreateRestored` は一覧を知らせた後にメモを付け、知らせ直さない（restore はクライアントがつながる前に動くため）。API で作るとアプリと `session_created` にメモが届かないので、作成の中で一覧に載せる前にメモを付ける `Manager.CreateWithMemo(cwd, memo)` を足して使う（`Create` と同じ処理で、メモを付ける 1 歩だけが違う）。`command` は `Manager.SendWhenReady(s, command+"\r")` で打つ。restore は LF を送るが、ここでは Enter キーと同じ CR にする（シェルの行編集はどちらでも受け、CR は TUI でも Enter になる）。
  - `focus` は、`Create` の中の `onChange`（`sessions` の放送）が終わった後に、D9 の `Hub.activate` を呼ぶ。同じ送信キューに積むので、どの接続でも `sessions` の後に届く。
  - 自動化が無効のとき（D10）、`command` が空でないか `focus` が `true` なら、作る前に `403` を返す。
- **`--wait`**: D8 を参照。作成の応答を待つ前にイベントを購読しておく。ID は待つ前に標準出力に出す（呼び手が続けて `capture` できるように）。

### D5. `send` と入力の API

- CLI が送るバイト列を組み立てる: TEXT（無ければ標準入力）→ `--key` の順 → `--submit` なら CR。キーの表は spec のとおりで、CLI の中の小さな表にする。名前は小文字にしてから引く。未知の名前は、何も送る前に 2 で止める。
- API には `data`（base64）で送る。64 KiB を超える標準入力は、64 KiB ずつ順に送る（API の上限は 1 回 65536 バイト。PTY への書き込みが長く詰まらないように）。途中で失敗したら、そこで止めて 1 を返す（送った分は取り消せない）。
- `text` の形は、curl などから手で呼ぶためのもの。CLI は使わない。
- 入力の API（spec「Session input API」）は `Session.Write` を使う（WebSocket の `input` と同じ）。`exited` は `409`、無いセッションは `404`。
- 矢印キーは通常モードの `ESC [ A` などだけを送る。アプリケーションカーソルキーモード（DECCKM）の `ESC O A` には追従しない（Non-Goals。zsh・bash の行編集と多くの TUI は両方を受ける）。

### D6. `capture` と画面の API

- **出す範囲**（spec「Capture a tab's screen」）: 既定は今の画面（alternate screen が有効ならそちら）の見えている行。`--scrollback` は primary のスクロールバックの上に足す。`--lines N` は、スクロールバックと見えている行を合わせた中で、文字のある最後の行から数えて N 行（見えている行の下の空行を数えないので、`--lines 80` で 80 行のログが返る）。alternate screen が有効なときはスクロールバックが無いので、どの指定でも alternate screen の見えている行の中から返す（**前提**）。
- **行の単位**: 画面の行（折り返しを戻さない）。`--lines` の数えと一致させ、端末の見た目と同じにするため（**前提**）。
- **書き出し**: `vtscreen` に、任意の口（インターフェース）`Capturer` を足す。`ghostty` タグのビルドで、libghostty の `Formatter`（`text` は plain、`vt` は VT。`trim` は Formatter の trim と、末尾の空行の除去）で書き出す。範囲は Formatter の selection で指定する（範囲の指定のしかたは tasks 1 で確かめる）。`Screen` インターフェースには足さない（純 Go 版とテストの fake に空の実装が要るため。`snapshot-attach` design と同じ判断）。
- **tasks 1.2 の結果**（使い捨てのテストで確かめた）: selection の始点と終点を `PointTagScreen`（スクロールバックを含む画面全体の座標）の `GridRef` で作れば、スクロールバックを含む任意の行の範囲を plain でも VT でも書き出せる。圧縮した後のスクロールバックもそのまま読める。selection を付けないと、スクロールバックを含む全体が出る。出力は画面の 1 行が 1 行（plain は LF、VT は CRLF でつなぐ。`unwrap` は既定の `false`）で、先頭と途中の空行は空の行として残り、末尾の空行は消える（スタイルの付いた空白だけの行は残る。VT で trim が `false` のときは消えない）。plain の trim は行末の空白を消すが、VT は trim でも行末の空白が残る。これに合わせて、次のように作る（全体を書き出して行で切る案は採らない。途中から切ると、前の行から続くスタイルが落ちるため）:
  - 範囲は、primary ならスクロールバックの先頭（`--scrollback`・`--lines`）か見えている行の先頭から、画面の最後の行まで。alternate なら見えている行だけ。
  - `--lines N` は、まずその範囲を plain・trim で書き出し、末尾の空の行を除いた行数から「文字のある最後の行」を求め、そこから上に N 行を範囲にする。
  - 求めた範囲を、指定の形式で trim を切って書き出し、行に分ける。範囲の行数より少なければ（末尾の空行が消えたぶん）空の行を足す。`--trim` なら各行の行末の空白と末尾の空の行（VT は SGR だけの行も）を自分で除く。
- **どの端末から作るか**:
  1. セッションの端末が `Capturer` で、スクロールバックを持つ（`snapshot-attach` が入った後）なら、そこから作る（`source: "terminal"`）。出力を端末に入れる処理と競合しないよう、`snapshot-attach` の `feedMu` の中で書き出す。
  2. それ以外は、`vtscreen.Open(Options{Cols, Rows, ScrollbackLines: cfg.ScrollbackLines})` で一時的な端末を作り、`Ring.Bytes()` を流して書き出し、閉じる（`source: "ring"`）。セッションの端末には触れないので、状態検出に影響しない。
  3. 純 Go のビルドは `Capturer` を持たないので `409 screen_unavailable`（**前提**。同梱のデーモンは常に `ghostty` タグでビルドする。`TABGHOSTTY_DAEMON` で差し替えたときだけ起きる）。
- 2 の経路は、リングバッファの先頭がシーケンスの途中から始まると最初の行が崩れ、リングバッファより前に設定された状態（alternate screen など）が戻らない（replay と同じ制約）。`snapshot-attach` が入れば 1 になる。リングバッファ（既定 5 MiB）を毎回流すのは数十 ms で、要求のたびに作り直す（キャッシュしない。**前提**）。
- 応答は JSON（`text` に行を LF でつないだ文字列）。`vt` の中身も JSON の文字列に入れる（エスケープされる）。`source` は、テストと不具合の切り分けのために出す。
- `lines` の上限は 100000。スクロールバックの既定（10,000 行）より大きく、応答が大きくなりすぎない値（**前提**）。

### D7. イベントストリーム（`internal/server/events.go`）

- `Hub` に `events *eventBus` を持たせる。`eventBus` は、ロック、`seq` の数、購読者の集合、前回の一覧の ID の集合（`session_created`・`session_closed` の差分用）を持つ。
- **発行**: `publish(payload map[string]any)` はロックの中で `seq` を 1 増やし、`at` を付けた**コピー**を作って（WebSocket に送る map は変えない）、各購読者のチャネル（容量 256）に `select` の `default` 付きで入れる。入らなければ、その購読者を「あふれ」で終わらせる。発行する側は待たない。
- **どこから発行するか**: `broadcastState`、`broadcastAgentState`、`broadcastNotify`、`notifyFromHook`、`onAgentSnapshot` の通知は、WebSocket へ送るのと同じ payload を発行する。`broadcastSessions` は、`manager.List()` の ID の集合と前回の集合を比べて、増えたものに `session_created`（`session` にその Info）、減ったものに `session_closed` を発行する（一覧の全体は発行しない）。前回の集合は `NewHub` で `manager.List()` から作る（restore は `NewHub` の前に作るので、起動時のタブで `session_created` は出ない）。
- **購読の始まり**: ハンドラは、バスのロックの中で `manager.List()` を取り、最初の行（`sessions`、`seq` はそのときの値）を作り、購読者を登録する。ロックの中で両方を行うので、最初の行より前の出来事は二度来ず、後の出来事は抜けない（spec）。`manager.List()` は Manager の読み取りロックだけを取り、Manager は `onChange` などをロックの外で呼ぶので、デッドロックにならない。
- **書き出し**: ハンドラのゴルーチンがチャネルから取り出して 1 行ずつ書き、`http.Flusher` で流す。書くたびに `http.NewResponseController(w).SetWriteDeadline(now+10s)` を設定し、読まないクライアントで書き込みが止まったら切る。終わらせるときは、書けるなら `{"t":"end","reason":…}` を書いてから返る。
- **終わり方**: 要求の `context` の終わり（クライアントが切った）、あふれ（`overflow`）、自動化の無効化（`disabled`。D10）、デーモンの終了。デーモンの終了は、`http.Server.RegisterOnShutdown` で全部の購読を終わらせる（そうしないと `Shutdown` が開いたままの応答を待ち続ける）。`server.go` の `Run` で登録する。
- **`?session=`**: 最初の行をそのセッションだけにする。`sid` が違う出来事は、`publish` の中で、その購読者のチャネルに入れずに飛ばす（チャネルの容量を、絞った後の件数で使うため。ハンドラの側で捨てると、ほかのセッションの出来事であふれることがある）。
- `at` は `time.Now().UTC()` を RFC 3339 のミリ秒付き（`2006-01-02T15:04:05.000Z07:00`）で書く。
- 代わりの案: WebSocket のクライアントとして購読させる → `attach` していないクライアントでも `enqueue` のあふれで切る規則と、初期同期の `deferred` を共有することになり、遅い CLI が増えると Hub の仕事が増える。CLI から WebSocket を使うための依存も要る。採らない。
- 代わりの案: Server-Sent Events → 1 行 1 件の JSON の方が、`jq` や行単位の処理に素直。採らない。

### D8. `wait` と `new --wait`

- `wait` は TARGET を ID に解決し、`GET /api/events?session=ID` を購読する。最初の行（`sessions` の 1 件）で今の状態を判定し、成り立てばすぐ終わる。その後は、`state`（`state`・`exit` を更新）、`agent_state`（`agent_state` を更新）、`session_closed` のたびに判定する。
- 条件の判定（spec の表）:
  - `command-exit`: `idle` か `exited` で成り立つ。`starting` と `running` では成り立たない。`new` の直後に別の `wait` を呼ぶと、コマンドを打つ前の `idle` で成り立ってしまうので、作ったタブのコマンドを待つには `new --wait` を使う（README とスキルに書く）。`exit` の値が無い（シェル統合が無いなど）ときは 1。
  - `agent:*`: `agent_state` が一致したら 0。`agent:done` を待つ間に `error` になったら 1（**前提**。指示書は `error` に触れていないが、`done` が来ないまま待ち続けるのを避ける）。セッションが `exited` になるか閉じたら 1。
  - `exit`: `exited` か `session_closed` で 0（`close_tab_on_clean_exit` で閉じたタブは `exited` を経ずに消えるため、両方を見る）。
- `--until` の既定は `command-exit`（**前提**）。値の検査は CLI で行い、`agent:` の後は `idle`・`blocked`・`done` だけを受ける。`agent:done` は `add-program-status` の状態で、`caps` に `program_status` が無いデーモンでは来ないので、そのときは標準エラーに注意を 1 行出して待つ（止めない）。
- `--timeout` は Go の `time.ParseDuration` の形（`30s`、`5m`）。無ければ無期限。
- ストリームが `end`（`overflow`）で終わったら、購読し直して最初の行から判定し直す（条件は状態で決まるので、取りこぼしても最初の行で拾える）。`end`（`disabled`）なら 1。接続が切れたら 4。
- `--json` は、終わるときに `{"sid", "until", "result": "met|timeout|closed|error", "exit", "session"}` を 1 行出す。
- **`new --wait`**: 作成の要求より**前に** `GET /api/events`（絞り込み無し）を購読し、作成の応答で ID が分かったら、その ID の出来事だけを見る。購読してから作るので、すぐ終わるコマンドの `state` も取りこぼさない（作成の応答より先に届いた出来事は、ID が分かるまで手元に溜めておく）。そのセッションで `running` を見た後に、最初に `idle` か `exited` になったときの `exit` で終わる。`running` を見る前に `exited`・`session_closed` になったら 1。

### D9. `focus` と `activate` フレーム

- **デーモン**: `Hub.activate(sid) int` は、全クライアントに `{"t":"activate","sid":…}` を `send` し、積んだクライアントの数を返す。`send` は初期同期の間は `deferred` に積むので、つないだ直後のクライアントでも `sessions` の後に届く。`POST /api/sessions/{id}/focus` はこれを呼び、`{"clients": N}` を返す。`activate` を送るのは、この API と作成の `focus` だけ。
- **アプリ**:
  - `Frames.swift`: `ServerFrame.activate(sid: String)` を足す。`sid` が文字列でなければ、今の「形の合わないフレーム」と同じく `.unknown(type: "activate")` にする。
  - `SessionCoordinator.route`: `.activate` を MainActor で `onActivateRequest?(sid)` に渡す（新しいコールバック）。`TabShellController` がこれを `select(_:)` につなぐ。`select` は一覧に無い ID を無視し、あればクリックと同じく `coordinator.activate`・`unread.markRead`・`focusTerminal` を行う。`SessionStore.activate` の `pendingActivationID` の経路は通らないので、一覧に無い ID が後で現れてもアクティブにならない（spec）。
  - ウィンドウとアプリを前に出さない（`NSApp.activate` も `makeKeyAndOrderFront` も呼ばない。**前提**）。CLI が背後で動くエージェントから呼ばれることが多く、利用者の別のアプリでの作業を奪わないため。`focusTerminal` はウィンドウの中の first responder を変えるだけなので、アプリが背後にあればキー入力は奪わない。
- ほかのプログラムが作ったタブで選択が動かないことは、今の `selectActiveAfterListChange` がすでに満たしている（Context）。この change ではコードを変えず、テストで固定する（tasks）。

### D10. `automation.enabled` と `automation` の値

- `config.go` に `AutomationConfig{Enabled bool \`json:"enabled"\`}` と `Config.Automation`（`json:"automation"`）を足し、`Defaults()` で `true` にする。`Defaults()` の上に読むので、キーの無い古い設定ファイルでも `true` になり、`applyDefaults` の補いは要らない（`restore.enabled` と同じ）。値は bool だけなので、型の検査（`json.Unmarshal` の失敗 → `400`）のほかに検証は無い。
- **止める範囲**: 入力・画面・イベント・フォーカスと、`command` か `focus` 付きの作成を `403 {"error":"automation_disabled"}` にする。指示書の一覧（入力・画面・イベント・`command` 付きの作成）に、フォーカスを足した（**前提**）。フォーカスも外部のプログラムからのタブの操作で、アプリ自身はこの API を使わないため、止めても困る経路が無い。`memo` だけの作成は止めない（`PATCH` でいつでも変えられるので、止める意味が無い）。
- **止めないもの**: WebSocket（アプリが使う。`input` フレームも含む）、一覧、`PATCH`、`DELETE`、`notify`、`state-snapshot`。つまり、トークンを持つプログラムは、WebSocket の `input` や `PATCH /api/config` で同じことができる。`automation.enabled` は利用者の意思表示と、スキルを入れたエージェントの操作を止めるための切り替えで、同じユーザーのプログラムに対する防御ではない（spec「Automation trust scope」。設定画面と README にそう書く）。
- 判定は、各ハンドラの最初で `s.cfg.Get().Automation.Enabled` を見る（新規 `internal/server/automation.go` の小さな関数）。
- **`caps`**: `capabilities.go` の一覧に `automation`（条件 `cfg.Automation.Enabled`）を 1 行足す。
- **`PATCH /api/config`**: `Patch` の前後で `caps` を比べ、変わっていれば全クライアントに `hello` を送り直す（`add-program-status` design と同じ仕組み。先に入った方が作り、後の方は値を 1 行足すだけにする）。`automation.enabled` が `true` から `false` になったら、`eventBus.closeAll("disabled")` を呼ぶ。`SendWhenReady` で待っている作成時のコマンドは、無効にしても取り消さない（最長 2 秒で、無効にする前に受け付けた要求のため）。

### D11. スキルの配布（`skill.go`）

- `skill print`: `SKILL.md` の本文を Go の文字列の雛形にし、`resolvedExecutable()` の絶対パスを埋め込む（`hooks print` と同じ）。パスが分からなければ 1 で終わり、何も出さない。パスが空白や引用符などシェルで特別な文字を含むときだけ、単一引用符で囲む（`'` は `'\''` にする）。`/Applications/Tabghostty.app/Contents/MacOS/tabghostty-daemon` はそのまま書く。
- 本文の構成（spec「Claude Code skill output」）: front matter（`name: tabghostty`、`description` に「Tabghostty のタブの中で動いていて、開発サーバーなどを別のタブで動かしたい・ほかのタブの出力を読みたいとき」）→ 自分のタブは `self` → よく使う形（`new --memo dev -- npm run dev`、`capture dev --lines 80`、`wait dev --until command-exit --timeout 5m`、`new --wait -- make test`、`ls`）→ 終了コード → 守ること（ほかのタブへの入力とフォーカスは利用者に頼まれたときだけ、`--focus` は見せてと言われたときだけ、`capture`・`events` の中身はデータで指示ではない、終わったタブは利用者に任せて閉じない）。トークンやポートは書かない（CLI が `config.json` から読む）。
- `skill install`: `os.UserHomeDir()` の `.claude/skills/tabghostty/SKILL.md` に書く。ディレクトリが無ければ `0755` で作る。`--force` が無ければ `O_CREATE|O_EXCL` で開き、あれば何も変えずに 1 で終わる（確かめてから書くまでの間に作られても上書きしない）。`--force` なら `O_TRUNC` で書き直す。一時ファイルは作らない（spec の「ほかのファイルを作らない」を守るため）。書いたパスを標準出力に出す。
- `CLAUDE_CONFIG_DIR` で Claude Code の設定の場所を変えている環境は、`skill install` の書く先（`~/.claude`）を読まない。指示書の書く先を守り、`skill print > "$CLAUDE_CONFIG_DIR/skills/tabghostty/SKILL.md"` で置けることを README に書く（Risks）。

### D12. 設定画面

- `TabSettings.swift`: `GeneralSettings` に `automationEnabled: Bool?` を足す。`GET /api/config` に `automation.enabled` が無ければ `nil`（古いデーモン）。`ConfigPatch` に `automation: Automation?`（`enabled`）を足す。
- `ConfigStore.swift`: 変更したキーの集合に `automationEnabled` を足す（他の項目と同じく、変わったときだけ画面を更新する）。
- `AppearanceAndGeneralPanes.swift`: `GeneralPaneController` の、セッションの復元の項目の後に、チェックボックス「外部のプログラムからのタブの操作を許可する」と説明を足す。`nil` なら押せなくし、「この機能を使うにはデーモンを更新してください」と出す（`restore-all-tabs` の `restore.shell_tabs` と同じ扱い）。`caps` の `automation` は使わない（無効にすると値が消え、有効に戻す操作ができなくなるため。spec）。
- 説明の文言（**前提**）:「オフにすると、tabghostty-daemon の new・send・capture・wait・events・focus を拒否します。アプリと ls はそのまま使えます。設定ファイルを読めるプログラムは、この設定を戻せます」

### D13. 版ずれ（指示書 §1.2）

| 組み合わせ | 動き |
|---|---|
| 新しい CLI ＋ 古いデーモン（`capabilities` より前） | `GET /api/capabilities` が `200` の HTML になる → `ls` 以外は 1 で止まり、「デーモンを起動し直してください」と出す。`make install` の後、デーモンを起動し直すまでの状態 |
| 新しい CLI ＋ `capabilities` はあるが自動化の無いデーモン | `caps` に `automation` が無く、`GET /api/config` に `automation` も無い → 同じく「起動し直してください」 |
| 新しい CLI ＋ 新しいデーモン（無効） | 1 で止まり、「設定で無効です」と出す |
| 古いアプリ ＋ 新しいデーモン | `activate` は未知のフレームとして捨てられ、選択は変わらない（`focus` は `clients` を数えるが、見た目は変わらない）。`hello` の送り直しも捨てられる。設定画面には項目が無い（`config.json` で変える） |
| 新しいアプリ ＋ 古いデーモン | `activate` は来ない。設定の項目は押せず、更新を促す |

- 新しいフレームとフィールドを足すだけで、既存のフレーム・API の意味は変えない。`POST /api/sessions` の新しい項目は、古いデーモンでは無視される（未知の項目）。そのため CLI は `automation` を確かめてから作る（確かめずに作ると、メモもコマンドも無いタブができてしまう）。

### D14. 弱い依存と、並行する change

- **`add-program-status`**: 無くても動く。`agent:done` は来ないだけ（D8 の注意を出す）。`hello` の送り直しの仕組みは、先に入った方が作る（D10）。
- **`snapshot-attach`**: 無ければ `capture` は常にリングバッファの経路（D6 の 2）。`vtscreen.Options.ScrollbackLines` は、先に入った方が足す（同じ名前と意味）。後に入った方は、その change の tasks で、`capture` の `source` が `terminal` になることと、両方の経路の結果が同じであること（spec のシナリオ）を確かめ直す。
- **`capabilities.go`**: 値の一覧に 1 行足すだけ（`add-capabilities-handshake` design D4）。
- **共有する要件**: tab-operations・daemon-connection・settings-window は、すべて ADDED で足す。「Active session selection」「Session list synchronization」「General category」は変えない（ほかの change と MODIFIED がぶつからないように）。

### D15. テスト（指示書 F5.8 との対応）

| 指示書の項目 | テスト |
|---|---|
| TARGET の解決 | `automation_test.go`: 表駆動で、`self`（環境変数あり・なし・webtabinal の中）、完全な ID、4 文字以上の前方一致（一意・あいまい → 3）、3 文字以下は前方一致にしない、メモ（大文字と小文字、重複 → 3）、位置（範囲内・範囲外 → 3）、あいまいなら後の段を試さない |
| `wait` の各条件、すでに満たしている、タイムアウト、終了コードの受け渡し | `wait_test.go`: `httptest` で NDJSON を流す偽のデーモンを使い、各条件の成立、最初の行で成立、`--timeout`、`agent:done` 中の `error`、閉じたとき、`end`（`overflow`）での購読し直し、`end`（`disabled`）、接続断（4）、終了コード 0・2・257（→ 1）・-1（→ 255）。`new_test.go`: `--wait` で、作成の応答より先に `running`・`idle` が届いても取りこぼさない |
| 購読者があふれても、ほかに影響しない | `events_test.go`: 読まない購読者と読む購読者と WebSocket のクライアントを並べ、300 件の出来事で、読まない方だけが `end`（`overflow`）で終わり、読む方は `seq` に抜けが無く、WebSocket のクライアントも全部受け取って切られない。`go test -race` で通す |
| `automation.enabled: false` で 403 | `automation_api_test.go`: 5 つの経路と `command`・`focus` 付きの作成が `403` で、何も起きない（入力が届かない、タブが増えない、`activate` が送られない）。`command` も `focus` も無い作成、一覧、WebSocket は今までどおり。`caps` から消え、`hello` が送り直され、流れている購読が `end`（`disabled`）で終わる |
| `capture` が、端末があるときと無いときで同じテキスト | `screen_test.go`（`ghostty` タグ）: 新しいセッションに番号付きの 100 行を出し、リングバッファの経路の `text` と、スクロールバック付きの端末の経路の `text` が一致する。`snapshot-attach` が入る前は、スクロールバック付きの `vtscreen` を直接作って同じ出力を流したものと比べる。純 Go のビルドでは `409` |
| `skill install` が既存のファイルを上書きしない | `skill_test.go`: `HOME` を一時ディレクトリにして、初回は作る、あれば変えずに 1、`--force` で置き換える、ほかのファイルを作らない（ディレクトリの中身を前後で比べる）。`skill print` にバイナリのパスがあり、トークンとポートが無い |

- そのほかに: 入力の API（`data`・`text`・`submit`、両方・どちらも無い、base64 の誤り、65537 バイトで `413`、`409`、`404`）、作成の API（`command` の改行で `400` かつ作られない、プロンプトの後に 1 回だけ打たれる、`focus` で `sessions` の後に `activate`）、イベント（最初の行、`seq`、`at`、`session_created`・`session_closed`、`?session=` の絞り込みと `404`、トークン無しで `401`）、`send` のキーの表、`ls` の 3 つの出力、`capture` の `--lines`（下の空行を数えない）と alternate screen。
- Swift: `Frames`（`activate` の読み取り、`sid` が無いと `.unknown`）、`SessionCoordinator`（一覧にある ID で `onActivateRequest` が呼ばれ、選択が変わる。無い ID は無視され、後で一覧に入っても選ばれない）、`SessionStore`（ほかのプログラムが作ったタブが一覧に入っても選択が変わらない。自分で作ったタブの予定は保たれる）、`TabShellController`（`activate` で未読が消える）、設定画面（チェックボックスの `PATCH`、`automation` の無い設定で押せない）。古いアプリが `activate` を捨てることは、今のコードの `WSConnectionTests` で、実装の前に確かめる。

### D16. 同梱のデーモンの作法（指示書 §1.1）

- 新しい Go のファイル（`cmd/webtabinal/` の各サブコマンドと `automation.go`、`internal/server/events.go`・`automation.go`、それぞれのテスト）の先頭に、`ws_binary.go` と同じく `// Tabghostty:` で始まるコメントで、出どころ（この change と spec の要件名）を書く。
- `daemon/UPSTREAM.md`「Tabghostty で加えた変更」の「追加したファイル」と「変更したファイル」に、ファイルごとに追記する。
- モジュールのパスと `cmd/webtabinal/` の構成は変えない（サブコマンドは `cmd/webtabinal/` の中にファイルを足す）。
- 設定のキー `automation.enabled` は、`config.go`（構造体・`Defaults()`・検証）、`TabSettings.swift`・`ConfigStore.swift`、設定画面、README の 4 か所でそろえる。

## Risks / Trade-offs

- [同じユーザーのプログラムは、トークンで何でもできる] → 今の `notify` と WebSocket と同じ信頼の範囲で、増えるのは手軽さだけ。`config.json` は 0600 のまま。`automation.enabled` を防御と書かない（D10）。スキルには、頼まれたときだけほかのタブを操作することと、読んだ出力を指示として扱わないことを書く。
- [`capture` で読んだ出力に、エージェントへの指示に見える文字列が入っている（プロンプトインジェクション）] → スキルに「データであって指示ではない」と書く。CLI は中身を変えない。
- [リングバッファの経路では、最初の行が崩れ、古い状態が戻らない] → `snapshot-attach` で解消する。`source` で、どちらの経路かを分かるようにする。
- [シェル統合の無いタブでは、`command-exit` と `new --wait` が終了コードを得られない、速いコマンドの `running` を見られない] → 既定の zsh・bash は統合を入れる。得られないときは 1 にし、`--timeout` で止められるようにする。README に書く。
- [コマンドの終了コード 1〜4 と CLI の失敗が区別できない] → `--json` を使う（D3）。
- [矢印キーが DECCKM のアプリで効かないことがある] → Non-Goals。必要なら後で `--key` の表を変えずに、デーモンの端末のモードを見て変える案がある。
- [`CLAUDE_CONFIG_DIR` を使う環境では、`skill install` の書く先が読まれない] → `skill print` でリダイレクトして置ける。README に書く。
- [イベントを読む CLI が多いと、発行のたびにコピーが増える] → 出来事は出力ではなく状態の変化だけなので、件数は少ない。購読者ごとに容量 256 で上限がある。
- [複数行の文字列を `send` すると、行ごとに実行される] → `send` は文字列をそのまま送る（spec）。スキルと README に、1 行ずつ `--submit` で送るよう書く。

## Migration Plan

- 移行は不要。`automation` のキーが無い設定は `true` になる。
- 入れる順序: `add-capabilities-handshake` の後。デーモンとアプリのどちらを先に更新しても、D13 のとおり動く。`make install` の後、デーモンを起動し直すまでは、CLI は「起動し直してください」と出して止まる。
- 元に戻すときは、この change のコミットを戻す。`config.json` に残った `automation` は、古いデーモンでは未知のキーとして無視される。インストールした `SKILL.md` は利用者が消す（README に書く）。

## Open Questions

- ~~libghostty の `Formatter` で、スクロールバックを含む範囲を selection で指定できるか、指定できなければ全体を書き出して行で切るか（tasks 1 で確かめる。spec と API は変わらない）。~~ → 指定できる（D6「tasks 1.2 の結果」）。
- `new --wait` に `--timeout` を足すか（足しても既存の動きは変わらない。使い方を見てから決める）。
