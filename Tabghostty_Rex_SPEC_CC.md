# Tabghostty: Rex 由来の機能の実装指示書

- 対象リポジトリ: `github.com/sudabon/Tabghostty`（調査時点のコミット `465abf8`、2026-11-28）
- 同梱デーモン: `daemon/`（webtabinal `6dca08f` から取り込み。`daemon/UPSTREAM.md`）
- 作成日: 2026-12-08
- 想定読者: 実装者本人、または Claude Code などのコーディングエージェント
- 参照した外部仕様（2026-12-07〜08 時点の公開ページを要約）:
  - Rex Program Status Protocol（OSC 7501）Rev 0.4
  - Rex Program Resume Protocol（OSC 7577）
  - Rex のセッション復元、再開ルール、CLI リファレンス
  - Claude Code の CHANGELOG（2.1.295 で OSC 7501 に対応、2.1.326 で改善）
  - URL は付録 B

> 外部仕様は要約である。実装の前に必ず原文を読み直して差分を確かめること。とくに OSC 7577 の `need` キーは、この指示書の作成時点で意味を確認できていない。

---

## 0. この指示書のゴール

Rex（Superlogical）にあって Tabghostty にない機能のうち、macOS 1 台でコーディングエージェントを動かす使い方に効くものを取り込む。Windows / Linux への対応、リモート接続、iOS、ペイン分割、Lua 設定は対象外とする。

| ID | 機能 | 優先度 | 主な変更範囲 | 依存 | 規模 |
|---|---|---|---|---|---|
| F1 | Program Status（OSC 7501）の受信 | 高 | デーモン（osc, session, agentdetect, server）、Swift（pill・通知） | C1 | M |
| F2 | 会話を特定した再開（SessionStart フック＋OSC 7577） | 高 | デーモン（新規 resume, restore, session, server, cmd） | C2 | M |
| F3 | すべてのタブの復元 | 高 | デーモン（restore, cmd）、設定画面 | C2 | S |
| F4 | Snapshot による attach（ADR 0001 の案 B） | 高 | デーモン（vtscreen, session, server）、Swift（TerminalCore, DaemonClient） | C1 | L |
| F5 | 自動化 CLI とイベントストリーム（＋スキルの配布） | 中 | デーモン（cmd, server, session）、Swift（activate） | C1（F1・F4 があると質が上がる） | M |
| F6 | 対応待ちタブへのジャンプ | 中 | Swift（Shell, TabghosttyApp） | （F1 があると質が上がる） | S |
| F7 | 閉じたタブを戻す | 中 | デーモン（session, server）、Swift | C1（F2 があると質が上がる） | M |

C1・C2 は複数の機能が共有する土台（§1）。

**推奨する順序**: C1 → F1 → C2 → F3 → F2 → F6 → F4 → F5 → F7

- F1 と F3 は小さく、効果がすぐ見える。
- F2 は F3 と同じスナップショットの形式変更（C2）に乗る。
- F6 は Swift だけで済み、F1 の状態を使うと効果が上がる。
- F4 が最も大きい。F5 の `capture` の質を上げるので、F5 より前に置く。

openspec の change にする場合の名前案: `add-capabilities-handshake`（C1）、`add-program-status`、`restore-snapshot-v2`（C2）、`restore-all-tabs`、`add-precise-agent-resume`、`add-attention-switcher`、`snapshot-attach`、`add-automation-cli`、`add-undo-close-tab`。

---

## 1. 共通の方針と土台

### 1.1 デーモンを変えるときの作法

- `daemon/` を変えたら、`daemon/UPSTREAM.md` の「Tabghostty で加えた変更」の表に追記する（webtabinal から取り込み直すときに当て直すため）。
- 新しいファイルの先頭には、`ws_binary.go` と同じく `// Tabghostty:` で始まるコメントで出どころと関連する change を書く。
- モジュールのパス（`github.com/sudabon/webtabinal`）と `cmd/webtabinal/` の構成は変えない。
- 設定キーを足したら、次をそろえる。
  - `internal/config/config.go` の構造体・`Defaults()`・値の検証
  - 設定画面に出すものは Swift の `Sources/DaemonClient/TabSettings.swift`・`ConfigStore.swift`・`Sources/Shell/Settings/`
  - README の該当箇所

### 1.2 アプリとデーモンの版ずれ

`make install` はデーモンを止めない（README「更新の手順」）。新しいアプリが古いデーモンにつながる状態は普通に起きるし、その逆も起きる。新しいフレームや API は、相手が対応していないときに黙って従来の動きに戻ること。

- 古いアプリは、未知の JSON フレームを捨て、未知のフィールドを無視する（`Frames.swift` の方針）。この性質を壊さない。
- 古いアプリの pill は、`agent_state` が `idle` / `working` / `blocked` 以外なら出ない（`TabPresentation.swift`）。新しい状態値を足しても壊れない。

### C1. 機能の宣言（capabilities）

アプリがデーモンの対応状況を知るための土台。F1・F4・F5・F7 が使う。

- WebSocket の接続直後、デーモンは `sessions` より前に次のフレームを送る。
  ```json
  {"t": "hello", "caps": ["program_status", "snapshot:1.0.0", "automation", "undo_close"]}
  ```
- `caps` の値:

  | 値 | 意味 | 機能 |
  |---|---|---|
  | `program_status` | OSC 7501 を受けて `agent_state` に反映する | F1 |
  | `snapshot:<libghostty-vt の版>` | attach で Snapshot を送れる | F4 |
  | `automation` | 自動化 API が有効 | F5 |
  | `undo_close` | 閉じたタブを戻せる | F7 |

- 古いデーモンは `hello` を送らない。アプリは `hello` より先に `sessions` を受け取ったら、`caps` は空とみなす。
- CLI 用に、REST でも `GET /api/capabilities` で `{"caps": [...]}` を返す。
- 変更するファイル:
  - `internal/server/ws.go`: `HandleWS` の初期同期（`sendNow` で `sessions` を送る前）に `hello` を足す
  - `internal/server/server.go`: ルートを足す
  - `Sources/DaemonClient/Frames.swift`: `ServerFrame` に `hello(caps: Set<String>)` を足す
  - `Sources/DaemonClient/SessionCoordinator.swift`（または `SessionStore.swift`）: 接続ごとに `caps` を持つ。再接続で入れ直す
- テスト: Go は `hello` が最初のフレームであること。Swift は `hello` 無しで `sessions` が来たら `caps` が空になること。

### C2. 復元スナップショットの版 2

F2 と F3 は `restore.json` の `Entry` に項目を足す。

- `internal/restore/snapshot.go` の `Version` を 2 にする。
- **`Load` は版 1 も受け付けること。** 今の `Load` は版が違うと空として扱う。そのままだと、更新した直後の最初の起動で、記録してあった復元が消える。版 1 の項目は `Kind: "agent"`、`Argv: nil` として読む。
- `Save` は常に版 2 で書く。
- 足す項目:
  ```go
  type Entry struct {
      Order  int       `json:"order"`
      Cwd    string    `json:"cwd"`
      Memo   string    `json:"memo"`
      Agent  string    `json:"agent"`
      SeenAt time.Time `json:"seen_at"`

      // 版 2 で足す
      Kind               string   `json:"kind,omitempty"`                // "agent" | "shell"（F3）
      Argv               []string `json:"argv,omitempty"`                // 確定した再開コマンド（F2）
      ResumeSource       string   `json:"resume_source,omitempty"`       // "hook:claude" | "osc7577"（F2）
      NotificationsMuted bool     `json:"notifications_muted,omitempty"` // F3
  }
  ```
- `Argv` には、エージェントのフラグ（モデル名など）が平文で入る。ファイルの権限 0600 と、原子的な置き換え（`Save` の今の作り）は守る。
- テスト: 版 1 のファイルを読めること、版 2 で書いて読み直せること、未知の版（3 など）は今までどおり空として扱うこと。

---

## F1. Program Status（OSC 7501）の受信

### F1.1 目的

エージェントが自分で申告する状態（作業中・入力待ち・完了・失敗）を、画面からの推定より優先して使う。

- Claude Code は 2.1.295 でこのプロトコルに対応した。2.1.326 では、バックグラウンドのコマンド・モニター・MCP タスクを待っている間を `working` として報告するよう改善されている。
- これで、思考のために出力が止まっただけで `idle` に落ちる誤判定と、承認待ちの種類（許可・質問・認証）が分からない問題が解消する。
- 画面からの推定は、申告しないエージェント（cursor-agent、agy、古い Claude Code）のためにそのまま残す。

