# daemon/ の取り込み元と、Tabghostty で加えた変更

`daemon/` は、Tabghostty.app に同梱するデーモン（`tabghostty-daemon`）の Go のモジュールである。webtabinal から取り込み、Tabghostty 単独で動作するようリポジトリ内で保守している（`openspec/changes/phase6-daemon-ghostty-screen` および `openspec/changes/decouple-from-webtabinal`）。ビルドやテストで webtabinal のチェックアウトを参照・変更することはない。

## 取り込み元

| 項目 | 値 |
|---|---|
| リポジトリ | https://github.com/sudabon/webtabinal |
| コミット | `6dca08f351aecef2923a494b850981deaf5a45a1`（2026-11-06） |
| 取り込んだ日 | 2026-11-09 |
| コピーした範囲 | `go.mod`、`go.sum`、`LICENSE`、`cmd/`、`internal/`、`tests/fixtures/agents/`、`scripts/record-agent-fixture.sh`（`internal/agentfixtures` のテストが実行する） |
| コピーしていないもの | `web/`（ブラウザ版 UI は同梱せず、ネイティブアプリ専用プレースホルダを返す）、`desktop/`、そのほかの `scripts/`、`openspec/`、`docs/`、`Makefile` |

コピーには `git archive` を使い、追跡されているファイルだけを取り込んだ。

```sh
git -C ../webtabinal archive <commit> go.mod go.sum LICENSE cmd internal tests/fixtures/agents scripts/record-agent-fixture.sh | tar -x -C daemon
```

モジュールのパス（`github.com/sudabon/webtabinal`）と `cmd/webtabinal/` ディレクトリ構成はそのまま変えていない（内部 import の書き換えを避け、上流との比較を容易に保つため）。

## Tabghostty で加えた変更

取り込み直すときは、この一覧の変更を当て直す。新しいファイルは、そのまま残せばよい。

### 追加したファイル

| ファイル | 内容 |
|---|---|
| `.gitignore` | ビルド成果物（`bin/`）と `internal/static/dist/*` を除く |
| `UPSTREAM.md` | このファイル |
| `scripts/pkg-config` | cgo に `Vendor/GhosttyVt.xcframework` を渡す pkg-config の代わり（phase6 design D1） |
| `internal/vtscreen/ghostty.go`、`ghostty_test.go` | libghostty-vt 版の画面モデル（`//go:build ghostty`。phase6 design D1） |
| `internal/vtscreen/open_charm.go` | 既定のビルド（`//go:build !ghostty`）の `Open`、`ModelName`、`LibraryVersion` |
| `internal/agentdetect/screens_test.go` | `-update-screens`（フィクスチャの最終画面。phase6 design D2） |
| `internal/agentdetect/manifests/agy.json` | `agy`（Antigravity CLI）用マニフェスト |
| `internal/agentdetect/agy_test.go` | `agy` の認識・バックグラウンド実行中判定のテスト |
| `internal/server/ws_binary.go`、`ws_binary_test.go` | バイナリフレーム（phase6 design D3） |
| `internal/server/testdata/binary_frames.json` | バイナリフレームの基準のバイト列（Go と Swift のテストが同じものを読む） |
| `internal/server/contract_test.go`、`testdata/probe_unauthorized.http` | トークン無しの `GET /api/config` への応答の記録（`X-Tabghostty-Daemon: 1` を含む。Swift のプローブのテストが、これをデーモンだと認めるかを確かめる） |
| `internal/server/capabilities.go`、`capabilities_test.go` | デーモンの対応機能一覧（`capabilities()`、`GET /api/capabilities` ハンドラ。`add-capabilities-handshake` design D3・D4） |
| `tests/fixtures/agents/agy/1.5.19/` | `agy` 1.5.19 の入力フィクスチャ（`case.json`、`metadata.json`、`stream.raw`） |
| `tests/fixtures/agents/**/screen.txt`、`screen.meta.json` | `make screens` が生成する最終画面（取り込み直した後は `make screens` で作り直す） |

### 変更したファイル

