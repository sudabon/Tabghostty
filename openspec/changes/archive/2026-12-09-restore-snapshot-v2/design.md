# Design

## Context

動機は proposal.md「Why」を参照。要件は `specs/session-restore/spec.md` を参照。

今の作り（`daemon/internal/restore/`、`daemon/cmd/webtabinal/restore.go`、`main.go`）:

- `snapshot.go`: `Version = 1`。`Save` は版を `Version` に書き換え、同じディレクトリに一時ファイルを作り、`0600` にしてから `rename` で置き換える。`Load` は、ファイルが無い・読めない・JSON が壊れている・版が `Version` と違う、のどれでも、空のスナップショットと理由を返す（起動は止めない）。
- `recorder.go`: `Entries` は、エージェントを検出していて再開コマンドが決まり、`Cwd` が空でないタブだけを記録する。`Recorder` は 5 秒ごとに比べ、`SeenAt` を除いて違うときだけ書く。起動後の最初の比較は必ず書き、`Stop` で最後に 1 回比べる。
- `plan.go`: `Order` の順に並べ、再開コマンドが決まらない・ディレクトリが無い・`max_age_hours` より古い・`max_sessions` に達した、の項目を理由つきで飛ばす。同じエージェントとディレクトリの 2 本目以降は `Autorun: false`（改行を付けずに入力行に置く）。
- `cmd/webtabinal/restore.go`: `restore.enabled` が偽、またはセッションが 1 つでもあれば、何もしない。`main.go` は、サーバーが待ち受けを始める前に `runRestore` を呼び、その後に `Recorder` を始める。
- `restore.json` を読むのはデーモンだけで、アプリ（Swift）は読まない。

## Goals / Non-Goals

**Goals:**

- 版 2 の形式（項目の追加）を、後の change が使う前に入れる。
- 更新の直後の最初の起動で、版 1 の記録を失わない。
- 今の復元の動きを `session-restore` の要件として書き起こし、後の change が要件を「足す」だけで済む形にする。

**Non-Goals:**

- 新しい項目を使うこと。`argv`・`resume_source` の記録と使い方は `add-precise-agent-resume`（F2）、シェルのタブと `notifications_muted` は `restore-all-tabs`（F3）で扱う。
- 設定の項目、設定画面、README、アプリとデーモンのプロトコルを変えること。
- 今の動きの直し（Risks の `seen_at` の件を含む）。

## Decisions

### D1. `Version` を 2 にし、`Save` は常に版 2 で書く

- `Save` が版を `Version` に書き換える今の作りを、そのまま使う。呼び出し側は版を気にしない。
- 代わりの案: 版 2 だけの項目が空なら版 1 で書く（古いデーモンに戻しても読める）→ 書く版が中身で変わり、テストと説明が増える。F2・F3 がすぐに項目を使い始めると意味がなくなる。採らない。

### D2. `Load` は版ごとに読み分ける

```go
switch snap.Version {
case 1:  // 各項目を Kind: "agent" にし、Argv・ResumeSource・NotificationsMuted を空にする
case 2:  // Kind が空の項目を "agent" にする
default: // 空のスナップショットと理由（今までどおり）
}
```

- 版 1 と版 2 は同じ `Entry` で読む（版 2 の項目は版 1 の上位集合）。版 1 用の別の構造体は作らない。
- 版 1 の項目では、`kind`・`argv`・`resume_source`・`notifications_muted` がファイルにあっても捨てる。版 1 を書くデーモンはこれらを書かないので、あれば手で書き足したものである。`argv` は F2 で自動で実行されうるため、古い形式のファイルから持ち込ませない。
- 版 2 で `kind` が無い項目は `agent` として読む。この change の記録は常に `kind` を書くが、手で編集したファイルに備える。
- 返す `Snapshot.Version` は、読んだ版によらず `Version`（2）にする。中身はすでに版 2 の形にそろえてあり、呼び出し側は版を使わない。
- 未知の版の理由の文言は、`version 3` のように読んだ版を含める（今の `TestLoadTreatsUnusableFilesAsEmpty` が `version 99` を探す）。
- `Load` はファイルを書き換えない。版 2 への書き換えは、`Recorder` の起動後の最初の比較（必ず書く）に任せる。

### D3. `Entry` の項目

