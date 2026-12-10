# Proposal: 復元したタブを、前回のタブのサイズで作る

## Why

デーモンを起動し直すと、復元したタブはどれも既定の 120×40 で作られ、`claude --resume …` などの再開コマンドがすぐにそのサイズで走る。アプリが後から窓のサイズ（例: 176×63）に広げても、Tabghostty の中の claude（2.1.341、代替画面で描く方式）は追従せず、120×40 のまま描画が固まる。入力しても、窓のサイズを変えても広がらない。`restore.scrollback` の有無に関係なく起きる（`restore-scrollback` の手動確認で、オンとオフの両方で再現した）。

claude がなぜサイズの変更に追従しないかは、claude の側の事情で、Tabghostty からは直せない（同じ claude も、単体の PTY では 120×40 で起動してから広げると描き直す）。一方、最初から正しいサイズでタブを作れば、claude は正しいサイズで起動し、アプリの `resize` も同じサイズなので PTY のサイズは変わらず、問題が起きない。

## What Changes

- **タブのサイズを記録する**: `restore.json` の各項目に、そのタブの PTY のサイズ `cols`・`rows` を書く。値はアプリが最後に送った `resize`（まだ一度も無ければ作ったときのサイズ）。サイズが変わったことも「記録が変わった」に数え、次の比較（5 秒ごと）か停止時の最後の比較で書く。
- **記録したサイズで復元する**: 起動時の復元で、項目に正しい `cols`・`rows` があれば、そのサイズで PTY と画面モデルを作ってから、再開コマンドを送る。無い、または範囲外（1〜10000 の外）なら、今までどおり既定の 120×40 で作る。
- **閉じたタブを開き直すときも同じ**: 最近閉じたタブの一覧（`undo-close-tab`）の項目に、閉じたときのサイズを持たせ、開き直すタブをそのサイズで作る。再開コマンドがすぐ走る点は復元と同じなので、同じ問題が起きうる。
- `restore.json` の `version` は 2 のまま。`cols`・`rows` は省略できる項目で、古いデーモンは知らないキーとして読み飛ばす。`version: 1` の項目はサイズ無しとして読む。
- アプリ・プロトコルは変えない。アプリは今までどおり live になったら `resize` を送る。サイズが同じなら PTY は変わらず、SIGWINCH も出ない。

利用者から見た変更: 窓のサイズを変えずにデーモンを起動し直すと、復元した claude のタブが窓いっぱいの大きさで描かれる。`restore.scrollback` がオンのときは、流し込む画面も正しい幅で折り返される。

## Non-goals

- claude がサイズの変更に追従しない原因そのものを直すこと（claude の側の問題）。前回と窓のサイズが違うとき（別のディスプレイなど）は、記録したサイズで起動した後に広がるので、claude が追従しない問題は残る。
- アプリから作る新しいタブ（`POST /api/sessions`）と、自動操作の `new -- CMD` の初期サイズ。新しいタブはシェルが先に起動し、利用者がコマンドを打つ前にアプリの `resize` が届くので、ここでは扱わない。
- 再開コマンドを、アプリの最初の `resize` が届くまで待たせること（design の「検討した案」を参照）。

## Capabilities

### New Capabilities

（なし）

### Modified Capabilities

- `session-restore`: 項目にタブのサイズ（`cols`・`rows`）を記録する要件と、復元するタブを記録したサイズで作る要件を足す（ADDED のみ）。
- `undo-close-tab`: 最近閉じたタブの一覧から開き直すタブを、閉じたときのサイズで作る要件を足す（ADDED のみ）。

## Impact

- デーモン:
  - `daemon/internal/restore/`: `Entry`・`Observed` に `Cols`・`Rows`、`Entries` で引き継ぐ、比較に含める、`version: 1` の読み込みで捨てる、範囲の確かめ。
  - `daemon/internal/session/`: `Info` にサイズ（プロトコルには出さない）、`CreateRestored` がサイズを受け取って `CreateOpts.Cols`・`Rows` に渡す、`closedEntry` にサイズ、`reopenEntry` で渡す。
  - `daemon/cmd/webtabinal/restore.go`: `observedFrom` でサイズを渡す、`runRestore` で項目のサイズを渡す。
  - `daemon/UPSTREAM.md`: 変更したファイルの行を足す。
- 依存: `restore-scrollback`（`CreateRestored` に `preamble` の引数を足し、`Observed.ID` を足した change）の後に実装する。どちらも `CreateRestored` と `observedFrom` の引数を変えるので、`restore-scrollback` を main に入れてから始める。
- アプリ（Swift）・WebSocket のプロトコル・設定: 変更なし。