| ファイル | 変更 |
|---|---|
| `go.mod`、`go.sum` | `go.mitchellh.com/libghostty v0.0.0-20261107144202-b13f277ddcb2` を追加する |
| `internal/vtscreen/adapter.go` | `Open` を `openCharm` に改名する（ビルドタグで `Open` を選ぶため） |
| `internal/vtscreen/adapter_test.go` | charmbracelet の内部を調べる 2 つのテストを、ghostty のビルドでは skip する |
| `internal/server/ws.go` | `clientMsg.Binary`、`wsClient.binary`、attach での記録、replay と output と attach 中の出力のバイナリ送信（replay は 1 MiB ずつ。replay と attach 中の出力は、送信キューが半分まで空くのを待ってから積む）、`send` から `sendBytes` を分ける、`writeClient` でメッセージの種類を選ぶ、初期同期で `sessions` より前に `hello` を送る |
| `internal/paths/paths.go` | `AppName` を `"Tabghostty"`、`CLIName` を `"tabghostty-daemon"` に変更（サポートディレクトリ・ログディレクトリを独立化） |
| `internal/config/config.go`、`config_test.go` | 既定ポートを `8643` に変更し、テストのパス・ポートを更新 |
| `internal/launchd/launchd.go`、`launchd_test.go` | `Label` を `"com.tabghostty.daemon"` に変更し、テストを更新 |
| `internal/server/server.go`、`server_test.go`、`image_test.go`、`notify_hook_test.go`、`snapshot_test.go` | 認証 Cookie 名を `"tabghostty_token"` に変更、全レスポンスに `X-Tabghostty-Daemon: 1` ヘッダーを付与し `LoopbackListening` で検証、ヘッダー無し 401（webtabinal 相当）の拒否テストを追加、`GET /api/capabilities` のルートを追加 |
| `internal/integration/`（`inject.go`, `inject_test.go`, `integration.go`, `integration.zsh`, `integration.bash`, `zdot/*`, `bash-inject/bashrc`） | 環境変数・関数名・内部変数接頭辞を `TABGHOSTTY_*` / `__tabghostty_*` / `__tg_*` に分離 |
| `internal/session/session.go`、`shellenv_test.go`、`shellexit_test.go`、`locale_test.go`、`manager_test.go`、`manager_memo_test.go`、`restore.go` | セッション環境変数を `TABGHOSTTY_SESSION_ID` に変更、`dropForeignShellHooks` で親環境のすべての `WEBTABINAL_*` および `TABGHOSTTY_*` を除去、関連テストを更新 |
| `internal/agentdetect/registry.go`、`loader_test.go`、`identity.go`、`identity_test.go`、`types.go`、`golden_test.go` | マニフェスト既定ディレクトリのコメント・テストを `Tabghostty` へ更新、同一ランク一致時のローカルマニフェスト優先、`IDAgy` 定数と `golden_test.go` の検証対象追加 |
| `cmd/webtabinal/`（`main.go`, `notify.go`, `notify_test.go`, `hooks.go`, `hooks_test.go`, `snapshot.go`, `client.go`, `restore_live_test.go`） | `sessionEnvVar` を `"TABGHOSTTY_SESSION_ID"` に変更、`WEBTABINAL_SESSION_ID` がある入れ子環境では環境変数由来の `TABGHOSTTY_SESSION_ID` を無視するよう修正、出力メッセージと既定ポートを `Tabghostty` / `8643` に統一、`runServe()` のプレースホルダ警告ログを削除 |
| `internal/static/static.go`、`placeholder/index.html` | ネイティブアプリ専用案内ページへ更新し、`placeholderMarker` を同期 |

## 取り込み元から引き継いだ既知の問題

- 既定のビルド（charmbracelet）で `go test -race` を実行すると、`internal/vtscreen` と、セッションを作る `internal/server` のテストが data race で失敗する。
  - 取り込み元の `6dca08f` でも同じように失敗する。
  - 原因は、charmbracelet/x/vt の `Emulator.Close` と、`drainEmulatorReplies` の `Emulator.Read` の競合である。
  - そのため、`make daemon-test` は既定のビルドを `-race` なしで実行する。ghostty のビルドは `-race` 付きで実行し、通っている。同梱するデーモンは ghostty のビルドなので、この競合の影響を受けない。

## webtabinal 本体の修正を取り込む手順

1. webtabinal で、取り込みたいコミットを決める。
2. `daemon/` を作り直す。
   1. 上の「追加したファイル」を退避する。
   2. `daemon/` の中身を消し、上のコマンドでコピーし直す。
   3. 退避したファイルを戻す。
3. 「変更したファイル」の変更を当て直す（`git diff <取り込み前のコミット> -- daemon/<ファイル>` で、以前の変更を確かめられる）。
4. この表の「コミット」と「取り込んだ日」を更新する。
5. 次を実行して確認する。
   - `make daemon-test`
     - `TestUnauthorizedProbeResponseMatchesTheRecordedContract` が失敗したら（トークン無しの応答が変わった）、
       `cd daemon && go test ./internal/server -run TestUnauthorizedProbeResponseMatchesTheRecordedContract -update-contract` で記録し直す。
       その後の `make test` で、プローブがまだ同梱のデーモンを認めるかが分かる。
   - `make screens` と `make fixtures` を実行してから、`make test`（一致検証）
