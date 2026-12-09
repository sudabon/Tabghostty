# Proposal: 復元スナップショット（restore.json）を版 2 にする

## Why

後に続く change（`restore-all-tabs`、`add-precise-agent-resume`、`add-undo-close-tab`、スクロールバックの持ち越し）は、`restore.json` の 1 項目に、タブの種類・確定した再開コマンド・通知のミュートなどを足す必要がある。今の `restore.Load` は、版が `1` 以外のファイルを空として扱う。形式だけを変えて版を上げると、アプリを更新した直後の最初のデーモンの起動で、古いデーモンが書いた版 1 の記録が読めず、エージェントのタブが戻らない。

そこで、各機能より先に、スナップショットの形式だけを版 2 に上げる。版 1 を読めるようにしたうえで、後の change が項目を使い始められる土台にする。あわせて、今の復元の動き（何を記録し、いつ、どう戻すか）を spec に書き起こし、後の change が要件を足す先を作る。

## What Changes

- **スナップショットの版を 2 にする**: デーモンが `restore.json` を書くときは、常に版 2 で書く。
- **版 1 を読めるようにする**: 版 1 のファイルは、各項目をエージェントのタブ（種類 `agent`、再開コマンドの記録なし）として読む。更新の直後でも、記録してあったエージェントのタブが戻る。
- **未知の版は今までどおり空として扱う**: 版 1・2 以外（`3` や版の無いファイルなど）は、理由をログに出して空とし、起動は止めない。
- **項目を足す**（どれも省略できる）: `kind`（タブの種類）、`argv`（確定した再開コマンド）、`resume_source`（`argv` の出どころ）、`notifications_muted`（通知のミュート）。値が空のときはファイルに書かない。
- **記録するエージェントの項目に `kind: "agent"` を付ける**。`argv` などの新しい項目は、この change では書かず、復元にも使わない（使い始めるのは後の change）。
- **種類の分からない項目は復元しない**: `kind` がデーモンの知らない値の項目は、理由をログに出して飛ばす。
- **権限 0600 と原子的な置き換えは今のまま**: `argv` にはエージェントのフラグが平文で入るため、この性質を要件として明記する。
- 今の復元の動き（記録の条件、書き込みの間隔、起動時に復元する条件、`restore.max_sessions`・`restore.max_age_hours`、同じエージェントとディレクトリの 2 本目以降は実行しないこと）を、新しい capability `session-restore` の要件として書き起こす。動きは変えない。

利用者から見た変更: なし（更新の前後で、エージェントのタブの復元が今までどおり働く）。設定の項目、アプリ（Swift）、プロトコルは変えない。

## Capabilities

### New Capabilities

- `session-restore`: デーモンが停止の前に開いていたタブを記録し、次の起動で戻す仕組み。スナップショットの形式（版・項目・権限・原子的な置き換え）、記録の条件と間隔、起動時の復元の条件、再開コマンドの決め方、復元の上限と重複の扱いを扱う。

### Modified Capabilities

（なし。`bundled-daemon`「Standalone runtime identity」の `restore.json` の置き場所、`settings-window`「General category」の `restore.enabled` のチェックボックスは変えない）

## Impact

- `daemon/internal/restore/snapshot.go`（`Version`、`Entry`、`Load`）、`snapshot_test.go`
- `daemon/internal/restore/recorder.go`（`Entries` が `Kind` を付ける）、`recorder_test.go`
- `daemon/internal/restore/plan.go`（種類の分からない項目を飛ばす）、`plan_test.go`
- `daemon/cmd/webtabinal/restore_test.go`（版 1 のファイルからの復元）
- `daemon/UPSTREAM.md`（「Tabghostty で加えた変更」の表）
- 設定（`internal/config/`）、`session`、`server`、アプリ（Swift）、README は変更しない。
- 移行: 版 1 のファイルはそのまま読み、次の記録で版 2 に書き換わる。新しいデーモンから古いデーモンに戻すと、版 2 のファイルは古いデーモンに空として扱われる（design のリスク参照）。
