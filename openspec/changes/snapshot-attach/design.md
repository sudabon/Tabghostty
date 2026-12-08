# Design

## Context

動機は proposal.md「Why」を参照。要件は各 spec の delta を参照。ここでは、今のコードの形と、実装で守る制約だけを書く。

**デーモン（2026-12-08 時点のコード）**

- `Session.readLoop`（`internal/session/session.go`）は、チャンク（最大 32 KiB）ごとに `Ring.Write` → `parser.Feed` / `handleEvents` → `feedScreen` → `onOutput` の順に処理する。ロックは無い。`handleEvents` は色の問い合わせに答えるため PTY に書くことがある（`replyColorQueries`）。
- `onOutput` は `Manager` を経て `agentdetect` の `OnOutput` と `Hub.broadcastOutput` を呼ぶ。`broadcastOutput` は `c.mu` を取り、attach 中（`c.replaying`）なら `pending` に積み（4 MiB を超えたら overflow）、そうでなければ `Hub.send` → `enqueue` で送信キューに積む。キューが満杯なら待たずに切断する。
- attach（`ws.go` `handleClient`）は、クライアントの読み取りの goroutine の上で、`c.replaying` を立ててから `Ring.Bytes()` を読み、replay を送り（バイナリなら `waitForSendRoom` で待ちながら 1 MiB ずつ）、`flushAttachPending` で attach 中の出力を送る。`Ring.Write` は `onOutput` より前なので、「リングに入ったが、まだ `onOutput` されていないチャンク」が replay と `pending` の両方に入る隙間が今もある。
- `vtscreen` の ghostty 版（`ghostty.go`）は `WithMaxScrollbackLines(0)` で、continuation の記録は無い。`Screen` インターフェースの `Snapshot` は、状態検出用の正規化した行（`vtscreen.Snapshot`）を返す。libghostty の Terminal Snapshot とは名前がぶつかる。
- `capabilities.go`（`add-capabilities-handshake` design D3）が `caps` の一覧を 1 か所で作る。値は 1 行足せばよい。

**アプリ（Swift）**

- `TerminalController` は `.detached` / `.replaying` / `.live` の phase を持ち、`.replaying` の間は `output` を捨て、端末の応答（`ptyWrite`）とクリップボードへの書き込みを捨てる。端末は `private let terminal: VTTerminal` で、差し替えられない。
- `VTTerminal` は `ghostty_terminal_new` でしか作れない。callback（`installCallbacks`）、スクロールバック（`setMaxScrollback`）、Kitty Graphics（`configureKittyGraphics`、64 MiB）を init の中で設定している。
- `Frames.swift` の `BinaryKind` は `0x01`〜`0x03`。知らない先頭のバイトは JSON として読み、読めなければ捨てる。
- `caps` は `SessionStore.capabilities`（`add-capabilities-handshake` design D5）にある。attach は `sessions` を受けたときに行い、`hello` はその前に届く。

**Go のバインディングで見たもの**（`go.mitchellh.com/libghostty` `b13f277ddcb2`、モジュールのキャッシュを読んだだけ。tasks 1 で確かめ直す）

- `Terminal.Snapshot() ([]byte, error)`、`SnapshotBuf`、`SnapshotWriteTo`（どれも、端末へのほかの操作と直列にすること）
- `WithContinuationMaxBytes(limit)`、`Terminal.Compress(TerminalCompressionFull | Incremental)`、`CompressionActivity()`
- `NewSnapshotDecoder` / `NewSnapshotDecoderBytes`（Go のテストでデコードできる）、`SysSetDecodePng`
- `snapshot.h`: Snapshot の形式はライブラリとは別に版が付き、ABI の約束の外。Snapshot は Kitty Graphics の画像と配置も運ぶ。端末の Kitty の保存領域の既定は 10 MB。

## ADR に記録する判断（`docs/adr/0002-snapshot-attach.md` に写す）

ADR は実装の最初の作業で書く（tasks 2）。ここに、その中身になる判断を置く。

### ADR 0001 を見直す理由

