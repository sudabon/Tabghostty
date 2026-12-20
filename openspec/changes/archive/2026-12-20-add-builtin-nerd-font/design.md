# Design

## Context

Tabghostty は `libghostty-vt` を仮想端末エンジンとして使い、描画とフォント解決は Swift 側の `Sources/TerminalUI`（`FontResolver`、`MetalRenderer`、`CoreTextRenderer`、`GlyphAtlas`）が自前で行っている。Motivation については [proposal.md](./proposal.md) を参照。

現在の `FontResolver.fontForText(_:bold:italic:)` は、プライマリフォントがグリフを持たない場合に `CTFontCreateForString` のみでシステムフォントを検索する。macOS 標準フォントには Nerd Font の私用領域（PUA）グリフが存在しないため、既定の `Menlo` 等では `?` として描画される。一方、`MetalRenderer` と `CoreTextRenderer` の両方が `FontResolver.fontForText` を単一の入口として使っているため、`FontResolver` のフォールバック解決を拡張すれば両レンダラーの描画一致（Rendering parity）を保ったまま対応できる。

また、Tabghostty は `Vendor/` に外部バイナリを配置し、`scripts/fetch-*.sh` + `scripts/*.lock`（SHA-256 検証付き）を `make deps` から呼ぶ運用を採っている。

## Goals / Non-Goals

**Goals:**
- `Menlo` 等の未パッチ等幅フォントのまま、Ghostty・Rex と同等に Nerd Font v3 の全アイコンセット（Seti/Custom、Devicons、Font Awesome、Codicons、Octicons、Powerline、Material Design Icons 等）を文字化けなく描画する
- 既存の CJK・絵文字・通常 Unicode のフォールバック、プライマリフォント優先、Metal / Core Text 間の Rendering parity を壊さない
- ユーザー環境（Font Book / `~/Library/Fonts`）を変更せず、プロセスローカルで同梱フォントを読み込む
- リポジトリに約 2.4MB のバイナリフォントを直接コミットせず、既存の `make deps` / `Vendor/` 仕組みに乗せて再現可能に取得・検証する

**Non-Goals:**
- `font-codepoint-map` 相当のユーザー設定項目や設定画面 UI の追加
- Nerd Font の複数スタイル（Propo / Bold / Italic 等）の同梱（シンボル専用等幅フォント `SymbolsNerdFontMono-Regular.ttf` 1本で十分）
- グリフごとの独自スケーリング規則の作り込み（まず `SymbolsNerdFontMono` の等幅メトリクスで描画し、調整が必要なら別 change で扱う）

## Decisions

### D1. 同梱フォントは `SymbolsNerdFontMono-Regular.ttf` を採用し、`make deps` で取得・検証する
上流 `ryanoasis/nerd-fonts` のリリースに含まれる `NerdFontsSymbolsOnly.tar.xz`（または単体 `SymbolsNerdFontMono-Regular.ttf`、MIT ライセンス）を `scripts/nerd-font.lock`（バージョン・URL・SHA-256）と `scripts/fetch-nerd-font.sh` で取得し、`Vendor/SymbolsNerdFontMono-Regular.ttf`（および検証スタンプ `.tabghostty-nerd-font-verified` と `LICENSE`）として配置する。
- **代替案1**: `Sources/TerminalUI/Resources/` に 2.4MB の TTF を直接コミットする → Git 履歴が肥大化し、既存の `build-system` の「外部バイナリを Git 管理外にする」方針と反するため不採用。
- **代替案2**: システムの Nerd Font インストールを利用者に求める → Ghostty や Rex と比べて初期体験が劣り、Tabghostty 単体で完結しないため不採用。

### D2. フォントの探索経路とプロセスローカル読み込み（`CTFontManagerCreateFontDescriptorsFromURL`）
同梱フォントは OS へ永続登録せず、Core Text の `CTFontManagerCreateFontDescriptorsFromURL(_:)` で `CTFontDescriptor` を1回だけ取得してプロセス内でキャッシュし、`FontResolver` のインスタンスごとに `CTFontCreateWithFontDescriptor(descriptor, size, nil)` で現在の `font_size` に合わせた `CTFont` を生成する。

