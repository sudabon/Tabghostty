# Design

## Context

動機は proposal.md「Why」、要件は `specs/session-restore/spec.md` と `specs/settings-window/spec.md` を参照。前提とする `restore-snapshot-v2`（C2）の要件と設計は `openspec/changes/restore-snapshot-v2/` にある。

C2 を入れた後の作り（この change の出発点）:

- `daemon/internal/restore/snapshot.go`: 版 2。`Entry` に `Kind`・`Argv`・`ResumeSource`・`NotificationsMuted`（`omitempty`）。定数は `KindAgent` だけ（C2 design D3 は「`shell` の定数は F3 で足す」とする）。
- `recorder.go`: `Observed` は `Order`・`Cwd`・`Memo`・`Agent` だけ。`Entries` は、再開コマンドが決まり `Cwd` が空でないタブを `Kind: KindAgent` で記録し、ほかは捨てる。終了したタブ（`exited`）を見分ける項目は無い。`entriesEqual` は `SeenAt` を除いた `reflect.DeepEqual`。
- `plan.go`: `Order` の順に並べ、`Kind` が `agent` でない項目を飛ばす（C2 D5）。上限は `len(plan.Items) >= cfg.MaxSessions` で、作る項目すべてを数えている。
- `cmd/webtabinal/restore.go`: `restoreSessions` は `CreateRestored(cwd, memo)`。`runRestore` はセッションが 1 つでもあれば何もしない。`main.go` は `runRestore` を `server.NewHub` より前に呼ぶので、復元の間は変更の知らせ（`onChange`）を受けるクライアントがいない。
- `session/restore.go`: `CreateRestored` は `Create` の後に `SetMemo` だけをする。ミュートを当てる口は無い（`Restart` は `Patch(&memo, &muted)` でまとめて当てている）。
- `config.go`: `RestoreConfig` は `Enabled`・`Commands`・`MaxSessions`（1〜32、0 は既定に補う）・`MaxAgeHours`。`Patch` は、今の設定の写しの上に JSON を `Unmarshal` するので、`{"restore":{"shell_tabs":false}}` のような一部だけの変更は、ほかの `restore.*` を残す。
- アプリ: `GeneralSettings` は `shell` と `restoreEnabled`。設定画面「一般」は「セッションの復元」に `restore.enabled` のチェックボックス（「エージェントセッションを復元する」）だけを持つ。

## Goals / Non-Goals

**Goals:**

- 「更新の手順」でデーモンを入れ替えても、タブの数・順序・メモ・作業ディレクトリ・ミュートが戻る（指示書 F3.7）。
- C2 の要件を書き換えず（MODIFIED にせず）、要件を足すだけで済ませる。
- `restore.json` の版を上げない。

**Non-Goals:**

- C2 の `seen_at` の進め方（C2 の Open Questions）を直すこと。Risks と Open Questions を参照。
- 復元のあいだのタブの作成を速くすること（並べて作るなど）。今のとおり 1 つずつ作る。

## Decisions

### D1. 記録: 終了していないタブをすべて、`agent` か `shell` に分ける

`Entries` の判定を次の順にする。

1. `Exited` なら記録しない。
2. `Cwd` が空なら記録しない。
3. `Restorable(Agent, overrides)` なら `Kind: KindAgent`（今のまま）。
4. それ以外は `Kind: KindShell`、`Agent: ""`。

- `Observed` に `NotificationsMuted bool` と `Exited bool` を足し、`observedFrom` が `session.Info` の `NotificationsMuted` と `State == session.StateExited` から埋める。`restore` パッケージは `session` を import しない今の方針（`snapshot.go` の package コメント）を守るため、状態の文字列ではなく真偽値で渡す。
- どちらの種類にも `NotificationsMuted` を入れる。`entriesEqual` は `Kind`・`NotificationsMuted` も比べるので、ミュートの切り替えで書き直す（spec「Recording notification mute」）。
- 記録は `restore.shell_tabs` と上限を見ない。設定は復元のときに当てる（D3）。
- 代わりの案:
  - 再開コマンドが決まらないエージェントのタブ（`generic` など）を記録しない → Rex は「再開できないペインはシェルで開く」。タブの数と順序が戻らなくなる。採らない。
  - シェルの項目にもエージェントの ID を残す → C2 のデーモン（戻したとき）のログや、同じエージェントとディレクトリの判定で、シェルの項目がエージェントのように見える。今は使い道も無い。採らない（F2 が必要なら足す）。
  - `restore.shell_tabs` が偽なら記録しない → 設定を戻したときに、その間のタブが戻らない。`Recorder` が設定を読む口も増える。採らない。