### F1.2 仕様の要点（Rev 0.4 の要約）

**書式**

- 報告: `ESC ] 7501 ; <pairs> ST`。ST は `ESC \` か BEL。
- `<pairs>` は `key=value` を `:` で区切ったもの。空白は取り除く。キーは `[a-z]+`、値に使える文字は `A-Za-z0-9_.,+/=-`。
- 不正な組（`=` が無い、キーが空、許されない文字を含む）は、その組だけ捨てる。未知のキーは無視する。同じキーが重なったら最後の値を使う。

**キー**

| キー | 内容 | 不正なとき |
|---|---|---|
| `state` | 必須。`idle` / `working` / `done` / `blocked` / `error` / `clear` | 無い・未知なら報告ごと無視 |
| `kind` | `permission` / `question` / `auth`。`blocked` のときだけ意味を持つ | 未知なら無いものとして扱う |
| `progress` | 0〜100 の整数。`working` と `blocked` のときだけ意味を持つ | 範囲外なら無いものとして扱う |
| `app` | 安定した識別子（例 `cargo`）。グループ分けやアイコン用で、表示用のラベルではない。子のレコードは、無ければ最も近い祖先のものを継ぐ | — |
| `title` | 短いラベル。標準 base64 の UTF-8 | デコード後に制御文字があれば報告ごと捨てる |
| `msg` | 1 行の説明。標準 base64 の UTF-8。端末は短くしてよいが、意味を解釈してはならない | 同上 |
| `id` | `segment("/"segment)*`、segment は `[A-Za-z0-9_.+-]{1,32}`。無ければルートのレコード | 文法違反なら報告ごと無視（ルートに振り替えない） |

制御文字は U+0000–001F、U+007F、U+0080–009F。

**レコードと寿命**

- 報告は、そのレコードを丸ごと置き換える（省略したキーは消える）。レコードは端末ごとで、通常画面と代替画面の切り替えでは消えない。
- `working` と `blocked` は、プロセスの終了か OSC 133 `A`（新しいプロンプト）で消さなければならない。`idle` は消してもよい。`done` と `error` は、置き換えか `clear` まで残る（プロセスの終了やプロンプトを越えて残る）。
- `clear` は、`id` のレコードとその子を消す。`id` が無ければ全部消す。
- RIS（`ESC c`）で全部消す。DECSTR では消さない。
- ハートビートは無い。端末は、再送が無いことを理由にレコードを消してはならない。

**上限**（超えた報告は丸ごと捨てる）

| 対象 | 上限 |
|---|---|
| シーケンス全体 | 4096 バイト |
| キー | 16 バイト |
| `msg` | エンコード後 2732、デコード後 2048 バイト |
| `title` | エンコード後 256、デコード後 192 バイト |
| `app` | 32 バイト |
| `id` | 全体 128 バイト、segment 32 バイト、深さ 8 |
| レコード数 | 端末あたり 256（最低 64 は必須）。あふれたら最も長く更新されていないものを消す |

**機能検出**

- 問い合わせ: `ESC ] 7501 ; ? ST`
- 対応する端末の応答: `ESC ] 7501 ; ? : states=idle,working,done,blocked,error : kinds=permission,question,auth ST`
- プログラムは問い合わせの直後に `CSI c` を送る。DA の応答が先に届けば、非対応と判断する。問い合わせをせずに報告してもよい。

**安全**

- 端末が返すのは機能検出の応答だけ。レコードの中身を読み出す手段は作らない。
- `msg` と `title` はマークアップとして解釈しない。表示するときは、双方向制御などの見えない文字を無効にする。
- 通知や音の頻度は抑える。

### F1.3 現状

- `internal/osc/parser.go` の `parseOSC` は、OSC 7・133・9973・777・99・9 と色の問い合わせを扱う。7501 は捨てている。
- 色の問い合わせ（OSC 10〜12）には、`internal/session/session.go` の `handleEvents` → `replyColorQueries` が、デーモンから PTY へ直接応答している。7501 の問い合わせにも同じ形で答えられる。
- エージェントの状態は `internal/agentdetect` が決める。材料は、画面の下端（マニフェストのパターン）、出力量、OSC 9/99/777 の受信（`evaluate.go` の `recomputeLocked`）。`identity`（マニフェストの ID）が空なら、状態は常に `none` になる。
- 状態は `agent_state` フレーム（`internal/server/ws.go` の `agentStateMsg`）で、`agent`・`agent_state`・`agent_state_since`・`agent_state_signal`・`agent_state_detail` を送る。
- 通知は、`ws.go` の `onAgentSnapshot` → `attentionEvent` が、`blocked` への遷移と `working` → `idle`（`state.notify_on_idle` が有効なとき）で出す。`notifyarbiter` の 4 秒の first-wins で 1 回にまとめる。
- 通知の `notification.commands` による絞り込みはアプリ側（`Sources/Shell/Notifications.swift` の `commandAllowsNotification`）にある。

### F1.4 設計

**D1 パーサ**（`internal/osc/parser.go`、新規 `internal/osc/program_status.go`）

- `EventKind` に `EventProgramStatus`、`EventProgramStatusQuery`、`EventTerminalReset` を足す。
- `Event` に `Program *ProgramReport` を足す。
  ```go
  type ProgramReport struct {
      ID       string // "" はルート
      State    string // idle | working | done | blocked | error | clear
      Kind     string // permission | question | auth | ""
      Progress *int
      App      string
      Title    string // デコード済み
      Msg      string // デコード済み
  }
  ```
- `parseOSC` で、OSC 9 系より前に `7501;` を判定する。ペイロードがちょうど `7501;?` なら `EventProgramStatusQuery` にする。
- 検証は F1.2 の規則どおりにする。「報告ごと捨てる」と「その組だけ捨てる」を取り違えやすいので、規則ごとに表駆動テストを書く。
- `Parser.Feed` の内部バッファの上限（8192 バイト）は 4096 バイトのシーケンスを収められるので、変えない。
- RIS: `Feed` が OSC の外で `ESC c`（0x1B 0x63）を見つけたら、`EventTerminalReset` を出す。

**D2 問い合わせへの応答**（`internal/session/session.go`）

- `handleEvents` で `EventProgramStatusQuery` を受けたら、`replyColorQueries` と同じく PTY に応答を書く。
  ```
  ESC ] 7501 ; ? : states=idle,working,done,blocked,error : kinds=permission,question,auth ESC \
  ```
- デーモンは PTY の出力を読んだ時点で応答する。アプリ（libghostty-vt）の `CSI c` への応答は WebSocket を往復してから届くので、7501 の応答が必ず先に着く。この順序をテストで固定する。
- アプリは replay 中の端末の応答を捨てる（`TerminalController` の既存の動き）。7501 の応答はデーモンが返すので、この影響を受けない。
- 新しい設定 `state.program_status`（既定 `true`）が `false` か、`state.enabled` が `false` なら、応答せず、報告も捨てる。

**D3 レコードの保持**（新規 `internal/programstatus/`）

- セッションごとに `Store` を持つ。
- 操作:

  | 操作 | 呼ぶ場所 | 動き |
  |---|---|---|
  | `Apply(report)` | `EventProgramStatus` | 置き換え、または `clear` |
  | `OnPrompt()` | OSC 133 `A` | `working`・`blocked`・`idle` を消す。`done`・`error` は残す |
  | `OnCommandEnd()` | OSC 133 `D` | 同上 |
  | `OnExit()` | シェルの終了 | 同上 |
  | `OnReset()` | `EventTerminalReset` | 全部消す |

  `idle` も消すのは、エージェントを終えてシェルに戻ったあとに、古い `idle` が pill に残らないようにするため。
- あふれたら、最も長く更新されていないレコードを消す（上限 256）。
- `clear` は子孫も消す。子孫の判定は `id + "/"` の前方一致にする（`a/b` を消すときに `a/bc` を消さない）。
- 集約: タブに出す状態を 1 つに決める `Aggregate()` を作る。
  - ルートのレコードがあれば、それを使う。
  - 無ければ、優先度 `blocked` > `error` > `working` > `done` > `idle` の最も高いもの。同じ優先度なら、更新が新しいもの。
  - レコードが 1 つも無ければ nil。
- 表示用の `msg`・`title` から、双方向制御の文字（U+202A–202E、U+2066–2069 など）を取り除く。

**D4 状態検出への統合**（`internal/agentdetect`）

- `types.go`: `State` に `StateDone = "done"` と `StateError = "error"` を、`Signal` に `SignalProgram = "program"` を足す。
- `Detector` に、集約の結果 `program *programstatus.Aggregate`（無ければ nil）を持たせる。`Engine.OnProgramStatus(sessionID, agg)` で更新し、`recomputeLocked` を呼ぶ。
- `evaluate.go` の `recomputeLocked` で、`identity` が空かどうかを見る**前に**、`program` を確かめる。`program != nil` なら、画面・出力量・OSC 9 の判定をせずにそれを使う。
  - `state` は集約の状態、`signal` は `SignalProgram`
  - `detail` は、`blocked` なら `kind`、それ以外は空
  - `identity` が空でも `none` にしない。`Snapshot.AgentID` は、`identity` → `app` → `"program"` の順で最初の空でないもの
- `program` が nil に戻ったら、従来どおり画面からの推定に戻る。
- `internal/session/detect.go` の `observeEvent` に、`EventProgramStatus`・`EventTerminalReset` の分岐と、`EventPrompt`・`EventCmdEnd` から D3 の `OnPrompt`・`OnCommandEnd` を呼ぶ処理を足す。

**D5 フレームと通知**（`internal/server/ws.go`、`internal/session/manager.go`）

- `agentStateMsg` に次を足す。`session.Info`（`Manager.enrich`）にも同じものを足す（再接続した直後の `sessions` でも出すため）。
  - `agent_state_message`: `msg` のデコード結果。空なら出さない
  - `agent_state_progress`: `progress`。無ければ出さない
- `attentionEvent` に足す。

  | 遷移 | 種別（`kind`） | 本文 |
  |---|---|---|
  | `done` 以外 → `done` | `agent_done` | `msg`、無ければ「Done」 |
  | `error` 以外 → `error` | `agent_error` | `msg`、無ければ「Error」 |

  前の状態が `none` のとき（タブを開いた直後に古い完了を受けたときなど）は通知しない。
- 申告による状態は画面からの推定ではないので、`notify_on_idle` の対象外にする。新しく `state.notify_on_done`（既定 `true`、`agent_done` と `agent_error` に効く）を足す。`blocked` は今までどおり `notify_on_blocked` に従う。
- Claude Code の Stop フック（`tabghostty-daemon notify`）と 7501 の `done` が両方届いても、既存の 4 秒の dedupe で通知は 1 回になる。テストで確かめる。

**D6 アプリ（Swift）**

- `Frames.swift`: `SessionInfo` と `agent_state` の更新に `agentStateMessage: String?` と `agentStateProgress: Int?` を足す。
- `TabPresentation.swift`: `AgentPillModel` が `done` と `error` も作る。
  - `blocked` は `agentStateDetail`（`kind`）で文言を変える（許可待ち／質問／認証）
  - `progress` があれば pill に % を出す
  - `message` はツールチップに出す
- `Unread.swift` との関係: `done` のタブを選んだら、pill の見た目を `idle` と同じに戻す。レコードは消さず、デーモンにも何も送らない（表示だけの扱い）。
- `SessionStore.swift`・`Notifications.swift`: `notify` フレームの `kind` を `SessionEvent` まで運び、`agent_done`・`agent_error` の文面を作る。`notification.commands` の絞り込みは今のまま通す。
- `caps` に `program_status` が無いデーモンにつないでいるときは、何も変えない。

### F1.5 変更するファイル

| ファイル | 変更 |
|---|---|
| `daemon/internal/osc/parser.go` | `EventKind` の追加、`7501;` の判定、RIS の検出 |
| `daemon/internal/osc/program_status.go`（新規） | 報告の解析と検証 |
| `daemon/internal/programstatus/`（新規） | レコードの保持と集約 |
| `daemon/internal/session/session.go` | 問い合わせへの応答、`Store` の保持 |
| `daemon/internal/session/detect.go` | イベントの振り分け |
| `daemon/internal/agentdetect/types.go`、`evaluate.go`、`detector.go`、`engine.go` | 状態・Signal の追加、申告の優先 |
| `daemon/internal/server/ws.go` | フレームの項目、`attentionEvent` |
| `daemon/internal/session/manager.go` | `Info` の項目 |
| `daemon/internal/config/config.go` | `state.program_status`、`state.notify_on_done` |
| `Sources/DaemonClient/Frames.swift`、`SessionStore.swift`、`TabSettings.swift` | 項目、`kind` の受け渡し、設定 |
| `Sources/Shell/TabPresentation.swift`、`AgentStatePillView.swift`、`Notifications.swift` | 表示と通知 |
| `Sources/Shell/Settings/`（通知） | 「完了・失敗を通知する」の切り替え |
| `scripts/osc7501-probe.sh`（新規） | 動作確認用 |
| `daemon/UPSTREAM.md`、README | 記録と説明 |

### F1.6 テスト

- `internal/osc`: 仕様の不正例の表駆動テスト（壊れた組、未知のキー、`state` 無し、範囲外の `progress`、`id` の文法違反、base64 の失敗、制御文字、各上限の超過）。ST が BEL のときと `ESC \` のときの両方。
- `internal/programstatus`: 寿命（プロンプト、コマンドの終了、RIS）、子孫の `clear`（`a/b` と `a/bc` の区別）、256 件のあふれ、集約の優先度。
- `internal/agentdetect`: 申告があるとき画面のパターンが無視されること、申告が消えたら画面からの推定に戻ること、`identity` が空でも状態が出ること。
- `internal/session`: 問い合わせへの応答が PTY に書かれること（`replyColorQueries` のテストと同じ作り）。`state.program_status: false` で応答しないこと。
- `internal/server`: `agent_state` の新しい項目、`agent_done` の通知、Stop フックとの dedupe、`none` → `done` で通知しないこと。
- Swift: `AgentPillModel` の各状態、`done` を選んだあとの見た目、`kind` の受け渡し。
- `scripts/osc7501-probe.sh`（webtabinal の `osc9-notification-probe.sh` と同じ役割）: `working` → `blocked kind=permission` → `working progress=50` → `done` を 2 秒おきに出す。

### F1.7 実装の前に確かめること

- **Claude Code が Rex 以外の端末でも報告するか。** CHANGELOG には「対応する端末で表示できる」としか書かれていない。問い合わせの応答で判断しているのか、環境変数などで Rex を見分けているのかが分からない。
- 確かめ方: まず D1・D2 だけを入れ、問い合わせと報告の受信をデバッグログに出す。Tabghostty で Claude Code（2.1.326 以降）を起動し、ログを見る。
- 報告が来なければ、Claude Code では F1 の効果が出ない。それでも、プローブや今後対応するエージェントのために実装を残す価値はあるが、優先度は下げてよい。

### F1.8 完了条件

- プローブで、pill が working → blocked（許可待ち）→ working 50% → done と変わり、done で通知が 1 回だけ出る。
- Claude Code で、思考のために出力が止まっても `idle` に落ちない。`agent_state_signal` が `program` になっている。
- cursor-agent など申告しないエージェントの判定が変わらない（既存のフィクスチャのテストが通る）。
- 古いデーモン＋新しいアプリ、新しいデーモン＋古いアプリのどちらでも壊れない。

---

## F2. 会話を特定した再開

### F2.1 目的

今の復元は、`internal/restore/command.go` の組み込みコマンド（`claude --continue`、`codex resume --last`、`cursor-agent resume`）を打つ。戻るのは「そのディレクトリで最後に使った会話」なので、同じディレクトリで 2 本動かしていると、2 本目は入力行にコマンドを置くだけになる（`restore/plan.go` の `Autorun`）。

タブごとに、そのタブで動いていた会話の ID を使って再開する。

### F2.2 Rex のやり方（調査結果）

- Rex は 2 つの経路で再開コマンドを受け取る。プログラム自身が OSC 7577 で申告する経路と、Rex がエージェントに入れるフックが申告する経路である。
- **Claude Code は OSC 7577 を自分では出さない。** Rex の Claude Code の再開は、`rex skill setup` で入るフックがセッションを申告する方式である。自分で OSC 7577 を出すのは Pi（1.6.1 以降）など。Codex・OpenCode・Gemini CLI などは、ルールはあるが申告する仕組みが無いので、再開しない。
- 組み込みルールの形は、`claude --resume <uuid>`、`codex resume <uuid>`、`pi --session <uuid>` など。Claude Code の `--continue` は再開のときに落とし、`--model` や `--permission-mode` は残す。`--print` 付きで起動したものは再開しない。
- sudo の下で動くものは再開しない。シェル以外のプログラム（サンドボックスなど）に包まれて動くものも信頼しない。

Tabghostty も同じく、**フックの経路を主とし、OSC 7577 を汎用の予備**とする。

### F2.3 設計

**D1 再開レコード**（新規 `daemon/internal/resume/`）

```go
type Record struct {
    Argv       []string  // 例: ["claude", "--resume", "0f1c…"]
    Cwd        string    // 空ならセッションの cwd
    Source     string    // "hook:claude" | "osc7577"
    OwnerPID   int       // OSC 7577 のときだけ
    ReportedAt time.Time
}
```

- セッションごとに、最後に受理した 1 件を持つ。OSC 7577 の「所有者（pid）ごとの管理」は D3 の中で行い、タブの再開に使うのは最新の 1 件とする。
- 中身は `session.Info` に出さない（フラグに秘密が入りうるため）。`Info` には `resumable bool` だけを足す。
- 消すとき:
  - フックの経路: エージェントの `identity` が外れ、シェルのプロンプト（OSC 133 `A`）に戻ってから 1.5 秒後。猶予は、プロセスが終わる直前に届く報告を拾うため。
  - OSC 7577 の経路: D3 の規則による。
- デーモンを止めたときにレコードが消えないことを確かめる。`cmd/webtabinal/main.go` では、`recorder.Stop` が `mgr.Close` より先に走るよう defer を並べてあるので、セッションを閉じる前に最終スナップショットが取られる。この順序に依存するので、テストで固定する。

**D2 フックの経路（Claude Code）**

- 新しいサブコマンド `tabghostty-daemon resume-report --agent claude` を足す（`cmd/webtabinal/resume_report.go`）。
  - 標準入力の JSON（SessionStart フックの入力）から `session_id`・`cwd`・`source` を読む。
  - `session_id` が UUID の形でなければ、何もしない。
  - 送り先のセッションは `notify` と同じく `sessionFromEnv`（`TABGHOSTTY_SESSION_ID`。webtabinal の入れ子の扱いも同じ）で決める。
  - `PUT /api/sessions/{id}/resume` を呼ぶ。本文は次のとおり。
    ```json
    {"agent": "claude", "argv": ["claude", "--resume", "<session_id>"], "cwd": "<cwd>", "source": "hook:claude"}
    ```
  - どんな失敗でも終了コード 0 で終わる。タイムアウトは 2 秒（`notify` と同じ方針。フックがエージェントを止めないため）。
- SessionStart は `startup`・`resume`・`clear`・`compact` のすべてで発火させる（matcher は空）。`/clear` で会話 ID が変わるので、毎回送り直して上書きする。
- `cmd/webtabinal/hooks.go` の `hookSnippets()` で、`claude` の断片に SessionStart を足す。
  ```json
  {
    "hooks": {
      "SessionStart": [
        { "matcher": "", "hooks": [ { "type": "command", "command": "<bin> resume-report --agent claude" } ] }
      ],
      "Stop": [
        { "matcher": "", "hooks": [ { "type": "command", "command": "<bin> notify --title 'Claude Code'" } ] }
      ]
    }
  }
  ```
- API `PUT /api/sessions/{id}/resume`（`internal/server/api.go`）:
  - 本文を D4 の信頼ルールで検証し、通れば D1 のレコードを置き換えて 204 を返す。通らなければ 422 を返す（CLI は 0 で終わる）。
  - 存在しないセッションは 204 で受け流す（`handleSessionNotify` と同じ）。
  - `cwd` が空なら、セッションの cwd を使う。
- Codex・cursor-agent・agy は、会話 ID を外へ出す仕組みが見つかるまで、今の組み込みコマンドのままにする。見つかったら、同じ API に載せる。

**D3 OSC 7577 の経路（汎用）**

*仕様の要点*

- 書式は `ESC ] 7577 ; <body> ST`。`<body>` は `key=value` を `:` で区切り、最後のキーは必ず `mac`。値に使える文字は `[A-Za-z0-9_.,+/=-]`。
- 必須のキー: `pid`（正の整数）、`time`（Unix 時刻の秒）、`mac`（64 桁の小文字の 16 進）。
- 任意のキー: `argv`、`cwd`、`clear=1`、`need`。`argv` と `clear` は、どちらか一方だけ。
- `argv` と `cwd` は UTF-8 の標準 base64 で、制御文字を含んではならない。`argv` の要素は `,` で区切る。
- 受け付ける大きさは、全体で 2048 バイト以上、`argv` は 64 要素以上。
- 機能検出は、環境変数 `OSC7577_TOKEN` があるかどうかだけで行う（問い合わせは無い）。

*トークン*

- セッションを作るときに、`crypto/rand` で 32 バイトを作り、パディング無しの base64url（43 文字）にする。仕様の条件（`[A-Za-z0-9_-]`、22〜64 文字）を満たす。
- `session.go` の `shellEnv` で `OSC7577_TOKEN` として渡す。
- `dropForeignShellHooks` で、親の環境の `OSC7577_TOKEN` を落とす（Rex や別の端末の中からデーモンを起動したときの混線を防ぐ）。

*受理の手順*（順番を守る）

1. **文法**: 上の書式どおりか。パーサ（`internal/osc`）は `7577;` で始まるものを `EventProgramResume` として、本文をそのまま渡す。検証はセッション側で行う。
2. **MAC**: `SHA-256( <":mac=" より前の本文のバイト列> + ":" + <トークン> )` を小文字の 16 進にし、`crypto/subtle.ConstantTimeCompare` で比べる。HMAC ではない。トークンは末尾に置く。
3. **時刻**: デーモンの時計との差が 60 秒以内であること。同じ `pid` で、直前に受理した報告の `time` より古ければ捨てる。
4. 1〜3 を通った報告を、このあとの段で拒否したときは、その `pid` のレコードをすべて消す。
5. **所有者**: `pid` が、このセッションのシェルの子孫であることを確かめる（`agentdetect/process.go` の `psCommPPID` と同じく、`ps` で親をたどる）。
6. **中身**: `argv`・`cwd` を base64 デコードし、制御文字があれば拒否する。
7. **信頼ルール**: D4 に照らす。
8. `clear=1` なら、その `pid` のレコードを消す。

*そのほか*

- `need`: 作成時点で意味を確認できていない。確認できるまでは、`need` 付きの報告は記録せず、ログに残す。
- 所有者の終了: `pid` が消えたら、1.5 秒後にレコードを消す。`Manager` の `fallbackLoop` の周期で `kill(pid, 0)` を確かめる。
- デーモンが root で動いているときは、報告を受理しない。

**D4 信頼ルール**（`daemon/internal/resume/rules.go`）

再開のときに自動で実行するので、届いた `argv` をそのまま信じない。フックの経路も OSC 7577 の経路も、同じルールを通す。

- 組み込みのルール:

  | 名前 | 形 |
  |---|---|
  | `claude` | `claude --resume <uuid>` |
  | `codex` | `codex resume <uuid>` |
  | `pi` | `pi --session <uuid>` |

- 照合の規則:
  - `argv[0]` の basename が、ルールの先頭の語と一致する。
  - 残りが語単位で一致し、`<uuid>` の位置の値が UUID の形である。
  - ルールに無い引数があれば拒否する（フラグの引き継ぎは D6 で別に扱う）。
- 利用者が足すルール（`config.json` の `restore.trust`。設定画面には出さない）:
  ```json
  {
    "restore": {
      "trust": {
        "nvim": { "command": ["nvim", "-S", "<path>"], "dir": "~/src" }
      },
      "trust_disabled": ["codex"]
    }
  }
  ```
  - 置き換えの記号: `<uuid>` は UUID、`<path>` は存在するファイルの絶対パス、`<id>` は `[A-Za-z0-9_.-]{1,128}`。
  - `dir` があれば、再開する cwd がその下にあること。
  - `trust_disabled` に入れた名前は、組み込みでも使わない。

**D5 復元での使い方**（`internal/restore/`、`cmd/webtabinal/restore.go`）

- `Observed` と `Entry` に `Argv` と `ResumeSource` を足す（C2）。レコードは `session.Info` に出さないので、`observedFrom` は `Manager` の別の口（例 `Manager.ResumeRecord(id)`）から受け取る。
- `BuildPlan`:
  - `Argv` があり、今の信頼ルールも通るなら、それをコマンドにする。
  - 無ければ、従来の `ResolveCommand`（`restore.commands` の上書きを含む）。
- `Argv` を入力行の文字列にするとき、各要素を POSIX のシングルクォートで囲んで、空白でつなぐ（`'` は `'\''` にする）。
  - 仕様は「シェルのソースとして組み立てない」ことを求めている。Tabghostty はシェルの入力行に打ち込む方式なので、クォートで「1 要素が 1 引数」を保証することで代える。
  - 元の argv に戻るか（`sh -c 'printf "%s\n" "$@"' _ <組み立てた文字列>` の往復）をテストで確かめる。
- `Autorun` の重複の判定: `Argv` を持つ項目どうしは、`Argv` がまったく同じときだけ重複とみなす。会話 ID が違えば、同じディレクトリでもすべて自動で実行する。`Argv` を持たない項目は今までどおり。

**D6 フラグの引き継ぎ（任意。後回しでよい）**

- Rex は、`--model` や `--permission-mode` を再開のときにも残す。
- Tabghostty では、デーモンがフォアグラウンドの `claude` の argv を `sysctl(KERN_PROCARGS2)` で読み、許可リストにあるフラグだけを足す形にできる。
- 既定の許可リストは `--model`・`--permission-mode`・`--add-dir` くらいに絞る。`--dangerously-skip-permissions` は既定では引き継がず、`restore.keep_flags` に利用者が書いたときだけ引き継ぐ。

### F2.4 変更するファイル

| ファイル | 変更 |
|---|---|
| `daemon/internal/resume/`（新規） | レコード、OSC 7577 の検証、信頼ルール |
| `daemon/internal/osc/parser.go` | `7577;` の判定（`EventProgramResume`） |
| `daemon/internal/session/session.go` | トークンの生成と `shellEnv`、`dropForeignShellHooks`、レコードの保持 |
| `daemon/internal/session/manager.go` | `ResumeRecord`、`fallbackLoop` での所有者の確認 |
| `daemon/internal/server/api.go`、`server.go` | `PUT /api/sessions/{id}/resume` |
| `daemon/internal/restore/`（`snapshot.go`、`recorder.go`、`plan.go`） | C2、`Argv` の使い方、`Autorun` |
| `daemon/internal/config/config.go` | `restore.trust`、`restore.trust_disabled`、（D6 なら）`restore.keep_flags` |
| `daemon/cmd/webtabinal/resume_report.go`（新規）、`main.go`、`hooks.go`、`restore.go` | サブコマンド、フックの断片、復元 |
| README | フックの設定手順、`restore.trust` の説明 |

### F2.5 テスト

- **MAC**: 仕様の例と同じ組み立て（`pid=74877:time=1795543200:clear=1` に `:` とトークンを足す）で、Go の計算と `printf '%s' … | shasum -a 256` の結果が一致すること。
- 時刻の窓、`pid` ごとの単調性、後段での拒否で、その `pid` のレコードが消えること。
- 仕様のページにある `resume-wrap` に相当するシェルスクリプトをテスト用に置き、実際の PTY で報告が受理されること。
- `need` 付きの報告を記録しないこと。トークンの違う報告を捨てること。
- **フックの経路**: `resume-report` に SessionStart の JSON を流し込むと API が呼ばれること。`source: "clear"` で ID が置き換わること。デーモンが止まっているとき・セッションの外でも終了コードが 0 であること。
- **信頼ルール**: 組み込みの 3 つ、余分な引数の拒否、`trust_disabled`、`dir` の外の拒否。
- **復元**: 同じディレクトリに会話 ID の違う Claude Code のタブが 2 本あるとき、両方で `claude --resume <それぞれの ID>` が自動で実行されること。版 1 の `restore.json` からも復元できること。
- クォートの往復（空白、`'`、日本語を含む要素）。

