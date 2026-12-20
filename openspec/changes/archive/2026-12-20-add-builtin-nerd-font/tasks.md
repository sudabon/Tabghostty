# Tasks

## 1. フォント取得とビルド組み込み

- [x] 1.1 `scripts/nerd-font.lock`（上流 `ryanoasis/nerd-fonts` のリリース版、`SymbolsNerdFontMono-Regular.ttf` を含むアーカイブ URL、ピン留め SHA-256）と `scripts/fetch-nerd-font.sh` を作成し、SHA-256 検証・検証スタンプ書き出し・不一致時の非ゼロ終了と残骸クリーンアップ・既存検証済み時のスキップを実装する。`bash scripts/fetch-nerd-font.sh` で `Vendor/SymbolsNerdFontMono-Regular.ttf` とライセンスファイルが配置され、`git status` に未追跡ファイルが出ないことを確認する
- [x] 1.2 `Makefile` の `deps` と `check-deps` を更新し、`make deps` が `fetch-nerd-font.sh` も実行すること、およびフォント未取得時の `make build` / `make test` が `make deps` を案内して非ゼロ終了することを確認する
- [x] 1.3 `scripts/build-app.sh` を更新し、`Vendor/SymbolsNerdFontMono-Regular.ttf` と MIT ライセンス表記を `build/Tabghostty.app/Contents/Resources/` に同梱する。`make app` 後にバンドル内リソースの存在とコード署名を確認する

## 2. FontResolver のフォールバック拡張

- [x] 2.1 `Sources/TerminalUI/FontResolver.swift` に同梱 `SymbolsNerdFontMono-Regular.ttf` の探索（テスト注入 URL → `Bundle.main` → `TABGHOSTTY_NERD_FONT` → 開発時 `Vendor/`）と `CTFontManagerCreateFontDescriptorsFromURL` によるプロセスローカル読み込み・キャッシュを実装する。ファイル欠落時は `nil` で安全に縮退することを確認する
- [x] 2.2 `FontResolver.fontForText(_:bold:italic:)` に 4 段階フォールバック（プライマリ優先 → PUA 範囲で同梱フォント優先 → `CTFontCreateForString` → システム未解決の非 PUA 記号を同梱フォントで救済）を実装し、`font_size` 変更時に新サイズで生成されることを確認する

## 3. テストと検証

- [x] 3.1 `Tests/TerminalUITests/FontAndPaletteTests.swift` にテストを追加し、既定 `Menlo` で Nerd Font アイコン（`U+E5FF`, `U+E5FE`, `U+E627`, `U+EAF0`, `U+F15B`, `U+E0A0`, `U+F0001`）が同梱フォントへフォールバックすること、プライマリフォント優先、CJK・絵文字の既存フォールバック維持、同梱フォント欠落時の安全な縮退を検証する
- [x] 3.2 `Tests/TerminalUITests/` に Metal / Core Text 両レンダラーで Nerd Font グリフが描画・ラスタライズ（空グリフでないこと）される結合テストを追加し、`make test` が通ることを確認する
- [x] 3.3 `make app` でビルドした `Tabghostty.app` で `codeview`（`--icons nerd`）を起動し、フォルダ・ファイル・アクティビティバーのアイコンが `?` にならず正しく描画されることを目視確認する
- [x] 3.4 `openspec validate add-builtin-nerd-font --strict`、`make test`、`make app` がすべて通ることを確認する
