# Design

## Context

動機は proposal.md「Why」を参照。要件は specs の bundled-daemon「Capabilities announcement」と daemon-connection「Capabilities handshake」。

今のコードで、この change の前提になること:

- デーモン（`daemon/internal/server/ws.go`）の `HandleWS` は、接続の直後に `syncing = true` のまま `sendNow` で `sessions` と各セッションの `state` を積み、`finishClientSync` で、同期の間に保留した放送のフレーム（`deferred`）を流す。クライアントからのメッセージを読むループは、その後に始まる。`sendNow` で `sessions` より前に積んだフレームは、必ず接続で最初のフレームになる。
- REST のルートは `server.go` の `routes` にある。`/api` で始まるパスは、ミドルウェアが Bearer トークン（または Cookie）を確かめる。登録の無いパスは `/` のハンドラ（`static.Handler()`）に落ち、拡張子の無いパスはプレースホルダのページを `200`（HTML）で返す。つまり、今のデーモンに `GET /api/capabilities` を送ると、`200` の HTML が返る。
- アプリ（`Sources/DaemonClient/`）では、`WSConnection` が接続ごとに `.connected` を知らせてから受信ループに入り、`.unknown` のフレームは捨てる。`SessionCoordinator.route` は、`sessions` / `state` / `agent_state` / `notify` を MainActor の `apply` で `SessionStore` に反映する。`.connected` の処理は、その接続の最初のフレームより先に終わる。

## Goals / Non-Goals

**Goals:**

- `caps` を、デーモンの 1 か所で作り、WebSocket と REST で同じものを返す。
- 後の change が、値を 1 つ足すだけで済む形にする（「Capabilities announcement」「Capabilities handshake」の要件を書き換えずに済む）。
- 版ずれのどの組み合わせでも、今の動きを変えない。

**Non-Goals:**

- `caps` の値そのもの（`program_status`、`snapshot:…`、`automation`、`undo_close`）の実装。それぞれの change で行う。
- アプリが REST の `GET /api/capabilities` を使うこと。アプリは `hello` だけを使う。
- 接続の途中で `caps` が変わったときに、デーモンが `hello` を送り直すこと（D2）。
- CLI（`tabghostty-daemon` のサブコマンド）から `GET /api/capabilities` を使うこと。最初に使うのは `add-automation-cli`。

## Decisions

### D1. `sessions` に混ぜず、別の `hello` フレームにする

- `HandleWS` の初期同期で、`sessions` を積む前に `sendNow(c, {"t":"hello","caps":…})` を積む。`syncing` の仕組みにより、同期の間の放送（`agent_state` など）は `hello` と `sessions` の後に流れる。
- 代わりの案: `sessions` フレームに `caps` の項目を足す → `sessions` は一覧が変わるたびに全クライアントへ送り直すので、接続ごとの情報が混ざる。また、`sessions` は 3 つの change（この change、`add-program-status`、`add-automation-cli`）が触る要件に関わる。採らない。
- 代わりの案: 接続の後にアプリが REST で取りに行く → 取得と `sessions` の到着の順序が決まらず、attach の判断（`snapshot-attach`）に間に合わないことがある。採らない。

### D2. デーモンは `caps` を接続のたびと REST の要求のたびに作る。`hello` は接続ごとに 1 回だけ送る

- `caps` は、ビルド（`ghostty` タグの有無）と、そのときの設定（例: 後の `automation.enabled`）で決まる。保存せず、必要なときに作る。
- この change のデーモンは、`hello` を接続の最初に 1 回だけ送る。設定を変えても送り直さない。
- アプリ側の要件は、同じ接続で `hello` が何度来ても、そのたびに置き換えると定めている。後の change が、設定の変更のときに `hello` を送り直すことにしても、アプリ側の要件を変えずに済む（**前提**。指示書は送り直しに触れていない）。

### D3. 値の一覧は `daemon/internal/server/capabilities.go`（新規）の 1 か所で作る