実行形態ごとの探索順は次のとおりにする（最初に存在したファイルを使う）：
1. 明示注入 URL（テスト用イニシャライザ引数 `symbolFontURL`）
2. `Bundle.main.url(forResource: "SymbolsNerdFontMono-Regular", withExtension: "ttf")`（`Tabghostty.app/Contents/Resources/`。`scripts/build-app.sh` が `Vendor/` からコピーする）
3. 環境変数 `TABGHOSTTY_NERD_FONT`（開発・CI での上書き用）
4. 開発実行 / `swift test` 用に、ソース位置またはカレントから相対の `Vendor/SymbolsNerdFontMono-Regular.ttf`

見つからない場合は `nil` とし、クラッシュせず従来のシステムフォールバックのみで動作する。

### D3. フォールバックの優先順位
`FontResolver.fontForText(_:bold:italic:)` の解決順を次の 4 段階にする：
1. **プライマリフォント優先**: `Self.canRender(text, with: base)` が真なら `base` を返す（利用者が `JetBrainsMono Nerd Font` 等を設定していればそちらが優先される）。
2. **PUA 範囲での同梱フォント優先**: `text` に私用領域スカラー（BMP PUA `U+E000...U+F8FF` または Supplementary PUA-A `U+F0000...U+FFFFD`）が含まれ、同梱 `symbolFont` で `Self.canRender(text, with: symbolFont)` が真なら `symbolFont` を返す。
   - ※ BMP PUA にある Apple ロゴ（`U+F8FF`）など macOS システムフォント固有の例外は、`SymbolsNerdFontMono` にグリフが無ければ自動的に次段階の `CTFontCreateForString` へ落ちる。
3. **システムフォールバック**: `CTFontCreateForString(base, ...)` を呼ぶ（CJK、絵文字、一般記号はこれまで通りここで解決）。
4. **最終フォールバック（非 PUA の Nerd 記号）**: 段階3で返ったフォントで `Self.canRender(text, with: systemFallback)` が偽であり、かつ同梱 `symbolFont` で `Self.canRender(text, with: symbolFont)` が真なら `symbolFont` を返す（IEC 電源記号 `U+23FB...U+23FE` 等の非 PUA Nerd Font 記号を救済する）。

- **代替案**: `CTFontCreateForString` の後にだけ同梱フォントを試す → システムに別の PUA フォントが中途半端に入っていた場合や、`CTFontCreateForString` がグリフを持たないまま代替フォントを返した場合に誤って拾うリスクがある。また毎回システムフォールバック検索を走らせるより PUA を先に同梱フォントへ当てる方が高速で確実。

### D4. レンダラーとグリフアトラスへの影響
`CoreTextRenderer` と `MetalRenderer` はいずれも `view.fonts.fontForText(...)` が返した `CTFont` をそのまま使ってシェーピング・描画・ラスタライズする。`GlyphAtlas` は `CTFont` ごとに `fontID` を割り当ててグレースケール R8 ページにキャッシュするため、同梱のモノクロシンボルフォントを追加してもシェーダーやアトラス構造の変更は不要。ただし `FontResolver` のインスタンス変更（`font_size` 変更時）には既存の `fontsIdentity` 監視でアトラスとシェープキャッシュが自動でクリアされる。

## Risks / Trade-offs

- [Nerd Font の一部グリフがセル幅よりわずかに広く、隣のセルと近づく] → `SymbolsNerdFontMono-Regular.ttf`（Mono 版）を選ぶことで 1 セル幅に収まるメトリクスを基本とし、Metal / Core Text の実機表示とテストで崩れを確認する。必要に応じて将来セル幅クランプを追加する。
- [オフライン環境で `make deps` を未実行のまま `make test` を回すと失敗する] → `Makefile` の `check-deps` で既存の `libghostty-vt` と同じく明確な案内（`make deps` を実行するよう促す）を出す。ランタイム自体はファイル欠落時もクラッシュしないよう安全に縮退させる。
- [上流 Nerd Fonts リリース URL の変更] → `scripts/nerd-font.lock` にバージョン・URL・SHA-256 を集約し、既存の `scripts/libghostty.lock` と同じ手順で差し替えられるようにする。
- [ライセンス遵守] → `SymbolsNerdFontMono-Regular.ttf` は MIT ライセンスのため、`build-app.sh` でライセンスファイルも `Contents/Resources/`（例: `SymbolsNerdFont-LICENSE`）へ同梱する。
