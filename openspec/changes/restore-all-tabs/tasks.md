# Tasks

> 対象の spec: `session-restore`（ADDED のみ。`restore-snapshot-v2` が新設する capability）、`settings-window`（ADDED のみ）。方針は design D1〜D9、指示書に無い判断は design「前提」A1〜A13。始める前に `restore-snapshot-v2` の実装が入っていること（`restore.Version == 2`、`Entry.Kind`、`KindAgent`）を確かめる。

## 1. 失敗するテスト（デーモン）

- [ ] 1.1 `daemon/internal/restore/recorder_test.go` に次のテストを書き、`cd daemon && go test ./internal/restore -run 'Entries|Recorder'` で失敗する（コンパイルエラーを含む）ことを確かめる
  - (a) プレーンなシェル（`Agent: ""`）、`generic`、`restore.commands` で無効にした `cursor-agent` のタブは `Kind: "shell"`・`Agent: ""` で、`claude` のタブは `Kind: "agent"` で、記録した順に 1 つの一覧に入る（design D1、A1）
  - (b) `Exited: true` のタブは、エージェントの有無によらず記録しない。`Cwd` が空のシェルのタブも記録しない
  - (c) `NotificationsMuted: true` のタブは、どちらの種類でも項目の `NotificationsMuted` が真
  - (d) 記録済みのタブのミュートだけを切り替えると、次の `Tick` で書き直し、外すと `notifications_muted` のキーが無くなる
  - (e) 今の `TestEntriesKeepsOnlyRestorableAgentSessions`・`TestEntriesRespectsDisablingOverride`・`TestRecorderDropsEntryWhenAgentExits`・`TestRecorderClearsSnapshotWhenTheLastAgentExits` を、「エージェントが抜けたタブはシェルとして残る」「最後のタブを閉じると空になる」に直し、名前も合わせる
- [ ] 1.2 `daemon/internal/restore/plan_test.go` に次のテストを書き（`config.RestoreConfig` に `ShellTabs`・`MaxShellTabs` が要る）、`go test ./internal/restore -run BuildPlan` で失敗することを確かめる
  - (a) 混ざった順序: シェル `/a`（order 0、メモ `ビルド`）、`claude` `/b`（1）、シェル `/c`（2）が、その順に `Items` に入る。シェルの項目は `Kind: "shell"`・`Command: ""`・`Autorun: false`・`Input() == ""`、メモが残る
  - (b) 種類ごとの上限: `MaxSessions: 1`、`MaxShellTabs: 2` で、シェルと `claude`（別のディレクトリ）を 3 つずつ交互に並べると、シェル 2 つと `claude` 1 つが記録の順に戻り、残りは `shell tabs reached` と `sessions reached` の理由で飛ぶ
  - (c) 飛ばした項目は数えない: `MaxShellTabs: 1` で、最初のシェルのディレクトリが無ければ、次のシェルが戻る。シェルの項目は `MaxSessions` に数えない
  - (d) `ShellTabs: false`: シェルの項目は `restore.shell_tabs` を含む理由で飛び、`claude` は戻る
  - (e) 消えたディレクトリ: シェルの項目は飛び、理由にディレクトリを含み、`Items` にホームなどの代わりの項目が無い（`DirExists` を差し替える）
  - (f) 古すぎる記録: `MaxAgeHours: 72` で 80 時間前のシェルの項目は飛ぶ。`MaxAgeHours: 0` なら 1 年前でも戻る
  - (g) ミュート: 項目の `NotificationsMuted` が `PlanItem` に渡る（両方の種類）
  - (h) `Kind: "pane"` は今までどおり飛び、どちらの上限にも数えない