- `Hub` のメソッド（例: `capabilities() []string`）にする。`Hub` は `manager` と `cfg` を持つので、後の change がビルドや設定で値を出し分けられる。REST のハンドラは `s.hub` から呼ぶ。
- 値ごとに「値の文字列」と「今出すかどうかを決める条件」を、ファイルの中の一覧に並べる。この change では一覧は空である。
- 返す配列は、重複を除いて昇順に並べる。空のときも `nil` ではなく空の配列にする（JSON で `[]` になる）。並べるのはテストと記録を安定させるためで、順序に意味は無い（spec）。
- 代わりの案: 各パッケージの `init()` で登録する → 値がどこで足されるか追いにくく、`UPSTREAM.md` の表と対応させにくい。採らない。

### D4. 値の形と、予定している値（登録簿）

- 形は spec のとおり、`<name>` または `<name>:<version>`。`<name>` は英小文字・数字・`_`。版の比較は文字列の完全一致で行う（`snapshot-attach` は libghostty-vt の版が完全に一致するときだけ使う）。
- 予定している値（**前提**。この change では出さない。定義と出す条件は、それぞれの change の spec に書く）:

  | 値 | 意味 | change | 出す条件（指示書から分かる範囲） |
  |---|---|---|---|
  | `program_status` | OSC 7501 を受けて `agent_state` に反映する | `add-program-status` | 指示書に記述なし。`state.program_status` / `state.enabled` で出し分けるかは、その change で決める |
  | `snapshot:<libghostty-vt の版>` | attach で Snapshot を送れる | `snapshot-attach` | `ghostty` タグのビルドだけ（既定の純 Go のビルドでは出さない） |
  | `automation` | 自動化 API が有効 | `add-automation-cli` | `automation.enabled` が `true` のとき |
  | `undo_close` | 閉じたタブを戻せる | `add-undo-close-tab` | 指示書に記述なし。`undo_close.grace_seconds: 0` でも「最近閉じたタブ」から戻せるので常に出す案が自然だが、その change で決める |

- 後の change が値を足す手順:
  1. `capabilities.go` の一覧に、値と条件を 1 行足す。
  2. 自分の capability の spec に、値の意味と、値が無いときのアプリの動き（従来どおり）を ADDED の要件として書く。「Capabilities announcement」「Capabilities handshake」は MODIFIED にしない。
  3. 値が出る条件と出ない条件のテストを足す（D7 の形の検査は自動で効く）。
  4. アプリ側は `SessionStore.capabilities` で値を確かめる。

### D5. アプリは `SessionStore` に `caps` を持ち、`SessionCoordinator` が接続の切れ目で空に戻す

- `Frames.swift`: `ServerFrame` に `hello(caps: Set<String>)` を足す。
  - `caps` が無ければ空の集合にする（`decodeIfPresent`）。
  - `caps` が文字列の配列でなければ、今の「形の合わないフレーム」と同じく `.unknown(type: "hello")` にしてログに残す。`WSConnection` が捨てるので、接続は切れず、`caps` も変わらない。
  - 知らない値もそのまま集合に入れる。機能は自分の値だけを見るので、知らない値は何も有効にしない。
- `SessionStore`: `public private(set) var capabilities: Set<String>` を持ち、`apply(.hello)` で置き換える。接続の切れ目のための `resetCapabilities()` を足す。値が変わったときは `onChange` を呼ぶ（メニューの有効・無効などを更新できるように。**前提**）。
- `SessionCoordinator`:
  - `route` で `.hello` を `sessions` などと同じ MainActor の `apply` に渡す。
  - `.connected` と `.disconnected` の処理で `store.resetCapabilities()` を呼ぶ。`WSConnection` は `.connected` を知らせ終えてから受信を始めるので、空に戻すのは、その接続の `hello` より必ず先になる。
- 代わりの案: `SessionCoordinator` に持つ → UI は `SessionStore` の `onChange` で更新しているので、別の通知が要る。採らない。
- 代わりの案: `WSConnection`（actor）に持つ → UI から読むのに `await` が要る。採らない。
- 指示書は「`hello` より先に `sessions` を受け取ったら `caps` は空」としている。この設計では、接続の始まりで空にし、`hello` が来たときだけ値を入れるので、`hello` の無い古いデーモンでは、`sessions` の時点でも以後も空のままになる。`sessions` を受け取ったことを特別に扱う処理は要らない。

### D6. 版ずれ