- 指示書の構造体のとおりに足す（`kind`、`argv`、`resume_source`、`notifications_muted`。すべて `omitempty`）。
- 種類の値は定数にする（`KindAgent = "agent"`）。`shell` の定数は F3 で足す。
- `resume_source` の値（`hook:claude`、`osc7577`）は F2 が決めるので、spec では値を列挙しない。

### D4. 記録する項目に `Kind: "agent"` を付ける

- `Entries` が作る項目に `Kind: KindAgent` を付ける。`Observed` には項目を足さない（`NotificationsMuted` は F3、`Argv`・`ResumeSource` は F2 が足す）。
- 付けておくと、ファイルだけで項目の種類が分かり、F3 でシェルの項目が混ざっても読み違えない。
- `entriesEqual` は `reflect.DeepEqual` なので、F2 で `Argv` を足すときは `nil` と空のスライスをそろえる必要がある（F2 への申し送り）。

### D5. 種類の分からない項目は `BuildPlan` で飛ばす

- `BuildPlan` の最初に、`Kind` が `agent` でない項目を「`kind "<値>" is not restored`」の理由で `Skips` に入れる。上限（`max_sessions`）には数えない。
- この change のデーモンが F3 のデーモンの書いたファイル（同じ版 2 で、`kind: "shell"` を含む）を読む場合（戻したとき）に効く。チェックが無くても `agent` が空なので「no detected agent」で飛ぶが、理由が分かりにくい。
- `Argv` は、この change の `BuildPlan` では読まない。spec「Recorded argv requires a trust check」は、信頼の判定がまだ無いので常に従来のコマンドを使う、という形で満たす。信頼の判定は F2 が足す。

### D6. `session-restore` の要件の分け方（後の change への申し送り）

後の change が MODIFIED ではなく ADDED で済むように、要件を細かく分け、適用範囲を限った書き方にした。

| 後の change | 足す見込みの要件 | この change の要件との関係 |
|---|---|---|
| F3 `restore-all-tabs` | シェルのタブの記録、シェルの項目の復元（`restore.shell_tabs`、`restore.max_shell_tabs`）、ミュートの復元 | 「Recording agent tabs」は、エージェント以外のタブについて何も言わない（「エージェントのタブだけを記録する」とは書かない）。「Restoring agent entries」の上限は「エージェントの項目」に限ってある。「Entries of an unrestorable kind are skipped」は「この capability が戻し方を定めていない種類」なので、F3 が `shell` の戻し方を足せば、`shell` は自動で対象から外れる |
| F2 `add-precise-agent-resume` | 信頼の判定、`argv` による復元、`argv` を持つ項目どうしの重複の判定 | 「Restoring agent entries」と「Same agent in the same directory runs once」は「`argv` から戻さない項目」「解決したコマンドで戻す項目」に限ってある。「Recorded argv requires a trust check」は、判定の中身を F2 に任せる |
| F7 `add-undo-close-tab`、スクロールバックの持ち越し | （未定） | 形式（「Snapshot entry fields」）に項目を足すなら、版を上げずに `omitempty` の項目として足す |

ADDED で済まない見込みのもの（その change で MODIFIED にする）:

- F2 が、組み込みのコマンドの無いエージェントでも `argv` があれば記録するなら、「Recording agent tabs」のシナリオ「Agent without a resume command」を MODIFIED にする。
- F3 の「終了したタブ（`exited`）は記録しない」は、「Recording agent tabs」の「live tab」で読める。足りなければ F3 で MODIFIED にする。

### D7. 版ずれ（指示書 §1.2）

- アプリは `restore.json` を読まず、フレームと API も変えないので、アプリとデーモンの版ずれの影響は無い。
- 影響するのは、デーモンの入れ替え（古いデーモンが書き、新しいデーモンが読む）である。
  1. `make install` の後も古いデーモンは動き続け、版 1 で記録する。
  2. 「更新の手順」で古いデーモンを止めると、`Recorder.Stop` が版 1 で最後の記録を書く（`pkill` の SIGTERM は `signal.NotifyContext` で受けるので、`defer recorder.Stop()` が走る）。
  3. 新しいデーモンが起動し、`Load` が版 1 を読み（D2）、エージェントのタブを戻す。
  4. 起動後の最初の比較で、`Recorder` が版 2 で書き直す。
- テストでは 3. を、版 1 の JSON をそのまま書いたファイルで確かめる（`Save` は版 2 でしか書けないため）。

### D8. テスト

