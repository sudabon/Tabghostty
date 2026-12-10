# Tasks

> 対象の spec: `session-restore`（ADDED のみ。`restore-snapshot-v2` が新設し、`restore-all-tabs` が要件を足す capability）、`settings-window`（ADDED のみ）。方針は design D1〜D10、指示書に無い判断は design「前提」A1〜A15。始める前に、`restore-all-tabs`（`CreateRestored(cwd, memo, notificationsMuted)`、`PlanItem.Kind`・`Order`、`restore.shell_tabs`）と `snapshot-attach`（`ghostty` 版の端末のスクロールバック、`TerminalEncoder`、`feedMu`・`outputSeq`）の実装が入っていることを確かめる。`-tags ghostty` の `go test` は、`daemon/` で、Makefile の `DAEMON_GO_ENV` と同じ環境変数（`PKG_CONFIG`・`CGO_ENABLED`・`CGO_CFLAGS`）を付けて実行する。

## 1. フォーマッタの確かめ（`ghostty` タグ）

- [x] 1.1 `daemon/internal/vtscreen/ghostty_test.go` に一時的な調べ用のテストを書き、`cd daemon && go test -tags ghostty ./internal/vtscreen -run FormatterProbe -v` で次を確かめ、結果を design D2 の「tasks 1 で確かめる」の箇所に書き足す（調べ用のテストは 2 章のテストに置き換えて消す）
  - (a) スクロールバック 10,000 行の端末で 500 行を出し、`FormatterFormatVT`・`FormatterExtrasNone`・`Unwrap(true)`・`Trim(true)`・選択無しのフォーマッタの出力に、画面から押し出された行が含まれるか（含まれなければ、スクロールバックの先頭から画面の末尾までの選択を作る手に切り替える）
  - (b) 行の区切りが CRLF か LF だけか
  - (c) `ESC [ ? 1049 h` / `? 1047 h` / `? 47 h` で代替画面に入った端末に `ESC [ ? 1049 l` を入れたとき、`ActiveScreen()` が主画面に戻るか（戻らない入り方があれば、対応する解除のシーケンスを足すか、書かない扱いにするかを決める）
  - (d) `Compress(TerminalCompressionFull)` の後でもフォーマッタが同じ出力を返すか
  - (e) 10,000 行（1 行 200 文字、色付き）の書き出しにかかる時間（design A2 の 3 秒の妥当性）

## 2. 失敗するテスト（デーモン）

- [x] 2.1 `daemon/internal/restore/screens_test.go`（新規。先頭に `// Tabghostty:` のコメント）に次のテストを書き、`go test ./internal/restore -run 'Screen|Separator'` で失敗する（コンパイルエラーを含む）ことを確かめる
  - (a) `TrimScreen`: 3 MiB の番号付きの行（SGR 付き）→ 2 MiB 以下、`ESC[0m` の後が行の頭、最後の行で終わり、番号が最後まで連続。200 KiB はそのまま。2 MiB を超える 1 行 → 2 MiB 以下で、CSI の途中・UTF-8 の文字の途中から始まらない（`b` が `ESC[38;2;255;0;0m` の途中と `日` の途中に来る 2 つの入力）
  - (b) `WriteScreen` / `PrepareScreens`: ファイルが 0600、ディレクトリが 0700（umask を 022 にしても）、一時ファイル（`.screen-*`）が残らない、空の中身ではファイルを作らない
  - (c) `LoadScreen`: 無ければ `ok == false`、あれば中身と更新時刻
  - (d) `RemoveScreens`: 一時ファイルを含めて消える、ディレクトリが無くても失敗しない
  - (e) `Separator`: `2026-12-08 10:00` のローカル時刻で `── 12/08 10:00 のセッションから復元 ──` を含み、`ESC[0m` CRLF `ESC[2m` … `ESC[0m` CRLF の形