### D2. C2 の要件との関係（MODIFIED にしない理由）

| C2 の要件 | この change での扱い |
|---|---|
| Recording agent tabs | そのまま。`agent` の項目の条件は変えない。シナリオ「Agent without a resume command」は「`agent` の項目が無い」と書いてあり、`shell` の項目として記録しても矛盾しない（C2 design D6 の申し送りどおり）。 |
| Recording agent tabs の「live tab」 | C2 design D6 は「終了したタブは live tab で読める。足りなければ MODIFIED」とする。両方の種類に効くよう、ADDED「Exited tabs are not recorded」で明示する。C2 の文言とは矛盾しない。 |
| Snapshot entry fields | `kind` の値として `shell` を足す（ADDED「Recording shell tabs」で定義）。C2 は `kind` の値を閉じた一覧にしていないので、版は上げない（C2 design D6「版を上げずに足す」）。 |
| Entries of an unrestorable kind are skipped | 「この capability が戻し方を定めていない種類」が対象。ADDED「Restoring shell entries」が `shell` の戻し方を定め、`shell` は対象外になると明記する。`pane` など未知の種類は今までどおり飛ばす。 |
| Restoring agent entries | 上限は「すでに戻したエージェントの項目の数」と書いてあり、シェルを数えない。ただし C2 の作り（`len(plan.Items)`）はシェルも数えてしまうので、エージェントの数を別に数える（D3）。 |
| Same agent in the same directory runs once | そのまま。シェルの項目はコマンドを持たないので対象外。 |
| Restore on daemon start | そのまま。「タブが 1 つでもあれば復元しない」はシェルにも効く（spec のシナリオ「Sessions already exist」）。 |
| Snapshot follows live tabs | そのまま。シェルのタブの `cwd` の変化でも書き直すので書く回数は増えるが、5 秒に 1 回までで変わらない。 |

C2 の要件と矛盾するものは無い。

### D3. 計画: 1 つの順序で混ぜ、種類ごとに確かめて数える

`BuildPlan` は今のとおり `Order` で並べ、項目ごとに種類で分ける。

```go
agents, shells := 0, 0
for _, entry := range entries {
    switch entry.Kind {
    case KindAgent: // C2 の確認（再開コマンド → ディレクトリ → 年齢 → agents >= MaxSessions）
    case KindShell: // shell_tabs → ディレクトリ → 年齢 → shells >= MaxShellTabs
    default:        // C2 のとおり kind を理由に飛ばす
    }
}
```

- シェルの確認の順序は、`restore.shell_tabs` を最初にする（設定で止めたことが理由として一番分かりやすく、ディレクトリを `stat` しなくて済む）。残りはエージェントと同じ順序（ディレクトリ、年齢、上限）。
- ディレクトリと年齢の確認は、エージェントとシェルで同じ関数を使い、理由の文言もそろえる。
- 飛ばした項目は、どちらの上限にも数えない。上限に達した種類の後の項目は飛ばし、もう片方の種類は続ける。
- `PlanItem` に `Kind` と `NotificationsMuted` を足す。シェルの項目は `Command: ""`、`Autorun: false`、`Agent: ""`。`Input()` は空になる。
- 理由の文言（ログに出る）: `shell tab restore is turned off (restore.shell_tabs is false)`、`restore limit of %d shell tabs reached`。エージェントの上限の文言は今のまま（`... %d sessions reached`）。
- 代わりの案: エージェントとシェルを別々に計画してから順序で合わせる → 同じ並べ替えを 2 回し、混ぜる処理が増える。1 回の走査で済むので採らない。

### D4. 作成: `CreateRestored` にミュートを渡し、シェルには何も入力しない

