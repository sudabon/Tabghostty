# Design

## Context

動機は proposal.md「Why」を参照。ここでは、判定の仕組みのうち、今回の方針に関わる部分だけを書く。

- 状態の判定は `daemon/internal/agentdetect` が行う。セッションごとに、マニフェスト（`manifests/*.json`）の規則で、画面の下部の行と出力量から `blocked` > `working` > `idle` の順に決める（`evaluate.go` の `recomputeLocked`）。
  - `working`: マニフェストの `authority.working` に `screen` があり、画面の下部の行が `screen.states.working` のどれかに一致すれば、出力が無くても `working` になる。`activity` があれば、`activity_window_ms` の間に `activity_min_bytes` 以上の出力で `working` になる。
  - `idle`: `working` の証拠が無く、`quiescence_ms` の間出力が無ければ `idle` になる。
- エージェントの特定（`identity.go` の `Resolve`）は、前面のプロセス（と祖先）の実行ファイル名の完全一致、コマンド行のパターン、`generic` の順で決める。agy はどれにも当たらず `generic` になる。
- `generic` は、画面の文言を一切使わない（`working` は `activity` だけ、`blocked` は無効）。どんな TUI にも当たるため、ここに agy の文言を足すと、ほかの TUI に誤って当たる。
- 前例: Claude Code のバックグラウンド実行（`✻ … still running`）は、`claude` マニフェストの `working` パターン `background` で扱っている（`claude_background_test.go`、フィクスチャ `claude/2.1.239/background*`）。
- 同梱のマニフェストは、`verified_against` に、同じ版のフィクスチャのディレクトリが必要である（`loader.go` と `golden_test.go` の `TestVerifiedAgainstHasMatchingFixtures`）。

## Goals / Non-Goals

**Goals:**

- agy のバックグラウンドタスクの実行中を `working` にし、終わったら今までどおり `idle` に戻す。
- バックグラウンドタスク以外の agy の判定は、今の `generic` と同じに保つ（回帰させない）。

**Non-Goals:**

- agy の承認画面（`Do you want to proceed?` など）を `blocked` にすること。文言と画面の形を検証していないため、今回は扱わない（今の `generic` でも `blocked` にならないので、回帰ではない）。必要になったら、フィクスチャを取って別の change で足す。
- agy のサブエージェントの実行中の扱い。画面にどう出るかを確認していない。
- OSC による `idle` の判定（`osc_authoritative`）。agy が OSC 9 / 99 / 777 を出すかを確認していない。
- アプリ（Swift）の `agentDisplayName` に agy の名前を足すこと。pill のラベルは spec どおり id（`agy`）になる。
- `notification.commands` の既定値に `agy` を足すこと。

## Decisions

### D1. agy 専用のマニフェストを足す（`generic` は変えない）

`manifests/agy.json` を足し、`executables: ["agy"]` と `command_patterns: ["^\\s*(\\S*/)?agy(\\s|$)"]`（コマンド先頭の `agy` または `/agy` だけで照合し、`vim /opt/tools/bin/agy` のような引数には当てない）で認識する。また、`identity.go` の同一ランクのタイブレークでは、同梱マニフェストよりローカルマニフェストを優先し、別 ID（例: `antigravity`）で `agy` を定義している既存ローカル設定が上書きされないようにする。

- 代わりの案: `generic` に agy の行のパターンを足す → `generic` はどんな TUI にも当たるので、ほかの TUI の画面に同じ形の行があると `working` になる。また、`generic` は「画面の文言を使わない」という前提で作られている。採らない。
- 代わりの案: ローカルのマニフェスト（`~/Library/Application Support/Tabghostty/manifests/`）で利用者に定義してもらう → 利用者ごとに設定が要る。同梱のほうがよい。
- `cursor-agent` の `command_patterns` にある `(^|/)agent(\\s|$)` は `agy` に当たらないので、衝突しない。

### D2. バックグラウンドタスクの行のパターン

`screen.states.working` に、次のパターンを `background` として足す。

```
^\s*●\s+\[[0-9]{2}:[0-9]{2}:[0-9]{2}\]\s+\S.*\srunning$
```

- 行の末尾が `running` であることを条件にする。画面のスナップショットは行末の空白を削る（bundled-daemon「libghostty-vt screen model」）ので、`$` で固定できる。
  - タスクが終わって行が残っても、末尾が `running` でなくなれば当たらない。終わった後の行の形（`done` / `exited` / 消える、など）を知らなくても、`idle` に戻れる。
