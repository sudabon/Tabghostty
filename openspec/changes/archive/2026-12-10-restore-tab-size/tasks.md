# Tasks

> 対象の spec: `session-restore`（ADDED のみ）、`undo-close-tab`（ADDED のみ）。方針は design D1〜D4。`restore-scrollback` を main に入れた後に始める。テストは `daemon/` で実行する。`-tags ghostty` の `go test` には、Makefile の `DAEMON_GO_ENV` と同じ環境変数（`PKG_CONFIG`・`CGO_ENABLED`・`CGO_CFLAGS`）を付ける。新しく足したコードと変えた箇所には `// Tabghostty: restore-tab-size` の注を付ける。

## 1. 前提の確かめ

- [x] 1.1 main に `restore-scrollback` が入っていることを、`grep -n 'preamble \[\]byte' daemon/internal/session/restore.go` と `grep -n 'ID    string' daemon/internal/restore/recorder.go` の両方が 1 行以上出ることで確かめ、main から作業用のブランチを作る

## 2. 記録の形（`internal/restore`）

- [x] 2.1 `snapshot_test.go` に次のテストを書き、`go test ./internal/restore -run Snapshot` で失敗する（コンパイルエラーを含む）ことを確かめる
  - (a) `cols: 176`・`rows: 63` の項目を `Save` → `Load` すると同じ値が戻る
  - (b) `Cols`・`Rows` が 0 の項目のファイルに `cols`・`rows` のキーが無い
  - (c) `version: 1` のファイルの項目にある `cols`・`rows` は 0 として読まれる
  - (d) `cols: 70000`・`rows: -1` の `version: 2` のファイルも `Load` が失敗せず、その値のまま読める（範囲の確かめは復元の側。design D1）
- [x] 2.2 `Entry` に `Cols`・`Rows`（`int`、`omitempty`）を足し、`Load` の `case 1` で 0 にして、2.1 のテストが通ることを確かめる
- [x] 2.3 `recorder_test.go` に、`Observed` の `Cols`・`Rows` がエージェントの項目にもシェルの項目にも写ること、サイズだけが変わった観測で次の `Tick` が書き込むこと、変わらなければ書かないことのテストを書いて失敗を確かめ、`Observed` に `Cols`・`Rows` を足して `Entries` で写し、`go test ./internal/restore -run Recorder` が通ることを確かめる
- [x] 2.4 `plan_test.go` に、`BuildPlan` がエージェントの項目とシェルの項目の両方で `Entry` の `Cols`・`Rows` を `PlanItem` に写すテストを書いて失敗を確かめ、`PlanItem` に `Cols`・`Rows` を足して `go test ./internal/restore` の全体が通ることを確かめる

## 3. サイズを指定してタブを作る（`internal/session`）

- [x] 3.1 `session` のテストに次を書き、`go test ./internal/session -run 'RestoreSize|InfoSize|CreateRestoredSize|ResizeSameSize'` で失敗することを確かめる
  - (a) `RestoreSize` の表: `176,63` → そのまま、`1,1` と `10000,10000` → そのまま、`0,63`・`176,0`・`10001,63`・`176,-1`・`0,0` → 0 の `Size`
  - (b) `Info()` の `Cols`・`Rows` が、作ったときのサイズと `Resize` の後のサイズを返す。`json.Marshal(info)` に `cols`・`rows` のキーが無い（プロトコルを変えない。design D2）
  - (c) `CreateRestored(..., Size{176, 63})` のセッションで、`pty.Getsize` が 63 行・176 桁、画面モデルのスナップショットが 176×63、`resize` を一度も送る前にシェルで `stty size` を実行すると `63 176` が出る（`restore_test.go` の `scriptShell` などの補助を使う）。0 の `Size` では 120×40
  - (d) シェルで `trap 'echo WINCH' WINCH` を設定したセッションに、同じサイズの `Resize` では `WINCH` が出ず、違うサイズでは出る（spec「The app's first resize changes nothing」）
