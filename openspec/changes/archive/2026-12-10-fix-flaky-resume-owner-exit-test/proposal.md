# Proposal: 再開レコードの持ち主の終了を確かめるテストが、ときどき落ちるのを直す

## Why

`daemon/internal/session/resume_test.go` の `TestResumeOwnerExitRemovesOnlyThatRecord` が、ときどき `log "", want the removal logged` で落ち、`make daemon-test` を止める。`fix-manager-list-deadlock` の検証（tasks 3.1）で見つかった。

原因はテストの側にある。OSC 7577 の記録の持ち主が終わると、`checkResumeOwners` の猶予のタイマーが、`store.OwnerGone(pid)` で記録を消してから、`m.logResume` でログを書く。テストは「記録が消えた」のを待つだけで、その直後にログを調べるので、間に割り込むと、まだ書かれていないログを読んで落ちる。

- 単独で流して 80 回中 2 回ほど落ちた（`-count=40 -cpu 1,4`）。
- `fix-manager-list-deadlock` の前のコードのままでも、`OwnerGone` と `logResume` の間に 50ms の眠りを入れると 3 回とも落ちた。`add-precise-agent-resume` のときからある競合で、デーモンの振る舞いの誤りではない。

## What Changes

- `TestResumeOwnerExitRemovesOnlyThatRecord` が、記録が消えたことに加えて、ログが書かれるのも待ってから中身を確かめるようにする。
- 記録が消えるまでの時間の確認（猶予の 1.5 秒より後、3 秒以内）と、残る記録・消える記録の確認は今までどおりにする。
- デーモンのコード（`resume.go` の記録を消す順とログ）は変えない。

## Capabilities

### New Capabilities

（なし）

### Modified Capabilities

（なし）。テストだけの修正で、仕様の振る舞いは変わらないので、`.openspec.yaml` に `skip_specs: true` を置く。テストが確かめる要件は、今の `agent-resume` のまま（記録の持ち主の終了と、ログに書く項目）。

## Impact

- デーモン（`daemon/`）のテスト: `internal/session/resume_test.go`（`TestResumeOwnerExitRemovesOnlyThatRecord`）だけ。
- `daemon/UPSTREAM.md`: `resume_test.go` はもう「Tabghostty で加えた変更」の表に載っている（`add-precise-agent-resume`）。行を足すかどうかは design で決める。
- デーモンのコード・API・設定・アプリ（Swift）は変えない。依存なし。
