# Tasks

> 対象の spec: bundled-daemon「libghostty-vt screen model」「Binary output frames format」「Snapshot attach」「Attach boundary consistency」、daemon-connection「Binary output frames」、terminal-session「Attach starts a fresh replay」「No terminal responses during replay」「Recover from attach overflow」、terminal-clipboard「OSC 52 clipboard access」、terminal-engine「Terminal from snapshot」。方針は design D1〜D8。
> 前提: `add-capabilities-handshake`（`hello` と `caps`、`capabilities.go`、`SessionStore.capabilities`）が実装済みであること。アーカイブは `add-capabilities-handshake` の後に行う。

## 1. 事前の確認（コードを変える前に）

- [x] 1.1 `go.mitchellh.com/libghostty`（`daemon/go.mod` の版）の `Terminal.Snapshot()`・`SnapshotWriteTo`・`WithContinuationMaxBytes`・`Compress`・`CompressionActivity`・`NewSnapshotDecoderBytes` の実際のシグネチャを読み、使い捨てのテスト（`-tags ghostty`、コミットしない）で、120×40・スクロールバック 10,000 行の端末に 5 MiB を書いてエンコードとデコードができることを確かめる。圧縮がバインディングにあるか、cgo の薄い関数が要るかを決め、結果を ADR 0002 の下書きに書く
- [x] 1.2 同じ使い捨てのテストで、continuation の上限（64 KiB）を超える書きかけのシーケンス（長い OSC 52）の途中でエンコードしたときの結果（エラーの種類、または上限で切れた continuation）を確かめ、design D1 の「replay に戻す」で足りるかを ADR 0002 の下書きに書く
- [x] 1.3 Kitty Graphics の画像が Snapshot に入るかを確かめる。デーモンと同じ設定の Go の端末（PNG を読む関数は無し）に、RGBA の画像と PNG の画像を送り、エンコードしたものを Swift の `VTTerminal` の設定でデコードして、`KITTY_IMAGES_PRIMARY` と配置が残るかを見る。結果（入る・入らない・形式による）を ADR 0002 の下書きに書き、入らないものがあれば 10.3 の README の記述に回す
- [x] 1.4 Snapshot を作ったときの端末の大きさとビューの大きさが違うとき（120×40 で作り、100×30 と 140×50 のビューで復元）の見え方を、Swift の使い捨てのテストで確かめる。デコードした直後に `resize` したときの画面（折り返し、カーソル、alternate screen）を記録し、design D4 の順序（差し替え → `resize` → `resize` フレーム）で問題が無いかを ADR 0002 の下書きに書く
- [x] 1.5 圧縮した端末（`Compress(Full)` の後）のエンコードの時間を、圧縮しない端末と比べて測る（中央値）。`feedMu` の中で行ってよい時間か（目安: 10,000 行で数 ms）を ADR 0002 の下書きに書き、大きく超えるなら design D2 を見直してから先に進む
- [x] 1.6 アプリの配色（`setColors`）を、Snapshot から作った端末に設定したとき、プログラムが OSC 10/11/4 で変えた色が残ることを Swift の使い捨てのテストで確かめる。残らなければ、terminal-engine「Terminal from snapshot」の配色の扱いを直してから先に進む

## 2. ADR 0002（最初の成果物）

- [x] 2.1 `docs/adr/0002-snapshot-attach.md` を書く（状態: 採用、0001 を置き換え）。design「ADR に記録する判断」の、見直す理由の表、B を採り C を採らない理由、D1〜D3 の要点と、1.1〜1.6 の結果を書く。0001 の形（背景・検討した方式・計測・比較・結論）に合わせ、9 の計測の結果を書く節を空けておく
- [x] 2.2 `docs/adr/0001-snapshot-replay.md` のステータスの行を「置き換え（<書いた日>、ADR 0002）」に直す（本文は変えない）。2.1 と合わせて、0001 から 0002 へのリンクがたどれることを確かめる

## 3. デーモン: 端末（`internal/vtscreen`。design D1）

- [x] 3.1 `daemon/internal/vtscreen/ghostty_snapshot_test.go`（新規、`//go:build ghostty`、先頭に `// Tabghostty:` のコメント）に次のテストを書き、今のコードで失敗する（コンパイルエラーを含む）ことを `cd daemon && go test -tags ghostty ./internal/vtscreen/` で確かめる
  - (a) `ScrollbackLines: 10000`、40 行の画面に 500 行を書き、エンコードしてデコードした端末のスクロールバックに、画面から出た行が順に残る
  - (b) `plain ESC[3` や `plain E6 97` の後でエンコードでき、デコードした端末と元の端末に残りのバイトを書くと、VT のフォーマッタの出力が一致する
  - (c) `CompressAfter` を短くして出力を止めると、`GHOSTTY_TERMINAL_DATA_MEMORY_USAGE` が減り、圧縮の前後でエンコードしたものをデコードした中身が一致する。`Close` の後にタイマーが動かない
  - (d) 閉じた端末・使えなくなった端末はエンコードできず、`ErrUnavailable` を返す