- `snapshot_test.go`: 版 1 のファイル（指示書の項目だけ）を読めて `Kind` が `agent`・`Argv` が `nil` になる、版 1 に `argv`・`kind` を書き足しても捨てる、版 2 の全項目の往復、空の項目がファイルに出ない、版 2 で `kind` 無しは `agent`、版 3 と版無しは空で理由に版を含む、`Save` の版が 2（`TestSaveStampsVersion` は `Version` を見るのでそのまま通る）。
- `recorder_test.go`: 記録した項目の `Kind` が `agent`。
- `plan_test.go`: 未知の `kind` の項目が飛ばされ、ほかは戻り、上限に数えない。版 1 から読んだ項目で今までどおりの計画になる。
- `cmd/webtabinal/restore_test.go`: 版 1 の JSON を直接書いた `restore.json` から、`runRestore` がタブを作ってコマンドを送る。
- 権限と原子的な置き換えは、既存の `TestSaveIsOwnerOnly`、`TestSaveNeverExposesAPartialSnapshot`、`TestSaveLeavesNoTemporaryFiles` が版 2 でも通ることで確かめる。

### D9. `daemon/UPSTREAM.md`（指示書 §1.1）

- 新しいファイルは作らない（テストは既存のファイルに足す）。`// Tabghostty:` の見出しコメントは不要。
- 「変更したファイル」の表に、`internal/restore/`（`snapshot.go`、`recorder.go`、`plan.go` とそれぞれのテスト）の行を足し、`cmd/webtabinal/` の行に `restore_test.go` を足す。
- モジュールのパスと `cmd/webtabinal/` の構成は変えない。設定キーは足さないので、§1.1 の設定のそろえ方は対象外。

## 指示書に無い判断（前提）

- A1. 版 1 の項目の `resume_source`・`notifications_muted` も空にする（指示書は `Kind` と `Argv` だけを挙げる）。D2。
- A2. 版 2 で `kind` が無い項目を `agent` として読む。D2。
- A3. `Load` が返す `Snapshot.Version` は、版 1 を読んだときも 2 にする。D2。
- A4. 版が無い（`0`）ファイルは、未知の版として空にする（今の動きのまま）。
- A5. 記録する項目に `Kind: "agent"` を書く（指示書は `Save` の版だけを挙げる）。D4。
- A6. `BuildPlan` は、`kind` が `agent` でない項目を理由つきで飛ばす。D5。
- A7. この change では `Argv` を復元に使わない。spec では「信頼の判定に通ったときだけ使う」と書き、判定は F2 が足す。D5。
- A8. 今の復元の動き（記録・間隔・起動時の条件・上限・重複）を、この change の spec に書き起こす。動きは変えない。D6。

## Risks / Trade-offs

- [新しいデーモンから古いデーモンに戻すと、古いデーモンは版 2 のファイルを空として扱い、最初の比較で空のスナップショットを書く。記録したエージェントのタブは 1 回分失われる] → 戻すことはまれで、失うのは復元の記録だけ（タブの中身はデーモンを止めた時点で失われている）。D1 の代わりの案は採らない。
- [`argv` にエージェントのフラグが平文で入る] → `0600` と原子的な置き換えを spec の要件にし、既存のテストで守る。この change ではまだ書かない。
- [手で編集したファイルの `argv` が実行される] → 版 1 では捨て（D2）、版 2 でも信頼の判定を通らなければ使わない（spec「Recorded argv requires a trust check」）。
- [今後また版を上げると、同じ版ずれが起きる] → 版を上げる change は、1 つ前の版を読めるようにする。この change の `Load` の読み分け（D2）を、その形の例にする。
- [`seen_at` は、記録した中身が変わったときにしか進まない。同じタブのまま `restore.max_age_hours`（既定 72 時間）より長く動いたデーモンを止めると、次の起動で全部が古いとして飛ばされる] → 今の動きであり、この change では変えない。spec は今の動きのとおり「`seen_at` は、その項目を書いた記録の時刻」と書く。Open Questions 参照。

## Migration Plan

- 移行の手順は不要。版 1 のファイルはそのまま読み、新しいデーモンの最初の記録で版 2 に書き換わる。
- 元に戻すときは、この change のコミットを戻す。戻したデーモンは版 2 のファイルを空として扱う（Risks 参照）。

## Open Questions

- `seen_at` を、中身が変わらなくても定期的に（または `Recorder.Stop` で）進めるべきか。直すなら `restore.max_age_hours` の意味が「最後に見た時刻から」になる。spec・作業の分け方は変わらないので、別の change で扱う。
