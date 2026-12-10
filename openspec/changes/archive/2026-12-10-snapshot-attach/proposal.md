# Proposal: attach で libghostty-vt の Snapshot を送り、画面の崩れと状態の欠落をなくす

## Why

タブを開いたときと再接続したときの replay には、2 つの問題がある。

1. **先頭の崩れ**: リングバッファは区切りを考えずに古いバイトを捨てるので、replay の先頭がエスケープシーケンスや UTF-8 の途中から始まり、最初の行が崩れることがある。
2. **状態の欠落**: リングバッファより前に設定された状態（alternate screen、スクロール領域、モード、SGR、タイトルなど）は戻らない。vim や Claude Code などの全画面の UI を開いたまま再接続すると、表示が崩れる。

ADR 0001（2026-11-09）は、デーモンの端末の Snapshot を送る案 B を「今は採用しない」とした。最大の理由は「どのクライアントにも replay の経路が残る」ことだった。その後の `decouple-from-webtabinal`（2026-11-28）で、Tabghostty がつなぐのは `ghostty` タグでビルドした同梱のデーモンだけになり、ブラウザ版の UI も同梱しなくなった。replay は「`ghostty` タグ無しのデーモン（`TABGHOSTTY_DAEMON` で差し替えたとき）」と「アプリとデーモンの版ずれ」のときの予備としてだけ残る。見直す条件がそろったので、案 B を採る。残る費用（デーモンのメモリ、Snapshot の形式が ABI の約束の外）は、アイドル時の圧縮と、版の完全一致の交渉で抑える。

## What Changes

- **デーモンの端末を Snapshot が取れる形にする**（`ghostty` タグのビルドだけ）
  - 各セッションの libghostty-vt の端末に、利用者と同じスクロールバック（`scrollback_lines`、既定 10,000 行）と continuation の記録を持たせる。状態検出の端末とは、まず 1 つにまとめる（フィクスチャのテストが通らなければ分ける）。
  - 出力が 30 秒止まったセッションの端末を圧縮する（ADR の計測で 9.77 MB → 0.65 MB）。
  - 純 Go のビルドは Snapshot を作らない。
- **attach の交渉と新しいバイナリフレーム**
  - attach に `"snapshot": "<libghostty-vt の版>"` を足す。デーモンは、版が自分の版と完全に一致し、そのセッションの端末が使えるときだけ Snapshot を送る。それ以外は今の replay を送る。
  - バイナリフレームに `0x04`（Snapshot の途中のチャンク）と `0x05`（最後のチャンク）を足す。中身は Snapshot を 1 MiB ずつ分けたもの。
  - `hello` の `caps` に `snapshot:<libghostty-vt の版>` を載せる（`ghostty` タグのビルドで、libghostty-vt が使えるときだけ）。
- **Snapshot と live の出力の一貫性**
  - セッションにチャンク単位の通し番号と、出力を端末に入れてから送るまでを囲むロックを持たせる。attach は、このロックの中で Snapshot（または replay の中身）を取り、そのクライアントを attach 済みにする。どのチャンクも「最初の中身に入り live に出ない」か「最初の中身に入らず live に出る」のどちらかになる。
  - 同じロックで、replay の経路の境界（リングバッファの中身と attach 中の出力の重なり）も揃える。
- **アプリ（Swift）**
  - `caps` の版が自分の libghostty-vt の版と完全に一致するときだけ、attach に `snapshot` を付ける。
  - Snapshot を受けている間は、replay と同じく、端末の応答・キー入力・クリップボードへの書き込みを捨てる。最後のチャンクで `ghostty_snapshot_decoder_decode`（履歴を圧縮しながら）で端末を作って差し替え、callback・スクロールバックの上限・Kitty Graphics・配色を設定し直し、live に移って `resize` を送る。
  - デコードに失敗したら、`snapshot` を付けずに attach し直す（replay）。そのセッションでは、以後 Snapshot を求めない。
- **記録**: `docs/adr/0002-snapshot-attach.md` で ADR 0001 を置き換える（状態: 採用）。30 セッションのメモリを `docs/performance.md` に記録し、README「既知の制約」の replay の境界の記述を直す。

利用者から見た変更: タブを開いたときと再接続したときに、最初の行が崩れなくなり、全画面の UI を開いたままアプリを起動し直しても表示が元どおりに戻る。古いデーモンや純 Go のデーモンにつないだときは、今までどおり replay で動く。設定の項目は追加しない。

