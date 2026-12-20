# Proposal

## Why

現在の Tabghostty はシステムにインストールされたフォントだけを `CTFontCreateForString` でフォールバック対象にしているため、既定のフォント設定（`Menlo, Monaco, 'Courier New', monospace`）のままでは Nerd Font の私用領域（PUA）アイコンがすべて未定義グリフ（`?`）として描画される。Ghostty や Rex と同様に Symbols Nerd Font をアプリに同梱して自動フォールバックさせることで、`codeview`・Neovim・yazi・Starship・lsd などの TUI ツールがユーザー側のフォント設定なしでアイコン表示できるようにする。

## What Changes

- **Symbols Nerd Font Mono の自動フォールバック**: `TerminalUI` の `FontResolver` に同梱の `SymbolsNerdFontMono-Regular.ttf` を使ったフォールバック経路を追加する。
  - 利用者が設定したプライマリフォント（例: `JetBrainsMono Nerd Font`）がそのグリフを持つ場合はプライマリフォントを優先する。
  - プライマリフォントにグリフが無い Nerd Font コードポイント（PUA 範囲、およびシステムフォールバックでも解決できない非 PUA の Nerd 記号）を同梱フォントで描画する。
  - CJK・絵文字・通常記号の既存システムフォールバック挙動および Metal / Core Text 間の描画一致（Rendering parity）を維持する。
- **検証済みフォントの取得とアプリ同梱**:
  - `make deps` で上流 `ryanoasis/nerd-fonts` のピン留めされた `SymbolsNerdFontMono-Regular.ttf` を取得・SHA-256 検証して `Vendor/` に配置する（Git 管理外）。
  - `make app`（`scripts/build-app.sh`）でフォントを `Tabghostty.app/Contents/Resources/` に同梱し、実行時にアプリバンドル内からプロセスローカルで読み込む（OS のフォントブックへは登録しない）。

対象外（Non-goals）: ユーザー定義の `font-codepoint-map` 設定 UI、複数の Nerd Font バリアント選択、カラー絵文字フォントの同梱。

## Capabilities

### New Capabilities

（なし。既存の `terminal-rendering` と `build-system` の要件を拡張する）

### Modified Capabilities

- `terminal-rendering`: 「Font resolution from the configured font stack」に、同梱の Symbols Nerd Font による Nerd Font 記号の自動フォールバック要件と優先順位（プライマリフォント優先、通常文字・CJK・絵文字のフォールバック維持）を追加する。
- `build-system`: `make deps` でのピン留め済み Symbols Nerd Font の取得・チェックサム検証・`Vendor/` 配置（Git 管理外）と、`make app` での `Tabghostty.app/Contents/Resources/` への同梱要件を追加する。

## Impact

- 対象コード: `Sources/TerminalUI/FontResolver.swift`（同梱フォントの読み込み・フォールバック解決）、`Tests/TerminalUITests/FontAndPaletteTests.swift`・`Tests/TerminalUITests/MetalRendererTests.swift`（フォールバックと Metal/CoreText 両描画の検証）
- ビルド・配布: `Makefile`、`scripts/fetch-nerd-font.sh`、`scripts/nerd-font.lock`、`scripts/build-app.sh`、`.gitignore`（`Vendor/` 除外の確認）、ライセンス表記（MIT ライセンスの Symbols Nerd Font を同梱）
- 既存のデーモン通信プロトコル・設定スキーマ・Web クライアントへの破壊的変更はなし。
