# Proposal: Program Status（OSC 7501）を受け取り、エージェントの申告を状態に使う

## Why

今のエージェントの状態は、画面の下端・出力量・OSC 9/99/777 からの推定だけで決まる。そのため、思考のために出力が止まっただけで `idle` に落ちる誤判定があり、`blocked` になっても何を待っているのか（許可・質問・認証）が分からない。Claude Code は 2.1.295 で、プログラムが自分の状態を端末に申告する Program Status Protocol（OSC 7501、Rex Rev 0.4）に対応し、2.1.326 ではバックグラウンドのコマンドやモニターを待つ間も `working` と申告する。この申告を受け取れば、申告するエージェントについては推定より正確な状態を出せる。画面からの推定は、申告しないエージェント（cursor-agent、agy、古い Claude Code）のために残す。

## What Changes

- **デーモンが OSC 7501 を受け取る**
  - 報告 `ESC ] 7501 ; <pairs> ST` を、仕様の規則（組だけ捨てる／報告ごと捨てる、各上限）どおりに検証して受け取る。
  - 機能検出の問い合わせ `ESC ] 7501 ; ? ST` に、デーモンが PTY へ直接答える（`states=idle,working,done,blocked,error`、`kinds=permission,question,auth`）。
  - セッションごとにレコードを持ち、置き換え・`clear`（子孫も）・寿命（プロンプト、コマンドの終了、シェルの終了、RIS）・あふれ（256 件）を扱い、タブに出す状態を 1 つに集約する。
  - 表示に使う `msg`・`title` から、双方向制御などの見えない文字を取り除く。
- **申告を画面からの推定より優先する**
  - 集約した申告があれば、その状態を `agent_state` にし、`agent_state_signal` を `program` にする。新しい状態 `done` と `error` を足す。
  - 申告があれば、マニフェストでエージェントを特定できないセッションでも状態を出す（エージェント ID は、特定したもの → `app` → `program` の順）。
  - 申告が消えたら、従来の推定に戻る。
- **フレームと通知**
  - `agent_state` フレームと `sessions` の各セッションに `agent_state_message`（`msg`）と `agent_state_progress`（`progress`）を足す。
  - `done` と `error` への遷移で `notify` フレーム（種別 `agent_done` / `agent_error`）を送る。新しい設定 `state.notify_on_done`（既定 `true`）で切り替える。Stop フックの通知とは、既存の 4 秒の重複排除で 1 回にまとめる。
  - 新しい設定 `state.program_status`（既定 `true`）が `false` なら、問い合わせに答えず、報告も捨てる。
  - `hello` フレームと `GET /api/capabilities` の `caps` に、`state.enabled` と `state.program_status` が両方 `true` の間だけ `program_status` を載せる（`add-capabilities-handshake` の土台を使う）。設定の変更で載せる・外すが変わったら、`hello` を送り直す。
- **アプリ（Swift）**
  - pill が `done` と `error` も出す。`blocked` は申告の種類で文言を変え（許可待ち／質問／認証）、`progress` があれば % を出し、`message` をツールチップに出す。選んだ後の `done` は `idle` と同じ見た目にする。
  - `notify` フレームの `kind` を通知の処理まで運び、`agent_done` / `agent_error` の通知の文面を作る。
  - 設定画面の「通知」に「完了・失敗を通知する」（`state.notify_on_done`）を足す。デーモンが `program_status` を宣言しているときだけ出す。
- **動作確認用のプローブ** `scripts/osc7501-probe.sh` を足す。

利用者から見た変更: Claude Code（2.1.326 以降）などの申告するプログラムのタブで、pill が考え中に `idle` へ落ちなくなり、`done` / `error` と、待っている内容（許可待ち・質問・認証）と進み具合が出る。完了・失敗の通知が出る（設定で止められる）。申告しないエージェントの判定は変わらない。

実装の前に確かめること: Claude Code が Rex 以外の端末にも報告を送るかは分かっていない。最初に、パーサと問い合わせへの応答だけを入れてデバッグログで確かめる（tasks の 1）。送られなければ優先度を下げるが、プローブや今後のプログラムのために実装は残す。

## Capabilities

### New Capabilities

- `program-status`: OSC 7501 の報告と問い合わせの解析・検証・上限、問い合わせへの応答、セッションごとのレコード（寿命・`clear`・あふれ・集約）、表示用テキストの無害化、`state.program_status` と `state.notify_on_done`、`done` / `error` の通知、`program_status` の機能の宣言（設定で外すときの `hello` の送り直しを含む）。

### Modified Capabilities

- `agent-state-detection`: 申告が画面からの推定より優先されること、状態 `done` / `error` とシグナル `program`、申告があるときのエージェント ID、申告が消えたら推定に戻ること、申告の中身だけが変わっても `agent_state` を送ること（すべて ADDED。agy の要件には触れない）。
- `tab-sidebar`:「Agent state pill」を変える（`done` / `error` の pill、`blocked` の文言、% の表示、ツールチップ、選んだ後の `done` の見た目、未知の状態では pill を出さない）。
- `notifications`:「Notification content」を変える（`agent_done` / `agent_error` の文面）。
- `settings-window`: 「完了・失敗を通知する」の切り替えを足す（ADDED。`program_status` を宣言するデーモンのときだけ出す）。
- `daemon-connection`: `agent_state_message` と `agent_state_progress` の受け取りを足す（ADDED）。

## Impact

- デーモン（`daemon/`）
  - `internal/osc/parser.go`、新規 `internal/osc/program_status.go`
  - 新規 `internal/programstatus/`
  - `internal/session/session.go`、`detect.go`、`manager.go`
  - `internal/agentdetect/types.go`、`evaluate.go`、`detector.go`、`engine.go`
  - `internal/server/ws.go`（`agentStateMsg`、`attentionEvent`、設定の変更での `hello` の送り直し）、`internal/server/capabilities.go`（`add-capabilities-handshake` が作る一覧に `program_status` を足す）
  - `internal/config/config.go`（`state.program_status`、`state.notify_on_done`）
  - `daemon/UPSTREAM.md`
- アプリ
  - `Sources/DaemonClient/Frames.swift`、`SessionStore.swift`、`TabSettings.swift`、`ConfigStore.swift`
  - `Sources/Shell/TabPresentation.swift`、`AgentStatePillView.swift`、`Notifications.swift`、`SidebarViewController.swift`、`Settings/NotificationsPane.swift`
- そのほか: 新規 `scripts/osc7501-probe.sh`、README
- フレームの互換性: 追加するのは、新しいフィールドと新しい状態値・通知の種別だけで、既存のフィールドの意味は変えない。古いアプリは未知のフィールドを無視し、`done` / `error` では pill を出さない。古いデーモンは `hello` を送らず `program_status` を宣言しないので、新しいアプリは何も変えない（「完了・失敗を通知する」も出さない）。
- 依存: `add-capabilities-handshake`（`hello` フレームと `caps`）。**archive after add-capabilities-handshake**。
- 共有する要件: `tab-sidebar`「Agent state pill」と `notifications`「Notification content」は MODIFIED で全文を写している。ほかの change（`add-attention-switcher` など）も同じ要件に触れることがあるので、archive の直前に、最新の main の spec に合わせて delta を当て直す。`daemon-connection`「Session list synchronization」は `add-capabilities-handshake` と `add-automation-cli` も触れるので、この change では変えずに ADDED で足す。
- 移行は不要。設定のキーは、無ければ既定値（どちらも `true`）になる。