ADR 0001 の不採用の理由と、今の状況は次のとおり。

| ADR 0001 の理由 | 今 | この change での扱い |
|---|---|---|
| 1. どのクライアントにも replay が残る（ブラウザ版、webtabinal 本体のデーモン） | `decouple-from-webtabinal` で、Tabghostty は同梱のデーモン（`ghostty` タグ）にだけつなぎ、ブラウザ版の UI も同梱しない。replay は、純 Go のデーモンへの差し替えと版ずれのときの予備だけになった | 解消。予備の replay は残す（リングバッファも残す） |
| 2. 得るものが小さい（転送量 91 %、時間は数 ms） | 変わらない | 受け入れる。目的は転送量ではなく、先頭の崩れと状態の欠落をなくすこと（正しさ） |
| 3. デーモンのメモリが約 2 倍 | 変わらない | アイドル 30 秒で圧縮（ADR の計測で 9.77 MB → 0.65 MB）。30 セッションで計測し `docs/performance.md` に記録する |
| 4. Snapshot の形式が ABI の約束の外 | 変わらない | libghostty-vt の版が完全に一致するときだけ使い、それ以外とデコードの失敗は replay に戻す |
| 4'. 状態が失われる問題は、報告された例がない | 全画面の UI（vim、Claude Code）を開いたまま再接続すると崩れることが分かった（指示書 F4.1） | 見直す条件「replay で状態が失われることによる表示の崩れが、実際に問題になる」も満たした |

### B（Snapshot）を採り、C（VT で描き直す）を採らない理由

ADR 0001 は、見直すときはまず C を検討するとした。C を推した理由は「ブラウザ版でも使える」と「転送量が小さい」だった。前者はブラウザ版を同梱しなくなったので意味を失った。後者は正しさに比べて小さい。一方で、C はフォーマッタが出力しない状態（書きかけのシーケンス、Kitty Graphics の画像など）を失う。B は、書きかけのシーケンスも含めて元の端末と同じに戻ることを ADR の計測（`snapshotRestoresAnUnfinishedSequence`）で確かめてある。よって B を採る。

### D1〜D3 の要点

- **D1**: デーモンのセッションの端末に、利用者と同じスクロールバックと continuation の記録を持たせ、アイドル 30 秒で圧縮する。状態検出の端末とは、まず 1 つにまとめる。純 Go のビルドでは Snapshot を作らない。
- **D2**: `feedMu` で「端末に入れてから送る」までを囲み、attach はその中で Snapshot を取って attach 済みにする。どのチャンクも Snapshot と live のどちらか一方にだけ入る。チャンクの通し番号で確かめる。
- **D3**: attach の `snapshot` に libghostty-vt の版を入れ、完全に一致するときだけ `0x04` / `0x05` で送る。`caps` に `snapshot:<版>` を出す。

状態: 採用。0001 を置き換える（0001 の状態は「置き換え（0002）」にする）。

## Goals / Non-Goals

**Goals:**

- Snapshot と replay のどちらで attach しても、最初の中身と live の出力の間に、抜けも重複も無いこと（D2）。replay の経路の今の隙間も、同じ仕組みで閉じる。
- `feedMu` の中で、どのクライアントも待たないこと（今の `enqueue` の性質を保つ）。
- 版ずれのどの組み合わせでも、黙って今の replay に戻ること（D7）。

**Non-Goals:**

- Snapshot を JSON のフレーム（base64）で送ること。Snapshot はバイナリの attach だけで使う。
- 設定の項目を足すこと（圧縮までの時間、continuation の上限、Snapshot の無効化）。
- Snapshot の転送量を減らすこと（圧縮した転送、差分の転送）。
- デーモンの端末で Kitty Graphics の PNG を読めるようにすること（D1 の確かめた結果しだいで、別の change）。

## Decisions

### D1. デーモンの端末（`internal/vtscreen`）