- [x] 3.2 `Size`・`RestoreSize`・`Info` の `Cols`・`Rows`（`json:"-"`）、`Manager.create(cwd, memo, preamble, size)`、`CreateRestored(cwd, memo, notificationsMuted, preamble, size)` を足し、`Create`・`CreateWithMemo` は 0 の `Size` を渡す。呼ぶ側（`undo.go` の `reopenEntry` は 4 章まで 0 の `Size`、`cmd/webtabinal` の `restoreSessions` と `fakeManager`、各テスト）を合わせ、`go build ./... && go test ./internal/session` が通ることを確かめる

## 4. 閉じたタブを開き直すときのサイズ（`internal/session`）

- [x] 4.1 `manager_undo_test.go` か `closed_test.go` に、150×50 に `Resize` したタブを閉じて猶予を過ぎてから開き直すと、新しいセッションの `Info` と `pty.Getsize` が 150×50 になること、サイズの無い `closedEntry` からは 120×40 になること、猶予中に開き直したセッションは同じセッションのまま 176×63 であることのテストを書き、失敗を確かめる
- [x] 4.2 `closedEntry` に `Cols`・`Rows` を足し、`entryFor` で `s.Info()` のサイズを写し、`reopenEntry` で `RestoreSize(int(e.Cols), int(e.Rows))` を渡して、4.1 のテストと `go test ./internal/session` の全体が通ることを確かめる

## 5. 起動時の復元（`cmd/webtabinal`）

- [x] 5.1 `restore_test.go` に、`observedFrom` が `Info` の `Cols`・`Rows` を `Observed` に渡すこと、`runRestore` が項目ごとに `RestoreSize(item.Cols, item.Rows)` を `CreateRestored` に渡すこと（`fakeManager` に渡されたサイズを記録させ、正しいサイズ・サイズ無し・範囲外の 3 つの項目で確かめる。タブの順番と自動で走るかどうかは変わらない）のテストを書いて失敗を確かめ、`observedFrom` と `runRestore` を直して `go test ./cmd/webtabinal -run 'Restore|ObservedFrom'` が通ることを確かめる
- [x] 5.2 `restore_live_test.go` に、実際のシェルを使う 2 つのテストを足し、通ることを確かめる
  - (a) `cols: 150`・`rows: 50` のシェルの項目を持つ `restore.json` から `runRestore` すると、復元したタブで `resize` の前に `stty size` が `50 150` を出す
  - (b) セッションを `Resize(176, 63)` してから記録すると、`restore.json` のその項目が `cols: 176`・`rows: 63` になる

## 6. 文書と全体の確かめ

- [x] 6.1 `daemon/UPSTREAM.md` の「変更したファイル」に restore-tab-size の行（`internal/restore`、`internal/session`、`cmd/webtabinal`）を足し、`grep -c 'restore-tab-size' daemon/UPSTREAM.md` が 1 以上になることを確かめる
- [x] 6.2 `README.md` の復元の説明に、復元したタブが前回のタブのサイズで作られること、窓のサイズが前回と違うと claude などが新しいサイズに追従しないことがあることを 1〜2 行で書き、読み返して既存の説明と矛盾しないことを確かめる
- [x] 6.3 `make daemon-test`（既定と `-tags ghostty` の両方）、`gofmt -l`（何も出ない）、両方のビルドの `go vet ./...`、`openspec validate restore-tab-size --strict` がすべて通ることを確かめる

## 7. 手動確認（要手動確認）

- [x] 7.1 `make install` の後、claude のタブ 2 つとシェルのタブ 1 つを開いて 10 秒以上待ち、`restore.json` の各項目に窓のグリッドサイズの `cols`・`rows` が入っていることを確かめる。`pkill -f 'tabghostty-daemon serve'` で止めてアプリを開き直し、claude のタブが窓いっぱいに描かれること（`tabghostty-daemon state snapshot <id> --json --buffer alternate` で、描いた幅が `cols` と同じ）、その後で窓のサイズを変えるとシェルのタブが追従することを確かめる
- [x] 7.2 claude のタブを閉じて猶予を過ぎてから開き直し、開き直したタブが窓いっぱいに描かれることを確かめる
- [x] 7.3 更新した直後の最初の起動（古い `restore.json` にサイズが無い）では、今までどおり 120×40 で作られ、エラーのログが出ないことを `~/Library/Logs/Tabghostty/daemon.log` で確かめる
