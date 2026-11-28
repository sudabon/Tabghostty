# Proposal: agy のバックグラウンドタスク実行中を working と表示する

## Why

agy（Antigravity CLI）がバックグラウンドでコマンドを実行している間、サイドバーの pill が `working` ではなく `idle` になる。agy はタスクの完了を待っており、終わり次第ターンを再開するので、利用者から見ると「作業中」である。さらに、`state.notify_on_idle` が有効な環境（既定値は `false`）では、`working` から `idle` に変わった時点でデーモンが「Ready for input」の `notify` を送る。そのため、背面のタブには未読の印が付く（`notification.commands` に `agy` があれば通知も出る）。まだ終わっていないのに、終わったように見える。

原因は、デーモンの状態検出に agy 用のマニフェストが無いことにある。

- 同梱のマニフェストは `claude` / `codex` / `cursor-agent` / `generic` の 4 つだけである。`agy` はどれの `executables` にも `command_patterns` にも一致しない。そのため、前面のプロセスが shell 以外であることから `generic`（Generic TUI）として扱われる（`identity.go` の `isGenericTUI`）。
- `generic` は `working` を出力量（1 秒あたり 32 バイト以上）だけで判定し、画面の文言では判定しない。1.5 秒出力が無いと `idle` になる。
- バックグラウンドタスクの待機中、agy の画面は止まっている。入力欄の下の `● [22:37:41] make daemon-test running` の時刻はタスクの開始時刻で、刻々とは変わらない。そのため、出力が止まって 1.5 秒で `idle` になる。

Claude Code の同じ状況（`✻ … still running`）は、`claude` マニフェストの `background` パターンで `working` を保っている。agy には、これに当たる仕組みが無い。

確認した環境（2026-11-28）: agy 1.5.19（`~/.local/bin/agy`）、利用者が提供した画面の画像。

## What Changes

- **agy 用のマニフェスト `agy` を同梱する**
  - `executables: ["agy"]` と `command_patterns` で agy を認識する。これにより、pill のエージェントは `generic` ではなく `agy` になる。
  - 画面の下部に、実行中のバックグラウンドタスクの行（`● [HH:MM:SS] <コマンド> running`）がある間は `working` とする。
  - それ以外は、今の `generic` と同じ判定にする（出力量で `working`、静かになったら `idle`）。`blocked` は判定しない（承認画面の文言を検証していないため）。
- **agy 1.5.19 の画面のフィクスチャを追加する**
  - バックグラウンドタスクの実行中、完了後、通常のターン終了の 3 つの場面を、`daemon/tests/fixtures/agents/agy/1.5.19/` に置く。
  - マニフェストの `verified_against` は、このフィクスチャを指す。
- **テストを追加する**
  - バックグラウンドタスクの行がある間は、出力が止まっても `working` のままであること。
  - 行が消えるか `running` でなくなったら、静かになった後に `idle` に戻ること。
  - このパターンは agy 専用で、他のマニフェストには影響しないこと。

利用者から見た変更は、次の 2 点である。

- agy のタブの pill が、バックグラウンドタスクの実行中は `working` になる。
- `state.notify_on_idle` が有効なとき、「Ready for input」の `notify`（未読の印と通知）が、タスクが終わって agy の入力待ちに戻ったときに届く（既定値は `false`。有効な環境では、今はタスクの開始から約 1.5 秒後に届いている）。

設定画面の項目は追加しない。

## Capabilities

### New Capabilities

- `agent-state-detection`: エージェントのセッションの状態（`idle` / `working` / `blocked`）を、デーモンが画面と出力から判定する規則。今回は、agy の認識と、バックグラウンドタスクの実行中の `working` を定める。

### Modified Capabilities

（なし）

- `tab-sidebar`「Agent state pill」の要件は変えない。pill のアクセシビリティのラベルは、既存の規則（Claude Code / Codex / Generic TUI 以外はエージェントの id）どおり `agy working` になる。

## Impact

- `daemon/internal/agentdetect/manifests/agy.json`（新規）
- `daemon/internal/agentdetect/types.go`（`IDAgy` 定数）
- `daemon/internal/agentdetect/registry.go`、`identity.go`、`identity_test.go`（同一ランク一致時にローカルマニフェストを同梱マニフェストより優先）
- `daemon/internal/agentdetect/agy_test.go`（新規）
- `daemon/internal/agentdetect/golden_test.go`（`IDAgy` を検証対象に追加）
- `daemon/tests/fixtures/agents/agy/1.5.19/`（新規のフィクスチャ。`screen.txt` と `screen.meta.json` は `make screens` で作る）
- `daemon/UPSTREAM.md`（追加・変更ファイル一覧へ agy の変更を追記）
- 通知: デーモンの `notify`（`source: screen`）のタイトルが、マニフェストの表示名（`Antigravity`）になる。今は `Generic TUI`。
- 既存の利用者への影響: ローカルのマニフェスト（`~/Library/Application Support/Tabghostty/manifests/`）で `agy` を定義していれば、ID が `agy` の場合だけでなく別 ID（例: `antigravity`）で `executables: ["agy"]` などを定義している場合も、今までどおりローカルの定義が優先される。移行は不要。
- アプリ（Swift）とブラウザ版は変更しない。