- `vtscreen.Options` に `ScrollbackLines` と `CompressAfter`（既定 30 秒。テストで短くする）を足す。`Manager.Create` は、セッションを作るときの `cfg.ScrollbackLines` を渡す。純 Go のビルド（`openCharm`）は、どちらも無視する。
- `openGhostty` は `WithMaxScrollbackLines(ScrollbackLines)` と `WithContinuationMaxBytes(64 KiB)` で端末を作る。continuation の上限を超えた書きかけのシーケンスがあるときは、エンコードが失敗するはずなので、その attach は replay に戻す（tasks 1 で失敗の仕方を確かめる）。
- Snapshot のエンコードは、`Screen` に足さず、別のインターフェース（例: `TerminalEncoder` の `EncodeTerminalSnapshot() ([]byte, error)`）にして、ghostty 版だけが実装する。既存の `Snapshot`（正規化した行）と名前を分ける。中では `s.mu` を取り、閉じた・使えない端末なら `ErrUnavailable`、panic は今の `Feed` と同じく `markUnavailableLocked` にする。
  - 代わりの案: `Screen` インターフェースに足す → 純 Go 版とテストの fake にも空の実装が要り、`vtscreen.Snapshot` と紛らわしい。採らない。
- `caps` 用に、`vtscreen` に「このビルドが Snapshot を作れるか」を返す関数を足す（ghostty 版は `LibraryVersion() != ""`、純 Go 版は `false`）。
- **状態検出の端末とまとめる**: 検出は画面の下端の行しか読まない（`readActiveLinesLocked` は active の領域だけを読む）ので、スクロールバックの有無は結果に影響しないはずである。`make screens` の差分が無く、`EngineParityTests` と `agentdetect` のテストがすべて通れば、まとめたままにする。通らなければ、検出用（スクロールバック 0）と attach 用の 2 つの端末に分け、同じチャンクを両方に入れる（ADR の計測で 5 MiB あたり数 ms）。
  - 代わりの案: 最初から分ける → メモリと CPU が 2 倍になるだけで、まとめて困る根拠がまだ無い。採らない。
- **アイドル時の圧縮**: 端末ごとに `time.AfterFunc(CompressAfter)` を持ち、`Feed` のたびに `Reset` する。発火したら `s.mu` を取り、閉じていなければ `Compress(TerminalCompressionFull)` を 1 回行う。`CompressionActivity()` が前回の圧縮から変わっていなければ何もしない。結果が `Unsupported` なら、その端末では以後試みない（ログは 1 回）。`Close` でタイマーを止める。
  - 代わりの案: `Manager` に、全セッションを数秒ごとに見回る goroutine を置く → `Manager` と `vtscreen` の両方を変えることになる。採らない。
  - 代わりの案: `Incremental` を何度も回す → アイドルのときだけ動くので、`Full` 1 回で足りる。採らない。
- **Kitty Graphics**: デーモンの端末は libghostty の既定（保存領域 10 MB、PNG を読む関数は登録しない）のままにする。PNG で送られた画像はデーモンの端末に残らず、Snapshot にも入らない見込みである。tasks 1 で確かめ、入らなければ README「既知の制約」に書く（指示書 D5）。

### D2. 一貫性（`internal/session`）

- `Session` に `feedMu sync.Mutex` と `outputSeq uint64` を足す。`readLoop` は次の順にする。

  ```
  parser.Feed(chunk) / handleEvents(events)   // feedMu の外（PTY に書くことがある）
  feedMu.Lock()
    outputSeq++
    Ring.Write(chunk)
    feedScreen(chunk)
    onOutput(s, chunk)                          // agentdetect.OnOutput と Hub.broadcastOutput
  feedMu.Unlock()
  ```

