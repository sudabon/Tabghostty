# Proposal: webtabinal からの完全独立（ビルド依存の解消と実行時リソースの分離）

## Why

現在の Tabghostty は、デーモンのソースをリポジトリ内の `daemon/` に取り込んでいるにもかかわらず、次の 2 点で `webtabinal` と密接に結びついている。

1. **ビルド時のローカル依存**: `scripts/build-app.sh` が `../webtabinal/web` を探してブラウザ版 UI をビルド・埋め込みする前提になっており、ローカルに `webtabinal` チェックアウトが無いと警告が出る。
2. **実行時リソースの共有**: ポート（`8642`）、設定・データ保存先（`~/Library/Application Support/WebTabinal/`）、ログ保存先（`~/Library/Logs/WebTabinal/`）、デーモン実行ファイル名（`webtabinal-daemon`）、シェル統合・通知の環境変数（`WEBTABINAL_SESSION_ID` 等）、LaunchAgent ラベル（`com.webtabinal.app`）、プローブ応答シグネチャをすべて `webtabinal` と共有している。

その結果、Tabghostty と webtabinal（ブラウザ版 / WebTabinal.app）を**それぞれ独立したターミナルとして同時に動かし、用途に応じて使い分けることができない**（後から起動した側が既存デーモンに相乗りし、セッション共有による端末応答の重複やサイズ取り合い、設定・復元ファイルの上書きが起きる）。

## What Changes

- **BREAKING: 実行時の名前空間・リソースを `Tabghostty` へ分離する**
  - デフォルトポートを `8642` から **`8643`** に変更する。
  - 設定・データ・画像・シェル統合・復元ファイルの保存先を `~/Library/Application Support/Tabghostty/` に変更する。
  - ログ保存先を `~/Library/Logs/Tabghostty/` に変更する。
  - 同梱デーモンのバイナリ名を `webtabinal-daemon` から **`tabghostty-daemon`** に変更する（`daemon/bin/tabghostty-daemon` → `Contents/MacOS/tabghostty-daemon`）。
  - LaunchAgent ラベルを `com.webtabinal.app` から **`com.tabghostty.daemon`** に変更する。
  - 認証 Cookie 名を `webtabinal_token` から **`tabghostty_token`** に変更する。
- **プローブ応答による相互誤認の防止**
  - デーモンの未認証 `GET /api/config`（401）応答に Tabghostty 固有の識別ヘッダー（`X-Tabghostty-Daemon: 1`）を追加し、Swift 側・Go 側双方のプローブで検証する。仮に `webtabinal` デーモンと同じポートが指定されても、別プロセス（`foreign`）として拒否する。
- **シェル統合・エージェント通知フックの環境変数分離**
  - セッション環境変数を `WEBTABINAL_SESSION_ID` から **`TABGHOSTTY_SESSION_ID`** へ、関連するシェル統合環境変数・関数名も `TABGHOSTTY_*` / `__tabghostty_*` へ分離する。
  - セッションのシェル起動時に親環境から継承された `WEBTABINAL_*` および不要な `TABGHOSTTY_*` を取り除き、webtabinal 側から起動しても環境変数が漏れないようにする。
  - これにより、Claude Code や cursor-agent の Stop Hook に `webtabinal notify` と `tabghostty-daemon notify` の両方を並記しても、実行元のアプリだけに通知が届く。
- **BREAKING: ビルド時の `../webtabinal` 参照とブラウザ版 UI 埋め込みを廃止する**
  - `scripts/build-app.sh` から `WEBTABINAL_DIR`（`../webtabinal/web`）の `npm run build` 処理を削除し、ローカルに `webtabinal` や Node.js / npm が無くても警告ゼロで `make app` / `make install` が完了するようにする。
  - ビルド済みデーモン指定の環境変数を `WEBTABINAL_DAEMON` から `TABGHOSTTY_DAEMON` へ変更する。
  - デーモンの静的エンドポイントのプレースホルダを「Tabghostty ネイティブアプリ専用」の案内に改め、起動時のプレースホルダ警告ログを削除する。