- `Manager.CreateRestored(cwd, memo string, notificationsMuted bool)`。`Create` → メモ（今のまま `SetMemo`、拒否されたらログ）→ `notificationsMuted` が真なら `s.Patch(nil, &muted)`。メモとミュートを別々に当てるので、メモが拒否されてもミュートは戻る（`Session.Patch` はメモが拒否されると全部を捨てるため、`Restart` のようにまとめては当てない）。
- ミュートは `CreateRestored` が返る前に当たるので、`runRestore` が `SendWhenReady` で再開コマンドを入れるより前にミュートになっている（spec「Restored tabs keep their notification mute」）。
- `CreateRestored` は `onChange` を呼び直さない。`runRestore` は `server.NewHub` より前に走るので知らせる相手がおらず、後から来たクライアントは `List` でミュートを受け取る。
- `runRestore`: シェルの項目は `CreateRestored` だけを呼び、`SendWhenReady` を呼ばない（`SendWhenReady` は空の入力を無視するが、意図を明らかにする）。ログは `restore: shell tab at %s reopened`。飛ばした項目のログは `restore: skipped %s (agent %s): %s` を、シェルでは `restore: skipped %s (shell): %s` にする。最後のまとめは `restore: restored %d tab(s) (%d agent, %d shell), skipped %d`。
- `restoreSessions` の `CreateRestored` の形が変わるので、テストの `fakeManager` も `muted` を記録するように直す。

### D5. 設定のキー

- `RestoreConfig` に `ShellTabs bool`（JSON のキーは `shell_tabs`）と `MaxShellTabs int`（`max_shell_tabs`）を足す。`Defaults()` は `true` と `32`。
- `applyDefaults`: `MaxShellTabs == 0` は既定に補う（`MaxSessions` と同じ）。`ShellTabs` は補わない（`Defaults()` の上に `Unmarshal` するので、キーが無ければ `true`、明示した `false` は残る。`restore.enabled` と同じ作り）。
- `validateRestore`: `MaxShellTabs` は 1〜64。範囲外の `PATCH /api/config` は拒否する。
- `GET /api/config` は構造体の項目をそのまま返すので、新しいキーは足すだけで出る。
- `restore.enabled` が偽なら、`BuildPlan` が空を返す今の作りで、シェルも戻らない。

### D6. アプリ（Swift）

- `GeneralSettings.restoreShellTabs: Bool?`。`GET /api/config` の `restore.shell_tabs` から読み、無ければ `nil`（古いデーモン）。既定の初期値も `nil`。
- `ConfigPatch.Restore` に `shellTabs: Bool?`（キーは `shell_tabs`、`nil` なら書かない）。`ConfigKey.restoreShellTabs`（`\.general.restoreShellTabs`）を足し、`ConfigPatch.keys` と `apply(to:)` に入れる。
- `GeneralPaneController`:
  - 「エージェントセッションを復元する」の下に「シェルのタブも復元する」のチェックボックスを置く。`observe` に `.restoreShellTabs` を足す。
  - 選べるのは `restoreEnabled` が真で、`restoreShellTabs` が `nil` でないときだけ。`nil` のときはチェックを外した表示にし、「デーモンを更新すると使えます」のヒントを出す。
  - 保存中の扱いは「エージェントセッションを復元する」と同じ（保存中のクリックは表示を戻すだけ）。失敗したら値を戻してエラーを出す（spec「Settings window layout」）。
  - 説明文を「デーモンの停止時に開いていたタブを、次回の起動でカレントディレクトリ・メモ・通知のミュートごと開き直します。エージェントのタブでは resume コマンドを実行し、ほかのタブはシェルだけを開きます」の趣旨に直す。`restore.commands` の説明は残す。
- 代わりの案: `restoreShellTabs` を `Bool`（既定 `true`）にして古いデーモンでも選べるようにする → 古いデーモンは知らないキーを捨てて保存し、応答にキーが無いので、チェックが勝手に戻る。採らない。

### D7. 版ずれ（指示書 §1.2）