- [x] 2.2 `daemon/internal/restore/recorder_test.go` に、`Stop` が `Final` を 1 回、最終の記録の項目とセッション ID の組で呼ぶこと（書いたとき・変わっていないとき）、`Save` が失敗するパス（書けないディレクトリ）では呼ばないこと、定期の `Tick` では呼ばないこと、`Final` が無くても今のとおり動くことのテストを書き、`go test ./internal/restore -run Recorder` で失敗することを確かめる（design D1、A3、A4）
- [x] 2.3 `daemon/internal/vtscreen/ghostty_test.go` に、1.1 の結果に合わせて次のテストを書き、`go test -tags ghostty ./internal/vtscreen -run ExportFinal` で失敗することを確かめる。あわせて既定のビルドのテスト（`adapter_test.go` など）に、純 Go の画面が書き出しのインターフェースを実装しないことを足す
  - (a) 押し出された行を含む全体が古い順に出る、赤い `FAIL` が SGR 付きで出る、折り返した行が 1 行につながる、行の区切りが CRLF
  - (b) ブラケットペースト（`?2004h`）・マウス（`?1000h`）・OSC 7・OSC 0（タイトル）を入れた端末の出力に、それらのシーケンスが無い
  - (c) `ls` の出力の後に `?1049h` で代替画面に入り `vim` 風の画面を描いた端末 → 出力は `ls` の出力とプロンプトで、代替画面の中身を含まない。1.1 (c) で戻せない入り方は `ErrUnavailable`
  - (d) 書き出した後の `Feed`・`Snapshot`・`EncodeTerminalSnapshot` は `ErrUnavailable`
  - (e) 圧縮した端末でも圧縮前と同じ出力
- [x] 2.4 `daemon/internal/session/session_test.go`（または `restore_test.go`）に次のテストを書き、`go test ./internal/session -run 'Preamble|CreateRestored'` で失敗することを確かめる
  - (a) `CreateOpts.Preamble` に `saved\r\n` を渡し、すぐに `printf first` するシェルで、`Ring.Bytes()` が `Preamble` で始まり、その後にシェルの出力が続く。`ScreenSnapshot` で `saved` の行がプロンプトより上にある
  - (b) `Preamble` に `ESC]7;file://host/tmp/other BEL` と OSC 133 を入れても、`Info().Cwd` が作ったときのディレクトリのまま、`State` がシェルの出力だけで決まる
  - (c) `Preamble` では `OnOutput` が呼ばれない（`snapshot-attach` の `outputSeq` が 0 のまま、最初の `BeginAttach` のリングと端末に `Preamble` が入る）
  - (d) `Manager.CreateRestored(cwd, memo, muted, preamble)` が `preamble` を渡し、`nil` なら今のとおり
- [x] 2.5 `daemon/internal/config/config_test.go` に、`restore.scrollback` の既定 `false`、キーが無い古い設定で `false`、明示した `true` が残る、`{"restore":{"scrollback":"yes"}}` の `PATCH` を拒否して前の値が残る、`{"restore":{"scrollback":true}}` の `PATCH` で `enabled`・`commands`・`max_sessions`・`max_age_hours`・`shell_tabs`・`max_shell_tabs` が残るテストを足し、`go test ./internal/config -run Restore` で失敗することを確かめる
- [x] 2.6 `daemon/cmd/webtabinal/restore_test.go` の `fakeManager` の `CreateRestored` に `preamble` を足して記録し、次のテストを書き、`go test ./cmd/webtabinal -run 'RunRestore|SaveScreens'` で失敗することを確かめる
  - (a) 流し込み: `restore.scrollback: true` で、`0.vt`（シェル）と `1.vt`（`claude`）がある記録 → どちらも `preamble` が「ファイルの中身（末尾の改行を落とす）+ 区切りの行」で、区切りに `0.vt` の更新時刻が入る。ファイルの無い項目は `preamble == nil`。`claude` の `SendWhenReady` は今のとおり 1 回
  - (b) 削除: 復元の後に `restore-screens` が無い。使わなかったファイル（ディレクトリの消えた項目の分、項目の無い `7.vt`、一時ファイル）も消える
  - (c) `restore.scrollback: false` でファイルがある → `preamble` は付かず、ファイルは消え、ログに理由が出る
  - (d) `restore.enabled: false`、セッションが既にある、の早く戻る道でもファイルが消える
  - (e) 2 MiB を超えるファイル（手で置いたもの）は `TrimScreen` を通してから流し込む
  - (f) `saveScreens`（`ExportFinalScreen` を持つ fake を使う）: 前のファイルを消してから書く、`enabled`・`scrollback` のどちらかが偽なら何も書かずディレクトリも作らない、`shell_tabs: false` ならシェルの項目を書かない、書き出せないビルド（fake が `ErrUnavailable` を返す / インターフェースを持たない）なら書かずにログ 1 行、時計を差し替えて 2 タブ目の後で期限切れ → 2 ファイルと、残り 3 タブを挙げたログ、`Order` ではなく `SessionID` で書き出すセッションを選ぶ（最終の比較の後でタブが消えて `Order` が詰まった場合）