- [ ] 1.3 `daemon/internal/config/config_test.go` に、`restore.shell_tabs`（既定 `true`、キーが無い古い設定でも `true`、明示した `false` が残る）、`restore.max_shell_tabs`（既定 32、キーが無い・0 なら 32、`PATCH` で 0 と 65 を拒否し 1 と 64 は通る）、`{"restore":{"shell_tabs":false}}` の `PATCH` で `enabled`・`commands`・`max_sessions`・`max_age_hours`・`max_shell_tabs` が残るテストを足し、`go test ./internal/config -run Restore` で失敗することを確かめる
- [ ] 1.4 `daemon/internal/session/manager_memo_test.go`（`testManager` を使う）に、`CreateRestored(cwd, memo, true)` の `Info().NotificationsMuted` が真、`false` なら偽、31 文字のメモ（拒否される）でもミュートが当たるテストを足し、`go test ./internal/session -run CreateRestored` で失敗することを確かめる
- [ ] 1.5 `daemon/cmd/webtabinal/restore_test.go` の `fakeManager` の `CreateRestored` に `muted` を足して記録し、次のテストを書き、`go test ./cmd/webtabinal -run 'RunRestore|ObservedFrom|Restart|FailedResume'` で失敗することを確かめる
  - (a) 混ざった記録（シェル、`claude`、シェル）から、記録の順に `CreateRestored` が呼ばれ、`SendWhenReady` は `claude --continue\n` の 1 回だけ。ログに `shell tab at` が出る
  - (b) ミュートした項目は `muted: true` で作られる（両方の種類）
  - (c) `ShellTabs: false` なら、シェルは作らず、ログに `restore.shell_tabs` と `(shell)` が出る
  - (d) 版 1 の JSON を直接書いた `restore.json`（`claude` と `codex` だけ）から、2 つのエージェントのタブが記録の順に戻り、どちらも `muted: false`、ほかのタブは作らない（C2 の版 1 の読み込みと合わせた確認）
  - (e) `TestObservedFromCarriesTheRecorderFields` に、`NotificationsMuted` と `State: StateExited` → `Exited: true` を足す
  - (f) `TestFailedResumeDropsOutOfTheNextStart` を「再開に失敗した `projB` は、次の起動ではシェルとして戻り、何も入力されない」に直す。`TestRestoreThenRestartDoesNotMultiplyTabs` は、シェルのタブを 1 つ足しても 2 回目の起動でタブの数が変わらないことも確かめる

## 2. 実装（デーモン）

- [ ] 2.1 `daemon/internal/config/config.go`: `RestoreConfig` に `ShellTabs`（`shell_tabs`）と `MaxShellTabs`（`max_shell_tabs`）、`Defaults()` に `true` と `32`、`applyDefaults` に `MaxShellTabs` の補い（`ShellTabs` は補わない理由をコメントに書く）、`validateRestore` に 1〜64 の確認を足す。`RestoreConfig` のコメントを「すべてのタブ」に直す。1.3 と既存の config のテストが `go test ./internal/config` で通ることを確かめる（design D5、A5）
- [ ] 2.2 `daemon/internal/restore/snapshot.go`: `KindShell = "shell"` を足し、package と `Entry` のコメントを「エージェントのタブとシェルのタブ」に直す。版は 2 のまま（A11）。`go test ./internal/restore -run 'Snapshot|Load|Save'` が通ることを確かめる
- [ ] 2.3 `daemon/internal/restore/recorder.go`: `Observed` に `NotificationsMuted`・`Exited` を足し、`Entries` を design D1 の順で分ける（`Exited` → `Cwd` → `Restorable` → `shell`）。1.1 が `go test ./internal/restore -run 'Entries|Recorder'` で通ることを確かめる
- [ ] 2.4 `daemon/internal/restore/plan.go`: `PlanItem` に `Kind`・`NotificationsMuted` を足し、`BuildPlan` を design D3 のとおり種類ごとに確かめて数える（エージェントの上限を `len(plan.Items)` からエージェントの数に変える）。ディレクトリと年齢の確認は 1 つの関数にまとめる。1.2 と既存の plan のテストが `go test ./internal/restore` で通ることを確かめる
- [ ] 2.5 `daemon/internal/session/restore.go`: `CreateRestored(cwd, memo string, notificationsMuted bool)` にし、メモとは別に `Patch(nil, &muted)` でミュートを当てる（design D4、A9）。コメントを直す。1.4 が `go test ./internal/session -run CreateRestored` で通ることを確かめる
- [ ] 2.6 `daemon/cmd/webtabinal/restore.go`: `restoreSessions` の `CreateRestored` の形、`observedFrom` の `NotificationsMuted`・`Exited`、シェルの項目では `SendWhenReady` を呼ばないこと、ログの文言（design D4、A13）、`runRestore` のコメント（「エージェントのタブ」→「記録したタブ」）を直す。1.5 が `go test ./cmd/webtabinal -run 'RunRestore|ObservedFrom|Restart|FailedResume'` で通ることを確かめる
- [ ] 2.7 `daemon/cmd/webtabinal/restore_live_test.go` に、実際のシェル（`/bin/bash`）で、ミュートしたシェルの項目とエコーのコマンドを使うエージェントの項目を記録の順に戻し、シェルのタブがその作業ディレクトリで開いて何も入力されず、`mgr.List()` でミュートが真になるテストを足す。`go test ./cmd/webtabinal -run LiveRestore` で通ることを確かめる