### F2.6 完了条件

- フックの断片を入れた状態で、同じディレクトリで Claude Code を 2 本動かしてからデーモンを止めて起動し直すと、2 本ともそれぞれの会話に戻る。
- `/clear` したあとに止めると、`/clear` の後の会話に戻る。
- フックを入れていない環境では、今までどおり `claude --continue` で戻る。

---

## F3. すべてのタブの復元

### F3.1 目的

デーモンを新しくするには、デーモンを止める必要がある（README「更新の手順」）。止めると、エージェント以外のタブはすべて消える。

Rex は、サーバーを起動し直したあと、セッション・タブ・ラベル付きのペインを戻す。プログラムを再開できないペインでは、サーバーが止まったときの作業ディレクトリでシェルを開く。Tabghostty も同じにする。

### F3.2 現状

- `internal/restore/recorder.go` の `Entries` は、エージェントを検出していて再開コマンドが決まるタブだけを記録する。
- `cmd/webtabinal/restore.go` の `runRestore` は、タブが 1 つでもあれば復元しない。
- 復元したタブには、通知のミュートを引き継がない（README に記載あり）。

### F3.3 設計

- **記録**（`Entries`）:
  - すべてのタブを記録する。エージェントのタブは `Kind: "agent"`、それ以外は `Kind: "shell"`。
  - `Cwd` が空のタブと、終了したタブ（`state == "exited"`）は記録しない。
  - `NotificationsMuted` も記録する（C2）。`Observed` に項目を足し、`observedFrom` で埋める。
