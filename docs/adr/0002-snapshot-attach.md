# ADR 0002: attach で Terminal Snapshot を送る

- ステータス: 採用（2026-12-09）。[ADR 0001](0001-snapshot-replay.md) を置き換える
- 関連: `openspec/changes/snapshot-attach`（design D1〜D8）、[ADR 0001](0001-snapshot-replay.md)
- 計測: `daemon/internal/session/snapshot_bench_test.go`（`TABGHOSTTY_BENCH=1`）、[docs/performance.md](../performance.md)

## 背景

ADR 0001（2026-11-09）は、デーモンの端末の Snapshot を attach で送る案 B を「今は採用しない」とした。replay（リングバッファのバイト列を流す）には、次の 2 つの問題が残っている。

- **先頭の崩れ**: リングバッファは区切りを考えずに古いバイトを捨てるので、replay の先頭がエスケープシーケンスや UTF-8 の途中から始まり、最初の行が崩れることがある。
- **状態の欠落**: リングバッファより前に設定された状態（alternate screen、スクロール領域、モード、SGR、タイトルなど）は戻らない。vim や Claude Code などの全画面の UI を開いたまま再接続すると、表示が崩れる。

その後の `decouple-from-webtabinal`（2026-11-28）で、Tabghostty がつなぐのは `ghostty` タグでビルドした同梱のデーモンだけになり、ブラウザ版の UI も同梱しなくなった。ADR 0001 の「再検討する条件」がそろったので、見直す。

### ADR 0001 を見直す理由

| ADR 0001 の理由 | 今 | この ADR での扱い |
|---|---|---|
| 1. どのクライアントにも replay が残る（ブラウザ版、webtabinal 本体のデーモン） | `decouple-from-webtabinal` で、Tabghostty は同梱のデーモン（`ghostty` タグ）にだけつなぎ、ブラウザ版の UI も同梱しない。replay は、純 Go のデーモンへの差し替えと版ずれのときの予備だけになった | 解消。予備の replay は残す（リングバッファも残す） |
| 2. 得るものが小さい（転送量 91 %、時間は数 ms） | 変わらない | 受け入れる。目的は転送量ではなく、先頭の崩れと状態の欠落をなくすこと（正しさ） |
| 3. デーモンのメモリが約 2 倍 | 変わらない | アイドル 30 秒で圧縮する（libghostty の値で 9.77 MB → 0.65 MB）。30 セッションで計測し [docs/performance.md](../performance.md) に記録する。計測の結果、この環境ではプロセスのメモリは下がらなかった（下の「計測」） |
| 4. Snapshot の形式が ABI の約束の外 | 変わらない | libghostty-vt の版が完全に一致するときだけ使い、それ以外とデコードの失敗は replay に戻す |
| 4'. 状態が失われる問題は、報告された例がない | 全画面の UI（vim、Claude Code）を開いたまま再接続すると崩れることが分かった | 見直す条件「replay で状態が失われることによる表示の崩れが、実際に問題になる」も満たした |

## 検討した方式

ADR 0001 と同じ 3 つである。

| | 方式 | attach でデーモンが送るもの | クライアントの処理 |
|---|---|---|---|
| A | 今のまま | リングバッファのバイト列（`replay`） | 新しい端末に書き込む |
| B | Snapshot | デーモンの端末の Snapshot（バイナリフレーム `0x04` / `0x05`） | `ghostty_snapshot_decoder_decode` で端末を作って差し替え、live に移る |
| C | VT で描き直す | デーモンの端末をフォーマッタ（VT）で作り直したもの（`replay`） | 今と同じく、新しい端末に書き込む |

### B を採り、C を採らない理由

ADR 0001 は、見直すときはまず C を検討するとした。C を推した理由は「ブラウザ版でも使える」と「転送量が小さい」だった。前者はブラウザ版を同梱しなくなったので意味を失った。後者は正しさに比べて小さい。一方で、C はフォーマッタが出力しない状態（書きかけのシーケンス、Kitty Graphics の画像など）を失う。B は、書きかけのシーケンスも含めて元の端末と同じに戻ることを、ADR 0001 の計測（`snapshotRestoresAnUnfinishedSequence`）と下の事前の確認で確かめた。よって B を採る。