## 3. 設定画面とアプリ（Swift）

- [ ] 3.1 `Tests/DaemonClientTests/TabSettingsTests.swift` に、`restore.shell_tabs` があれば `GeneralSettings.restoreShellTabs` がその値、無ければ `nil`、`ConfigPatch(restore: .init(shellTabs: false))` の JSON が `{"restore":{"shell_tabs":false}}` でキーが `[.restoreShellTabs]`、`apply(to:)` が値を写すテストを足す。`Tests/DaemonClientTests/ConfigEditorTests.swift` に、`restore.shell_tabs` だけの `PATCH` が送られ、失敗したら値が戻るテストを足す。`make test` で失敗することを確かめる
- [ ] 3.2 `Sources/DaemonClient/TabSettings.swift`（`GeneralSettings.restoreShellTabs: Bool?`、`ConfigPatch.Restore.shellTabs` と `CodingKeys`、`keys`、`apply(to:)`、コメント）と `Sources/DaemonClient/ConfigStore.swift`（`ConfigKey.restoreShellTabs` とアクセサ）を design D6 のとおり直し、3.1 が `make test` で通ることを確かめる
- [ ] 3.3 `Tests/ShellTests/SettingsWindowTests.swift` に、「シェルのタブも復元する」が保存した値を表示し、切り替えると `ConfigPatch(restore: .init(shellTabs: false))` を送り、失敗したら戻ること、`restoreEnabled` が偽なら選べないこと、`restoreShellTabs` が `nil`（古いデーモン）なら選べず、ヒントが出て、何も送らないことのテストを足し、失敗することを確かめる
- [ ] 3.4 `Sources/Shell/Settings/AppearanceAndGeneralPanes.swift` の `GeneralPaneController` に「シェルのタブも復元する」のチェックボックス・ヒント・保存の処理を足し、「セッションの復元」の説明文を直す（design D6、A6〜A8）。3.3 と既存の `restoreToggleReflectsPersistsAndRollsBack` が `make test` で通ることを確かめる

## 4. 版ずれの確認（指示書 §1.2）

- [ ] 4.1 新しいアプリ + 古いデーモン: 3.3 の `nil` のテストで、古いデーモンの設定（`restore.shell_tabs` が無い）では何も送らないことを確かめる（design D7）
- [ ] 4.2 古いアプリ + 新しいデーモン: `config_test.go` の 1.3 の一部だけの `PATCH`（`{"restore":{"enabled":false}}` でも `shell_tabs`・`max_shell_tabs` が残る）を足して確かめる。`Frames.swift` と `TabPresentation.swift` に手を入れていないこと（未知のキーを捨てる性質を変えていないこと）を `git diff --stat` で確かめる
- [ ] 4.3 デーモンの入れ替え: `restore_test.go` に、C2 のデーモンが書く形の版 2 の記録（`kind: "agent"` だけ、`notifications_muted` 無し）から、エージェントのタブだけがミュート無しで戻るテストを足す。逆向き（この change の記録を C2 のデーモンが読む）は、1.2 (h) と C2 の「未知の種類は飛ばす」テストで足りることを design D7 と照らして確かめる