- **計画**（`BuildPlan`）:
  - `Kind: "shell"` の項目は、コマンド無しで `CreateRestored(cwd, memo)` するだけ。
  - 上限は種類ごとに数える。エージェントは今の `restore.max_sessions`（既定 8）、シェルは新しい `restore.max_shell_tabs`（既定 32）。順序は、記録した順のまま両方を混ぜる。
  - 新しい設定 `restore.shell_tabs`（既定 `true`）が `false` なら、シェルの項目を飛ばす（理由をログに出す）。
  - ディレクトリが消えていたら、シェルの項目もホームでは開かずに飛ばす（エージェントと同じ扱い）。
  - `restore.max_age_hours` は両方に効く。
- **作成**: `Manager.CreateRestored` に `notificationsMuted` を渡せるようにする。
- 「タブが 1 つでもあれば復元しない」は今のまま。
- **設定画面**（一般）: 「セッションの復元」の下に「シェルのタブも復元する」を足す。
- README の「デーモン再起動後の復元では引き継がない」の記述を直す。

### F3.4 スクロールバックの持ち越し（任意。F4 の後）

Rex は、サーバーを起動し直したあとスクロールバックを戻さない。ここは Tabghostty が上回れる。

- デーモンを止めるとき（`Recorder.Stop` が最終スナップショットを取るのと同じ時点）に、各タブの画面とスクロールバックを、libghostty のフォーマッタで VT のシーケンスとして書き出す。
  - 置き場所: `~/Library/Application Support/Tabghostty/restore-screens/<order>.vt`（0600）
  - 大きさ: 1 タブ 2 MiB まで。超えたら古い行から切る
  - F4 のスクロールバック付きの端末が前提
