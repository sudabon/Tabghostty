# Proposal: デーモンを起動し直したとき、タブの画面とスクロールバックも持ち越す

## Why

`restore-all-tabs` で、デーモンを起動し直してもすべてのタブが作業ディレクトリ・メモ・ミュートごと戻るようになる。しかし、戻るのは空のシェルで、止める前に画面に出ていたビルドのログ、テストの結果、エージェントとのやり取りは消える。デーモンを新しくするたび（README「更新の手順」）に、直前の作業の文脈を失う。

Rex は、サーバーを起動し直したあとスクロールバックを戻さない。`snapshot-attach` で、`ghostty` タグのデーモンは各セッションにスクロールバック付きの libghostty-vt の端末を持つようになった。その端末から画面とスクロールバックを VT のシーケンスとして書き出せば、次の起動で新しいタブの先頭に流し込める。ここは Tabghostty が Rex を上回れる。

ただし、端末の中身（コマンドの出力、貼り付けた秘密の値など）が平文でディスクに残る。既定はオフにし、使い終わったら消す。

## What Changes

- **停止時に画面を書き出す**: デーモンが正常に止まるとき、最終の記録（`restore.json`）を書いたのと同じ時点で、記録した各タブの画面とスクロールバックを、libghostty-vt のフォーマッタで VT のシーケンス（文字と色・スタイル）にして、`~/Library/Application Support/Tabghostty/restore-screens/<order>.vt` に書く。
  - ファイルは所有者だけが読み書きできる（0600）。ディレクトリは 0700。
  - 1 タブ 2 MiB まで。超えたら古い側（先頭）から行の単位で切る。
  - 書き出すのは、最終の記録がディスクにあるとき（書いた、または変わっていない）だけ。書き出しには時間の上限を設け、超えた分のタブは書かない。
- **復元時に流し込む**: 次の起動の復元で、項目の `order` に対応するファイルがあれば、その内容と、薄い色の区切りの行（「── 12/08 10:00 のセッションから復元 ──」）を、新しいセッションのシェルが出力を始める前に、リングバッファと画面モデルに入れる。区切りの下に新しいシェルのプロンプトが出る。
  - 流し込んだ内容は、セッションの状態（作業ディレクトリ、状態、エージェントの検出）を変えない。
  - Snapshot の attach でも replay の attach でも、アプリには流し込んだ内容の下に新しいシェルの出力が続いて見える。
- **既定はオフ**: 新しい設定 `restore.scrollback`（既定 `false`）。`true` で、かつ `restore.enabled` が `true` のときだけ書き出す。オフのときは書かず、流し込まない。
- **使い終わったら消す**: 起動時の復元の処理が終わったら、使ったかどうかによらず `restore-screens` を中身ごと消す（設定がオフのとき、復元しなかったときも含む）。止めるときも、書く前に前のファイルを消す。デーモンが動いている間、このディレクトリにファイルは残らない。
- **純 Go のビルドでは書かない**: `ghostty` タグの無いデーモンは画面を書き出さない。復元は今のまま（空のシェル）。
- **設定画面（一般）**: 「セッションの復元」に「画面とスクロールバックも復元する」（`restore.scrollback`）を足す。説明に、端末の中身が平文でディスクに残ることを書く。`restore.enabled` がオフの間と、古いデーモンにつないでいる間は選べない。
- **README**: 「更新の手順」と復元の設定キーの説明に、画面の持ち越し、保存場所、既定がオフである理由を書く。

利用者から見た変更: 設定で有効にすると、`pkill -f 'tabghostty-daemon serve'` などでデーモンを止めて起動し直したあと、各タブに止める前の画面とスクロールバックが、区切りの行の上に表示される。デーモンが異常終了したとき（クラッシュ、強制終了）は、画面は持ち越さない（タブは今までどおり戻る）。

## Non-goals