- `Ring.Write` を `feedMu` の中に移す（**前提**。指示書は `feedScreen`〜`onOutput` だけを挙げている）。リングを読むのは attach だけなので、`handleEvents` との順序が変わっても影響は無い。これで replay の経路も同じ保証になる。
- attach の始まりを 1 つの関数にする（例: `BeginAttach(wantSnapshot bool, mark func()) AttachStart`。`AttachStart` は `Snapshot []byte`、`Replay []byte`、`Seq uint64`）。`feedMu` の中で、(1) `wantSnapshot` で端末がエンコードできればエンコードし、できなければ（失敗はログに残して）`Ring.Bytes()` を写し、(2) `mark()`（そのクライアントを attach 済み・attach 中にする）を呼び、(3) その時点の `outputSeq` を `Seq` として返す。
- **ロックの順序**: `feedMu` → 端末の `s.mu` / `c.mu` / `h.mu`。`c.mu` を持ったまま `feedMu` を取るコードを書かない（型のコメントに書く）。
- **`feedMu` の中で待たない**: 中で呼ぶものは `Ring.Write`、端末への書き込み、`agentdetect` の `OnOutput`、`broadcastOutput`（`c.mu` と `enqueue`）だけである。`enqueue` は満杯なら切断する今の作りのまま。`agentdetect` の `OnOutput` が待たないことは tasks で確かめる。Snapshot と replay のメッセージの送信（`waitForSendRoom` で待つ）は、`BeginAttach` から戻った後、`feedMu` の外で行う。
- **エンコードの時間**: ADR の計測（Swift、release）で 5 MiB 相当 1.3 ms。Go から呼ぶ C の関数は同じなので同じ程度のはずである。圧縮した端末のエンコードが遅くならないかを含め、tasks で計測し、ADR 0002 と `docs/performance.md` に書く。
- **通し番号の確かめ方**: `onOutput` は `feedMu` の中で呼ばれるので、その中で読んだ `outputSeq` が、そのチャンクの番号になる。テストは `OnOutput` で番号を記録し、`BeginAttach` の `Seq` の次から抜けも重複も無いことを確かめる。番号はプロトコルには載せない（**前提**）。

### D3. プロトコル（`internal/server`）

- `clientMsg` に `Snapshot string \`json:"snapshot,omitempty"\`` を足す。
- attach の処理は次のとおり。

  ```
  wantSnapshot := msg.Binary && binarySID(sid) && vtscreen の Snapshot が使える && msg.Snapshot == vtscreen.LibraryVersion()
  start := s.BeginAttach(wantSnapshot, func() { c.mu の中で attach・replaying・binary・pending を初期化 })
  start.Snapshot != nil → sendSnapshotBinary（0x04…0x05、1 MiB ずつ、waitForSendRoom）
  それ以外              → 今の replay（バイナリ / JSON）
  flushAttachPending → state
  ```

  今は関数の先頭で立てている `c.attach` / `c.replaying` は、`mark` の中に移す。セッションが無いときの後始末は今と同じ。
- `ws_binary.go`: `binaryKindSnapshot = 0x04`、`binaryKindSnapshotDone = 0x05` を足し、`wsMessageType` の範囲を `0x01`〜`0x05` にする。JSON は `{` で始まるので、ぶつからない。先頭のコメントの表を直す。
- `capabilities.go`: 「Snapshot が使えるビルドなら `snapshot:` + `vtscreen.LibraryVersion()`」の 1 行を足す。端末がセッションごとに使えなくなることはあるが、それは attach ごとに replay に戻すので、`caps` はビルドだけで決める。
- 比べる版は `ghostty_version()` の文字列（`vtscreen.LibraryVersion()`、Swift の `GhosttySystem.version`）で、Snapshot の形式の版ではない（**前提**）。形式の版より厳しいが、安全側である。開発版の版（`1.1.0-dev+abc1234`）も文字列で完全に一致するときだけ使う。

### D4. アプリ（Swift）