- 復元するときは、新しいセッションのシェルが出力を始める前に、その内容をリングバッファと画面モデルに流す。最後に区切りの行（薄い色で「── 12/08 10:00 のセッションから復元 ──」など）を出す。
  - `session.CreateOpts` に `Preamble []byte` を足し、`readLoop` を始める前に書き込む形にする。
- 端末の中身が平文でディスクに残るので、既定はオフにする（`restore.scrollback: false`）。使い終わったファイルは、復元のあとに消す。

### F3.5 変更するファイル

| ファイル | 変更 |
|---|---|
| `daemon/internal/restore/recorder.go`、`plan.go`、`snapshot.go` | すべてのタブの記録、種類ごとの上限 |
| `daemon/cmd/webtabinal/restore.go` | `observedFrom`、作成時のミュート |
| `daemon/internal/session/restore.go` | `CreateRestored` の引数 |
| `daemon/internal/config/config.go` | `restore.shell_tabs`、`restore.max_shell_tabs`、（F3.4 なら）`restore.scrollback` |
| `Sources/DaemonClient/TabSettings.swift`、`Sources/Shell/Settings/` | 設定の項目 |
| README | 復元の説明 |

### F3.6 テスト

- エージェントとシェルが混ざった記録が、記録した順に戻ること。
- 種類ごとの上限、`shell_tabs: false`、消えたディレクトリ、古すぎる記録。
- ミュートが戻ること。
- 版 1 のファイル（エージェントだけ）から戻せること（C2）。
- `pkill -f 'tabghostty-daemon serve'` → 起動で、シェルのタブも戻ること（手動確認）。