## 3. 実装（デーモン）

- [x] 3.1 `daemon/internal/config/config.go`: `RestoreConfig` に `Scrollback bool`（`json:"scrollback"`）、`Defaults()` に `false` を足し、`applyDefaults` で補わない理由をコメントに書く。2.5 と既存の config のテストが `go test ./internal/config` で通ることを確かめる（design D7）
- [x] 3.2 `daemon/internal/paths/paths.go` に `RestoreScreensDir()`（`<support>/restore-screens`）を足し、`go test ./internal/paths` が通ることを確かめる
- [x] 3.3 `daemon/internal/restore/screens.go`（新規。先頭に `// Tabghostty:` のコメントで、この change と spec の要件名「Saving tab screens at shutdown」「Saved screen files are private」「Saved screen size limit」「Saved screens are removed after use」を書く）に `MaxScreenBytes`、`TrimScreen`、`RemoveScreens`、`PrepareScreens`、`WriteScreen`、`LoadScreen`、`Separator` を design D3・D4・D6 のとおり作る。2.1 が `go test ./internal/restore -run 'Screen|Separator'` で通ることを確かめる
- [x] 3.4 `daemon/internal/restore/recorder.go`: `Observed.ID`、`Recorded`、`RecorderOpts.Final` を足し、`Tick` の中身を「項目と ID の組、ディスクと一致したか」を返す関数に分け、`Stop` だけが一致したときに `Final` を呼ぶ（design D1）。`Entries` の判定と `entriesEqual` は変えない。2.2 と既存の recorder のテストが `go test ./internal/restore` で通ることを確かめる
- [x] 3.5 `daemon/internal/vtscreen/`: `screen.go` に書き出しのインターフェース（`FinalExporter` など）を足し、`ghostty.go` の `ghosttyScreen` に、1.1 の結果に合わせた `ExportFinalVT`（`s.mu` の中、代替画面から戻す、フォーマッタの設定、CRLF、書き出した後は使えない状態にする）を design D2 のとおり作る。2.3 が `go test -race -tags ghostty ./internal/vtscreen` で、既定のビルドのテストが `go test ./internal/vtscreen` で通ることを確かめる
- [x] 3.6 `daemon/internal/session/`: `session.go` に `CreateOpts.Preamble` と、`go s.readLoop()` の前の `Ring.Write`・`feedScreen`、`Session.ExportFinalScreen` を足す。`manager.go` の `Create` を `m.create(cwd, preamble)` に分け、`Manager.ExportFinalScreen(id)` を足す。`restore.go` の `CreateRestored` に `preamble []byte` を足す（design D5）。2.4 と既存の session のテストが `go test ./internal/session` と `go test -race -tags ghostty ./internal/session` で通ることを確かめる
- [x] 3.7 `daemon/cmd/webtabinal/restore.go`: `observedFrom` で `ID` を埋め、`restoreSessions` の `CreateRestored` の形を合わせ、`runRestore` に `screensDir` を足して流し込みと `defer` の削除を入れ（design D6）、停止時の `saveScreens` を作る（design D4、`ScreenSaveTimeout = 3 * time.Second`）。`main.go` で `paths.RestoreScreensDir()` を求め、`runRestore` に渡し、`RecorderOpts.Final` に `saveScreens` をつなぐ（`defer` の順序は変えない）。2.6 が `go test ./cmd/webtabinal -run 'RunRestore|SaveScreens'` で通り、既存の `restore_test.go` がすべて通ることを確かめる
- [x] 3.8 `daemon/cmd/webtabinal/restore_live_test.go`（`//go:build ghostty` の部分、実際の `/bin/bash`）に、色付きの行と `BUILD OK` を出したセッションを `saveScreens` で書き、`runRestore` で流し込んで作ったセッションで、`ScreenSnapshot` とリングが「保存した行 → 区切りの行 → 新しいプロンプト」の順になり、ファイルが消え、流し込んだ古い Claude の許可の枠で `agent_state` が `blocked` にならないテストを足す。`go test -tags ghostty ./cmd/webtabinal -run LiveRestore` で通ることを確かめる

