# Tasks

> 対象の spec: `daemon-connection`（Started daemon has the default signal state）。方針は `design.md` の D1〜D3。テストは `make test`（`swift test`）と対象フィルタで実行する。

## 1. 回帰テスト（先に失敗を確かめる）

- [x] 1.1 `Tests/DesktopSupportTests/DesktopSupportTests.swift` の「デタッチ起動」に `detachedSpawnResetsTheSignalState` を追加する。テストの中で `Thread` を 1 本作り、そのスレッドで `pthread_sigmask(SIG_BLOCK, {SIGWINCH})` してから `spawnDetachedProcess(executablePath: "/bin/sh", arguments: ["-c", "trap 'echo WINCH-RECEIVED' WINCH; kill -WINCH $$; sleep 0.2"], logPath:)` を呼ぶ。2 秒以内にログへ `WINCH-RECEIVED` が出ることを `#expect` し、後片付けは既存テストと同じく `kill(-pid, SIGKILL)` と `waitpid` にする。`swift test --filter DesktopSupportTests` を実行し、修正前はこのテストが失敗する（`WINCH-RECEIVED` が出ない）ことを確かめる

## 2. 起動時のシグナル状態のリセット（D1・D2）

- [x] 2.1 `Sources/DesktopSupport/DesktopSupport.swift` の `spawnDetachedProcess` で、空のマスクを `posix_spawnattr_setsigmask`、全シグナル（`sigfillset`）を `posix_spawnattr_setsigdefault` に設定し、フラグに `POSIX_SPAWN_SETSIGMASK | POSIX_SPAWN_SETSIGDEF` を足す。どちらかの設定が失敗したら、既存の設定と同じく `DetachedProcessError(operation:code:)` を投げる。`swift test --filter DesktopSupportTests` で 1.1 と既存の `detachedSpawnCreatesSessionAndCapturesLogs` がどちらも通ることを確かめる
- [x] 2.2 `README.md` の、デーモンの再起動やアップデートについて書いた箇所に「この修正を反映するには、動作中のデーモンを `pkill -f 'tabghostty-daemon serve'` で止めてからアプリを起動し直す必要がある」旨を足すかを判断する。足す場合は、セッション復元でタブが戻ることも併記する。判断の結果を PR の説明に書く

## 3. 全体の検証と手動確認

- [x] 3.1 `make test`（全 Swift テスト）と `openspec validate fix-daemon-spawn-signal-mask --strict` がすべて通ることを確かめる
- [x] 3.2 手動確認（要手動確認）: `make install` 後、`pkill -f 'tabghostty-daemon serve'` で動作中のデーモンを止めてからアプリを起動する。新しいタブで Claude Code を起動し、ウィンドウを縮小→拡大して、Ctrl+L を押さずに Claude Code の画面が両方向に追随することを確かめる。同じタブで `sleep 100` を実行して Ctrl+Z で止まり、`fg` で再開できることも確かめる
- [x] 3.3 手動確認の補助（任意）: 縮小・拡大の前後で `stty -f /dev/ttysNNN size`（タブの tty）と Claude Code の再描画を見比べ、PTY のサイズが変わるたびに Claude Code が描き直していることを確かめる（デーモンの `GET /api/sessions/<id>/state-snapshot` の `cols`・`rows` と表示行の幅が一致すること）