- `Frames.swift`: `BinaryKind` に `.snapshot = 0x04`、`.snapshotDone = 0x05` を、`ServerFrame` に `.snapshot(sid:data:done:)` を足す。`TerminalOutgoingFrame.attach` に `snapshot: String?` を足し、nil なら JSON に `snapshot` を出さない。
- `SessionCoordinator`: `.snapshot` をそのセッションの `TerminalController` に渡す（`replay` と同じく受信ループから直接）。attach（新しいセッション、再接続、`attach_overflow`）のたびに、`store.capabilities` が `"snapshot:" + GhosttySystem.version` を含むかで、求める版（または nil）を `TerminalController.attach` に渡す。
- `TerminalCore.swift`: `VTTerminal` に、Snapshot のバイト列から作る init を足す。`ghostty_snapshot_decoder_new_buf` に `COMPRESS_HISTORY = true` と `KITTY_IMAGE_STORAGE_LIMIT = kittyImageStorageLimit`（64 MiB）を設定してデコードし、その後で `installCallbacks`、`setMaxScrollback`、`configureKittyGraphics` を行う。`sizeReport` はデコードした端末の大きさから作る。失敗は `VTError` を throw する。
- `TerminalController.swift`:
  - `terminal` を `var` にする。`Incoming` に `.snapshot([UInt8], done: Bool)` を足す。`Phase` は `.replaying` のまま使う。
  - `snapshotBuffer`（受け取り中のバイト列）と `snapshotDisabled`（このセッションでは以後求めない）を持つ。`attach()` と `connectionLost()` で `snapshotBuffer` を空にする。
  - `.replaying` 以外で届いた Snapshot は捨てる。`done` で `VTTerminal(snapshot:)` を作る。
    - 成功: 端末を差し替え（古い端末と、その上のエンコーダ・検索・選択・描画の読み取りを手放す）、配色を設定し直し、出た effect を捨て、ビューのグリッドがあれば `resize` し、入力モードと同期出力の保留を読み直し、全体を描き直し、検索中なら検索し直し、`.live` に移って `resize` を送る（今の replay の完了時と同じ順序）。
    - 失敗: `snapshotDisabled = true` にして、`attach()`（`snapshot` 無し）をやり直す。ログに残す。
  - 捨てる effect の振り分けは、今の `routeEffects` の「`.live` のときだけ」をそのまま使う。Snapshot の受信中も `.replaying` なので、応答とクリップボードは捨てられる。
- **大きさの違い**: 復元した端末は、デーモンの PTY の大きさ（ふつうは自分が最後に送った大きさ）である。すぐにビューのグリッドに `resize` し（折り返しが変わる）、`resize` フレームでプログラムに描き直させる。違うときの見え方は tasks 1 で確かめる（指示書 D5）。
- Snapshot の大きさの上限は設けない（**前提**）。デーモン側でスクロールバックの行数と Kitty の保存領域で抑えられている。

### D5. 一貫性と描画の確認の仕方

- デーモンの中で閉じる確認（Go）: 大量の出力を流すセッションに、WebSocket のテストクライアントで Snapshot の attach を繰り返し、Go のバインディングのデコーダで端末を作って live の出力を書き、出力が止まった後にデーモンの端末と画面（VT のフォーマッタの出力）が一致することを確かめる。
- Go と Swift の間の確認: `binary_frames.json` と同じく、Go のテストが作る基準のファイル（SGR の途中、UTF-8 の途中、alternate screen の中で取った Snapshot と、その後のバイト列と、期待する画面）を `daemon/internal/server/testdata/` に置き、Swift のテストが `VTTerminal(snapshot:)` で読む（**前提**）。基準のファイルは libghostty-vt の版に依存するので、版を記録し、Swift 側の版と違えば、`EngineParityTests` と同じく、作り直しを促すメッセージで失敗させる。

### D6. 作法（指示書 §1.1）

- 新しいファイル（テストを含む）の先頭に、`// Tabghostty:` で始まるコメントで、この change と spec の要件名を書く。
- `daemon/UPSTREAM.md` の「Tabghostty で加えた変更」の表に、変えたファイル（`vtscreen/ghostty.go`、`adapter.go`、`open_charm.go`、`session/session.go`、`manager.go`、`server/ws.go`、`ws_binary.go`、`capabilities.go`）と、足したファイルを書く。
- `ws_binary.go` の先頭のコメントの形式の表に `0x04` / `0x05` を足し、`wsMessageType` の説明を `0x01`〜`0x05` に直す。
- モジュールのパスと `cmd/webtabinal/` の構成は変えない。設定のキーは足さないので、`config.go`・設定画面・README の設定の節は変えない。

