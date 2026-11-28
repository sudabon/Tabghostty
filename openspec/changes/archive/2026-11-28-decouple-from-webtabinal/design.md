# Design: webtabinal からの完全独立

## Context

- 動機と変更の全体像は [proposal.md](proposal.md) を参照。
- すでに Phase 6 で Go デーモン本体が `daemon/` に取り込まれており（`daemon/UPSTREAM.md`）、テストフィクスチャも `Tests/Fixtures/agents/` にコミットされている。
- したがって、ローカルに `webtabinal` を置かずに単体動作させ、かつ `webtabinal` と同時に起動して使い分けられるようにするには、以下 2 系統の結合を切り離せばよい。
  1. **ビルド時の外部参照**: `scripts/build-app.sh` による `../webtabinal/web` のビルドと埋め込み。
  2. **実行時の共有リソース**: ポート、Support/Logs ディレクトリ、デーモンバイナリ名、環境変数、LaunchAgent ラベル、認証 Cookie、プローブ応答シグネチャ。

## Goals / Non-Goals

**Goals:**

- ローカルに `webtabinal` チェックアウト・バイナリ・Node.js / npm が一切無い環境で、警告ゼロで `make deps && make test && make daemon-test && make app && make install` が完結する。
- Tabghostty と webtabinal（ブラウザ版 / WebTabinal.app）を同じ macOS マシン上で同時起動しても、ポート・設定・ログ・セッション・シェル統合・エージェント通知フックが一切干渉しない。
- 万一ユーザーが同じポートを設定してしまっても、HTTP プローブのシグネチャで互いを別プロセスとして識別し、誤接続しない。

**Non-Goals:**

- ブラウザ版 Web UI を Tabghostty 側へ移植・同梱すること（ブラウザ利用時は webtabinal を使う）。
- 既存の `~/Library/Application Support/WebTabinal/config.json` からの自動移行・インポート（初回起動時は既定設定で `~/Library/Application Support/Tabghostty/config.json` を新規作成する）。
- `daemon/go.mod` の Go モジュールパス（`github.com/sudabon/webtabinal`）や `daemon/cmd/webtabinal/` ディレクトリ名の変更、およびプライベート OSC 番号（`OSC 9973`）の変更。
- 過去のアーカイブ済み OpenSpec や `SPEC.md`（初期指示書）の履歴書き換え。

## Decisions

### D1. 実行時リソースと識別子の分離マップ

以下の対応表に従って、Swift 側と Go デーモン側を同時に切り替える。

| 項目 | 変更前 | 変更後 |
|---|---|---|
| デフォルトポート | `8642` | `8643` |
| Support ディレクトリ | `~/Library/Application Support/WebTabinal` | `~/Library/Application Support/Tabghostty` |
| Logs ディレクトリ | `~/Library/Logs/WebTabinal` | `~/Library/Logs/Tabghostty` |
| ビルド出力 / 同梱バイナリ名 | `daemon/bin/webtabinal` / `Contents/MacOS/webtabinal-daemon` | `daemon/bin/tabghostty-daemon` / `Contents/MacOS/tabghostty-daemon` |
| CLI 名（usage / hooks） | `webtabinal` | `tabghostty-daemon` |
| LaunchAgent ラベル | `com.webtabinal.app` | `com.tabghostty.daemon` |
| 認証 Cookie 名 | `webtabinal_token` | `tabghostty_token` |
| プローブ識別ヘッダー | （なし） | `X-Tabghostty-Daemon: 1` |
| セッション環境変数 | `WEBTABINAL_SESSION_ID` | `TABGHOSTTY_SESSION_ID` |
| シェル統合環境変数 | `WEBTABINAL_INTEGRATION_LOADED`, `WEBTABINAL_INJECTION`, `WEBTABINAL_INTEGRATION_PATH`, `WEBTABINAL_ZSHRC_LOADED`, `WEBTABINAL_BASHRC_LOADED`, `WEBTABINAL_ZDOTDIR` | `TABGHOSTTY_INTEGRATION_LOADED`, `TABGHOSTTY_INJECTION`, `TABGHOSTTY_INTEGRATION_PATH`, `TABGHOSTTY_ZSHRC_LOADED`, `TABGHOSTTY_BASHRC_LOADED`, `TABGHOSTTY_ZDOTDIR` |
| シェル統合関数・内部変数接頭辞 | `__webtabinal_*`, `__wt_*` | `__tabghostty_*`, `__tg_*` |
| ビルド済みデーモン指定 env | `WEBTABINAL_DAEMON` | `TABGHOSTTY_DAEMON` |

**根拠:**
- ポート `8643` は `8642` の連番で分かりやすく、IANA 予約とも衝突しにくいローカル開発向けポートである。
- バイナリ名を `tabghostty-daemon` にすることで、`pkill -f 'tabghostty-daemon serve'` や `pgrep -fl 'tabghostty-daemon serve'` が webtabinal のデーモンを巻き込まない。
- LaunchAgent ラベルはアプリ本体のバンドル ID（`com.tabghostty.app`）と区別しやすい `com.tabghostty.daemon` とする。

### D2. プローブ応答への `X-Tabghostty-Daemon: 1` ヘッダー追加と契約テストの更新

- `daemon/internal/server/server.go` の `withSecurity` で全レスポンスに `X-Tabghostty-Daemon: 1` を付与し、`LoopbackListening` でもこのヘッダーの一致を必須とする。
- `Sources/DesktopSupport/DesktopSupport.swift` のプローブ関数群を `Tabghostty` 名義に改名し（`probeTabghostty`, `isTabghosttyProbeResponse`, `TabghosttyProbeResult`, `tabghosttyListening`）、`headers["x-tabghostty-daemon"] == "1"` を必須チェックに加える。
- `daemon/internal/server/contract_test.go` の記録対象ヘッダーに `X-Tabghostty-Daemon` を追加し、`testdata/probe_unauthorized.http` を更新して Go と Swift 双方の契約テストで整合性を保証する。

