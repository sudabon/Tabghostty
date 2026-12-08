# Proposal: agy のバックグラウンドタスクを選択中・詳細表示中も working と表示する

## Why

agy（Antigravity CLI）でバックグラウンドタスク（サブエージェントなど）を実行中なのに、サイドバーの pill が `idle` になることがある。`add-agy-agent-detection` で、入力欄の下のタスクの行（`● [HH:MM:SS] <コマンド> running`）がある間は `working` にしたが、次の 2 つの画面では当たらない。

1. **タスクの行が選択されている**: タスクを開いて閉じた後などに、行の先頭に選択カーソルが付き、`> ● [10:51:34] go test … running` になる。`background` パターン `^\s*●…` は先頭に空白しか許さないので、一致しない。
2. **タスクの詳細（Task Details）を開いている**: タスクの行の代わりに、入力欄の下に詳細のパネル（`Command:`、`Status:  ● running`、`Type:`、`Started:`、`Output` など）が出る。この画面に当たるパターンが無い。また、`Status:` の行はステータス行から 12 行上にあり、その下に空行が 0〜5 行残る（実測）ので、下から 15 行の窓の外に出ることがある。

確認した環境（2026-11-29）: agy 1.5.19。稼働中のデーモンの `state-snapshot`（171×60）で、1. の画面で `agent.state: idle`、`matches.working: []` であることを確かめた。2. は利用者の画像による。

## What Changes

- **`agy` マニフェストの `working` の判定を広げる**
  - `background` パターンで、行の先頭の選択カーソル `> ` を任意で許す。
  - Task Details の `Status:  ● running` の行に当たる `task-detail` パターンを足す。
  - 画面の下から見る行数（`screen.bottom_lines`）を 15 から 30 にする。
- **フィクスチャを足す**（`daemon/tests/fixtures/agents/agy/1.5.19/`）
  - `background-selected`: 選択カーソル付きのタスクの行（実画面の再構成）
  - `task-detail`: Task Details を開いた画面（画像の再構成）
- **テストを足す**: 上の 2 つの画面で `working` を保つこと、終わったら `idle` に戻ること、ほかのエージェントに影響しないこと。

利用者から見た変更: agy のタブの pill が、タスクの行を選択中でも、Task Details を開いていても、タスクの実行中は `working` になる。設定画面の項目は追加しない。

## Capabilities

### New Capabilities

（なし）

### Modified Capabilities

- `agent-state-detection`:「Antigravity CLI background tasks keep the session working」の、見る行数と、当たる行の形を広げる。

## Impact

- `daemon/internal/agentdetect/manifests/agy.json`
- `daemon/internal/agentdetect/agy_test.go`
- `daemon/tests/fixtures/agents/agy/1.5.19/`（`background-selected`、`task-detail` を追加。`screen.txt` と `screen.meta.json` は `make screens` で作る）と、その同期先の `Tests/Fixtures/`
- エンジン（`evaluate.go` など）、ほかのマニフェスト、アプリ（Swift）は変更しない。移行は不要。
