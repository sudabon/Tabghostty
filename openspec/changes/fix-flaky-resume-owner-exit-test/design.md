# Design

## Context

動機と再現は proposal.md「Why」を参照。

今の作り（`daemon/internal/session/`）:

- `checkResumeOwners`（`resume.go`）は、終わった持ち主ごとに `ownerExitGrace`（1.5 秒）のタイマーを掛ける。タイマーのコールバックは、`s.ownerGone` から外す → `store.OwnerGone(pid)` で記録を消す → `m.logResume(..., "the process exited, its record was removed")` → 記録の有無が変われば `notifyChange`、の順に動く。
- `TestResumeOwnerExitRemovesOnlyThatRecord`（`resume_test.go`）は、`waitUntil` で「`store.OwnerPIDs()` から子プロセスの PID が消えた」のを 20ms ごとに確かめ、続けて時間・残る記録・`LastTime` を確かめ、最後に `logs.String()` をそのまま 1 回だけ読む。
- 同じファイルのほかのテストは、ログが非同期に書かれるときは、ログの行そのものを `waitUntil` で待っている（「the log line」「five report log lines」など）。`resume_flags_test.go` などで、ログを書く呼び出し（`ReportHookResume`）が戻ってから読むものは、同期なので競合しない。起票の時点で `internal/session` のテストのログの読み方を見た範囲では、「別の条件だけを待って、非同期に書かれるログを読む」形はこのテストだけだった。
- `resume_test.go` は Tabghostty で加えたファイルで、`daemon/UPSTREAM.md`「追加したファイル」に載っている（`add-precise-agent-resume`）。

## Goals / Non-Goals

**Goals:**

- このテストが、記録を消す処理とログを書く処理の間に割り込んでも落ちないようにする。
- テストが確かめる中身（猶予の後に消えること、3 秒以内に消えること、生きている持ち主の記録が残ること、`LastTime` が消えること、ログに書かれること）は弱めない。

**Non-Goals:**

- `resume.go` の振る舞い（記録を消す順、ログの文言、`notifyChange`）を変えること。
- `waitUntil` などの共通の補助の作り直し。
- `internal/session` の外のテストの見直し。

## Decisions

### D1. テストがログの行も待つ

- 記録が消えたことを待った後の確認（時間・残る記録・`LastTime`）はそのままにし、最後のログの確認を、`waitUntil` で「`pid <子の PID>): the process exited` を含むログ」を待つ形に変える。このファイルのほかのテストと同じ書き方になる。
- 期限は `waitUntil` の 5 秒。コールバックの中で、記録を消してからログを書くまでは短いので、期限に掛かることはない。
- 代わりの案:
  - `resume.go` で、ログを書いてから記録を消す（またはロックの中で両方を行う）→ テストの都合でデーモンの順を変えることになる。ログの「its record was removed」が、消す前に書かれることにもなる。採らない。
  - 記録の消去とログの両方が終わったことを知らせる仕掛けをテストのために足す → コードに手を入れる量に見合わない。採らない。
  - 時間の確認（3 秒以内）より前にログを待つ → 待つ時間が `took` に入り、確認の意味が変わる。採らない（ログは最後に待つ）。

### D2. 直したことを、競合の間を広げて確かめる

- 直した後、一時的に `resume.go` の `store.OwnerGone(pid)` と `m.logResume` の間に 50ms の眠りを入れ、テストが通ることを確かめてから眠りを戻す。直す前は同じ眠りで 3 回とも落ちることを確かめてある（proposal.md）。眠りはコミットしない。

### D3. `UPSTREAM.md`

- `resume_test.go` は Tabghostty で加えたファイルで、取り込み直すときはそのまま残る（「追加したファイル」の扱い）。当て直す変更は無いので、`UPSTREAM.md` は変えない。

## Risks / Trade-offs

- [ログの文言が変わると、テストは期限まで待ってから落ちる] → 今も文言の一致で確かめているので、落ちること自体は変わらない。失敗までの時間が最長 5 秒延びるだけ。
- [同じ形の競合がほかのテストに残っている] → 起票の時点で見た範囲では無かった（Context）。tasks で、直した後にもう一度確かめる。