- [x] 3.2 `adapter.go` の `Options` に `ScrollbackLines` と `CompressAfter` を足し、`ghostty.go` で `WithMaxScrollbackLines`・`WithContinuationMaxBytes(64 KiB)`・エンコードの口（`Screen` とは別のインターフェース）・アイドル時の圧縮を design D1 のとおりに作る。`open_charm.go` に「Snapshot を作れない」を返す関数を足す。3.1 が通り、`go test ./internal/vtscreen/`（純 Go）も通ることを確かめる
- [x] 3.3 `internal/session/manager.go` の `Create` で、`cfg.ScrollbackLines` を画面モデルに渡す。`go test -tags ghostty ./internal/session/` が通ることを確かめる
- [x] 3.4 状態検出の端末とまとめたままでよいかを確かめる。`make screens` を実行して `git diff --stat daemon/tests/fixtures Tests/Fixtures` に差分が無いこと、`cd daemon && go test -race -tags ghostty ./internal/agentdetect/...` と `swift test --filter EngineParityTests` が通ることを確かめる。通らなければ、design D1 のとおり端末を分け、同じ確認をやり直す。結果を ADR 0002 に書く

## 4. デーモン: 一貫性（`internal/session`。design D2）

- [x] 4.1 `daemon/internal/session/attach_test.go`（新規、`// Tabghostty:` のコメント）に、大量の出力（番号付きの行を流し続けるシェルのコマンド）の中で `BeginAttach` を 100 回繰り返し、`OnOutput` で記録した通し番号が、各 attach の `Seq + 1` から抜けも重複も無く続くテストを、Snapshot と replay の両方について書く。今のコードで失敗する（コンパイルエラーを含む）ことを確かめる
- [x] 4.2 `session.go` に `feedMu`・`outputSeq`・`BeginAttach` を足し、`readLoop` を design D2 の順序にする（`Ring.Write` も `feedMu` の中、`parser.Feed` / `handleEvents` は外）。型のコメントにロックの順序を書く。`cd daemon && go test -race -tags ghostty ./internal/session/` と `go test ./internal/session/` で 4.1 と既存のテストが通ることを確かめる
- [x] 4.3 `feedMu` の中で呼ぶもの（`agentdetect` の `Engine.OnOutput`、`Hub.broadcastOutput`）が待たないことをコードで確かめ（チャネルの送信、ロックの待ちが無いこと）、待つものがあれば `feedMu` の外に出す。確かめた結果を `session.go` のコメントに 1 行で書く

## 5. デーモン: プロトコル（`internal/server`。design D3）

- [x] 5.1 `daemon/internal/server/snapshot_attach_test.go`（新規、`//go:build ghostty`、`// Tabghostty:` のコメント）に次のテストを書き、今のコードで失敗することを確かめる
  - (a) `binary: true` と一致する `snapshot` で、`0x04`…`0x05` が届き、`0x02` / `0x03` が届かない。その後に attach 中の出力が `0x01`、続いて `state`
  - (b) 版の不一致、`binary` 無し、`MarkScreenUnavailable` の後、`snapshot` 無しでは replay（今と同じ形）
  - (c) 2.5 MiB の Snapshot が 1 MiB・1 MiB・0.5 MiB（`0x04`・`0x04`・`0x05`）に分かれ、つなぐとエンコードしたものと一致する。1 MiB 以下は `0x05` 1 つ
  - (d) `hello` の `caps` と `GET /api/capabilities` に `snapshot:<vtscreen.LibraryVersion()>` がある
  - (e) alternate screen に切り替えてスクロール領域を設定した後、リングバッファより多く出力したセッションに Snapshot で attach し、Go のデコーダで作った端末が alternate screen で、画面がデーモンの端末と一致する
