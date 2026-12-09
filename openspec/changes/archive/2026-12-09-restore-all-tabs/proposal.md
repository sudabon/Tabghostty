# Proposal: デーモンを起動し直したとき、エージェント以外のタブも戻す

## Why

同梱のデーモンを新しくするには、デーモンを止める必要がある（README「更新の手順」）。今の復元は、エージェントを検出していて再開コマンドが決まるタブだけを記録するので、止めるとエージェント以外のタブ（ふつうのシェル、`vim` やビルドを動かしていたタブ）はすべて消え、作業ディレクトリとメモを手で作り直すことになる。通知のミュートも、復元したタブには引き継がれない。

Rex は、サーバーを起動し直したあと、プログラムを再開できないペインでも、止まったときの作業ディレクトリでシェルを開く。`restore-snapshot-v2` で `restore.json` の項目に種類（`kind`）とミュート（`notifications_muted`）を持てるようになったので、その上で、すべてのタブを戻す。

## What Changes

- **すべてのタブを記録する**: 終了していないタブのうち、作業ディレクトリが分かるものをすべて記録する。再開コマンドが決まるエージェントのタブは種類 `agent`、それ以外（エージェントが無い、または再開コマンドが決まらない）は種類 `shell` とする。作業ディレクトリが空のタブと、終了したタブ（`exited`）は記録しない。
- **ミュートを記録する**: どちらの種類の項目にも、タブの通知のミュートを記録する。ミュートを切り替えたら、次の比較で書き直す。
- **シェルの項目を戻す**: 種類 `shell` の項目は、記録した作業ディレクトリとメモでタブを作るだけで、コマンドは何も入力しない。エージェントの項目と混ぜて、記録した順に作る。
- **上限を種類ごとに数える**: エージェントは今の `restore.max_sessions`（既定 8）、シェルは新しい `restore.max_shell_tabs`（既定 32、1〜64）。片方の上限は、もう片方の項目を数えない。
- **シェルのタブの復元を止められる**: 新しい設定 `restore.shell_tabs`（既定 `true`）。`false` なら、シェルの項目を理由つきでログに出して飛ばす。記録は続ける。
- **作業ディレクトリが消えていたら飛ばす**: シェルの項目も、エージェントと同じく、ホームなどほかの場所では開かずに飛ばす。`restore.max_age_hours` も両方に効く。
- **復元したタブにミュートを戻す**: どちらの種類のタブも、記録したミュートのまま作る。エージェントのタブでは、再開コマンドを入力する前にミュートにする。
- 「タブが 1 つでもあれば復元しない」は今のまま。
- **設定画面（一般）**: 「セッションの復元」の下に「シェルのタブも復元する」（`restore.shell_tabs`）を足す。`restore.enabled` がオフの間と、古いデーモンにつないでいる間は選べない。
- **README**: 「更新の手順」の「エージェント以外のタブは戻りません」と、タブのミュートの説明を直し、新しい設定キーを書く。

利用者から見た変更: `make install` のあとにデーモンを止めて起動し直しても、タブの数・順序・メモ・作業ディレクトリ・ミュートが戻る（新しいデーモンが記録した分から。design のリスク参照）。シェルのタブで動いていたプログラム（`vim` など）と画面の中身は戻らない。

## Non-goals

- スクロールバックと画面の中身を持ち越すこと（指示書 F3.4）。後続: `restore-scrollback`（この change と `snapshot-attach` に依存する）。
- シェルのタブで動いていたプログラムを再開すること。シェルの項目はコマンドを記録しない。
- 再開コマンドが決まらなくなったエージェントの項目（記録したあとで `restore.commands` で無効にした場合など）を、シェルとして開くこと。`restore-snapshot-v2` のとおり飛ばす。
- `seen_at` の進め方を変えること（design の Open Questions）。
- `restore.max_shell_tabs` を設定画面に出すこと（`restore.max_sessions` と同じく `config.json` だけで変える）。

## Capabilities

### New Capabilities

（なし）

### Modified Capabilities

- `session-restore`（`restore-snapshot-v2` が新設する。この change では要件を足すだけ）: シェルのタブの記録、終了したタブを記録しないこと、ミュートの記録、シェルの項目の復元、種類ごとの上限（`restore.max_shell_tabs`）、`restore.shell_tabs`、復元したタブのミュートを足す。
- `settings-window`: 「一般」の「セッションの復元」の下の「シェルのタブも復元する」を、要件として足す（「General category」は `add-automation-cli` も触れるので、MODIFIED にせず ADDED で足す）。

## Impact

- デーモン
  - `daemon/internal/restore/recorder.go`（`Observed` の `NotificationsMuted`・`Exited`、`Entries` がすべてのタブを記録する）、`plan.go`（シェルの項目、種類ごとの上限、`shell_tabs`、`PlanItem` の `Kind`・`NotificationsMuted`）、`snapshot.go`（`KindShell`）と、それぞれのテスト
  - `daemon/cmd/webtabinal/restore.go`（`observedFrom`、シェルの項目には何も入力しない、作成時のミュート、ログ）、`restore_test.go`、`restore_live_test.go`
  - `daemon/internal/session/restore.go`（`CreateRestored` に `notificationsMuted`）、`restore_test.go`
  - `daemon/internal/config/config.go`（`restore.shell_tabs`、`restore.max_shell_tabs`）、`config_test.go`
  - `daemon/UPSTREAM.md`（「Tabghostty で加えた変更」の表）
- アプリ（Swift）
  - `Sources/DaemonClient/TabSettings.swift`（`GeneralSettings`、`ConfigPatch.Restore`）、`ConfigStore.swift`（`ConfigKey`）
  - `Sources/Shell/Settings/AppearanceAndGeneralPanes.swift`（「シェルのタブも復元する」）
  - `Tests/DaemonClientTests/TabSettingsTests.swift`、`ConfigEditorTests.swift`、`Tests/ShellTests/SettingsWindowTests.swift`
- README（「更新の手順」、「タブ」のミュート、復元の設定キー）
- `restore.json` の形式と版（2）は変えない（`kind: "shell"` は `restore-snapshot-v2` の項目の値として足す）。プロトコル（フレーム・API）は変えない。
- 依存: `restore-snapshot-v2`（版 2 の形式、`kind`・`notifications_muted`、`session-restore` の要件）。**archive after restore-snapshot-v2**。
- 移行: 不要。この change より前のデーモンが書いた `restore.json` にはシェルの項目が無いので、この change を入れる最初の更新ではシェルのタブは戻らない（エージェントのタブは戻る）。次の更新から戻る。