## Non-goals

- デーモンを起動し直したときに、スクロールバックを持ち越すこと（指示書 F3.4）。後続: `restore-scrollback`（この change に依存する）。
- リングバッファを無くすこと。予備の replay と、`add-automation-cli`（F5）の `capture` の予備のために残す。
- ブラウザ版（xterm.js）向けの、VT で描き直す方式（ADR 0001 の案 C）。

## Capabilities

### New Capabilities

（なし）

### Modified Capabilities

- `bundled-daemon`:
  - 「libghostty-vt screen model」を変える（スクロールバック、continuation、Snapshot のエンコード、アイドル時の圧縮、状態検出との共用、純 Go のビルドでは作らない）。
  - 「Binary output frames format」を変える（`0x04` / `0x05`、1 MiB のチャンク、先頭のバイトの範囲 `0x01`〜`0x05`）。
  - 要件「Snapshot attach」を足す（attach の `snapshot`、送る条件、replay に戻る条件、`caps` の `snapshot:<版>`）。
  - 要件「Attach boundary consistency」を足す（チャンクの通し番号、重複も抜けも無いこと、ロックの中で待たないこと）。
- `daemon-connection`:「Binary output frames」を変える（`0x04` / `0x05` を受け取る、`caps` の版が完全に一致するときだけ `snapshot` を付ける）。
- `terminal-session`:
  - 「Attach starts a fresh replay」を変える（Snapshot の受信と差し替え、デコードに失敗したら replay に戻り、以後そのセッションでは求めない）。
  - 「No terminal responses during replay」を変える（Snapshot の受信中も同じ）。
  - 「Recover from attach overflow」を変える（attach し直すときも、同じ条件で Snapshot を求める）。
- `terminal-clipboard`:「OSC 52 clipboard access」を変える（Snapshot の受信中の書き込みを捨てる）。
- `terminal-engine`: 要件「Terminal from snapshot」を足す（Snapshot から端末を作る、設定の当て直し、作った端末が通常の端末と同じに動くこと）。

## Impact

- デーモン
  - `daemon/internal/vtscreen/ghostty.go`、`ghostty_test.go`、`screen.go`（Snapshot のエンコードの口）、`adapter.go`（`Options` にスクロールバック）、`open_charm.go`
  - `daemon/internal/session/session.go`（`feedMu`、通し番号、attach の始まりを取る関数）、`manager.go`（`scrollback_lines` を渡す）
  - `daemon/internal/server/ws.go`（attach の交渉）、`ws_binary.go`（`0x04` / `0x05`、先頭のコメント）、`capabilities.go`（`add-capabilities-handshake` が作る。`snapshot:<版>` を足す）と、それぞれのテスト
  - `daemon/UPSTREAM.md`（「Tabghostty で加えた変更」の表）
- アプリ（Swift）
  - `Sources/TerminalCore/TerminalCore.swift`（Snapshot から `VTTerminal` を作る）、`TerminalController.swift`（受信、差し替え、replay に戻る）
  - `Sources/DaemonClient/Frames.swift`（`0x04` / `0x05`、attach の `snapshot`）、`WSConnection.swift`、`SessionCoordinator.swift`（振り分け、`caps` の版の照合）
  - `Tests/TerminalCoreTests/`、`Tests/DaemonClientTests/`
- 文書: `docs/adr/0002-snapshot-attach.md`（新規）、`docs/adr/0001-snapshot-replay.md`（状態を「置き換え」に）、`docs/performance.md`、README「既知の制約」
- プロトコル: attach の `snapshot` フィールドと、バイナリフレーム `0x04` / `0x05` を足す。既存のフレームは変えない。古いアプリは `snapshot` を送らないので replay のまま。新しいアプリは、`caps` に一致する版が無ければ `snapshot` を送らない。
- 依存: `add-capabilities-handshake`（`hello` と `caps`）。アーカイブは `add-capabilities-handshake` の後に行う。
- メモリ: デーモンの端末がセッションあたり最大で約 9.77 MB（10,000 行）になる。アイドル時の圧縮で約 0.65 MB に下げる。計測は tasks で行う。
- 移行は不要。`make install` の後、デーモンを起動し直すまでは、古いデーモンとの間で replay のまま動く。