- 先頭の `●` と `[HH:MM:SS]` を条件にする。agy の会話の行（`● Explored …`、`● Ran 3 commands …`）や、モデルの文章に出る `running` に当たらないようにするためである。
- 代わりの案: `running` を含む行すべて → 会話の文章に当たり、ターンが終わっても `working` のままになる。採らない。
- 代わりの案: 時刻が刻々と変わる行を探す → agy の行の時刻は開始時刻で、変わらない。使えない。

### D3. それ以外の規則は `generic` に合わせる

| 項目 | 値 | 理由 |
|------|----|------|
| `authority.working` | `["screen", "activity"]` | `screen` は D2 のため。`activity` は今の `generic` と同じ判定を保つため |
| `authority.idle` | `["screen+quiescence"]` | `generic` と同じ |
| `authority.blocked` | `[]` | Non-Goals を参照 |
| `osc_authoritative` | `false` | 未検証 |
| `quiescence_ms` / `activity_window_ms` / `activity_min_bytes` | `1500` / `1000` / `32` | `generic` と同じ |
| `bottom_lines` / `buffer` | `15` / `active` | バックグラウンドタスクの行は、入力欄とステータス行の間にあり、下から数行以内に出る |
| `screen.states.idle` | `[]` | `idle` の判定は静かさだけで決まる。パターンは診断の表示にしか使わないので、検証していない文言は入れない |

### D4. フィクスチャは画像からの再構成とし、実機で確かめる

agy の対話画面を自動で録るには、プロンプトの送信とモデルの呼び出しが要る。そこで、`claude/2.1.239` と同じく、利用者の画像の行を再構成したフィクスチャ（`platform: synthetic`、`reviewed: true`）を `agy/1.5.19/` に置く。

- `background`: 会話の行、入力欄、`● [22:37:41] make daemon-test running`、ステータス行。出力が止まっても `working`（signal `screen`）
- `background-to-idle`: 上の画面から、バックグラウンドタスクの行が消える。静かになった後に `idle`
- `completed-turn`: バックグラウンドタスクの行が無い、ターン終了の画面。静かになった後に `idle`

あわせて、実機で、Tabghostty の agy のタブを `tabghostty-daemon state snapshot <session-id> --json` で読み、`background` パターンが当たること、終わった後の行の形を確かめる（tasks 3）。

### D5. テスト

- `agy_test.go` に、`claude_background_test.go` と同じ形のテストを書く（D2 の行で `working`、行が消えたら `idle`、`generic` では当たらない、`agyx` は agy にならない）。
- `golden_test.go` の `TestManifestPatternsPositiveAndNegative` の対象に `IDAgy` を足す。
- `TestVerifiedAgainstHasMatchingFixtures` と `TestCommittedFixturesPassSafety` は、フィクスチャを足せば自動で対象になる。

## Risks / Trade-offs

- [agy の版が上がって、行の形が変わる] → パターンが当たらなくなり、今と同じ `idle` に戻るだけで、誤って `working` のままになることは無い。`verified_against` で検証した版を残し、形が変わったらフィクスチャとパターンを更新する。
- [コマンドが長く、行が切り詰められて末尾が `running` でなくなる] → 実機確認（tasks 3）で、狭い幅のタブでも末尾が `running` のままかを確かめる。違えば、パターンを直してフィクスチャを足す。
- [バックグラウンドタスクが複数のとき、1 行ずつではなく `2 running, 1 done` のような要約の行になる] → agy のバイナリに `%d running, %d done` という文字列があり、可能性がある。実機確認で、タスクを 2 つ動かして確かめる。要約の行が出るなら、それに当たるパターンとフィクスチャを足す。
- [会話の中に、同じ形の行（`● [HH:MM:SS] … running`）が残る] → 下から 15 行の中に残った場合だけ `working` になる。実機確認で、タスクが終わった後に会話に何が残るかを確かめる。
- [バックグラウンドタスクが止まらずに残る] → agy の表示が `running` の間は `working` のままになる。agy 自身がそう表示している以上、これは正しい表示とする。

## Migration Plan

- 移行は不要。`make install` の後、デーモンを起動し直せば効く。
- 元に戻すときは、`manifests/agy.json` とフィクスチャを消す。agy は `generic` の扱いに戻る。

## Open Questions

- バックグラウンドタスクが終わった後、agy は行をどう表示するか（消える、`done`、終了コード付き、など）。D2 は、どの形でも `idle` に戻るように作っているので、方針は変わらない。実機確認で分かったら、`background-to-idle` のフィクスチャの注記に書く。