## 5. 作法と文書（指示書 §1.1）

- [ ] 5.1 `daemon/UPSTREAM.md`「Tabghostty で加えた変更」の「変更したファイル」の表で、`internal/restore/` の行（C2 が足す）、`internal/session/` の行（`restore.go`、`manager_memo_test.go`）、`internal/config/` の行（`config.go`、`config_test.go`）、`cmd/webtabinal/` の行（`restore.go`、`restore_test.go`、`restore_live_test.go`）に、この change の変更（すべてのタブの記録、種類ごとの上限、`restore.shell_tabs`・`restore.max_shell_tabs`、ミュートの復元。`openspec/changes/restore-all-tabs`）を書き足す。新しいファイルを作っていないこと（`// Tabghostty:` の見出しが不要なこと）と、モジュールのパス・`cmd/webtabinal/` の構成を変えていないことを `git status` で確かめる
- [ ] 5.2 README を直す（A12）: 「更新の手順」の「エージェント…のタブは…戻ります。それ以外のタブは戻りません」を、すべてのタブ（作業ディレクトリ・メモ・順序・通知のミュート）が戻り、エージェントのタブでは resume コマンドを実行し、ほかのタブはシェルだけを開く（動いていたプログラムと画面の中身は戻らない）説明に直す。この change を入れる最初の更新ではシェルのタブが戻らないこと、`restore.shell_tabs`（既定 `true`、設定の「一般」）と `restore.max_shell_tabs`（既定 32、1〜64）、`restore.max_age_hours` を 0 にすれば記録の古さで飛ばさないことを書く。「タブ」の「通知」の説明に、ミュートはデーモンを起動し直しても残ることを足す。`grep -n '戻りません' README.md` で古い記述が残っていないことを確かめる

## 6. 検証

- [ ] 6.1 `make daemon-test`（既定のビルドと `-race -tags ghostty` のビルドの両方）がすべて通ることを確かめる
- [ ] 6.2 `make test`（Swift）がすべて通ることを確かめる
- [ ] 6.3 `openspec validate restore-all-tabs --strict` が通ることを確かめる
- [ ] 6.4 （要手動確認）`make install` で入れたアプリで、プレーンなシェルのタブ（メモ付き、ミュートしたもの）、`vim` を開いたタブ、`claude` のタブを混ぜて開き、5 秒ほど待ってから `~/Library/Application Support/Tabghostty/restore.json` に `kind: "shell"` と `notifications_muted: true` の項目があることを確かめる。`pkill -f 'tabghostty-daemon serve'` → `open /Applications/Tabghostty.app` で、シェルのタブも含めてすべてのタブが同じ順序・メモ・作業ディレクトリ・ミュートで戻り、シェルのタブには何も入力されず、`claude` のタブでは `claude --continue` が動くことを確かめる。設定の「一般」で「シェルのタブも復元する」を外して同じ手順を踏むと、エージェントのタブだけが戻り、デーモンのログに理由が出ることも確かめる
- [ ] 6.5 （要手動確認・完了条件 F3.7）この change のデーモンが動いている状態から、README「更新の手順」どおりに `make install` → `pkill -f 'tabghostty-daemon serve'` → `lsof -nP -iTCP:8643 -sTCP:LISTEN` で止まったことを確認 → `open /Applications/Tabghostty.app` と進め、新しいデーモンでタブの数・順序・メモ・作業ディレクトリ・ミュートがすべて戻ることを確かめる（この change より前のデーモンからの最初の更新ではシェルのタブが戻らないのは design D7 のとおり。記録が `restore.max_age_hours` より古くないことも確かめる）