- [x] 5.2 `ws_binary.go` に `0x04` / `0x05` と Snapshot の送信（1 MiB ずつ、`waitForSendRoom`）を足し、`wsMessageType` の範囲を `0x01`〜`0x05` にし、先頭のコメントの表と説明を直す。`ws_binary_test.go` に、`0x04` / `0x05` がバイナリのメッセージになり、JSON がテキストのままになるケースを足す。`testdata/binary_frames.json` に `0x04` / `0x05` の基準を足し、`Tests/DaemonClientTests/BinaryFrameTests.swift` が読む形を崩さないことを確かめる
- [x] 5.3 `ws.go` の `clientMsg` に `Snapshot` を足し、attach を design D3 のとおり `BeginAttach` に通す（`c.attach` / `c.replaying` の初期化を `mark` に移す）。`capabilities.go` に `snapshot:<版>` の 1 行を足す。5.1 と既存の `server` のテストが、`go test -race -tags ghostty ./internal/server/` と `go test ./internal/server/`（純 Go。(d) は `snapshot:` が無いことを確かめる別のテストにする）で通ることを確かめる
- [x] 5.4 止まったクライアントが、ほかのクライアントの attach とセッションの読み取りを待たせないテストを足す（片方のクライアントは読まず、もう片方が attach を繰り返す。読まない方は切断され、もう片方の attach は終わる）。`go test -race -tags ghostty ./internal/server/ -run Stalled` で通ることを確かめる

## 6. アプリ: Snapshot から端末を作る（`TerminalCore.swift`。design D4）

- [x] 6.1 `Tests/TerminalCoreTests/VTTerminalSnapshotTests.swift`（新規）に、terminal-engine「Terminal from snapshot」のシナリオのテストを書く（フィクスチャの往復で plain と VT の出力が一致、SGR と UTF-8 の途中からの続き、スクロールバック 100 行の上限と DA1 の応答が書き込みの後に 1 つ届く、`needle` の検索とリンクの検出が元と同じ、壊れたバイト列で throw して端末を作らない）。`swift test --filter VTTerminalSnapshotTests` で失敗する（コンパイルエラーを含む）ことを確かめる
- [x] 6.2 `VTTerminal` に Snapshot から作る init を足す（`COMPRESS_HISTORY`、`KITTY_IMAGE_STORAGE_LIMIT`、その後で callback・スクロールバック・Kitty Graphics を設定）。6.1 が通ることを確かめる

## 7. アプリ: 受信と差し替え（`Frames`・`WSConnection`・`SessionCoordinator`・`TerminalController`。design D4）

- [x] 7.1 `Tests/DaemonClientTests/` に、`0x04` / `0x05` が `.snapshot(sid:data:done:)` になること、`attach` の JSON が `snapshot` を nil なら出さず、あれば `"snapshot":"1.0.0"` を出すこと、`SessionCoordinator` が `caps` に `snapshot:<自分の版>` があるときだけ版を渡すこと（`snapshot:1.1.0` のとき、`hello` 無しのとき、純 Go のときは渡さない）、`0x04`・`0x04`・`0x05` がほかのセッションの `0x01` と混ざっても順に届くことのテストを書き、失敗することを確かめる
- [x] 7.2 `Frames.swift`・`WSConnection.swift`・`SessionCoordinator.swift` を design D4 のとおりに変え、7.1 と既存の `swift test --filter DaemonClientTests` が通ることを確かめる
- [x] 7.3 `Tests/TerminalCoreTests/TerminalControllerTests.swift` に、Snapshot → live（`0x05` までは端末に書かない、`0x05` の後に `resize` を送る）、受信中の `output` を捨てる、受信中のキー入力・端末の応答（`ESC[c`、`ESC[6n` を含む Snapshot）・OSC 52 の書き込みを送らない、デコードの失敗で `snapshot` 無しの attach をやり直し、以後の attach（`connectionLost` の後、`handleAttachOverflow`）でも付けない、Snapshot を求めた attach に replay が返っても live になる、overflow で同じ条件で求め直す、のテストを書き、失敗することを確かめる
- [x] 7.4 `TerminalController.swift` を design D4 のとおりに変える（`terminal` を `var`、`Incoming.snapshot`、`snapshotBuffer`、`snapshotDisabled`、差し替えの順序）。7.3 と既存の `swift test --filter TerminalCoreTests` が通ることを確かめる

## 8. 一貫性と崩れのテスト（指示書 F4.5。design D5）

- [x] 8.1 Go の一致の確認: `internal/server` に、大量の出力を流すセッションへ Snapshot の attach を 100 回繰り返し、各回で Go のデコーダで作った端末に live の出力を書き、出力が止まった後にデーモンの端末と VT のフォーマッタの出力が一致するテストを足す。`go test -race -tags ghostty ./internal/server/ -run Consistency` で通ることを確かめる
- [x] 8.2 Go と Swift の間の基準のファイル: Go のテストに `-update-snapshot-vectors` のフラグを足し、alternate screen の中・SGR の途中・UTF-8 の途中で取った Snapshot、その後のバイト列、期待する plain の画面、libghostty-vt の版を `daemon/internal/server/testdata/snapshot_attach/` に書く。Swift の `Tests/TerminalCoreTests/` に、それを `VTTerminal(snapshot:)` で読み、後のバイト列を書いて期待する画面になることと、版が違えば作り直しを促すメッセージで失敗することのテストを足す。`swift test --filter SnapshotAttachVectorTests` で通ることを確かめる
- [x] 8.3 アプリ側の一致の確認: `TerminalController` に、Snapshot（エンコードしたもの）と、その後の出力を渡した最終画面が、同じバイト列をすべて書いた端末の画面と一致することを、`EngineParityTests` と同じ正規化（`ScreenNormalizer`）で比べるテストを、フィクスチャの全件で足す。`swift test --filter TerminalControllerTests` で通ることを確かめる
- [x] 8.4 版ずれで replay に戻ることを確かめるテストがそろっていることを確認する（版の不一致: 5.1 (b) と 7.1、デコードの失敗: 7.3、`ghostty` タグ無しのデーモン: 5.3 の純 Go のテスト、`hello` を送らないデーモン: 7.1）。足りないものがあれば足し、`make daemon-test` と `make test` で通ることを確かめる