## 決めたこと（design D1〜D3 の要点）

- **D1（デーモンの端末）**: `ghostty` タグのビルドで、各セッションの libghostty-vt の端末に、利用者と同じスクロールバック（`scrollback_lines`、既定 10,000 行。セッションを作ったときの値）と continuation の記録（上限 64 KiB）を持たせる。出力が 30 秒止まった端末は `Compress(Full)` で圧縮する。状態検出の端末とは 1 つにまとめる（下の「状態検出の端末とまとめた結果」）。純 Go のビルドは Snapshot を作らない。
- **D2（一貫性）**: セッションに `feedMu` とチャンクの通し番号を持たせ、`Ring.Write` → 端末への書き込み → `onOutput`（状態検出と配信）を `feedMu` の中で行う。attach は `feedMu` の中で Snapshot（または replay の中身）を取り、そのクライアントを attach 中にする。どのチャンクも「最初の中身に入り live に出ない」か「最初の中身に入らず live に出る」のどちらかになる。Snapshot と replay のメッセージの送信は `feedMu` の外で行う。
- **D3（プロトコル）**: attach に `"snapshot": "<libghostty-vt の版>"` を足す。デーモンは、`binary: true`、版の完全一致（`ghostty_version()` の文字列）、端末が使えること、エンコードの成功がそろったときだけ、Snapshot を 1 MiB ずつ `0x04`（途中）/ `0x05`（最後）で送る。それ以外は今の replay。`hello` の `caps` に `snapshot:<版>` を載せる（ビルドだけで決める）。アプリは `caps` の版が自分の版と完全に一致するときだけ `snapshot` を付け、デコードに失敗したら `snapshot` 無しで attach し直し、そのセッションでは以後求めない。

## 事前の確認（tasks 1.1〜1.6）

### 環境

| 項目 | 値 |
|---|---|
| 機種 | MacBook Pro（Apple M5、メモリ 32 GB） |
| macOS | 26.6.2 |
| ビルド | Go 1.27.4（`-tags ghostty`）、Swift 6.4（`swift test`、debug） |
| libghostty-vt | 1.0.0（`scripts/libghostty.lock`）。Go のバインディングは `go.mitchellh.com/libghostty` `b13f277ddcb2` |
| 確認日 | 2026-12-09 |

使い捨てのテスト（コミットしない）で確かめた。入力は ADR 0001 と同じ「エージェント風」の出力（SGR の色、日本語、折り返す長い行、スピナーの書き換え）である。

### 1.1 バインディングと 5 MiB のエンコード・デコード

- バインディングに必要なものはそろっている。cgo の薄い関数は要らない。
  - エンコード: `(*Terminal).Snapshot() ([]byte, error)`（`ghostty_snapshot_encode_alloc`）、`SnapshotBuf`、`SnapshotWriteTo`。どれも端末へのほかの操作と直列にする。
  - 端末の設定: `WithMaxScrollbackLines(uint)`、`WithMaxScrollbackBytes(uint)`、`WithContinuationMaxBytes(uint)`。
  - 圧縮: `(*Terminal).Compress(TerminalCompressionFull | Incremental) (TerminalCompressionResult, error)`、`CompressionActivity() (uint64, error)`、`MemoryUsage() (MemoryUsage, error)`。
  - デコード（Go のテスト用）: `NewSnapshotDecoderBytes([]byte)`、`SetCompressHistory`、`SetKittyImageStorageLimit`、`Decode() (*Terminal, error)`。
- **`WithMaxScrollbackLines` だけでは足りない。** libghostty の既定のバイト数の上限（実際には 1 ページ）が先に効き、5 MiB を書いてもスクロールバックは 579 行だった。アプリの `VTTerminal.setMaxScrollback` と同じく、`WithMaxScrollbackBytes` で上限を外してから行数を設定する。外すと 9,687 行（ページ単位の削除のため 10,000 行より少し少ない）になった。
- 120×40・スクロールバック 10,000 行の端末に 5 MiB を書くと、Snapshot は 4.79 MB、エンコードは 1.36 ms（中央値）。履歴を圧縮しながらデコードした端末と元の端末の VT のフォーマッタの出力（extras はすべて）は一致した。