### D7. 版ずれ（指示書 §1.2）

| アプリ | デーモン | 何が起きるか |
|---|---|---|
| 新 | 古い（`hello` を送らない） | `caps` が空なので `snapshot` を付けない → replay |
| 新 | 新・純 Go（`TABGHOSTTY_DAEMON` で差し替え） | `caps` に `snapshot:` が無い → replay |
| 新 | 新・`ghostty` タグで、libghostty-vt の版が違う | `caps` の版が一致しない → `snapshot` を付けない → replay。付けて送っても、デーモンが版を比べて replay にする |
| 新 | 新・版が一致 | Snapshot。デコードに失敗したら replay に戻り、そのセッションでは以後求めない |
| 古い | 新 | 古いアプリは `snapshot` を送らない → replay。`hello` は未知のフレームとして捨てる。`0x04` / `0x05` は求めない限り届かない |

### D8. テストと計測

- Go（`make daemon-test` は純 Go と `-race -tags ghostty` の両方）
  - `vtscreen`（ghostty）: スクロールバックが残る、シーケンスの途中でエンコードできる（continuation）、アイドルで圧縮されメモリが減り、圧縮の前後で Snapshot の中身が同じ、閉じた端末はエンコードできない、純 Go 版はエンコードの口を持たない。
  - `session`: 大量の出力の中で `BeginAttach` を繰り返し、通し番号が `Seq + 1` から抜けも重複も無い（Snapshot と replay の両方）。`-race` で `feedMu` まわりの競合が無い。
  - `server`: attach の交渉（版の一致・不一致、`binary` 無し、端末が使えない、`snapshot` 無し）、1 MiB ずつの分割、`wsMessageType`、`caps` の `snapshot:<版>`（ghostty 版だけ）、D5 の一致の確認、止まったクライアントがほかを待たせない。
- Swift（`make test`、`make test-tsan`）
  - `VTTerminal(snapshot:)`: フィクスチャの往復、書きかけのシーケンスの続き、設定の当て直し、検索とリンク、壊れたバイト列、D5 の基準のファイル。
  - `TerminalController`: Snapshot → live、受信中の `output`・キー入力・応答・クリップボードを捨てる、`resize` の順序、デコードの失敗で replay に戻り以後求めない、overflow で同じ条件で求める。
  - `Frames` / `WSConnection` / `SessionCoordinator`: `0x04` / `0x05` の読み取り、attach の JSON の `snapshot` の有無、`caps` の一致・不一致・`hello` 無し。
- **TSan と race**（**前提**）: 指示書は「`make test-tsan` で `feedMu` まわりを確かめる」とするが、`feedMu` は Go のコードなので、競合の検査は `make daemon-test` の `-race -tags ghostty` で行う。`make test-tsan` は、Swift の端末の差し替えまわり（受信ループ、actor、描画の読み取り）の検査として実行する。
- **メモリ**: 30 セッション（エージェント風の出力 5 MiB、10,000 行）で、圧縮の前と後のデーモンの RSS と、libghostty の `GHOSTTY_TERMINAL_DATA_MEMORY_USAGE` の合計を測る。環境変数（ADR の `TABGHOSTTY_BENCH=1` と同じ形）で有効にするテストにし、結果を `docs/performance.md` に記録する。

## 指示書に無い判断（前提）

