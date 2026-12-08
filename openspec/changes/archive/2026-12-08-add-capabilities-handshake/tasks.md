# Tasks

> 対象の spec: bundled-daemon「Capabilities announcement」、daemon-connection「Capabilities handshake」。方針は design D1〜D8。`caps` の値はこの change では足さない（空の一覧）。

## 1. デーモン: 失敗するテスト

- [x] 1.1 `daemon/internal/server/capabilities_test.go`（新規。先頭に `// Tabghostty:` で始まるコメントで、この change と spec の要件名を書く）に、design D7 の Go のテストを書き、`cd daemon && go test ./internal/server -run Capabilit` で (a)〜(c) が失敗することを確かめる（(d) は 2.1 でコンパイルが通るまで保留）
  - (a) `httptest` で `HandleWS` につなぐと、最初のメッセージが `{"t":"hello","caps":[]}`、次が `sessions`、その後にセッションごとの `state` が来る
  - (b) 初期同期の間に保留した放送（`agent_state`）が、`hello` と `sessions` の後に届く
  - (c) `GET /api/capabilities` がトークン付きで `200`、`Content-Type: application/json`、`{"caps":[]}`（`null` ではない）を返し、その値が同じ時点の `hello` の `caps` と一致する。トークン無しでは、ほかの `/api` と同じく `401` で、`X-Tabghostty-Daemon: 1` が付く
  - (d) `capabilities()` の結果が `nil` でなく、重複が無く、昇順で、各値が `^[a-z0-9_]+(:\S+)?$` に合う

## 2. デーモン: 実装

- [x] 2.1 `daemon/internal/server/capabilities.go`（新規）を作り、先頭に `ws_binary.go` と同じ形の `// Tabghostty:` コメント（出どころ、spec bundled-daemon「Capabilities announcement」、`ws.go`・`server.go` の対応する変更、`UPSTREAM.md` への参照）を書く。値と条件の一覧（この change では空）と、重複を除いて昇順に並べ、空でも空の配列を返す `Hub` のメソッドを置き、値の足し方（design D4 の手順）をコメントに書く。`go test ./internal/server -run Capabilit` で (d) が通ることを確かめる
- [x] 2.2 `daemon/internal/server/ws.go` の `HandleWS` の初期同期で、`sessions` を `sendNow` する前に `hello` を `sendNow` する（`syncing` の仕組みと送信の順序は変えない）。1.1 の (a) と (b)、既存の `TestInitialSessionsPrecedeDeferredAgentState` が通ることを確かめる
- [x] 2.3 `daemon/internal/server/server.go` の `routes` に `GET /api/capabilities` を足し、ハンドラは 2.1 のメソッドの結果を `writeJSON` で `{"caps": [...]}` として返す。1.1 の (c) が通ることを確かめる
- [x] 2.4 `daemon/UPSTREAM.md`「Tabghostty で加えた変更」に、design D8 のとおり追記する（「追加したファイル」に `internal/server/capabilities.go`、`capabilities_test.go`。「変更したファイル」の `internal/server/ws.go` の行に `hello` の送信、`internal/server/server.go` の行に `GET /api/capabilities` のルート）。モジュールのパスと `cmd/webtabinal/` の構成を変えていないことを `git diff --stat daemon/` で確かめる
- [x] 2.5 `make daemon-test`（既定のビルドと `ghostty` タグのビルド）がすべて通ることを確かめる

## 3. アプリ: 版ずれの確認と失敗するテスト

- [x] 3.1 `Frames.swift` を変える前に、`Tests/DaemonClientTests/WSConnectionTests.swift` に、`{"t":"hello","caps":["feature_a"]}` → `sessions` → `output` を送るモックのテストを足し、今のコードで、接続が切れず、`sessions` と `output` が届くことを確かめる（古いアプリが未知の `hello` を捨てること。指示書 §1.2）。このテストは実装の後も通り続けること
- [x] 3.2 design D7 の Swift のテストを書き、`swift test $(SWIFT_TEST_FLAGS) --filter DaemonClientTests`（または `make test`）で、コンパイルできない・失敗することを確かめる
  - `Frames`: `{"t":"hello","caps":["feature_a","feature_b:1.0.0"]}` が `.hello(caps: ["feature_a","feature_b:1.0.0"])` になる。`caps` が無いと空の集合。`caps` が文字列の配列でないと `.unknown(type: "hello")`
  - `SessionStore`: `hello` を受けずに `sessions` を反映すると、一覧は反映され `capabilities` は空（指示書のテスト）。`hello` → `sessions` で値が入る。2 回目の `hello` で置き換わる。`resetCapabilities()` で空に戻る。値が変わったときに `onChange` が呼ばれる
  - `SessionCoordinator`（`MockDaemon`）: 最初の接続でだけ `hello` を送るモックで、最初の `sessions` を反映した時点で `capabilities` に値があり、デーモンの再起動（`dropAll`）と再接続の後は空になる

## 4. アプリ: 実装

- [x] 4.1 `Sources/DaemonClient/Frames.swift` の `ServerFrame` に `hello(caps: Set<String>)` を足し、`decode` で design D5 のとおり読む（`caps` が無ければ空、形が合わなければ今の catch の経路で `.unknown`）。3.2 の `Frames` のテストが通ることを確かめる
- [x] 4.2 `Sources/DaemonClient/SessionStore.swift` に `capabilities`（`public private(set)`）と `resetCapabilities()` を足し、`apply(.hello)` で置き換える。値が変わったときだけ `onChange` を呼ぶ。型のコメントに spec daemon-connection「Capabilities handshake」を書く。3.2 の `SessionStore` のテストが通ることを確かめる
- [x] 4.3 `Sources/DaemonClient/SessionCoordinator.swift` の `route` で `.hello` を `apply` に渡し、`handle` の `.connected` と `.disconnected` で `store.resetCapabilities()` を呼ぶ。型のコメントに、`caps` を接続ごとに入れ直すことを書く。3.1 と 3.2 のテストがすべて通ることを確かめる
- [x] 4.4 `ServerFrame` を網羅する `switch` がほかに無いか（`Sources/` と `Tests/` を `grep` で）確かめ、あれば `.hello` を扱う。`swift build` が警告無しで通ることを確かめる

## 5. 全体の確認

- [x] 5.1 `make daemon-test` と `make test` がすべて通ることを確かめる
- [x] 5.2 版ずれを手で確かめる（要手動確認）。`make install` の前に、新しいアプリを古いデーモン（今動いているもの）につなぎ、タブの一覧と入出力が今までどおり動くことを確かめる。その後、作業の区切りでデーモンを入れ替え（実行中のセッションが切れる）、`curl -H "Authorization: Bearer <token>" http://127.0.0.1:8643/api/capabilities` が `{"caps":[]}` を返すことを確かめる（トークンはログやメモに残さない）
