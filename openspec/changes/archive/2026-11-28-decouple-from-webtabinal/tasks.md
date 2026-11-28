# Tasks

> 対象の spec: `daemon-connection`, `bundled-daemon`, `build-system`, `notifications`, `app-shell`。方針は design D1〜D5。

## 1. Go デーモンの独立化（名前空間・ポート・プローブ・環境変数）

- [x] 1.1 `daemon/internal/paths/paths.go` の `AppName` を `"Tabghostty"`、`CLIName` を `"tabghostty-daemon"` に変更し、`daemon/internal/config/config.go` の既定ポートを `8643`、`daemon/internal/launchd/launchd.go` の `Label` を `"com.tabghostty.daemon"` に変更する。`cd daemon && go test ./internal/paths/... ./internal/config/... ./internal/launchd/...` が通ることを確かめる（テスト内の旧パス・旧ポート・旧ラベル参照もあわせて更新する）
- [x] 1.2 `daemon/internal/server/server.go` の `cookieName` を `"tabghostty_token"` に変更し、`withSecurity` で全応答に `X-Tabghostty-Daemon: 1` ヘッダーを付与して `LoopbackListening` でも検証する。`contract_test.go` と `testdata/probe_unauthorized.http` を更新し、ヘッダー無しの 401 応答（webtabinal 相当）を `LoopbackListening` が拒否するテストを追加して `cd daemon && go test ./internal/server/...` が通ることを確かめる
- [x] 1.3 `daemon/internal/integration/`（`inject.go`, `integration.go`, `integration.zsh`, `integration.bash`, `zdot/*`, `bash-inject/bashrc`）と `daemon/internal/session/session.go` の環境変数・関数名を `TABGHOSTTY_*` / `__tabghostty_*` に分離する。`shellEnv` で親環境の `WEBTABINAL_*` と不要な `TABGHOSTTY_*` を除去する処理とテストを追加し、`cd daemon && go test ./internal/integration/... ./internal/session/... ./internal/agentdetect/...` が通ることを確かめる
- [x] 1.4 `daemon/cmd/webtabinal/`（`main.go`, `notify.go`, `hooks.go`, `snapshot.go` と対応テスト）を更新し、`sessionEnvVar` を `"TABGHOSTTY_SESSION_ID"` に変更、出力メッセージの `WebTabinal` を `Tabghostty` に統一し、`runServe()` のプレースホルダ警告ログを削除する。`daemon/internal/static/placeholder/index.html` を Tabghostty ネイティブ専用案内に更新し、`cd daemon && go test ./cmd/webtabinal/... ./internal/static/...` が通ることを確かめる

## 2. Swift クライアントの独立化（プローブ・設定・デーモン起動・UI 文言）

- [x] 2.1 `Sources/DesktopSupport/DesktopSupport.swift` のプローブ API を `Tabghostty` 名義に改名し（`probeTabghostty`, `isTabghosttyProbeResponse`, `TabghosttyProbeResult`, `tabghosttyListening`）、`X-Tabghostty-Daemon: 1` ヘッダーの検証を追加する。`Tests/DesktopSupportTests/DesktopSupportTests.swift` を更新し、契約フィクスチャ（`probe_unauthorized.http`）の受理と `X-Tabghostty-Daemon` 欠落応答（webtabinal 相当）の拒否をテストし、`swift test --filter DesktopSupportTests` が通ることを確かめる
- [x] 2.2 `Sources/DaemonClient/DaemonConfig.swift` と `Sources/DaemonClient/DaemonLauncher.swift` の既定ポート（`8643`）、設定パス（`~/Library/Application Support/Tabghostty/config.json`）、ログパス（`~/Library/Logs/Tabghostty`）、同梱バイナリ名（`tabghostty-daemon`）、エラーメッセージを更新し、`Sources/TabghosttyApp/AppDelegate.swift` と `Sources/TabghosttyApp/Views.swift` のプローブ呼び出しと接続状態文言を合わせる。関連テスト（`DaemonClientTests`, `TabghosttyAppTests`, `ShellTests`, `TerminalUITests`）を更新して `make test` がすべて通ることを確かめる

## 3. ビルドスクリプト・Makefile・ドキュメントの整理

- [x] 3.1 `Makefile`、`scripts/build-app.sh`、`scripts/install-app.sh` を更新する:
  - `make daemon` の出力を `daemon/bin/tabghostty-daemon` に変更する
  - `scripts/build-app.sh` から `WEBTABINAL_DIR` と `prepare_web_ui` の `npm run build` 処理を削除し、`daemon/internal/static/dist/` 内の `.gitkeep` 以外を清掃してからビルドする
  - 環境変数 `WEBTABINAL_DAEMON` を `TABGHOSTTY_DAEMON` に変更し、バンドル内配置先を `Contents/MacOS/tabghostty-daemon` に変更する
  - `scripts/install-app.sh` の再起動案内を `tabghostty-daemon serve` に更新する
  - ローカルに `../webtabinal` が参照されない状態で `make daemon && make app` が警告なく成功し、`build/Tabghostty.app/Contents/MacOS/tabghostty-daemon` が生成されることを確かめる
- [x] 3.2 `README.md` と `daemon/UPSTREAM.md` を更新し、独立動作（ポート `8643`、設定パス `~/Library/Application Support/Tabghostty/`、ログパス `~/Library/Logs/Tabghostty/`、Node.js / `webtabinal` 不要）、webtabinal との同時運用・使い分け、`tabghostty-daemon hooks print` によるフック併記手順、および `daemon/` の変更一覧を反映する。記載内容に旧パス・旧コマンドの矛盾が残っていないことを `git grep` で確かめる

## 4. 全体検証と実機確認

- [x] 4.1 `make daemon-test`（純 Go と `-race -tags ghostty` の両方）、`make test`、`make app` を実行し、全テスト成功と `git status` に不要なビルド成果物（`daemon/internal/static/dist/` の残存物など）が混入していないことを確かめる
- [x] 4.2 `make install` で `/Applications/Tabghostty.app` を更新し、webtabinal（ポート `8642`）と Tabghostty（ポート `8643`）を同時に起動して、それぞれのタブ・設定・ログ・`tabghostty-daemon notify` / `webtabinal notify` の通知が互いに干渉せず独立して動作することを実機で確かめる（要手動確認）
