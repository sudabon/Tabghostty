# Tasks

> テストだけの修正（`skip_specs: true`）。方針は design D1〜D3。テストのコマンドは `cd daemon && go test ./internal/session -run <名前>`。

## 1. テストの修正

- [ ] 1.1 `internal/session/resume_test.go` の `TestResumeOwnerExitRemovesOnlyThatRecord` で、最後のログの確認を、`waitUntil` で `pid <子の PID>): the process exited` を含むログを待つ形に変える（design D1。記録が消えるのを待つ処理と、時間・残る記録・`LastTime` の確認は今の位置のまま）。`go test ./internal/session -run TestResumeOwnerExitRemovesOnlyThatRecord -count=40 -cpu 1,4` が 80 回とも通ることを確かめる
- [ ] 1.2 一時的に `internal/session/resume.go` の `store.OwnerGone(pid)` と `m.logResume` の間に `time.Sleep(50 * time.Millisecond)` を入れ、`go test ./internal/session -run TestResumeOwnerExitRemovesOnlyThatRecord -count=3` が 3 回とも通ることを確かめてから、眠りを戻す（design D2）。`git diff -- daemon/internal/session/resume.go` が空であることを確かめる
- [ ] 1.3 `internal/session` のテストで、別の条件だけを待ってから、非同期に書かれるログを読む箇所がほかに無いことを、もう一度確かめる（design の Context と Risks）。見つかったら、この change の中で同じ方針（ログの行を `waitUntil` で待つ）で直し、結果を design の Context に書き足す

## 2. 検証

- [ ] 2.1 `make daemon-test`（既定のビルドと `-race -tags ghostty` のビルド）がすべて通ることを確かめる。`daemon/UPSTREAM.md` を変えていないこと（design D3）を `git diff --stat` で確かめる
- [ ] 2.2 `openspec validate fix-flaky-resume-owner-exit-test --strict` が通ることを確かめる