| アプリ | デーモン | 動き |
|---|---|---|
| 新 | 新 | `hello` の値で、後の change の機能を使う |
| 新 | 旧 | `hello` が来ないので `caps` は空。後の change の機能は使わない |
| 旧 | 新 | `hello` は未知のフレームとして捨てられる（今の `ServerFrame.decode` は `.unknown` を返し、`WSConnection` が捨てる）。`sessions` 以降は今と同じ |
| CLI（後の change） | 旧 | `GET /api/capabilities` は `200` の HTML（プレースホルダ）になる。`200` かつ JSON で `caps` が配列のときだけ値を使い、それ以外は空として扱う（**前提**。`add-automation-cli` で守る） |

### D7. テスト

- Go（`daemon/internal/server/`）
  - `hello` が最初のフレーム: `httptest` で `HandleWS` につなぎ（`ws_binary_test.go` と同じ形）、最初のメッセージが `{"t":"hello","caps":[]}`、次が `sessions` であること。セッションがあるときは、その後に `state` が続くこと。
  - 同期の間に保留した放送が、`hello` と `sessions` の後に来ること（`TestInitialSessionsPrecedeDeferredAgentState` と同じ形）。
  - `GET /api/capabilities`: トークン付きで `200`、`application/json`、`{"caps":[]}`。トークン無しで `401`（`X-Tabghostty-Daemon: 1` 付き）。`hello` の `caps` と同じであること。
  - 値の形: `capabilities()` の結果が `nil` でなく、重複が無く、昇順で、各値が `^[a-z0-9_]+(:\S+)?$` に合うこと。今は空なので自明に通るが、後の change が値を足したときに効く。
- Swift（`Tests/DaemonClientTests/`）
  - `Frames`: `hello` の値、`caps` が無いとき（空）、`caps` が配列でないとき（`.unknown`）。
  - `SessionStore`: `hello` の無いまま `sessions` を反映すると `capabilities` が空。`hello` → `sessions` で値が入る。`resetCapabilities()` で空に戻る。
  - `SessionCoordinator`（`MockDaemon`）: 最初の接続で `hello` を送り、再接続では送らないモックで、再接続の後に `capabilities` が空になること。
  - `WSConnection`: `hello` を含むフレームの列で接続が切れないこと（既存の `unknownFramesAreIgnoredWithoutDisconnecting` と同じ形）。

### D8. 同梱のデーモンの作法（指示書 §1.1）

- `capabilities.go` と `capabilities_test.go` の先頭に、`ws_binary.go` と同じく `// Tabghostty:` で始まるコメントで、出どころ（この change と spec の要件名）と、対応する `ws.go`・`server.go` の変更を書く。
- `daemon/UPSTREAM.md`「Tabghostty で加えた変更」:
  - 「追加したファイル」に `internal/server/capabilities.go`、`capabilities_test.go` を足す。
  - 「変更したファイル」の `internal/server/ws.go` の行に「初期同期で `sessions` より前に `hello` を送る」を、`internal/server/server.go` の行に「`GET /api/capabilities` のルート」を足す。
- モジュールのパスと `cmd/webtabinal/` の構成は変えない。設定のキーは足さない。

## Risks / Trade-offs

- [後の change が、機能を無効にしたときに値を外し忘れる] → D4 の手順 3 で、出ない条件のテストを各 change に求める。
- [接続の途中で設定を変えても、アプリの `caps` は変わらない] → この change では値が無いので影響は無い。値が設定で変わる `add-automation-cli` で、`hello` を送り直すか、次の接続まで待つかを決める（アプリ側は送り直しに対応済み。D2）。
- [複数の change が並行して `capabilities.go` の一覧に行を足す] → 1 行ずつの追加なので、衝突しても解消は容易。
- [古いデーモンが `GET /api/capabilities` に `200` の HTML を返す] → D6 のとおり、利用者（CLI）は応答の形で判断する。

## Migration Plan

- 移行は不要。デーモンとアプリのどちらを先に更新しても、今の動きを保つ（D6）。
- 元に戻すときは、この change のコミットを戻す。`hello` を送らないデーモンに戻っても、新しいアプリは `caps` を空として動く。

## Open Questions

- `hello` にデーモンの版（ビルドの版）を載せるか。未知の項目は無視されるので、必要になった change で足せる。
