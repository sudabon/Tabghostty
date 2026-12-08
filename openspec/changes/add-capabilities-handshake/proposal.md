# Proposal: デーモンの対応機能をアプリと CLI に知らせる（capabilities）

## Why

これから取り込む Rex 由来の機能（Program Status、Snapshot による attach、自動化 API、閉じたタブを戻す）は、どれもデーモンとアプリの両方を変える。ところが、`make install` はデーモンを止めないので、新しいアプリが古いデーモンにつながる状態は普通に起きる（README「更新の手順」）。今のプロトコルには、つないだ先のデーモンが何に対応しているかを知る手段が無い。そのため、アプリは新しいフレームや操作を送ってよいか、メニューの項目を有効にしてよいかを決められない。

各機能がそれぞれ版の判定を作ると、判定の方法がばらばらになる。最初に、デーモンが対応している機能の一覧（capabilities）を知らせる共通の仕組みを作り、後の change はそこに値を足すだけで済むようにする。

## What Changes

- **デーモンが WebSocket の接続直後に `hello` フレームを送る**
  - `{"t": "hello", "caps": [...]}` を、初期同期の `sessions` より前の、接続で最初のフレームとして送る。
  - この change の時点では、`caps` は空の配列である。値は、その機能を実装する change が足す（`program_status`、`snapshot:<libghostty-vt の版>`、`automation`、`undo_close` を予定している）。
- **デーモンが `GET /api/capabilities` に答える**
  - CLI など WebSocket を使わない利用者のために、`hello` と同じ一覧を `{"caps": [...]}` で返す。認証は今の `/api` と同じ（Bearer トークン）。
- **アプリが接続ごとに `caps` を持つ**
  - `hello` を受け取ったら、その接続の `caps` にする。
  - `hello` を受け取る前（`hello` を送らない古いデーモンを含む）は、`caps` を空として扱う。`sessions` が先に届いても、同期はこれまでどおり進める。
  - 接続が切れたら `caps` を空に戻し、次の接続の `hello` で入れ直す。
- **版ずれの扱い**
  - 古いアプリは、未知の `hello` フレームを今までどおり捨てる（`Frames.swift` の方針）。動きは変わらない。
  - 新しいアプリが古いデーモンにつながったときは、`caps` が空なので、後の change の機能はすべて使わない（従来の動き）。

利用者から見た変更は無い。後の change が使う土台である。設定の項目も追加しない。

## Capabilities

### New Capabilities

（なし）

### Modified Capabilities

- `bundled-daemon`: 要件「Capabilities announcement」を足す（`hello` フレーム、`GET /api/capabilities`、値の追加の規則）。
- `daemon-connection`: 要件「Capabilities handshake」を足す（接続ごとの `caps`、`hello` が無いときは空、再接続で入れ直す）。
  - 「Session list synchronization」は変えない。今の文言（`sessions` の扱い、未知のフレームを無視する）は、`hello` を足しても成り立つ。`add-program-status` と `add-automation-cli` もこの要件に触れるので、MODIFIED の衝突を避けるため、初期同期の順序は新しい要件の中で定める。

## Impact

- デーモン
  - `daemon/internal/server/ws.go`（`HandleWS` の初期同期で、`sessions` より前に `hello` を送る）
  - `daemon/internal/server/server.go`（`GET /api/capabilities` のルート）
  - `daemon/internal/server/capabilities.go`（新規。値の一覧を作る場所）と、そのテスト
  - `daemon/UPSTREAM.md`（「Tabghostty で加えた変更」の表）
- アプリ（Swift）
  - `Sources/DaemonClient/Frames.swift`（`ServerFrame.hello(caps:)`）
  - `Sources/DaemonClient/SessionStore.swift`（接続ごとの `caps`）
  - `Sources/DaemonClient/SessionCoordinator.swift`（`hello` の振り分け、接続の始まりと終わりで `caps` を空に戻す）
  - `Tests/DaemonClientTests/`
- プロトコル: 新しいフレーム `hello` と、新しい REST の `GET /api/capabilities` を足す。既存のフレームと API は変えない。
- 後の change との関係: `add-program-status`、`snapshot-attach`、`add-automation-cli`、`add-undo-close-tab` は、この change に依存し、それぞれ `caps` に値を足す。
- 移行は不要。
