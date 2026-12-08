# Design

## Context

動機は proposal.md「Why」を参照。判定の仕組み（`evaluate.go` の `recomputeLocked`、`authority.working` の `screen`）と、agy のマニフェストの前提は、`add-agy-agent-detection` の design（archive）を参照。

実画面で分かったこと（2026-11-29、agy 1.5.19、171×60、`state-snapshot`）:

- タスクの行は、入力欄の下の区切りとステータス行の間に出る。タスクを開いて閉じた後は、先頭に選択カーソルが付き、`> ● [10:51:34] go test … running` になる。
- agy は主画面（primary）に描くインラインの TUI で、フレームの下（ステータス行の下）に空行が残ることがある。実測で 0、1、5 行だった。
- 選択されていない行は、先頭が空白 2 つになる（`  ● [11:03:11] task service:test:integration running`）。
- コマンドが長いと `...` で切り詰められ、末尾の ` running` は残る（171 列で確認。`add-agy-agent-detection` の design のリスク「行が切り詰められて末尾が `running` でなくなる」は起きない）。
- タスクが終わると、タスクの行は消える（`background-to-idle` の前提どおり）。
- フォアグラウンドのコマンド実行中は、スピナー（`⣾  2/5 steps · Running command...`）の出力で、`activity` により `working` になる。

Task Details の画面（利用者の画像）は、入力欄の下に次の行が出る。`Status:` の行は、ステータス行から 12 行上にある。

```
Task Details

Command: go test …
Status:  ● running
Type:    Agent
Started: 2026-11-29 10:51:34

──────────────
Output

(no output)


  ↑/↓ scroll · pgup/pgdown page · ctrl+end bottom · ctrl+home top · esc back
Model: …
```

## Goals / Non-Goals

**Goals:**

- タスクの行が選択されていても、Task Details を開いていても、タスクの実行中は `working` にする。
- 終わった後は、今までどおり静かになってから `idle` に戻す。

**Non-Goals:**

- エンジン（下から見る行の取り方、空行の扱い）を変えること。ほかのエージェントに影響するため。
- Task Details の出力が長く、スクロールして `Status:` の行が画面の外に出たとき。出力が流れている間は `activity` で `working` になる。
- 複数のタスクの要約の行（`%d running, %d done`）。画面を確認していない。

## Decisions

### D1. `background` パターンで選択カーソルを許す

```
^\s*(>\s+)?●\s+\[[0-9]{2}:[0-9]{2}:[0-9]{2}\]\s+\S.*\srunning$
```

- 実画面の選択カーソルは ASCII の `>` だった。見ていない記号（`›`、`❯` など）は足さない。
- 入力欄の行（`>` だけ）は `●` と時刻が無いので当たらない。

### D2. Task Details の `Status:` の行に当たる `task-detail` パターンを足す

```
^\s*Status:\s+●\s+running$
```

- `Status:` で始まり、`● running` で終わる行だけに当たる。会話の行（`● Ran …`、`○ Running (…)`、`● Checked 1 task (…)`）には当たらない。
- タスクが終わって状態が `running` 以外になる、またはパネルを閉じて行が消えれば、当たらなくなり `idle` に戻る。終わった後の状態の文言を知らなくてよい。
- 代わりの案: パネルの足元の行（`↑/↓ scroll · … · esc back`）に当てる → 終わったタスクの詳細でも出るので、`working` のままになる。採らない。

### D3. `screen.bottom_lines` を 15 から 30 にする

- `Status:` の行は、ステータス行から 12 行上にある。下に残る空行（実測で最大 5 行）を足すと、下から 17 行目になり、15 行の窓から外れる。
- 30 行は、12 + 5 に、出力の行が増えたときの余裕を足した値である。
- 窓を広げると、会話に残った同じ形の行に当たる心配が増える。どちらのパターンも、行の先頭の形（`●` と時刻、`Status:`）と末尾の `running` で固定しており、agy の会話の行の形（`● Ran …` など）には当たらない。
- 代わりの案: 窓を画面全体にする → 会話の古い行に当たる心配がさらに増える。採らない。
- 代わりの案: エンジンで、下に残る空行を除いてから下の行を取る → ほかのエージェントの判定が変わる。Non-Goals。

### D4. フィクスチャとテスト

- `background-selected`: 実画面の再構成（会話の行、入力欄、`> ● [10:51:34] … running`、区切り、ステータス行、下に空行 5 行）。80×30、`platform: synthetic`。出力が止まっても `working`（signal `screen`）。
- `task-detail`: 画像の再構成（Task Details のパネル、下に空行 5 行で、`Status:` の行が下から 17 行目）。80×30、`platform: synthetic`。出力が止まっても `working`（signal `screen`）。
- `agy_test.go` に、選択中の行、Task Details、`Status:` の行が下から 17 行目、終わった後に `idle`、`generic` では当たらない、会話の `○ Running (…)` だけでは当たらない、のテストを足す。
- `golden_test.go` の `TestManifestPatternsPositiveAndNegative` は、フィクスチャを足せば自動で対象になる。

## Risks / Trade-offs

- [Task Details の出力が長いと、`Status:` の行が 30 行の窓の外に出る] → 出力が流れている間は `activity` で `working`。止まると `idle` になりうる。実機で出力の多いタスクの詳細を開いて確かめ、外に出るなら別の change で扱う。
- [会話の中に `Status:  ● running` の形の行が残る（例: タスクの確認の結果を `ctrl+o` で展開したとき）] → 30 行の窓の中に残った場合だけ `working` になる。実機で見つかったら、パターンを狭める。
- [agy の版が上がって、行の形が変わる] → パターンが当たらなくなり、`idle` に戻るだけで、誤って `working` のままになることは無い。

## Migration Plan

- 移行は不要。`make install` の後、アプリを起動し直せば効く。
- 元に戻すときは、`agy.json` の変更と、追加したフィクスチャを消す。