- フレームと API の形は変えない。セッションの一覧はすでに `notifications_muted` を持つ。
- 古いアプリ + 新しいデーモン: 古いアプリは知らない設定キー（`restore.shell_tabs`、`restore.max_shell_tabs`）を読まず、送らない。デーモンは既定（`true`）でシェルのタブも戻す。古いアプリの `restore.enabled` の変更は一部だけの `PATCH` なので、新しいキーを消さない。戻ったシェルのタブは、ふつうのセッションとして並ぶ。
- 新しいアプリ + 古いデーモン: 設定画面のチェックボックスを選べなくし、何も送らない（D6）。
- デーモンの入れ替え:
  1. この change より前のデーモン（版 1、または C2 の版 2）は、エージェントの項目だけを記録している。この change のデーモンの最初の起動では、エージェントのタブだけが戻る（ミュートは版 1 では偽、C2 の記録では偽）。シェルのタブは、この 1 回だけ戻らない。
  2. この change のデーモンどうしの入れ替え（以後の更新）では、すべてのタブが戻る。F3.7 の確認はこの形で行う。
  3. この change のデーモンから C2 のデーモンに戻すと、シェルの項目は `kind "shell" is not restored` で飛ばされ、エージェントの項目は戻る。C2 より前のデーモンに戻すと、版 2 のファイルは空として扱われる（C2 の Risks のとおり）。

### D8. テスト

- `recorder_test.go`: 種類の分け方（プレーンなシェル、`vim` のタブ、`generic`、`restore.commands` で無効にしたエージェント → `shell`、`claude` → `agent`）、`Exited` のタブと `Cwd` が空のタブを記録しない、ミュートを記録する、ミュートの切り替えで書き直す。今の `TestEntriesKeepsOnlyRestorableAgentSessions`・`TestEntriesRespectsDisablingOverride`・`TestRecorderDropsEntryWhenAgentExits`・`TestRecorderClearsSnapshotWhenTheLastAgentExits` は、エージェントが抜けたタブがシェルとして残る動きに合わせて直す（名前も直す）。
- `plan_test.go`: 混ざった順序、種類ごとの上限、飛ばした項目を数えない、`shell_tabs: false`、消えたディレクトリ（ホームで開かない）、古すぎる記録、`max_age_hours: 0`、`PlanItem` の `Kind`・`NotificationsMuted`・空の `Command`、未知の種類は今までどおり飛ぶ。
- `config_test.go`: 既定、古い設定に既定が入る、明示した `false` が残る、`max_shell_tabs` の範囲、一部だけの `PATCH` でほかの `restore.*` が残る。
- `session/restore_test.go`: `CreateRestored` がミュートを当てる、メモが拒否されてもミュートが当たる。
- `cmd/webtabinal/restore_test.go`: 混ざった順序で `CreateRestored` が呼ばれ、シェルには何も送らない、ミュートが渡る、`shell_tabs: false` のログ、版 1 のファイル（エージェントだけ）から戻る、`observedFrom` が `NotificationsMuted`・`Exited` を埋める。`TestFailedResumeDropsOutOfTheNextStart` は「再開に失敗したタブは、次はシェルとして戻る」に直す。
- `restore_live_test.go`: 実際のシェルで、シェルの項目のタブがその作業ディレクトリで開き、何も入力されず、ミュートが一覧に出る。
- Swift: `TabSettingsTests`（`shell_tabs` の有無、`ConfigPatch` の JSON とキー）、`ConfigEditorTests`（`restore.shell_tabs` だけの `PATCH`）、`SettingsWindowTests`（反映・保存・失敗で戻る、`restore.enabled` がオフで無効、古いデーモンで無効と何も送らないこと）。

### D9. 作法（指示書 §1.1）

- 新しいファイルは作らない（テストは既存のファイルに足す）。`// Tabghostty:` の見出しは不要。
- `daemon/UPSTREAM.md`「変更したファイル」の表で、C2 が足す `internal/restore/` の行、`internal/session/` の行（`restore.go` を含む）、`internal/config/` の行、`cmd/webtabinal/` の行に、この change の変更（`openspec/changes/restore-all-tabs`）を書き足す。
- 設定キーは §1.1 のとおり、`config.go`（構造体・`Defaults()`・検証）、`TabSettings.swift`・`ConfigStore.swift`・`Sources/Shell/Settings/`（`restore.shell_tabs` だけ）、README をそろえる。

## 指示書に無い判断（前提）