### 1.2 continuation の上限を超えた書きかけのシーケンス

- 上限（64 KiB）を超える書きかけの OSC 52（約 133 KiB）の途中では、エンコードは `GHOSTTY_INVALID_VALUE`（Go では `*libghostty.Error`、`ResultInvalidValue`）で失敗する。部分的な Snapshot は返らない。
- 上限以内の書きかけの OSC 52（約 1 KB）はエンコードできる。
- 上限を超えた後でも、シーケンスが終わって ground に戻れば、またエンコードできる（その後の SGR の途中でも成功した）。
- よって、design D1 の「エンコードに失敗したら、その attach は replay に戻す」で足りる。失敗はその attach だけで、端末を使えなくする必要はない。

### 1.3 Kitty Graphics の画像

デーモンと同じ設定（libghostty の既定、PNG を読む関数は登録しない）の Go の端末に、RGBA（`f=32`）と PNG（`f=100`）の画像を送り、アプリと同じ設定（`COMPRESS_HISTORY`、保存領域 64 MiB）でデコードした。

| 画像の形式 | デーモンの端末に残るか | Snapshot に入るか（`KITTY_IMAGES_PRIMARY` と配置） |
|---|---|---|
| RGBA / RGB（`f=32` / `f=24`） | 残る | 入る（画像 1 つ、配置 1 つ。セルのピクセルの大きさが 0 でも同じ） |
| PNG（`f=100`） | 残らない（PNG を読めないので受け付けない） | 入らない |

`kitten icat` などは PNG で送るので、Snapshot で attach したタブでは、その画像は戻らない。README「既知の制約」に書く。直すなら、`SysSetDecodePng` でデーモンに PNG を読ませる change を別に起こす。

### 1.4 端末の大きさとビューの大きさが違うとき

120×40 で作った Snapshot を復元し、すぐに 100×30 と 140×50 に `resize` した。比べる相手は、同じバイト列を書いた 120×40 の端末を同じ大きさに `resize` したものである。

| 画面 | 100×30 | 140×50 |
|---|---|---|
| primary（スクロールバックあり、長い行） | plain の出力・カーソル（0, 29）が一致 | plain の出力・カーソル（0, 49）が一致 |
| alternate screen | alternate のまま。plain の出力・カーソル（9, 9）が一致 | alternate のまま。plain の出力・カーソル（9, 19）が一致 |

復元した端末は、元の端末と同じように折り返し直される。design D4 の順序（差し替え → ビューのグリッドに `resize` → `resize` フレームでプログラムに描き直させる）で問題は無い。

### 1.5 圧縮した端末のエンコードの時間

| 端末（エージェント風 5 MiB、10,000 行） | エンコード（中央値、9 回） | 端末のメモリ（libghostty の resident） |
|---|---|---|
| 圧縮しない | 1.36 ms | 9.77 MB（10,240,000 バイト） |
| `Compress(Full)` の後 | 1.66 ms | 0.65 MB（679,576 バイト） |

- `Compress(Full)` は `Complete` を返した。圧縮した端末をエンコードしても、端末は解凍されたままにならない（libghostty の resident は 0.65 MB のまま。プロセスのメモリについては下の「計測」）。`CompressionActivity()` もエンコードでは変わらない。
- 圧縮した端末のエンコードは約 2 割遅いが、2 ms 未満で、`feedMu` の中で行ってよい（目安の数 ms に収まる）。design D2 は変えない。

### 1.6 配色の当て直しと、プログラムが変えた色

プログラムが OSC 10 / 11 / 4 で色を変えた端末の Snapshot を復元し、アプリの配色（`setColors` と同じ `GHOSTTY_TERMINAL_OPT_COLOR_*`）を設定した。

- 実効の前景色・背景色（`GHOSTTY_TERMINAL_DATA_COLOR_FOREGROUND` / `BACKGROUND`）は、OSC で変えた色のまま。既定の色（`*_DEFAULT`）はアプリの配色になった。
- パレットも、OSC 4 で変えた番号はその色のまま、変えていない番号はアプリの配色になった。

