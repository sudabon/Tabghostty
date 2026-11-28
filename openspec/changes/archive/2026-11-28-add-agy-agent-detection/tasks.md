# Tasks

> 対象の spec: agent-state-detection（新規）。方針は design D1〜D5。

## 1. 失敗するテストとフィクスチャ（spec: agent-state-detection 全体）

- [x] 1.1 `daemon/internal/agentdetect/types.go` に `IDAgy = "agy"` を足し、`daemon/internal/agentdetect/agy_test.go` に次のテストを書く。マニフェストが無い今のコードで、(a)〜(c) が失敗し、(d) と (e) が通ることを `cd daemon && go test ./internal/agentdetect -run Agy` で確かめる
  - (a) コマンド `agy` のセッションの `AgentID` が `agy` になる。コマンド `/opt/tools/bin/agy --resume` でも `agy` になる
  - (b) 画面が `● [22:37:41] make daemon-test running` と入力欄の行で、出力の後に `DefaultQuiescence` の 2 倍の時間がたっても、`State` が `working`、`Signal` が `screen` のまま
  - (c) (b) の後で、その行が消え、静かになった後に `idle` になる。行の末尾が `running` 以外（例: `done`）になったときも同じ
  - (d) コマンド `agyx` と `magy` のセッションは `agy` にならない
  - (e) `generic` のセッション（`OnForegroundInfo` で `Executable: "vim"`、`UsingAlt: true`）で同じ行を出しても、静かになった後に `idle` になる
- [x] 1.2 `daemon/tests/fixtures/agents/agy/1.5.19/` に、design D4 の 3 つのフィクスチャ（`background`、`background-to-idle`、`completed-turn`）を、`claude/2.1.239` と同じ形式（`case.json`、`metadata.json`、`stream.raw`）で置く。`metadata.json` は `platform: synthetic`、`reviewed: true`、80×24 とし、`notes` に「利用者の画像からの再構成で、対話の録画ではない」ことを書く。`cd daemon && go test ./internal/agentfixtures/...` が通り、`TestCommittedFixturesPassSafety` がホームディレクトリのパスや秘密を検出しないことを確かめる

## 2. マニフェストの追加（spec: agent-state-detection「Antigravity CLI recognition」「… background tasks keep the session working」「… turn states without background tasks」）

- [x] 2.1 `daemon/internal/agentdetect/manifests/agy.json` を design D1〜D3 のとおりに書く（`display_name: "Antigravity"`、`verified_against: ["1.5.19"]`、`working` に D2 の `background` パターン）。`notes` に、検証した版、フィクスチャの場所、`blocked` と OSC を検証していないことを書く。`go test ./internal/agentdetect -run Agy` で 1.1 のテストがすべて通ることを確かめる
- [x] 2.2 `golden_test.go` の `TestManifestPatternsPositiveAndNegative` の対象に `IDAgy` を足す。`go test ./internal/agentdetect/...` で、`TestVerifiedAgainstHasMatchingFixtures` と `TestClaudeBackgroundPatternIsClaudeOnly`（対象は codex と cursor-agent だけなので、agy の `background` は影響しない）を含むすべてのテストが通ることを確かめる
- [x] 2.3 `make screens` で `agy/1.5.19/*/screen.txt` と `screen.meta.json` を作り、`Tests/Fixtures/agents/agy/` に同期されることを確かめる。`screen.txt` の下部に `● [22:37:41] make daemon-test running` の行があることを目で確かめる
- [x] 2.4 `make daemon-test` と `make test` がすべて通ることを確かめる（既存のマニフェストとフィクスチャに回帰が無いこと）

## 3. 実機での確認（要手動確認）

- [x] 3.1 `make install` の後、Tabghostty のタブで agy を起動し、`sleep 60` をバックグラウンドで実行させる。待機中に、サイドバーの pill が `working` のままであること、`tabghostty-daemon state snapshot <session-id> --json` の `agent.id` が `agy`、`matches.working` に `background` があることを確かめる
- [x] 3.2 3.1 のタスクが終わった後、agy の入力待ちに戻ると pill が `idle` になり、`state.notify_on_idle: true`（既定値は `false`）の環境で背面のタブなら未読の印が 1 回だけ付くことを確かめる。終わった後の行の形を、`state snapshot` の `lines` で確かめ、design の Open Questions を閉じる（分かった形を `background-to-idle` の `metadata.json` の `notes` に書く）
- [x] 3.3 バックグラウンドタスクを 2 つ同時に動かしたときと、タブの幅を 60 列ほどに狭めたときも、`matches.working` に `background` が出ることを確かめる。出ないときは、その行の形でフィクスチャとテストを足し、パターンを直す（design「Risks / Trade-offs」）
