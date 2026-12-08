# Tasks

> 対象の spec: agent-state-detection「Antigravity CLI background tasks keep the session working」。方針は design D1〜D4。

## 1. 失敗するテストとフィクスチャ

- [x] 1.1 `daemon/internal/agentdetect/agy_test.go` に次のテストを書き、今の `agy.json` で (a)〜(c) が失敗し、(d)〜(f) が通ることを `cd daemon && go test ./internal/agentdetect -run Agy` で確かめる
  - (a) 画面に `> ● [10:51:34] go test ./internal/... running` があり、出力の後に `DefaultQuiescence` の 2 倍の時間がたっても、`State` が `working`、`Signal` が `screen`
  - (b) Task Details のパネル（`Status:  ● running` を含む）で、(a) と同じく `working`、`screen`
  - (c) (b) の下に空行 5 行があり、`Status:` の行が下から 17 行目でも `working`
  - (d) (b) の後で、`Status:` が `● done` になる、またはパネルが閉じて行が消えると、静かになった後に `idle`
  - (e) `generic` のセッションで (a) と (b) の行を出しても、静かになった後に `idle`
  - (f) agy のセッションで、会話の行 `○ Running (go test ./internal/...) (ctrl+o to expand)` だけでは、静かになった後に `idle`
- [x] 1.2 `daemon/tests/fixtures/agents/agy/1.5.19/` に、design D4 の `background-selected` と `task-detail` を、既存の agy のフィクスチャと同じ形式で置く。`cd daemon && go test ./internal/agentfixtures/...` が通り、`TestCommittedFixturesPassSafety` がホームディレクトリのパスや秘密を検出しないことを確かめる

## 2. マニフェストの修正

- [x] 2.1 `daemon/internal/agentdetect/manifests/agy.json` を design D1〜D3 のとおりに直し、`notes` を更新する。`go test ./internal/agentdetect -run Agy` で 1.1 のテストがすべて通ることを確かめる
- [x] 2.2 `make screens` で、追加したフィクスチャの `screen.txt` と `screen.meta.json` を作り、`Tests/Fixtures/agents/agy/` に同期されることを確かめる。`screen.txt` に、選択カーソル付きの行と `Status:  ● running` の行があることを目で確かめる
- [x] 2.3 `make daemon-test` と `make test` がすべて通ることを確かめる（既存のマニフェストとフィクスチャに回帰が無いこと）

## 3. 実機での確認（要手動確認）

- [ ] 3.1 `make install` の後、アプリを起動し直し（実行中のセッションが切れるので、作業の区切りで行う）、agy にバックグラウンドタスクを走らせる。タスクの行を選択した状態と、Task Details を開いた状態のそれぞれで、`state-snapshot` の `agent.state` が `working`、`matches.working` に `background` / `task-detail` があることを確かめる
- [ ] 3.2 タスクが終わった後、静かになると `idle` に戻ることを確かめる。Task Details を開いたまま終わったときの `Status:` の文言を `state-snapshot` の `lines` で確かめ、`task-detail` の `metadata.json` の `notes` に書く
