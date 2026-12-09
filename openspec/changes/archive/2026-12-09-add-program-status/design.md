# Design

## Context

動機は proposal.md「Why」を参照。要件は specs/ の各 delta を参照（受け取り・検証・レコード・通知は `program-status`、状態への反映は `agent-state-detection`）。

今の作り（2026-12-08、`df0e1d3`）:

- `daemon/internal/osc/parser.go` の `Parser.Feed` は、出力の中の OSC（`ESC ]` から `BEL` か `ESC \` まで）を探して `parseOSC` に渡す。OSC 7・133・9973・777・99・9 と色の問い合わせ（10〜12）を扱い、7501 は捨てている。OSC の外のバイトは見ていない。OSC の始まりが無いまま 8192 バイトを超えると、末尾の 4096 バイトを残して捨てる（残した部分は次の `Feed` でもう一度走査される）。
- `daemon/internal/session/session.go` の `readLoop` は、チャンクごとに `Ring.Write` → `parser.Feed` → `handleEvents` → `feedScreen` → `onOutput`（クライアントへの送信）の順に処理する。色の問い合わせには `handleEvents` の中の `replyColorQueries` が PTY へ直接答えている。
- シェル統合（`internal/integration/integration.zsh`）は、`precmd` で OSC 133 `D` と `A`、`preexec` で OSC 9973 `cmd` と 133 `C` を出す。どちらの `cmd` 系も `EventCmdStart` になる。
- `internal/agentdetect` の `Detector.recomputeLocked` は、`identity` が空なら `none` にして終わる。`finishLocked` は、状態か `identity` が変わったときだけ `changed` にし、`Engine.notify` → `Hub.onAgentSnapshot` が `agent_state` を送る。シェルが終わると `Manager.handleExit` が `dropDetector` を呼び、そのセッションの状態は消える。
- `internal/server/ws.go` の `onAgentSnapshot` は、`lastAgent`（前の状態。初めてのセッションは空文字）と新しい状態から `attentionEvent` で通知を決め、`notifyarbiter`（セッションごとに 4 秒の first-wins）に通す。Stop フック（`notifyFromHook`）と OSC 9/99/777（`broadcastNotify`）も同じ `arbiter` を通る。
- 設定の変更は `internal/server/api.go` の `PATCH /api/config` → `Manager.ApplyStateConfig` で反映される。`config.Store.Patch` は未知のキーを黙って捨てる（古いデーモンに `state.notify_on_done` を送っても保存されない）。
- アプリの `ServerFrame.notify` は `sid`・`title`・`body` だけを読み、`kind` と `source` を捨てている。`AgentPillModel` は `idle` / `working` / `blocked` だけを作り、それ以外は `nil`（pill を出さない）。
- `add-capabilities-handshake`（C1）が、`internal/server/capabilities.go` の値の一覧、接続の最初の `hello`、`GET /api/capabilities`、アプリの `SessionStore.capabilities` を用意する。C1 の spec は「値は、ビルドが対応し、そのときの設定で有効な間だけ出す」と定め、`hello` の送り直しは後の change に任せている（C1 design D2）。
- 同梱の libghostty-vt（`Vendor/GhosttyVt.xcframework`）は OSC 7501 に対応している（`terminal.h` の `GHOSTTY_TERMINAL_OPT_PROGRAM_STATUS`）。コールバックを登録したときだけ、問い合わせに `ESC ] 7501 ; ?:states=idle,working,done,blocked,error:kinds=permission,question,auth ST` で答える。アプリの `TerminalCore` も、デーモンの `vtscreen/ghostty.go` も、このコールバックを登録していないので、今はどちらも答えない。ヘッダーの説明は、レコードの規則（置き換え、子孫の `clear`、`app` の継承、プロンプトと終了で `working`・`blocked` を消す、`done`・`error` は「利用者が見るまで」残す、256 件、RIS）と、表示するときに見えない書式文字を除くことを求めている。

## Goals / Non-Goals

**Goals:**

- 申告の解析・検証を `internal/osc` に、レコードの保持と集約を新しい `internal/programstatus` に閉じ込め、`agentdetect` には集約の結果だけを渡す。
- 申告しないセッションの判定のコード経路を変えない（`program == nil` のときは今の `recomputeLocked` をそのまま通す）。
- 古いアプリ・古いデーモンとの組み合わせで、今の動きを保つ。

**Non-Goals:**

- 複数のレコードを一覧で見せること。タブに出すのは集約した 1 つだけで、`title` はアプリに送らない（表示用に無害化はしておく）。
- OSC 9;4（ConEmu の進み具合）を進み具合として使うこと。
- 申告の頻度を間引くこと（同じ内容の繰り返しは送らないが、内容が変われば毎回送る。Risks を参照）。
- libghostty-vt のコールバックを使うこと（D1 の代わりの案）。
- Claude Code などのプログラムの側の設定。

## Decisions

### D1. パーサ（`internal/osc/parser.go`、新規 `program_status.go`）

- `EventKind` に `EventProgramStatus`、`EventProgramStatusQuery`、`EventTerminalReset` を足し、`Event` に `Program *ProgramReport` を足す（`ProgramReport` の形は指示書 F1.4 D1 のとおり。`Progress *int`、`Title` と `Msg` はデコード済み）。
- 報告ごと捨てた報告は `EventProgramStatusRejected`（`Event.Reject` に理由）として返す（実装で足した。D10 の「捨てた理由」のログのためだけで、`session.handleEvents` がログに出して止め、`onEvent` には渡さない）。
- `parseOSC` で、色の問い合わせの次、OSC 7 より前に `7501;` を判定する（OSC 9 系の判定より前であればよい）。ペイロードがちょうど `7501;?` なら `EventProgramStatusQuery`。
- 検証は次の順に行う。各段で「報告ごと捨てる」か「その組だけ捨てる」かを決め、表駆動テストの 1 行を 1 つの規則に対応させる。
  1. シーケンス全体の長さ（`ESC ]` から終端まで。`Feed` が終端の長さを知っているので、`parseOSC` に渡す）。4096 バイトを超えたら報告ごと捨てる。
  2. `:` で組に分け、各組を最初の `=` でキーと値に分け、キーと値の前後のスペースとタブを除く（Rex「Whitespace around keys and values is removed」。内側の空白は残るので、その組は 4 で捨てる）。`=` の無い組はキーを持たないので、3 の対象にせず 4 で捨てる。
  3. 各組のキーの長さ。16 バイトを超えるキーが 1 つでもあれば報告ごと捨てる（キーの文字の検査や、既知かどうかより先に見る）。
  4. 組の形（`=` の有無、キーが `[a-z]+`、値の文字）。外れた組だけを捨てる。
  5. 既知のキーだけを、後勝ちで拾う。
  6. `state` が無い・未知なら報告ごと捨てる。
  7. `id` の上限と文法、`app` の長さ（32 バイト）、`title`・`msg` のエンコード後の長さ → base64（標準のアルファベット。末尾の `=` は任意。Rex「Padding is optional」）→ デコード後の長さ → UTF-8 → 制御文字。外れたら報告ごと捨てる。
  8. `kind`・`progress`・`app` は、外れたら無いものとする。`progress` は 10 進の数字だけで書かれた 0〜100（**前提**: Rex は「整数。ほかは無いものとする」とだけ書き、符号や小数点を定めていないので、`+50`・`-5`・`50.5` は無いものとする）。`app` は空か、`[A-Za-z0-9_.+-]` の外の文字を含めば無いものとする（Rex「A value outside the character set is treated as absent」。33 バイト以上は 7 の上限で報告ごと捨てる）。
- RIS: `Feed` は、OSC の外のバイトを、新しく受け取った分だけ 1 回ずつ走査し、`ESC c` を見つけたら `EventTerminalReset` を出す。`ESC` がチャンクの末尾にあるときは、次のチャンクの先頭とつなげて判定する。今の「末尾の 4096 バイトを残す」処理で同じバイトを 2 回見ると、RIS を 2 回出してしまうので、走査済みの位置を `Parser` に持つ。イベントの順序は、バイト列の中の位置の順にする（RIS の後の報告は消されない）。
- `Feed` の内部バッファの上限（8192 バイト）は変えない。4096 バイトの報告を収められる。
- 代わりの案: デーモンの `vtscreen/ghostty.go` で libghostty-vt の `OPT_PROGRAM_STATUS` を登録し、検証済みの報告を受け取る → `ghostty` タグの無い既定のビルド（`go test ./...` と charm の画面モデル）で動かない。画面モデルと状態の検出の責務も混ざる。採らない。ただし、ヘッダーの説明は規則の読み違いを見つける手がかりにする（Risks）。

### D2. 問い合わせへの応答（`internal/session/session.go`）

- `handleEvents` で `EventProgramStatusQuery` を受けたら、`replyColorQueries` と同じく PTY に応答を書き、`onEvent` には渡さない。`handleEvents` は `onOutput` より前に走るので、応答は、そのチャンクがクライアントに届く前に書かれる。アプリの端末エンジンの `CSI c` への応答は、チャンクを受け取ってから WebSocket を往復するので、必ず後になる。テストでは、`onOutput` が呼ばれた時点で、PTY に応答が書かれ終わっていることを確かめる。
- 応答の終端は、問い合わせの終端によらず `ESC \` にする（**前提**。指示書の D2 のとおり。Rex の原文は応答を `... ST` と書くだけで、ST は `ESC \` か `BEL` のどちらでもよく、問い合わせと合わせることも求めていない。tasks 1.1 で確かめた）。
- 有効かどうかは、`Manager` が `CreateOpts` で渡す関数（`state.enabled && state.program_status` を `config.Store` から読む）で決める。無効なら、問い合わせに答えず、`EventProgramStatus` も `onEvent` に渡さない。
- アプリは replay 中の端末の応答を捨てる（terminal-session「No terminal responses during replay」）が、7501 の応答はデーモンが返すので影響を受けない。アプリの `TerminalCore` は `OPT_PROGRAM_STATUS` を登録しないので、二重に答えることも無い（tasks で確かめる）。

### D3. レコードの保持（新規 `internal/programstatus/`）

- セッションごとに `Store` を 1 つ持つ（`Session` のフィールド）。`readLoop` の goroutine と、シェルの終了・設定の変更の goroutine から触るので、`Store` の中に `sync.Mutex` を持つ。
- 操作:

  | 操作 | 呼ぶ場所 | 動き |
  |---|---|---|
  | `Apply(report)` | `EventProgramStatus` | 置き換え、または `clear`（子孫は `id + "/"` の前方一致） |
  | `OnPrompt()` | OSC 133 `A` | `working`・`blocked`・`idle` を消す |
  | `OnCommandEnd()` | OSC 133 `D` | 同上 |
  | `OnExit()` | シェルの終了 | 同上 |
  | `OnCommandStart()` | OSC 133 `C`、OSC 9973 `cmd` | `done`・`error` に「見た」印を付ける（消さない。**前提**。下を参照） |
  | `OnReset()` | `EventTerminalReset` | 全部消す |
  | `Reset()` | 設定で無効にしたとき | 全部消す |

- `OnCommandStart` は指示書に無い（**前提**）。指示書のとおりだと、`done` のレコードは置き換えか `clear` まで集約に出続け、その間は画面からの推定が止まる。同じタブで次に申告しないエージェント（cursor-agent など）を起動すると、その `blocked` が出ず、通知も出ない（F1.8 の「申告しないエージェントの判定が変わらない」に反する）。
  - Rex の原文は、`done`・`error` のレコードを「置き換えか `clear` まで残る」とし、端末に任せるのは「いつ表示をやめるか」だけ（「The terminal decides when to stop showing them, for example when the user returns to the terminal and presses a key」）。libghostty-vt の説明も「利用者が見るまで残す」としている。そこで、レコードは消さずに「見た」印（`seen`）を付け、集約からだけ外す（tasks 1.1 で前提を直した。前は「消す」としていた）。シェルで次のコマンドを始めたことを、利用者が端末に戻ってキーを押した印として扱う。
  - 見たレコードも、あふれの数に入り、子に `app` を継がせ、置き換え・`clear`・RIS・`Reset` で消える。置き換えた報告は新しいレコードなので、印は付いていない。プロンプトでは印を付けないので、`cargo build` の後のプロンプトでは `done` が出たまま残る。
- あふれ: 更新ごとに増える通し番号を各レコードに持ち、最も小さいものを消す（時刻を使わないので、同じ時刻の更新でも順序が決まる）。集約の「同じ優先度なら新しいもの」も、この番号で比べる。
- 集約 `Aggregate()` は指示書 F1.4 D3 のとおりで、見たレコードを除いて選ぶ。`app` の継承は、集約するときに、今あるレコード（見たものも含む）の祖先（`id` を `/` で切り詰めたもの、最後にルート）から探す（**前提**。報告を受けた時点の祖先を写しておく方式は採らない。親が後から来ても継げるように）。
- `title`・`msg` は、`Apply` の時点で見えない書式文字を除いた形で保存する（除く文字の集合は spec のとおり。**前提**: 指示書の「U+202A–202E、U+2066–2069 など」に、方向の印 U+200E・U+200F・U+061C、幅の無い文字 U+200B–U+200D・U+2060–U+2064・U+FEFF を足した）。除いた結果が空になっても、報告は捨てない。
- `kind` と `progress` はレコードには入れたまま、集約の結果で状態に応じて出し分ける（`kind` は `blocked`、`progress` は `working`・`blocked` だけ）。

### D4. 状態の検出への統合（`internal/agentdetect`）

- `types.go`: `StateDone`、`StateError`、`SignalProgram` を足す。`Snapshot` に `Message string` と `Progress *int` を足す。
- `Detector` に `program *programstatus.Aggregate` を持たせ、`Engine.OnProgramStatus(sessionID, agg)` で入れ替えて、すぐに `recomputeLocked` を呼ぶ（debounce を待たない）。`programstatus` は `agentdetect` を import しないので、循環しない。
- `recomputeLocked` の最初（`identity` が空かを見る前）で `program != nil` を見て、指示書 F1.4 D4 のとおりに状態・シグナル・`detail` を決めて `finishLocked` に進む。`pendingOSC` は捨てる。`program == nil` のときは今のコードをそのまま通す。
- `AgentID` は `snapshotLocked` で決める: `program != nil` なら `identity` → `program.App` → `"program"`。`identity` は書き換えない（マニフェストの判定と `provisional` を壊さないため）。
- `finishLocked` の `changed` に、`AgentID`、`detail`、`Message`、`Progress` の変化を足す。`since` を進めるのは、今と同じく状態か `AgentID` が変わったときだけにする。これで、進み具合だけが変わった報告でも `agent_state` が出て、同じ報告の繰り返しでは出ない。
- `Disable()`（`state.enabled: false`）は今のまま `none` にする。そのときは D5 で `Store` も空になり、`program` も nil になる。

### D5. セッションと Manager（`internal/session/detect.go`、`manager.go`）

- `observeEvent` に分岐を足す。`EventProgramStatus` → `Store.Apply`、`EventTerminalReset` → `Store.OnReset`、`EventPrompt` → `Store.OnPrompt`、`EventCmdEnd` → `Store.OnCommandEnd`、`EventCmdStart` → `Store.OnCommandStart`。どれも、その後に集約の結果を検出器に渡す。今の `OnPrompt`・`OnCommandEnd`・`OnCommandStart` の呼び出しは残す（先に `Store` を直してから、今の呼び出しをする）。
  - `EventProgramStatus`・`EventTerminalReset` では `Engine.OnProgramStatus(s.ID, agg)`（入れ替えて、すぐに計算し直す）。
  - シェルの印（`EventPrompt`・`EventCmdEnd`・`EventCmdStart`）では `Engine.SetProgramStatus(s.ID, agg)`（入れ替えるだけで計算し直さない）を呼び、続く今の呼び出しの計算で両方を一度に反映する（実装で足した。`OnProgramStatus` を先に呼ぶと、申告が消えた直後に、まだエージェントを特定したままの画面の判定で `idle` が一度送られ、`notify_on_idle` の通知が出得る。逆に今の呼び出しを先にすると、新しいコマンドの ID と古い `done` を組み合わせた状態が一度送られる）。申告が消えるときは、どちらの経路でも画面の評価をすぐに予約する。
- シェルの終了（`handleExit`）では `Store.OnExit` を呼ぶ。直後に `dropDetector` で状態ごと消えるので、見た目は変わらない（**前提**: 残った `done` を終了したタブに出し続けることはしない）。
- `ApplyStateConfig`: `state.enabled && state.program_status` が `false` になったら、すべてのセッションの `Store.Reset()` と `Engine.OnProgramStatus(id, nil)` を呼ぶ。
- `Info` に `AgentStateMessage string`（`agent_state_message,omitempty`）と `AgentStateProgress *int`（`agent_state_progress,omitempty`）を足し、`enrich` で `Snapshot` から写す。
- `EventProgramStatus`・`EventTerminalReset` は、`Hub.broadcastStateFromEvent` に渡ると `state` フレームを送ってしまう。`state` は変わらないので、この 2 つでは `state` フレームを送らないように、`broadcastStateFromEvent` で除く。

### D6. フレームと通知（`internal/server/ws.go`、`capabilities.go`、`api.go`）

- `agentStateMsg` に `agent_state_message`（空なら出さない）と `agent_state_progress`（nil なら出さない）を足す。
- `attentionEvent(prev, snap)` にする（シグナルを見るため）。`prev` が空文字（`lastAgent` に無い）のときは `none` として扱う。
  - `done` 以外・`none` 以外 → `done`: `agent_done`、本文は `snap.Message`、無ければ `Done`
  - `error` 以外・`none` 以外 → `error`: `agent_error`、本文は `snap.Message`、無ければ `Error`
  - `working` → `idle` で、シグナルが `program`: 通知しない
  - `blocked` は今のまま（本文 `Waiting for input`。**前提**: 申告の `msg` は本文に使わない。pill のツールチップで見られる）
- `agent_done`・`agent_error` は `state.enabled && state.program_status && state.notify_on_done` のときだけ送る。`source` は `program`（**前提**。今の値は `screen` と `hook`）。申告による `blocked` の `agent_blocked` も、シグナルが `program` なので `source` を `program` にする（実装で合わせた。アプリは `source` を使わない）。`title` は今と同じく `agentDisplayName(snap.AgentID)`（`terraform` や `program` はそのまま出る）。重複の排除は今の `allowAttention` を通すだけでよい。
- `capabilities.go`: C1 の一覧に、`program_status` と条件 `state.enabled && state.program_status` を 1 行足す（**前提**: 指示書は条件に触れていないが、C1 の spec が「設定で有効な間だけ出す」と定めている）。
- `hello` の送り直し（**前提**。C1 は後の change に任せている）: `api.go` の `PATCH /api/config` で、`Patch` の前後で `caps` を比べ、変わっていれば、接続中のすべてのクライアントに `hello` を送る。アプリの側は、C1 の要件で、`hello` が来るたびに置き換える。古いアプリは未知のフレームとして捨てる。

### D7. 設定（`internal/config/config.go`）

- `StateConfig` に `ProgramStatus bool`（`program_status`）と `NotifyOnDone bool`（`notify_on_done`）を足し、`Defaults()` で両方 `true` にする。`Load` と `Patch` は `Defaults()` の上に読み込むので、キーの無い古い設定ファイルでも `true` になり、明示した `false` は残る（`restore.enabled` と同じ扱い）。値の検証は要らない（bool）。
- 設定画面に出すのは `state.notify_on_done` だけにする（**前提**: 指示書 F1.5 の設定画面の項目は「完了・失敗を通知する」だけ）。`state.program_status` は README に書き、設定ファイルで変える。そのため Swift の `TabSettings.swift`（`StateSettings`、`ConfigPatch.State`、変更したキーの集合）には `notifyOnDone` だけを足す。

### D8. アプリ（Swift）

- `Frames.swift`: `SessionInfo` と `AgentStateUpdate` に `agentStateMessage: String?` と `agentStateProgress: Int?` を足す（`decodeIfPresent`）。`ServerFrame.notify` に `kind: String?` を足す。
- `SessionStore.swift`: `agentState` の反映で 2 つの項目を写す（無ければ nil にする）。`SessionEvent.agentWaiting` に `kind: String?` を足して運ぶ。
- `TabPresentation.swift`: `AgentPillModel.Kind` に `done` と `error` を足す。文言（`blocked` の言い換えは `agent_state_signal == "program"` のときだけ）、`N%`、ツールチップを作る。`TabRowModel` に「見た `done`」かどうかを渡し、そうなら `idle` の pill を作る。
- 見た `done` の扱い（**前提**: 指示書は「選んだら idle の見た目に戻す」だけを定めている）: `Unread.swift` の `UnreadTracker` と同じ形の小さな追跡（セッション ID の集合）を `Shell` に置く。アクティブなタブが変わったとき、前のタブと新しいタブのうち `done` のものを集合に入れる。`SessionStore` の `agentState` の反映で状態が変わったセッションは集合から外す。一覧から消えたセッションも外す。デーモンには何も送らない。「アクティブなタブが `done` になった」だけでは入れないので、見ている間は `done` が出て、離れると `idle` の見た目になる。
- `AgentStatePillView.swift`: `done` は accent の色で回る印を出さない。`error` は `blocked` と同じ danger の色にする（**前提**: パレットに成功の色が無いので、新しい色は足さない）。ツールチップは `message` があればそれ、無ければ今どおりラベル。
- `Notifications.swift`: `agentWaitContent` の結果に、`kind` が `agent_done` なら `✓ `、`agent_error` なら `✗ ` を title の前に付ける（**前提**: 指示書は「文面を作る」としか書いていない。コマンドの完了の通知と同じ印にそろえた）。通知を出すかの判定（「Notification decision」）には `kind` を使わない。今の要件のままで、未読の付け方も変わらない。
- `Settings/NotificationsPane.swift`: 「完了・失敗を通知する」を「画面検知でプロンプト復帰を通知する」の下に足す。`SessionStore.capabilities` に `program_status` があるときだけ出し、状態検出が無効なら押せなくする。`capabilities` の変化（`onChange`）で出し入れする。

### D9. 版ずれ

| アプリ | デーモン | 動き |
|---|---|---|
| 新 | 新 | すべて有効 |
| 新 | 旧 | `hello` が無く `caps` は空。新しいフィールドも `done`・`error` も来ないので pill と通知は今のまま。「完了・失敗を通知する」は出さない |
| 旧 | 新 | `hello` は未知のフレームとして捨てる。`agent_state_message`・`agent_state_progress` は未知のフィールドとして無視する。`done`・`error` では pill を出さない（`AgentPillModel` が nil）。`agent_done`・`agent_error` の `notify` は、`title`・`body` を使う今の待ちの通知として出る |

### D10. 事前確認とプローブ

- tasks の 1 で、D1 と D2 だけを先に入れ、問い合わせと報告の受信をデーモンのログに出す。ログには、セッション ID、種類（問い合わせ・報告・捨てた理由）、`state`・`id`・`app`・`kind`・`progress` と、`msg`・`title` の長さだけを出し、本文は出さない（**前提**: ログに会話の内容を残さないため）。確認が終わったら、捨てた理由のログは残し、受け取りのログは消すか、詳細ログの設定がある場合はそちらに回す。
- `scripts/osc7501-probe.sh`（新規。先頭に `# Tabghostty:` で出どころを書く）: 問い合わせを 1 回送って応答を表示し、`working` → `blocked kind=permission` → `working progress=50` → `done`（`msg` 付き）を 2 秒おきに出す。`ESC \` と `BEL` を引数で選べるようにする。