## 4. 設定画面とアプリ（Swift）

- [x] 4.1 `Tests/DaemonClientTests/TabSettingsTests.swift` に、`restore.scrollback` があれば `GeneralSettings.restoreScrollback` がその値、無ければ `nil`、`ConfigPatch(restore: .init(scrollback: true))` の JSON が `{"restore":{"scrollback":true}}` でキーが `[.restoreScrollback]`、`apply(to:)` が値を写すテストを足す。`Tests/DaemonClientTests/ConfigEditorTests.swift` に、`restore.scrollback` だけの `PATCH` が送られ、失敗したら値が戻るテストを足す。`make test` で失敗することを確かめる
- [x] 4.2 `Sources/DaemonClient/TabSettings.swift`（`GeneralSettings.restoreScrollback: Bool?`、`ConfigPatch.Restore.scrollback` と `CodingKeys`、`keys`、`apply(to:)`、コメント）と `Sources/DaemonClient/ConfigStore.swift`（`ConfigKey.restoreScrollback` とアクセサ）を design D7 のとおり直し、4.1 が `make test` で通ることを確かめる
- [x] 4.3 `Tests/ShellTests/SettingsWindowTests.swift` に、「画面とスクロールバックも復元する」が保存した値（既定はオフ）を表示し、チェックすると `ConfigPatch(restore: .init(scrollback: true))` を送り、失敗したら戻ってエラーが出ること、`restoreEnabled` が偽なら選べないこと、`restoreScrollback` が `nil`（古いデーモン）なら選べず、ヒントが出て、何も送らないこと、説明文に `restore-screens` と平文で保存することが書いてあることのテストを足し、`make test` で失敗することを確かめる
- [x] 4.4 `Sources/Shell/Settings/AppearanceAndGeneralPanes.swift` の `GeneralPaneController` に、「シェルのタブも復元する」の下へ「画面とスクロールバックも復元する」のチェックボックス・ヒント・説明文・保存の処理を足す（design D7、A14）。`restore-all-tabs` の「シェルのタブも復元する」の表示と動きは変えない。4.3 と既存の設定画面のテストが `make test` で通ることを確かめる

## 5. 版ずれの確認（指示書 §1.2）

- [x] 5.1 純 Go のデーモン: 2.6 (f) の書き出せないビルドのテストと、既定のビルドで `go test ./cmd/webtabinal -run 'SaveScreens|RunRestore'` が通ることで、純 Go のビルドは `restore.scrollback: true` でもファイルを作らず、復元は区切りの行無しで今のとおり動き、残っていたファイルは消すことを確かめる（spec「Builds without the libghostty terminal save no screens」、design A13）
- [x] 5.2 設定がオフ（既定）: 2.6 (c) と、`restore.scrollback` の無い `config.json` で `saveScreens` が何も書かないテストで、更新しただけでは動きもディスクも変わらないことを確かめる（spec「Scrollback restore is off by default」）
- [x] 5.3 新しいアプリ + 古いデーモン: 4.3 の `nil` のテストで、何も送らないことを確かめる。古いアプリ + 新しいデーモン: 2.5 の一部だけの `PATCH`（`{"restore":{"enabled":false}}` でも `scrollback` が残る）を足して確かめる。`Frames.swift`・`TabPresentation.swift`・`daemon/internal/server/` に手を入れていないこと（プロトコルを変えていないこと）を `git diff --stat` で確かめる（design D8）