`setColors` は既定の色だけを変え、OSC の上書きを消さない。terminal-engine「Terminal from snapshot」のとおり、復元した後に配色を設定し直せばよい。

### 状態検出の端末とまとめた結果（tasks 3.4）

状態検出の端末と attach 用の端末は、**1 つにまとめたままにした**（分けなかった）。

- フィクスチャを流す画面モデル（`agentdetect` の `replayFixture` と `-update-screens`）を、セッションと同じスクロールバック（10,000 行）を持つ設定に変えた。
- `make screens` を実行しても、`daemon/tests/fixtures` と `Tests/Fixtures` の `screen.txt` / `screen.meta.json` に差分は無かった（26 件）。
- `go test -race -tags ghostty ./internal/agentdetect/...` と `swift test --filter EngineParityTests` はすべて通った。

検出が読むのは画面の active の領域だけなので、スクロールバックがあっても正規化した画面と検出の結果は変わらない。リサイズで行が画面に引き戻される（resize pull）ときの違いは、フィクスチャに含まれないので実機で確かめる（tasks 12.3）。

## 計測（tasks 9）

30 セッション（本物の PTY、エージェント風の出力 5 MiB、120 列 × 40 行、リングバッファ 5 MiB）で測った。手順と環境は [docs/performance.md](../performance.md)「デーモンの端末のメモリと Snapshot のエンコード（snapshot-attach）」。

| 30 セッション × 5 MiB | プロセスの footprint の増分 | libghostty の端末（1 セッション） | エンコード（中央値） |
|---|---|---|---|
| スクロールバック 0 行（この ADR の前） | 189 MB | 11.7 MB（0.39 MB） | 0.07 ms |
| スクロールバック 10,000 行、圧縮の前 | 514 MB | 293 MB（9.77 MB） | 3.3〜3.4 ms |
| スクロールバック 10,000 行、圧縮の後 | 522 MB | 19.4 MB（0.65 MB） | 2.8〜4.2 ms |

- スクロールバックを持たせると、30 セッションでプロセスの footprint が約 325 MB（1 セッションあたり約 10.8 MB）増えた。リングバッファ（150 MB）は変わらないので、その上に 2 倍強が乗る。
- **アイドル時の圧縮は、libghostty の値（9.77 MB → 0.65 MB）を下げたが、プロセスの footprint と RSS は下げなかった。** 圧縮したページの物理メモリが OS に返されていない（libghostty のページの領域の dirty は変わらず、reclaimable になったのはごく一部）。この環境（macOS 26.6.2、Apple M5、libghostty-vt 1.0.0）では、ADR 0001 の理由 3（デーモンのメモリ）への対策として、圧縮は効いていない。
- エンコードは 10,000 行で数 ms で、`feedMu` の中で行ってよい範囲だった（design D2 は変えない）。

## 結論

**B（attach で Terminal Snapshot を送る）を採用する。** ADR 0001 は置き換える。

- `ghostty` タグのデーモンでは、タブを開いたときと再接続したときに Snapshot で attach する。先頭の崩れと状態の欠落は起きない。
- 純 Go のデーモン、`hello` を送らない古いデーモン、libghostty-vt の版が違うとき、エンコードやデコードに失敗したときは、今の replay に戻る。replay の制約（先頭の崩れ、状態の欠落）はそのときだけ残る。
- デーモンのメモリは、30 セッションで約 325 MB 増える。アイドル時の圧縮は入れたが、この環境ではプロセスのメモリを下げなかった（上の「計測」）。理由 3 の費用は、今のところ下がらないまま受け入れている。
- PNG の Kitty Graphics の画像は Snapshot に入らない（1.3）。

### 再検討する条件

- デーモンのメモリ（30 セッションで約 325 MB の増分）が問題になる。圧縮がプロセスのメモリを下げない原因（libghostty-vt の版、ページの返し方）を確かめて報告するか、`scrollback_lines` の既定や裏のセッションの扱いを見直す change を起こす。
- libghostty-vt が Snapshot の形式の互換性を約束する（版の完全一致を、形式の版の一致に緩められる）。
- PNG の Kitty Graphics の画像を Snapshot で戻す必要が出る（デーモンに PNG を読ませる）。