- 端末の状態（モード、カーソルの形、パレット、タイトル、Kitty Graphics の画像）を戻すこと。戻すのは文字とスタイルだけ。新しいシェルの端末の状態は、新しいシェルが決める。
- 全画面のプログラム（`vim` など）の画面を戻すこと。止めたときに代替画面にいたタブは、通常の画面（プログラムを起動する前のスクロールバック）を書き出す。
- デーモンが異常終了したときに画面を持ち越すこと（定期的に画面を書き出すこと）。平文のファイルが動いている間も残ることになるため、行わない。
- ファイルを暗号化すること。
- 1 タブの上限（2 MiB）や時間の上限を設定に出すこと。
- 純 Go のビルドで画面を書き出すこと。

## Capabilities

### New Capabilities

（なし）

### Modified Capabilities

- `session-restore`（`restore-snapshot-v2` が新設し、`restore-all-tabs` が要件を足す。この change でも要件を足すだけ）: 停止時の画面の書き出し（置き場所・権限・大きさの上限・書く条件・時間の上限・純 Go のビルド）、復元時の流し込み（シェルの出力より前、区切りの行、セッションの状態を変えないこと）、`restore.scrollback`（既定オフ）、ファイルの削除を足す。
- `settings-window`: 「一般」の「セッションの復元」に「画面とスクロールバックも復元する」を、要件として足す（`restore-all-tabs` が足す「Shell tab restore option in the General category」は変えず、ADDED で別の要件として足す）。

## Impact

- デーモン
  - `daemon/internal/vtscreen/ghostty.go`（VT のフォーマッタで画面とスクロールバックを書き出す口、代替画面から戻す）、`screen.go`（書き出しの口のインターフェース）、`ghostty_test.go`
  - `daemon/internal/session/session.go`（`CreateOpts.Preamble`、`readLoop` の前に書き込む）、`manager.go`（画面の書き出しをセッション ID で呼ぶ口）、`restore.go`（`CreateRestored` に流し込む内容を渡す）と、それぞれのテスト
  - `daemon/internal/restore/`（新規 `screens.go`: ファイルの書き込み・読み込み・削除、2 MiB の切り詰め、区切りの行。`recorder.go`: 最終の記録の後に呼ぶ口）と、それぞれのテスト
  - `daemon/cmd/webtabinal/restore.go`（流し込む内容を作り、復元の後に消す）、`main.go`（停止時の書き出しを `Recorder` につなぐ）、`restore_test.go`、`restore_live_test.go`
  - `daemon/internal/config/config.go`（`restore.scrollback`）、`config_test.go`
  - `daemon/internal/paths/paths.go`（`restore-screens` の場所）
  - `daemon/UPSTREAM.md`（「Tabghostty で加えた変更」の表）
- アプリ（Swift）
  - `Sources/DaemonClient/TabSettings.swift`（`GeneralSettings`、`ConfigPatch.Restore`）、`ConfigStore.swift`（`ConfigKey`）
  - `Sources/Shell/Settings/AppearanceAndGeneralPanes.swift`（「画面とスクロールバックも復元する」）
  - `Tests/DaemonClientTests/TabSettingsTests.swift`、`ConfigEditorTests.swift`、`Tests/ShellTests/SettingsWindowTests.swift`
- README（「更新の手順」、復元の設定キー）
- `restore.json` の形式と版（2）は変えない。プロトコル（フレーム・API）は変えない（`GET /api/config` に `restore.scrollback` が出るだけ）。
- ディスク: 有効にすると、停止から次の起動までの間、最大でタブの数 × 2 MiB の平文のファイルが残る。
- 依存: `restore-all-tabs`（シェルのタブの復元、`CreateRestored` のミュートの引数、`restore.shell_tabs`）、`snapshot-attach`（デーモンのスクロールバック付きの端末）。**archive after restore-all-tabs and snapshot-attach**。
- 移行: 不要。既定はオフなので、更新しただけでは動きは変わらない。有効にした後の最初の停止から画面が書き出される。
