# Tasks

> 対象の spec: `session-restore`（新規）。方針は design D1〜D9、指示書に無い判断は design「前提」A1〜A8。

## 1. 失敗するテスト

- [x] 1.1 `daemon/internal/restore/snapshot_test.go` に次のテストを書き、`cd daemon && go test ./internal/restore -run 'Snapshot|Load|Save'` で (a)〜(e) が今の `snapshot.go` で失敗する（コンパイルエラーを含む）ことを確かめる
  - (a) 版 1 の JSON をそのまま書いたファイル（`order`・`cwd`・`memo`・`agent`・`seen_at` だけ）を `Load` すると、エラーが無く、各項目の `Kind` が `"agent"`、`Argv` が `nil`、`Snapshot.Version` が 2
  - (b) 版 1 のファイルの項目に `kind: "shell"`・`argv`・`resume_source`・`notifications_muted: true` を書き足しても、`Kind` は `"agent"`、ほかは空として読む（design D2、A1）
  - (c) 版 2 で全項目（`kind`・`argv`・`resume_source`・`notifications_muted` を含む）を `Save` して `Load` すると、同じ値が返る
  - (d) `Argv`・`ResumeSource` が空で `NotificationsMuted` が偽の項目を `Save` すると、ファイルに `argv`・`resume_source`・`notifications_muted` のキーが無い
  - (e) 版 2 で `kind` の無い項目は `Kind: "agent"` として読む（A2）
  - (f) `TestLoadTreatsUnusableFilesAsEmpty` に、版 3 と版の無いファイルの場合を足す。どちらも空で、理由に読んだ版（`version 3`、`version 0`）を含む（今も通ってよい）
- [x] 1.2 `daemon/internal/restore/recorder_test.go` に、`Entries` が作る項目の `Kind` が `"agent"` であるテストを足し、失敗することを確かめる
- [x] 1.3 `daemon/internal/restore/plan_test.go` に、`Kind: "pane"` の項目が理由（`kind "pane"` を含む）つきで `Skips` に入り、続く `claude` の項目は戻り、`max_sessions` に数えないテストを足し、失敗することを確かめる

## 2. 実装

- [x] 2.1 `daemon/internal/restore/snapshot.go`: `Version` を 2 にし、`KindAgent` の定数と、`Entry` の `Kind`・`Argv`・`ResumeSource`・`NotificationsMuted`（`omitempty`）を足す。`Load` を design D2 のとおり版ごとに読み分け、`Version` のコメントを「版 1 と版 2 を読む」に直す。1.1 のテストと既存の `TestSaveIsOwnerOnly`・`TestSaveNeverExposesAPartialSnapshot`・`TestSaveLeavesNoTemporaryFiles`・`TestSaveStampsVersion` が通ることを `go test ./internal/restore -run 'Snapshot|Load|Save'` で確かめる（`0600` と原子的な置き換えの作りは変えない）
- [x] 2.2 `daemon/internal/restore/recorder.go`: `Entries` が作る項目に `Kind: KindAgent` を付ける（design D4）。`Observed` には項目を足さない。1.2 と既存の recorder のテストが通ることを確かめる
- [x] 2.3 `daemon/internal/restore/plan.go`: `BuildPlan` の先頭で、`Kind` が `KindAgent` でない項目を理由つきで飛ばす（design D5）。`Argv` は読まない。1.3 と既存の plan のテストが通ることを確かめる

## 3. 版ずれの確認（指示書 §1.2）

- [x] 3.1 `daemon/cmd/webtabinal/restore_test.go` に、版 1 の JSON を直接書いた `restore.json`（`claude` と `codex` の 2 項目、同じディレクトリの `claude` 2 項目を含む）から、`runRestore` が記録の順にタブを作り、`claude --continue\n`・`codex resume --last\n` を送り、2 本目の `claude` には改行を付けないテストを足す。`cd daemon && go test ./cmd/webtabinal -run RunRestore` で通ることを確かめる
- [x] 3.2 `cd daemon && go test ./cmd/webtabinal -run 'Restore'` で、既存の `TestRestoreThenRestartDoesNotMultiplyTabs`・`TestFailedResumeDropsOutOfTheNextStart`・`restore_live_test.go` が版 2 でも通ることを確かめる

## 4. 作法（指示書 §1.1）

- [x] 4.1 `daemon/UPSTREAM.md`「Tabghostty で加えた変更」の「変更したファイル」の表に、`internal/restore/snapshot.go`、`snapshot_test.go`、`recorder.go`、`recorder_test.go`、`plan.go`、`plan_test.go`（復元スナップショットの版 2、版 1 の読み込み、`kind`。`openspec/changes/restore-snapshot-v2`）の行を足し、`cmd/webtabinal/` の行に `restore_test.go` を足す。新しいファイルを作っていないこと（`// Tabghostty:` の見出しが不要なこと）と、モジュールのパス・`cmd/webtabinal/` の構成を変えていないことを `git status` で確かめる

## 5. 検証

- [x] 5.1 `make daemon-test`（既定のビルドと `-race -tags ghostty` のビルドの両方）がすべて通ることを確かめる
- [x] 5.2 `make test`（Swift）が通ることを確かめる（アプリは変えていないので、回帰が無いことの確認）
- [x] 5.3 （要手動確認）更新前のデーモンでエージェントのタブ（`claude` など）を開き、`~/Library/Application Support/Tabghostty/restore.json` の `version` が 1 であることを確かめる。`make install` の後、README「更新の手順」どおりに古いデーモンを止めてアプリを起動し直し、エージェントのタブが戻ること、5 秒ほど後に `restore.json` の `version` が 2・各項目に `"kind": "agent"` があること、`stat -f %Lp` が `600` であることを確かめる