- `Ring.Write` も `feedMu` の中に移し、replay の経路も `BeginAttach` を通す（D2）。指示書は Snapshot の経路だけを挙げているが、同じ仕組みで replay の今の隙間（リングと `pending` の重複）も閉じられ、費用は 5 MiB の写しが `feedMu` の中に入るだけである。
- continuation の上限は 64 KiB（D1）。ADR の計測は 4,096 バイトだった。Kitty Graphics の 1 チャンク（base64 で最大 4,096 バイト）と、ふつうの OSC 52・OSC 8 を超える余裕を取った。超えたときは replay に戻る。
- デーモンの端末のスクロールバックは、セッションを作ったときの `scrollback_lines` で決める。後で設定を変えても、既存のセッションの端末は変えない（アプリ側は自分の上限で丸めるので、見える行数は設定どおりになる）。
- Snapshot はバイナリの attach だけで送る（D3）。JSON の経路では常に replay。
- 圧縮までの時間（30 秒）と continuation の上限は定数にし、設定に出さない。
- 「以後 Snapshot を求めない」は `TerminalController` がメモリに持つ。セッションが一覧から消えるか、アプリを終了するまで続く。再接続では消えない。
- 比べる版は `ghostty_version()` の文字列（D3）。
- デーモンの端末の Kitty Graphics は libghostty の既定のまま（D1）。デコードする側は、アプリの保存領域の上限（64 MiB）を使う（D4）。
- アプリ側で Snapshot の大きさの上限を設けない（D4）。
- `feedMu` の競合の検査は Go の `-race` で行い、`make test-tsan` は Swift 側に使う（D8）。
- Go と Swift の間の確認に、`binary_frames.json` と同じ形の基準のファイルを使う（D5）。
- チャンクの通し番号はデーモンの中だけで使い、プロトコルには載せない（D2）。
- `caps` の `snapshot:<版>` は、ビルドだけで決める（D3）。
- ADR 0001 の状態を「置き換え（0002）」に直す。本文は変えない。

## Risks / Trade-offs

- [デーモンのメモリが増える。出力が止まらないセッションが多いと、圧縮が効かない（30 セッションで最大約 290 MB）] → 30 秒止まったセッションは圧縮する。30 セッションで計測して `docs/performance.md` に記録し、問題になる値なら、圧縮までの時間を短くするか `Incremental` を使う change を別に起こす。
- [圧縮した端末のエンコードが遅く、`feedMu` を長く持つ] → tasks 1 と 9 で計測する。遅ければ、attach の直前に圧縮を解く必要があるかを含めて ADR 0002 に書き、設計を見直す。
- [スクロールバックを持たせると、リサイズで行が画面に引き戻され（resize pull）、リサイズの後の状態検出が今と変わる] → フィクスチャのテストはリサイズを含まないので検出できない。引き戻された画面はアプリが見せる画面と同じなので、正しい方向の変化と考える。実機の確認（tasks 12）で、全画面の UI と、リサイズ後の pill を確かめる。
- [PNG の Kitty Graphics が Snapshot に入らない] → replay では、リングに残っていれば戻っていた。tasks 1 で確かめ、入らなければ README に書く。直すなら `SysSetDecodePng` でデーモンに PNG を読ませる change を別に起こす（Open Questions）。
- [端末の差し替えで、古い端末を参照したままの読み取り（描画、検索、選択）が残る] → 差し替えは actor の中で行い、古い端末の上のオブジェクトをすべて手放す。`make test-tsan` で確かめる。
- [ロックの順序を誤るとデッドロックする] → 順序を D2 に決め、コメントに書く。`-race` 付きのテストで、attach と大量の出力と resize を並行させる。
- [版が一致しても、Snapshot が壊れていてデコードに失敗する] → replay に戻り、そのセッションでは以後求めない。ログに残す。
- [少ない出力のセッションでは、Snapshot のほうが replay より大きい（ADR: 64 KiB に対して 0.20 MB）] → 1 MiB 未満で 1 メッセージに収まり、時間の差は無い。受け入れる。

## Migration Plan

- データの移行は無い。`make install` の後も、デーモンを起動し直すまでは、新しいアプリは古いデーモンと replay で動く（D7）。作業の区切りでデーモンを入れ替えると Snapshot が使われる。
- 元に戻すときは、アプリとデーモンのどちらか一方を戻すだけでも、replay に戻る（D7）。

## Open Questions

- デーモンに PNG を読ませて、Kitty Graphics の画像も Snapshot に載せるか（tasks 1 の結果しだいで、別の change にする。この change の spec と作業は変わらない）。