- A1. 再開コマンドが決まらないエージェントのタブ（`generic`、`restore.commands` で無効にしたもの）は、`shell` として記録する。`agent` は空にする。D1。
- A2. `Observed` に `Exited` も足す（指示書は `NotificationsMuted` だけを挙げる）。D1。
- A3. 記録は `restore.shell_tabs` と上限に関係なく行い、復元のときに絞る。D1。
- A4. シェルの項目の確認の順序は、`shell_tabs` → ディレクトリ → 年齢 → 上限。D3。
- A5. `restore.max_shell_tabs` の範囲は 1〜64。0 とキーが無いときは既定（32）に補う。`restore.max_shell_tabs` は設定画面に出さない。D5。
- A6. `restore.enabled` が偽なら、シェルのタブも戻さない（`restore.enabled` を全体のスイッチとして扱う）。設定画面では、そのあいだ「シェルのタブも復元する」を選べなくする。D5、D6。
- A7. 「エージェントセッションを復元する」のラベルは変えず、説明文だけを直す（「シェルのタブ**も**」が従の項目であることを、選べなくする表示で示す）。D6。
- A8. 古いデーモンにつないでいるときは、「シェルのタブも復元する」を選べなくし、ヒントを出す。D6、D7。
- A9. ミュートはメモと別に当て、メモが拒否されてもミュートは戻す。D4。
- A10. 記録した後で再開コマンドが決まらなくなったエージェントの項目（`restore.commands` で無効にした、など）は、シェルとして開かず、C2 のとおり飛ばす。
- A11. `restore.json` の版は 2 のまま（`kind` の値を足すだけ）。D2。
- A12. README には、指示書の言う「デーモン再起動後の復元ではミュートを引き継がない」の記述が見当たらない。代わりに「更新の手順」の「それ以外のタブは戻りません」と、「タブ」の「通知」の説明を直す。
- A13. ログの文言は D3・D4 のとおり。

## Risks / Trade-offs

- [この change を入れる最初の更新では、シェルのタブが戻らない（古いデーモンが記録していない）] → proposal と README の更新の手順に書く。F3.7 の確認は、この change のデーモンどうしの入れ替えで行う（D7）。
- [`seen_at` は記録の中身が変わったときにしか進まない（C2 の Risks）。シェルのタブは何日も開いたままになりやすく、タブを動かさずに `restore.max_age_hours`（既定 72 時間）より長く動いたデーモンを入れ替えると、すべてのタブが古いとして飛ばされ、F3.7 を満たさない] → この change では直さない（C2 が別の change に回した）。README に、そのときは `restore.max_age_hours` を 0 にすれば年齢で飛ばさないことを書く。Open Questions 参照。
- [止める直前に、エージェントをまだ検出していないタブ（起動したばかりの `claude` など）は `shell` として記録され、次はシェルだけが開く] → 今は記録から消えていたので、タブが残るだけ良くなる。検出は次の比較（5 秒）で追いつく。
- [起動時に多くのタブ（既定で最大 8 + 32）を 1 つずつ作るので、クライアントがつながるまでの時間が延びる] → `Create` はシェルの起動を待たない（プロンプトを待つのは `SendWhenReady` の別の goroutine）。手動の確認で、32 タブの復元にかかる時間を見る。
- [`restore.json` に、すべてのタブの作業ディレクトリとメモが平文で入る] → C2 のとおり `0600` と原子的な置き換えを守る。中身の種類（パスとメモ）は今のエージェントの項目と同じ。

## Migration Plan

- 移行の手順は不要。古いデーモンが書いた `restore.json` はそのまま読み（C2）、この change のデーモンの最初の記録で、シェルの項目とミュートが入る。
- 元に戻すときは、この change のコミットを戻す。戻したデーモン（C2）は、シェルの項目をログに出して飛ばし、エージェントの項目は戻す。`config.json` に残った `restore.shell_tabs`・`restore.max_shell_tabs` は、戻したデーモンが読み捨てる。

## Open Questions

- `seen_at` を、中身が変わらなくても `Recorder.Stop` で（または定期的に）進めるべきか。直すと F3.7 の「長く動いたデーモン」の場合も満たせる。この change の spec・作業の分け方は変わらず、C2 の Open Questions と同じく別の change で扱える。
- `restore.max_shell_tabs` の上限 64 が足りるか。足りなければ検証の数を変えるだけで済む。