**採用しなかった案:**
- 既存の CSP ヘッダーと 401 本文だけで判定し続ける案: ポート設定を誤って `8642` に合わせたとき、webtabinal デーモンを Tabghostty デーモンと誤認して接続してしまい、独立性の保証が崩れる。

### D3. セッション起動時の親環境クリーンアップ（`WEBTABINAL_*` / `TABGHOSTTY_*` 遮断）

- `daemon/internal/session/session.go` の `dropForeignShellHooks`（または同等のヘルパー）を拡張し、`PROMPT_COMMAND` に加えて、親プロセスから継承された `WEBTABINAL_*` および `TABGHOSTTY_*` 環境変数をすべて除去してから `TABGHOSTTY_SESSION_ID=<id>` を付与する。
- これにより、webtabinal 上のターミナルから `open /Applications/Tabghostty.app` や `swift run Tabghostty` を起動した場合でも、Tabghostty 内のシェルに `WEBTABINAL_SESSION_ID` が残らず、Stop Hook の通知先が混線しない。
- `daemon/cmd/webtabinal/notify.go` は `TABGHOSTTY_SESSION_ID` のみを参照し、未設定なら即座に終了コード `0` で抜ける。したがって `~/.claude/settings.json` や `~/.cursor/hooks.json` に `webtabinal notify` と `/Applications/Tabghostty.app/Contents/MacOS/tabghostty-daemon notify` を併記するだけで、両アプリで独立してフック通知が機能する。

### D4. ブラウザ版 UI 埋め込みの廃止とネイティブ専用プレースホルダ化

- `scripts/build-app.sh` から `WEBTABINAL_DIR` と `prepare_web_ui` を削除する。`daemon/internal/static/dist/` には git 管理下の `.gitkeep` だけを残す（ビルド前に残存ビルド物があれば清掃する）。
- `daemon/internal/static/placeholder/index.html` を、Tabghostty ネイティブアプリから利用する旨を伝える簡潔な HTML に置き換える（`placeholderMarker` との整合性を `static_test.go` で保つ）。
- `daemon/cmd/webtabinal/main.go` の `runServe()` で `static.IsPlaceholder()` 時に出していた `warning: embedded frontend is a placeholder...` ログを削除する。

**採用しなかった案:**
- `WEBTABINAL_DIR` 指定時だけオプトインで埋め込む案: 使い分けの前提上、ブラウザ版は webtabinal 側が担うため、ビルドスクリプトに外部リポジトリ参照を残す理由がない。

### D5. Go モジュールパスとプライベート OSC 番号は据え置く

- `daemon/go.mod` の `module github.com/sudabon/webtabinal` および `daemon/cmd/webtabinal/` ディレクトリ構成は変更しない。
  - 理由: 実行時・ビルド時の独立性には一切影響せず、内部 import の大規模書き換えを避けることで変更差分を最小限に保ち、将来の上流修正の参照・比較も容易に保つため。
- シェル統合が PTY 内に流すプライベート OSC 番号（`OSC 9973`）も変更しない。
  - 理由: PTY ごとに独立したデーモンがパースするため、両アプリが同時起動しても衝突しない。

## Risks / Trade-offs

- **[`daemon/internal/static/dist/` に過去のビルド成果物がローカルに残っていると、それが埋め込まれてしまう]** → `scripts/build-app.sh`（および `make daemon`）で `daemon/internal/static/dist/` 内の `.gitkeep` 以外を掃除するか、ドキュメント・タスクで残存物の削除を明記する。特に `scripts/build-app.sh` で引き続き `.gitkeep` 以外を清掃しておけば、以前の `make app` の残骸を誤って埋め込む事故を防げる。
- **[既存の Tabghostty 利用者がアップデートした際、従来の `WebTabinal/config.json` のカスタム設定が反映されない]** → 意図した非互換（案 3 の前提）。README に新しい設定パスと、必要に応じた手動コピー手順（ポートだけ `8643` に変える／消すこと）を明記する。
- **[既存の Stop Hook（`webtabinal notify` のみ）では Tabghostty 側の通知が届かなくなる]** → `tabghostty-daemon hooks print claude` / `cursor-agent` で生成されるスニペットを併記する手順を README に記載する。
- **[テストコード内の `WebTabinal` や `8642` のハードコードが多数ある]** → Go（`make daemon-test`）と Swift（`make test`）の両テストスイートを網羅的に更新し、特に契約テスト（`probe_unauthorized.http`）とシェル統合テストで抜け漏れを機械的に検出する。

## Migration Plan

1. 既存の `WebTabinal` のデータ・デーモンには一切手を付けない。
2. 更新後の Tabghostty を `make install` で配置する。
3. 以前の Tabghostty が起動していた旧 `webtabinal-daemon` を止めたい場合は（webtabinal を使っていないときのみ）手動停止する。webtabinal を使い続ける場合はそのまま残して問題ない。
4. 新しい `Tabghostty.app` を起動すると、ポート `8643` で `tabghostty-daemon` が起動し、`~/Library/Application Support/Tabghostty/config.json` が初期生成される。
5. 必要であれば、エージェントの Stop Hook に `/Applications/Tabghostty.app/Contents/MacOS/tabghostty-daemon hooks print <agent>` の出力を追記する。