- **UI 文言・ドキュメントの更新**
  - エラーメッセージ、接続中表示、`make install` の案内、README、Upsteam 記録（`daemon/UPSTREAM.md`）を Tabghostty 独立構成に合わせて更新する。

## Capabilities

### New Capabilities

（なし）

### Modified Capabilities

- `daemon-connection`: 設定ファイルパスを `~/Library/Application Support/Tabghostty/config.json`、既定ポートを `8643`、同梱デーモン実行ファイル名を `tabghostty-daemon`、ログパスを `~/Library/Logs/Tabghostty/daemon.stdio.log` に変更し、プローブで Tabghostty デーモン固有ヘッダーを検証して webtabinal デーモンと区別する。
- `bundled-daemon`: 独立した実行時識別子（パス・ポート・Cookie・環境変数・LaunchAgent・プローブヘッダー・ネイティブ専用プレースホルダ）と、親環境からの `WEBTABINAL_*` 遮断、ビルド出力名 `daemon/bin/tabghostty-daemon` を要件として追加・更新する。
- `build-system`: `make app` から `../webtabinal` / `WEBTABINAL_DIR` / `WEBTABINAL_DAEMON` 依存を取り除き（`TABGHOSTTY_DAEMON` に変更）、ローカルに webtabinal が無くても警告なくネイティブ専用バンドル（`Contents/MacOS/tabghostty-daemon`）を構築できること、`make install` の案内を更新することを明記する。
- `notifications`: CLI ターン完了通知のシナリオを `tabghostty-daemon notify` と `TABGHOSTTY_SESSION_ID` に更新し、webtabinal のフックと干渉しないことを明記する。
- `app-shell`: About パネル要件の文言を「bundled daemon」へ揃える。

## Impact

- **Swift クライアント**:
  - `Sources/DesktopSupport/DesktopSupport.swift`（プローブ関数・ヘッダー判定）
  - `Sources/DaemonClient/DaemonConfig.swift`, `DaemonLauncher.swift`（パス・ポート `8643`・実行ファイル名 `tabghostty-daemon`・エラー文言）
  - `Sources/TabghosttyApp/AppDelegate.swift`, `Views.swift`（プローブ呼び出し・接続バナー文言）
  - 関連テスト（`Tests/DesktopSupportTests/`, `Tests/DaemonClientTests/`, `Tests/ShellTests/`, `Tests/TerminalUITests/`, `Tests/TabghosttyAppTests/`）
- **Go デーモン (`daemon/`)**:
  - `daemon/internal/paths/paths.go`（`AppName`, `CLIName`）
  - `daemon/internal/config/config.go`（既定ポート `8643`）
  - `daemon/internal/server/server.go`, `contract_test.go`, `testdata/probe_unauthorized.http`（Cookie 名・`X-Tabghostty-Daemon` ヘッダー・プローブ契約）
  - `daemon/internal/launchd/launchd.go`（`com.tabghostty.daemon`）
  - `daemon/internal/session/session.go`（`TABGHOSTTY_SESSION_ID`、親環境の `WEBTABINAL_*` 除去）
  - `daemon/internal/integration/`（`inject.go`, `integration.go`, `integration.zsh`, `integration.bash`, `zdot/*`, `bash-inject/bashrc`）
  - `daemon/cmd/webtabinal/`（`main.go`, `notify.go`, `hooks.go`, `snapshot.go`）
  - `daemon/internal/static/placeholder/index.html`
  - 関連 Go テスト群
- **ビルド・スクリプト・ドキュメント**:
  - `Makefile`, `scripts/build-app.sh`, `scripts/install-app.sh`, `README.md`, `daemon/UPSTREAM.md`
- **既存利用者への影響**:
  - 既存の `~/Library/Application Support/WebTabinal/` と `webtabinal` デーモンには一切触れない。
  - 更新後、Tabghostty の初回起動時に `~/Library/Application Support/Tabghostty/config.json` が既定値（ポート `8643`）で自動生成される（自動引き継ぎは行わない）。既存の設定を流用したい場合のみ手動コピーできる。
  - Claude Code / cursor-agent の Stop Hook を使う場合は、`tabghostty-daemon hooks print <agent>` の出力を追記することで webtabinal 用フックと併用できる。