### F3.7 完了条件

- 「更新の手順」どおりにデーモンを新しくしても、タブの数・順序・メモ・作業ディレクトリ・ミュートが戻る。

---

## F4. Snapshot による attach（ADR 0001 の案 B）

### F4.1 目的

タブを開いたときと再接続したときに起きる、次の 2 つの問題をなくす。

- replay の先頭が、エスケープシーケンスや UTF-8 の途中から始まり、最初の行が崩れる。
- リングバッファより前に設定された状態（alternate screen、スクロール領域、モード、SGR、タイトルなど）が戻らない。全画面の UI（vim、Claude Code など）を開いたまま再接続すると表示が崩れる。

Rex は、サーバーが PTY の出力を解析して正となる状態を持ち、各クライアントが libghostty で描く。案 B は、これと同じ方向である。

### F4.2 ADR 0001 を見直す理由

ADR 0001（2026-11-09）は案 B を「今は採用しない」とし、見直す条件の 1 つ目に「Tabghostty が replay の経路を持たなくてよくなる」ことを挙げている。その後の `decouple-from-webtabinal`（2026-11-28）で、次のように変わった。

- Tabghostty がつなぐのは、同梱の `tabghostty-daemon` だけになった（`X-Tabghostty-Daemon: 1` で見分け、webtabinal のデーモンにはつながない）。
- 同梱のデーモンは `ghostty` タグでビルドしている。
- ブラウザ版の UI は同梱しない。

このため、不採用の理由 1（どのクライアントにも replay が残る）と、ブラウザ版との互換性の問題はほぼ無くなった。replay は、「`ghostty` タグ無しでビルドしたデーモン（`TABGHOSTTY_DAEMON` で差し替えたとき）」と「アプリとデーモンの版ずれ」のときの予備としてだけ残る。

理由 2〜4（転送量があまり減らない、デーモンのメモリが増える、Snapshot の形式が ABI の約束の外）は残る。メモリへの対策と、版の交渉を設計に入れる。

**最初の作業**として `docs/adr/0002-snapshot-attach.md` を書き、0001 を置き換える（状態: 採用）。上の理由と、D1〜D3 の判断を記録する。

### F4.3 設計

**D1 デーモンが持つ端末**（`internal/vtscreen/ghostty.go`）

- 各セッションに、利用者と同じスクロールバック（`scrollback_lines`、既定 10,000 行）を持つ libghostty の端末を持たせる。
- 作った直後に continuation の記録（`GHOSTTY_TERMINAL_OPT_CONTINUATION_MAX_BYTES`）を有効にする。これが無いと、シーケンスの途中でエンコードできない（ADR 0001「採用する場合の注意」）。
- 状態検出用の端末（今は `WithMaxScrollbackLines(0)`）とまとめるか、分けるか:
  - **まず 1 つにまとめる。** 検出は画面の下端の行しか読まないので、スクロールバックの有無は結果に影響しないはずである。エージェントのフィクスチャのテスト（`make screens` と `EngineParityTests`、`agentdetect` のテスト）がすべて通れば、まとめたままにする。
  - 通らなければ分ける。PTY の出力を 2 回解析することになるが、ADR の計測では 5 MiB で数 ms である。
- **メモリ**: 出力が 30 秒止まったセッションは、`ghostty_terminal_compress` で圧縮する（ADR の計測で 9.77 MB → 0.65 MB）。Go のバインディング（`go.mitchellh.com/libghostty`）に無ければ、`internal/vtscreen` に cgo の薄い関数を足す。
- 既定のビルド（純 Go、charmbracelet）では Snapshot を作らない。`caps` にも `snapshot:` を出さない。
- ADR によれば、Go のバインディングには `Terminal.Snapshot()` がある。実際のシグネチャを確かめてから使う。

**D2 一貫性**（いちばん間違えやすいところ）

Snapshot と、そのあとに送る live の出力の間に、抜けも重複もあってはならない。

- `Session.readLoop` は、チャンクごとに `Ring.Write` → イベントの処理 → `feedScreen` → `onOutput`（各クライアントへの送信）の順で処理する。
- `feedScreen` と `onOutput` の間で Snapshot を取ると、そのチャンクは Snapshot にも live にも入ってしまう。
- **対策**:
  - セッションに `feedMu` を作る。`readLoop` は、`feedScreen` から `onOutput` までを `feedMu` の中で行う。
  - attach の処理は、`feedMu` を取った中で (1) Snapshot をエンコードし、(2) そのクライアントを「attach 済み」にする。
  - こうすると、どのチャンクも「Snapshot に入り、live には出ない」か「Snapshot に入らず、live に出る」のどちらかになる。
- `feedMu` の中では、待つ処理をしない。今の `Hub.send` はキューに積むだけで、満杯なら切断する（`enqueue`）。この性質を保つ。エンコードは ADR 0001 の計測（Swift、release ビルド）で 5 MiB 相当 1.3 ms なので、`feedMu` を持ったまま行ってよい。Go のデーモンでも同じ程度か、実装したあとで計測して確かめる。
- 検証のため、セッションに出力の通し番号（チャンク単位）を持たせる。テストでは、Snapshot に含まれる最後の番号と、live で最初に届く番号が連続することを確かめる。

**D3 プロトコル**

- attach のメッセージに `"snapshot": "<libghostty-vt の版>"` を足す。Snapshot の形式は ABI の約束の外なので、**ライブラリの版が完全に一致するときだけ**使う。
- デーモンは、自分の `vtscreen.LibraryVersion()` と一致し、端末が使えるときだけ Snapshot を送る。それ以外は今の replay を送る。
- バイナリフレームに種類を足す（`internal/server/ws_binary.go`）。

  | 先頭のバイト | 意味 |
  |---|---|
  | `0x04` | Snapshot の途中のチャンク（続きがある） |
  | `0x05` | Snapshot の最後のチャンク |

  中身は Snapshot のバイト列を 1 MiB ずつ分けたもの。`wsMessageType` の判定範囲を `0x01`〜`0x05` に広げる（JSON は `{` で始まるので、ぶつからない）。
- Snapshot のあとは、attach の間にたまった出力を送り、live に移る（今の `flushAttachPending` を使う）。
- アプリがデコードに失敗したら、`snapshot` を付けずに attach し直す（＝replay）。そのセッションでは、以後 Snapshot を求めない。
- `caps` に `snapshot:<版>` を入れる（C1）。アプリは、自分の版と一致するときだけ attach に `snapshot` を付ける。
- `ws_binary.go` の先頭のコメントと、`openspec/specs/bundled-daemon/spec.md`・`openspec/specs/daemon-connection/spec.md` の「Binary output frames format」を更新する。

**D4 アプリ（Swift）**

- `Sources/TerminalCore/TerminalCore.swift`: 今は `ghostty_terminal_new` でしか端末を作れない。`ghostty_snapshot_decoder_decode` で作る初期化を足し、`GHOSTTY_SNAPSHOT_DECODER_OPT_COMPRESS_HISTORY` を付ける（ADR: 復元した直後のメモリを 9.77 MB から 0.65 MB に抑えられ、時間は 1 ms ほどしか増えない）。callback、スクロールバックの上限、Kitty Graphics の設定は、復元したあとで設定し直す。
- `Sources/TerminalCore/TerminalController.swift`:
  - `Phase` は `.replaying` のまま使う。受け取るものに `.snapshot([UInt8], done: Bool)` を足す。
  - Snapshot を受けている間は、replay と同じく、端末の応答とクリップボードへの書き込みを捨てる。
  - 最後のチャンクで端末を差し替え、live に移り、ビューのグリッドサイズで `resize` を送る（今の replay の完了時と同じ順序）。
- `Sources/DaemonClient/WSConnection.swift`、`SessionCoordinator.swift`: 新しいバイナリの種類を振り分ける。
- 検索（`TerminalSearch`）とリンクの検出が、Snapshot から作った端末でも同じに動くこと。

**D5 確かめること**

- Kitty Graphics の画像が Snapshot に入るか。入らなければ、制約として README に書く。
- Snapshot を作ったときの端末のサイズとビューのサイズが違うときの見え方。
- リングバッファは残す（予備の replay と、F5 の `capture` の予備のため）。

### F4.4 変更するファイル