## 6. 作法と文書（指示書 §1.1）

- [x] 6.1 `daemon/UPSTREAM.md`「Tabghostty で加えた変更」の「追加したファイル」に `internal/restore/screens.go`・`screens_test.go` を、「変更したファイル」の `internal/vtscreen/`（`screen.go`、`ghostty.go`、`ghostty_test.go`）、`internal/session/`（`session.go`、`manager.go`、`restore.go` とテスト）、`internal/restore/`（`recorder.go`、`recorder_test.go`）、`internal/config/`、`internal/paths/`、`cmd/webtabinal/`（`main.go`、`restore.go`、`restore_test.go`、`restore_live_test.go`）の行に、この change の変更（停止時の画面の書き出し、`Preamble`、`restore.scrollback`。`openspec/changes/restore-scrollback`）を書き足す。新しいファイルの先頭に `// Tabghostty:` のコメントがあること（`grep -L '^// Tabghostty:' daemon/internal/restore/screens*.go` が何も出さないこと）と、モジュールのパス・`cmd/webtabinal/` の構成を変えていないことを `git status` で確かめる
- [x] 6.2 README を直す: 復元の設定キーに `restore.scrollback`（既定 `false`、設定の「一般」の「画面とスクロールバックも復元する」）を足し、「更新の手順」に、有効にすると停止の前の画面とスクロールバックが区切りの行の上に戻ること、保存場所（`~/Library/Application Support/Tabghostty/restore-screens`、0600）、1 タブ 2 MiB まで、端末の中身が平文で残るので既定がオフであること、次の起動の後に消えること、デーモンが異常終了したときは戻らないこと、この change より前のデーモンに戻すときは `restore-screens` を手で消すことを書く。`grep -n 'restore.scrollback' README.md` で書いたことを確かめる

## 7. 検証

- [x] 7.1 `make daemon-test`（既定のビルドと `-race -tags ghostty` のビルドの両方）がすべて通ることを確かめる
- [x] 7.2 `make test`（Swift）がすべて通ることを確かめる
- [x] 7.3 `openspec validate restore-scrollback --strict` が通ることを確かめる
- [x] 7.4 （要手動確認）`make install` で入れたアプリで、設定の「一般」の「画面とスクロールバックも復元する」をオンにし、シェルのタブで色付きの出力（`ls -G` など）と `seq 1 20000` を出し、`claude` のタブで短いやり取りをし、`vim` を開いたタブも作る。`pkill -f 'tabghostty-daemon serve'` → `ls -l ~/Library/Application\ Support/Tabghostty/restore-screens` で `<order>.vt` が 0600、ディレクトリが 0700、各ファイルが 2 MiB 以下であることを確かめる → `open /Applications/Tabghostty.app` で、各タブに前の出力（色付き、`seq` は古い側が切られて最後の行まで）が薄い色の「── MM/DD HH:MM のセッションから復元 ──」の上に表示され、その下に新しいプロンプトが出ること、`claude` のタブでは区切りの下で `claude --continue` が動き、`blocked` の通知が出ないこと、`vim` のタブには `vim` を開く前のスクロールバックが出ることを確かめる。起動の後に `restore-screens` が無いことを確かめる。あわせて、40 タブ程度で復元にかかる時間（デーモンのログの最初の復元の行から `listening` まで）を見る
- [x] 7.5 （要手動確認）設定をオフにして同じ手順を踏むと、`restore-screens` が作られず、タブは区切りの行無しで戻ることを確かめる。設定をオンにしたまま `pkill -9 -f 'tabghostty-daemon serve'` で止めると、`restore-screens` が作られず、次の起動でタブは区切りの行無しで戻ることを確かめる