## Risks / Trade-offs

- [Claude Code が Rex 以外の端末では報告しない] → tasks の 1 で先に確かめる。報告が来なくても、プローブと今後のプログラムのために実装は残し、優先度だけ下げる。
- [シェル統合が無効なタブ（◌）では、プロンプトの印が来ないので `working`・`blocked` が消えない] → `clear`・RIS・シェルの終了では消える。プログラムが終わるときに `clear` を送るかは、事前確認でログを見て確かめ、送らない場合は README の既知の制約に書く。
- [申告がある間は画面の判定を使わないので、申告が古いまま止まると誤った状態が出続ける] → 指示書の方針（申告を優先）どおり。プロンプト・次のコマンド・RIS で消えるか集約から外れるので、エージェントを終えれば戻る。
- [進み具合を細かく送るプログラムで `agent_state` フレームが増える] → 同じ内容の繰り返しは送らない（D4）。プローブと Claude Code で量を見て、問題があれば別の change で間引く。
- [検証規則の読み違い（組だけ捨てるか、報告ごと捨てるか）] → 規則ごとの表駆動テストにする（D1）。tasks 1.1 で Rex の原文（Rev 0.4、2026-10-10）と libghostty-vt のヘッダーの説明を読み直した結果は、下の「原文との突き合わせ」のとおり。
- [`app` がマニフェストの ID と同じ値（例 `claude`）だと、`identity` が空のときに復元（restore）がそのエージェントのタブとして記録する] → `app` を使うのは申告がある間だけで、次のコマンドかプロンプトで集約から外れる。マニフェストに無い値（`terraform`、`program`）は、復元で「再開のコマンドが無い」として飛ばされる。
- [`ESC c` を OSC の外で検出するので、DCS・APC の中の `ESC c` を RIS と取り違える] → それらの中の `ESC` は終端の `ESC \` にしか使われないので、実害は無い想定。テストで DCS の終端の直後を確かめる。
- [MODIFIED で全文を写した「Agent state pill」「Notification content」を、ほかの change も変える] → archive の直前に、最新の main の spec に合わせて delta を当て直す（proposal の Impact）。
- [`app` に `claude` などを入れて、別のエージェントのふりをした通知を出せる] → libghostty-vt の説明は「どの端末から来た文か分かるようにする」よう求めている。通知はタブ（セッション）に結び付いて出て、選ぶとそのタブに移るので、ほかのタブのふりはできない。title の名前を変えるだけなので、この change では手当てしない。

### 原文との突き合わせ（tasks 1.1）

Rex Program Status Protocol Rev 0.4（2026-10-10）と `terminal.h`（`GhosttyTerminalProgramStatus`、`GhosttyTerminalProgramStatusFn`、`GHOSTTY_TERMINAL_OPT_PROGRAM_STATUS`）を読み直した結果。

| 前提 | 原文 | 結果 |
|---|---|---|
| 長さは `ESC ]` から終端まで | 上限の表は「Whole sequence, OSC through ST」 | 一致 |
| 空の `id=` は文法違反 | segment は `{1,32}`。文法に合わない `id` の報告は無視する | 一致 |
| 応答の終端は `ESC \` | 応答は `... ST` とだけ書き、終端を問い合わせと合わせることを求めていない | 一致 |
| 空白はスペースとタブを、どこにあっても除く | 「Whitespace around keys and values is removed」。値の内側の空白は値に使えない文字になる | **食い違い** → キーと値の前後だけを除くよう spec と D1 を直した（空白の文字はスペースとタブのまま。原文は定めていない） |
| base64 はパディング付きの標準形 | 「Padding is optional」 | **食い違い** → パディングを任意にした |
| `app` は値の文字なら受け付ける | 「A value outside the character set is treated as absent」（文字の集合は `id` の segment と同じ） | **抜け** → 空か集合の外なら無いものとする規則を足した。長さの超過は上限の一般則（報告ごと捨てる）のまま |
| `done`・`error` は次のコマンドで消す | 置き換えか `clear` まで残る。端末に任せるのは表示をやめる時期だけ。ヘッダーも「利用者が見るまで残す」 | **食い違い** → 消さずに「見た」印を付け、集約から外すよう D3 と spec を直した |
| `progress` は 0〜100 の整数 | 「integer 0 to 100」「Anything else is treated as absent」。符号・小数点は定めていない | 一致（10 進の数字だけを受け付けると D1 に書いた） |

あわせて、spec の「Broken base64」の例 `msg=@@@` は、`@` が値に使えない文字なので組だけが捨てられ、`done` のレコードができる（base64 の失敗にならない）。例を `msg=A` に替え、`@@@` は「組だけ捨てる」例として残した。

## Migration Plan

- 移行は不要。設定のキーは、無ければ既定値（`true`）になる。
- `make install` はデーモンを止めない。アプリだけが新しくなった状態では D9 の「新・旧」の動きになり、デーモンを起動し直すと（タブは切れるので作業の区切りで）新しい動きになる。
- 元に戻すときは、この change のコミットを戻す。設定ファイルに残った `state.program_status`・`state.notify_on_done` は、古いデーモンが黙って捨てる。

## Open Questions

- Claude Code（2.1.326 以降）が Tabghostty で報告を送るか、送るなら `app` に何を入れ、終わるときに `clear` を送るか。tasks の 1 で確かめる。結果は、作業の優先度と README の書き方に効くが、spec と設計は変えない。
  - **結果（2026-12-09、Claude Code 2.1.340、tasks 1.3）**: 送る。デーモンを起動し直すと利用者のタブがすべて切れるので、デーモンの代わりに、PTY をつないだ試験用のスクリプトで端末のふりをし、デーモンと同じバイト列（`osc.ProgramStatusReply`）で問い合わせに答えて、出力の中の OSC 7501 を記録した（`TERM=xterm-256color`、`TERM_PROGRAM` などの端末の印は外した）。デーモンを通した確認は tasks 9.2・9.3 で行う。
    - 起動直後に問い合わせ（終端は `ESC \`）を送り、続けて `CSI c` を送る。応答が届くと `state=idle:app=claude-code` を報告する。
    - 1 ターンで `state=working:app=claude-code` → `state=done:app=claude-code`。`msg`・`title`・`id`・`kind`・`progress` は無かった（許可の要らない短いターン）。ターンの後は `done` のままで、`idle` には戻さない。
    - `/exit` で `state=clear`（`id` 無し）を 2 回送ってから終わる。
    - 問い合わせに答えないと、報告を 1 つも送らない（Rex を環境変数などで見分けているのではなく、応答で判断している）。そのため、D2 の「`CSI c` への応答より先に答える」順序が効く。
    - `app` は `claude-code` で、マニフェストの ID（`claude`）とは違う。マニフェストで特定できるので `AgentID` は `claude` のまま。特定できないとき（ラッパーのスクリプトから起動したなど）は `claude-code` になり、表示名もそのまま `claude-code` になる。