| ファイル | 変更 |
|---|---|
| `docs/adr/0002-snapshot-attach.md`（新規） | 判断の記録 |
| `daemon/internal/vtscreen/ghostty.go`（ほか） | スクロールバック、continuation、Snapshot、圧縮 |
| `daemon/internal/session/session.go` | `feedMu`、通し番号、Snapshot の取得 |
| `daemon/internal/server/ws.go`、`ws_binary.go` | attach の交渉、新しいフレーム |
| `Sources/TerminalCore/TerminalCore.swift`、`TerminalController.swift` | Snapshot からの端末の作成、受信 |
| `Sources/DaemonClient/WSConnection.swift`、`SessionCoordinator.swift`、`Frames.swift` | フレームの振り分け、`caps` |
| `docs/performance.md` | メモリの計測 |
| README「既知の制約」 | replay の境界の記述を更新 |

### F4.5 テスト

- **一貫性**: 大量の出力を流しながら attach を繰り返し、アプリ側の最終画面がデーモンの端末と一致すること（`EngineParityTests` と同じ比べ方）。D2 の通し番号の連続。
- alternate screen の中、SGR の途中、UTF-8 の途中で attach しても崩れないこと（ADR の `snapshotRestoresAnUnfinishedSequence` の延長）。
- 版の不一致、デコードの失敗、`ghostty` タグ無しのデーモンで、replay に戻ること。
- 30 セッションでのデーモンのメモリ（圧縮あり・なし）を計測し、`docs/performance.md` に記録する。
- `make test-tsan` で、`feedMu` まわりの並行アクセスを確かめる。

### F4.6 完了条件

- vim や Claude Code の全画面の UI を開いたままアプリを起動し直しても、表示が崩れずに戻る。
- タブを開いたときの、最初の行の崩れが起きない。
- 古いデーモン（Snapshot 非対応）にも、今までどおりつながる。

---

## F5. 自動化 CLI とイベントストリーム

### F5.1 目的

エージェントやスクリプトから、ほかのタブを作る・入力を送る・画面を読む・終わるのを待つ。Rex の `rex new` / `run` / `send` / `capture` / `wait` / `events` と、`rex skill setup` に当たる。

使い方の例: Claude Code が別のタブで開発サーバーを起動し、ログを読んでエラーを確かめる。サブエージェントを、見えるタブで動かす。

### F5.2 コマンド（`tabghostty-daemon` のサブコマンド）

| コマンド | 動作 | 主なオプション |
|---|---|---|
| `ls` | タブの一覧 | `--json`、`-q`（ID だけ） |
| `new [-- CMD...]` | タブを作る。CMD があれば、プロンプトが出てから打って実行する | `-c DIR`、`--memo TEXT`、`--focus`、`--json`、`--wait`（CMD の終了を待ち、その終了コードを返す） |
| `send TARGET [TEXT]` | 入力を送る。TEXT が無ければ標準入力から読む | `--submit`（最後に Enter）、`--key KEY...`（`ctrl+c`、`enter`、`esc`、`tab`、`up` など） |
| `capture TARGET` | 画面とスクロールバックを出す | `--lines N`、`--scrollback`、`--format text\|vt`、`--trim` |
| `wait TARGET` | 条件を満たすまで待つ | `--until command-exit\|agent:idle\|agent:blocked\|agent:done\|exit`、`--timeout DUR`、`--json` |
| `events` | イベントを流し続ける | `--session TARGET`、`--json`（1 行 1 件の JSON） |
| `focus TARGET` | アプリでそのタブを選ぶ | — |

- **TARGET の解決**（上から順に試す）:
  1. `self`（`TABGHOSTTY_SESSION_ID`）
  2. 完全な ID
  3. ID の前方一致（一意のとき）
  4. メモ（大文字と小文字を区別しない。一意のとき）
  5. サイドバーの位置（1 始まりの数字）
- **終了コード**:

  | コード | 意味 |
  |---|---|
  | 0 | 成功 |
  | 1 | 失敗、タイムアウト |
  | 2 | 使い方の誤り |
  | 3 | 対象が見つからない、またはあいまい |
  | 4 | デーモンにつながらない |

  `wait --until command-exit` と `new --wait` は、コマンドの終了コードを返す（255 を超えたら 256 で割った余り）。
- **接続**: `notify` と同じく、`config.json` からポートとトークンを読む（`cmd/webtabinal/client.go` の `daemonClientFromConfig`）。
- `--key` の表は小さく保つ（制御文字、Enter、Esc、Tab、矢印、Home/End、PageUp/PageDown）。kitty keyboard protocol の符号化はしない。

### F5.3 追加する API

| メソッドとパス | 内容 |
|---|---|
| `POST /api/sessions`（拡張） | 本文に `command`（文字列）、`memo`、`focus` を足す。`command` は `Manager.SendWhenReady` で打つ |
| `POST /api/sessions/{id}/input` | `{"data": "<base64>"}` か `{"text": "…", "submit": true}`。終了したセッションには 409 |
| `GET /api/sessions/{id}/screen` | `lines`、`scrollback`、`format`。F4 の端末があればそこから作る。無ければ、リングバッファを一時的な `vtscreen` の端末に流して作る |
| `GET /api/events` | 1 行 1 件の JSON を流し続ける。`?session=ID` で絞る |
| `POST /api/sessions/{id}/focus` | アプリへ `{"t": "activate", "sid": …}` を流す |
| `GET /api/capabilities` | C1 |

- **イベントの種類**: `session_created`、`session_closed`、`state`（コマンドの開始・終了と終了コード）、`agent_state`、`notify`。中身は今の WebSocket のフレームと同じ形にし、通し番号 `seq` と時刻 `at` を足す。
- 作り方: `Hub` の broadcast（`broadcastSessions`、`broadcastState`、`broadcastAgentState`、`broadcastNotify` など）に、WebSocket のクライアントとは別の「イベントの購読者」を足す。購読者の送信キューがあふれたら、その購読を切る（`enqueue` と同じ方針）。
- `wait` は `GET /api/events?session=ID` を購読する。購読を始めた時点の状態を最初に 1 件流してもらい、すでに条件を満たしていれば、すぐに終わる。

### F5.4 新しいタブの選択

- CLI で作ったタブは、既定ではアプリの選択を動かさない（作業中のタブを奪わない）。`--focus` のときだけ `activate` フレームを送る。
- Swift: `Frames.swift` に `activate` を足し、`SessionStore.activate(_:)` を呼ぶ。今の `SessionStore` が、外から作られたタブを勝手に選ばないこと（`selectActiveAfterListChange` の規則）を確かめる。

### F5.5 安全

- 同じユーザーで動くプロセスは、今でも `config.json` のトークンで API を呼べる（`notify` と同じ信頼の範囲。`config.json` は 0600）。
- 入力を送れる API が増えるので、`automation.enabled`（既定 `true`）を足す。`false` のときは、`input`・`screen`・`events`・`command` 付きの作成を 403 にし、`caps` から `automation` を外す。
- 設定画面（一般）に「外部のプログラムからのタブの操作を許可する」を足す。

### F5.6 スキルの配布（Rex の `rex skill setup` に当たる）

- `tabghostty-daemon skill print`: Claude Code 用の `SKILL.md` を標準出力に出す。
  - 書く内容: 自分のタブは `self`。開発サーバーは `new --memo dev -- npm run dev` で別のタブに起動する。ログは `capture dev --lines 80` で読む。終わるのを待つには `wait`。ほかのタブへの入力は、利用者に頼まれたときだけにする。
  - コマンドの絶対パスは、`hooks print` と同じく埋め込む。
- `tabghostty-daemon skill install`: `~/.claude/skills/tabghostty/SKILL.md` だけを書く。すでにあれば、`--force` が無い限り上書きしない。ほかの設定ファイルには触れない（`hooks print` と同じ方針）。

### F5.7 変更するファイル

| ファイル | 変更 |
|---|---|
| `daemon/cmd/webtabinal/`（`ls.go`、`new.go`、`send.go`、`capture.go`、`wait.go`、`events.go`、`skill.go` などを新規、`main.go`） | サブコマンド |
| `daemon/internal/server/api.go`、`server.go`、`ws.go`（新規 `events.go`） | API、イベントの購読者 |
| `daemon/internal/session/manager.go` | 作成時のコマンド、入力 |
| `daemon/internal/config/config.go` | `automation.enabled` |
| `Sources/DaemonClient/Frames.swift`、`SessionStore.swift` | `activate` |
| `Sources/Shell/Settings/` | 設定の項目 |
| README | CLI の説明 |

### F5.8 テスト