## 9. 計測（design D8）

- [x] 9.1 `TABGHOSTTY_BENCH=1` のときだけ動く Go のテストで、30 セッション（エージェント風の出力 5 MiB、10,000 行）のデーモンの RSS と、libghostty の端末のメモリの合計を、圧縮の前と後で測る。あわせて、`BeginAttach` のエンコードの時間（中央値）を測る
- [x] 9.2 結果を `docs/performance.md` に、ADR 0001 の計測の表と同じ形（環境・手順・結果）で記録し、ADR 0002 の計測の節にも要点を書く。今のリングバッファ（5 MiB × 30）と比べた増減を書く

## 10. 作法と文書（指示書 §1.1。design D6）

- [x] 10.1 新しく作ったファイル（`ghostty_snapshot_test.go`、`attach_test.go`、`snapshot_attach_test.go`、`testdata/snapshot_attach/` を作るテストなど）の先頭に `// Tabghostty:` のコメント（出どころ、この change、spec の要件名）があることを `grep -L '^// Tabghostty:'` で確かめる
- [x] 10.2 `daemon/UPSTREAM.md` の「Tabghostty で加えた変更」の表に、追加したファイルと変更したファイル（`vtscreen/ghostty.go`、`adapter.go`、`open_charm.go`、`session/session.go`、`manager.go`、`server/ws.go`、`ws_binary.go`、`capabilities.go`、`testdata/binary_frames.json`）を、この change の名前とともに書く。モジュールのパスと `cmd/webtabinal/` の構成を変えていないこと、設定のキーを足していないことを `git diff --stat` で確かめる
- [x] 10.3 README「既知の制約」の「replay の境界」を、「`ghostty` タグのデーモンでは Snapshot で attach するので起きない。純 Go のデーモンと版ずれのときだけ replay になり、従来の制約が残る」という内容に書き直し、ADR 0002 へのリンクにする。1.3 で Kitty Graphics の画像が入らないと分かったら、その制約も書く

## 11. 版ずれ（指示書 §1.2。design D7）

- [x] 11.1 （要手動確認）`make install` の前に、新しいアプリを今動いている古いデーモンにつなぎ、タブの一覧・入出力・タブを開いたときの表示が今までどおりで、`attach` に `snapshot` が付かないこと（`log stream` かデバッグのログ）を確かめる
- [x] 11.2 （要手動確認）純 Go のデーモン（`cd daemon && go build -o bin/tabghostty-daemon-purego ./cmd/webtabinal`。`bin/` は git の管理外）を `TABGHOSTTY_DAEMON` で同梱したアプリで、`GET /api/capabilities` に `snapshot:` が無く、タブが replay で開くことを確かめる（トークンはログやメモに残さない）

## 12. 最終の検証（指示書 F4.6）

- [x] 12.1 `make daemon-test`（純 Go と `-race -tags ghostty`）、`make screens` の後の差分なし、`make test`、`make test-tsan` がすべて通ることを確かめる（`feedMu` の競合は `-race`、端末の差し替えは TSan で見る。design D8）
- [x] 12.2 （要手動確認）`make install` の後、作業の区切りでデーモンを入れ替える（実行中のセッションが切れる）。vim と Claude Code の全画面の UI を開いたままアプリを終了して起動し直し、表示が崩れずに戻ること、キー入力がそのプログラムに届くことを確かめる
- [x] 12.3 （要手動確認）大量の出力（例: `yes | head -c 20000000`）を流したタブや、日本語と色の多い出力のタブを開き直して、最初の行が崩れないことを確かめる。ウィンドウの大きさを変えた後に開き直しても崩れず、エージェントのタブの pill がリサイズの前後で変わらないことを確かめる（design の Risks）
- [x] 12.4 （要手動確認）11.1 の古いデーモン（または Snapshot 非対応のデーモン）に、今までどおりつながることを、最終のビルドでもう一度確かめる