- TARGET の解決（前方一致があいまいなとき 3 を返す、メモの一致、位置の数字）。
- `wait` の各条件、すでに満たしているとき、タイムアウト、コマンドの終了コードの受け渡し。
- `events` の購読者があふれたとき、ほかのクライアントに影響しないこと。
- `automation.enabled: false` で 403 になること。
- `capture` が、F4 の端末があるときと無いとき（リングバッファから）の両方で、同じ見た目のテキストを返すこと。
- `skill install` が既存のファイルを上書きしないこと。

### F5.9 完了条件

- スキルを入れた Claude Code に「別のタブで `npm run dev` を起動して、起動ログにエラーが無いか確かめて」と頼むと、タブを作り、`capture` でログを読んで答える。そのとき、アプリの選択中のタブは変わらない。
- `tabghostty-daemon new --wait -- make test` が、`make test` の終了コードで終わる。

---

## F6. 対応待ちタブへのジャンプ

### F6.1 目的

タブが多いとき、入力を待っているタブにすぐ移る。Rex の Activity ポップオーバー（Command-.）に当たる。

### F6.2 設計（Swift だけ）

**並べる規則**（新規 `Sources/Shell/Attention.swift`。純粋な関数にしてテストする）

1. `blocked`（`agent_state_since` が古い順）
2. `error`
3. `done` で未読
4. 未読のドットがあるタブ（コマンドの完了など）
5. `working`

`idle`・`none` のタブは出さない。F1 が無いデーモンでは、3 と 2 は空になる。

**ポップオーバー**（新規 `Sources/Shell/AttentionPopover.swift`）

- 各行: 位置の番号、メモか cwd、エージェント名、状態、F1 の `message`、経過時間。
- 操作: ↑↓ と Enter、または数字キーで移る。Esc で閉じる。
- 対象が無ければ「対応待ちのタブはありません」と出す。

**ショートカット**

- 表示メニューに「対応待ちのタブ…」（Command-.）を足す（`Sources/TabghosttyApp/AppDelegate.swift`）。
  - Command-. は、macOS では `cancelOperation:` に結び付いている。`TerminalView` がこれを端末へ送っていないか、メニューより先に受け取っていないかを確かめる。ぶつかるなら、別のキー（Command-Shift-A など）にする。
- Control-J のコードに `attention`（既定のキー `a`）を足す。押すと、規則の先頭のタブへ移る（ポップオーバーは開かない）。
  - `KeyBindingsConfig`（デーモンの `config.go`）と Swift の `KeyBindings` に `attention` を足す。
  - `Keymap.swift` の検証（重複、予約されたキー）と `ChordController.swift` の振り分けに入れる。
  - 設定画面（キーボード）に項目を足す。
- 任意: Dock のアイコンのメニューに、`blocked` のタブを並べる。

### F6.3 テスト

- 並べる規則の表駆動テスト（未読と `done` の組み合わせ、`since` の順序、F1 が無いとき）。
- ポップオーバーのキー操作、空のとき。
- Control-J → `a` の振り分けと、キーの重複の検証。

### F6.4 完了条件

- タブが 10 本以上あっても、Command-.（または代わりのキー）から 2 打鍵以内で、入力を待っているタブに移れる。

---

## F7. 閉じたタブを戻す

### F7.1 目的

誤って閉じたタブを戻す。Rex は、閉じたタブやペインを戻せる（Undo Close）。

### F7.2 設計（2 段構え）

1. **猶予**（デーモン）: タブを閉じても、`undo_close.grace_seconds`（既定 10 秒、`0` で無効）の間は PTY を閉じずに隠しておく。この間に戻せば、プロセスも画面もそのまま戻る。
2. **最近閉じたタブ**（デーモン）: 猶予を過ぎたタブは本当に閉じる。cwd・メモ・順序・エージェント・F2 の再開レコードを、最大 10 件まで覚えておく（メモリの中だけ。ディスクには書かない）。戻すときは新しいタブを作り、F2 のレコードがあれば自動で再開する。無ければ、組み込みのコマンドを入力行に置くだけにする（実行しない。別の会話を開くおそれがあるため）。

**隠したセッションの扱い**

- `List` と `sessions` フレームから外す。
- 出力は、リングバッファと画面モデルに流し続ける（戻したとき、隠れていた間の出力も見える）。
- 通知は出さない。状態の検出は続ける。
- 記録係（`Recorder`）は記録しない。
- 猶予の間にシェルが終わったら、2 段目に移す。

**対象**

- 利用者が閉じたタブだけ。自動で閉じたタブ（`close_tab_on_clean_exit`）は対象外。
- 終了済みのタブを閉じたときは、2 段目だけ。
- `confirm_close_running` の確認は今のまま（確認してから隠す）。

**API**

| メソッドとパス | 内容 |
|---|---|
| `DELETE /api/sessions/{id}` | 隠す動きに変わる（応答は今と同じ） |
| `POST /api/sessions/reopen-closed` | 最新の 1 件を戻し、`SessionInfo` を返す。猶予の間なら同じ ID |
| `GET /api/sessions/closed` | 戻せるタブの一覧 |

**副作用**

- 開発サーバーを止めるつもりで閉じても、猶予の間はポートを使い続ける。README に書く。気になる人は `grace_seconds: 0` にする。

**アプリ（Swift）**

- ファイルメニューに「閉じたタブを開く」（Command-Shift-T）を足す。戻したタブを選ぶ。
- `caps` に `undo_close` が無いデーモンでは、項目を無効にする。
- 最後のタブを閉じるとアプリが終わる（`quit_when_no_tabs`）。そのあとアプリを起動し直したときに、猶予の中のタブがあれば自動で戻すかどうかは、ここでは決めない（戻さないを既定とし、メニューから戻せるようにする）。

### F7.3 変更するファイル

| ファイル | 変更 |
|---|---|
| `daemon/internal/session/manager.go` | 隠す・戻す・最近閉じたタブ、猶予のタイマー |
| `daemon/internal/server/api.go`、`server.go`、`ws.go` | API、隠したセッションへの通知の抑止 |
| `daemon/cmd/webtabinal/restore.go` | 隠したセッションを記録しない |
| `daemon/internal/config/config.go` | `undo_close.grace_seconds` |
| `Sources/DaemonClient/RESTClient.swift`、`Sources/Shell/TabShellController.swift`、`Sources/TabghosttyApp/AppDelegate.swift` | メニューと呼び出し |

### F7.4 テスト

- 猶予の中で戻すと、同じ ID・同じ PTY で、隠れていた間の出力も見えること。
- 猶予を過ぎると、プロセスに SIGHUP が届き、2 段目に移ること。
- 2 段目から戻すと、F2 のレコードがあれば自動で再開し、無ければコマンドを置くだけになること。
- 隠したセッションで通知が出ないこと、記録されないこと。
- `grace_seconds: 0` で、今までどおりすぐ閉じること。

### F7.5 完了条件

- Claude Code のタブを誤って閉じても、Command-Shift-T で、10 秒以内なら作業中のまま、それ以降でも同じ会話に戻せる。

---

## 付録 A. Rex との対応

| Rex | この指示書 |
|---|---|
| Program Status Protocol（OSC 7501） | F1 |
| Program Resume Protocol（OSC 7577）、再開ルール、`rex skill setup` のフック | F2 |
| サーバーを起動し直したあとのセッションの復元 | F3（スクロールバックの持ち越しは F3.4。Rex には無い） |
| サーバーが状態を持ち、クライアントが libghostty で描く | F4 |
| `rex new` / `run` / `send` / `capture` / `wait` / `events`、エージェントのスキル | F5 |
| Activity ポップオーバー | F6 |
| Undo Close | F7 |
| ペイン分割、Lua の設定、リモート接続、iOS、Windows / Linux | 対象外 |

## 付録 B. 参照

- Rex Program Status Protocol: https://www.superlogical.com/rex/docs/build/program-status
- Rex Program Resume Protocol: https://www.superlogical.com/rex/docs/build/program-resume
- Rex のセッション復元: https://www.superlogical.com/rex/docs/features/session-restore
- Rex の再開ルール: https://www.superlogical.com/rex/docs/customize/resume-rules
- Rex の CLI リファレンス: https://www.superlogical.com/rex/docs/reference/cli
- Claude Code の CHANGELOG: https://github.com/anthropics/claude-code/blob/main/CHANGELOG.md（2.1.295 と 2.1.326 の項）
- Tabghostty の関連文書: `SPEC.md`、`docs/adr/0001-snapshot-replay.md`、`daemon/UPSTREAM.md`、`openspec/specs/`
