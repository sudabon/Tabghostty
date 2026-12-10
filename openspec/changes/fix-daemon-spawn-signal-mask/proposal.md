# Proposal: 同梱デーモンを既定のシグナル状態で起動し、セッション内のプログラムに SIGWINCH を届ける

## Why

Claude Code を起動したままウィンドウを縮小してから拡大すると、Claude Code の画面が小さいサイズのまま追随しない（Ctrl+L で描き直すと直る）。調査の結果、原因はアプリがデーモンを起動する経路にあった。

- `DaemonLauncher.ensureRunning()` は `nonisolated` の `async` 関数で、Swift Concurrency の協調スレッド（GCD のワーカースレッド）上で動く。このスレッドは SIGWINCH を含む多くのシグナルをブロックしている。
- `spawnDetachedProcess`（`Sources/DesktopSupport/DesktopSupport.swift`）は `posix_spawn` でシグナルマスクもシグナルの扱いも指定しないため、呼び出したスレッドのブロック状態がデーモンにそのまま引き継がれる。
- Go のデーモンは子プロセスに起動時のシグナルマスクを渡し、対話 bash も受け継いだマスクを子に渡す。そのため、セッション内のすべてのプログラムが SIGWINCH をブロックした状態で動く。PTY のサイズが変わっても、プログラムはそれを知る手段がない。

実測で確かめた事実:

- 実セッションで PTY の幅を 157→156→157 と変えても、Claude Code は 1 バイトも出力しなかった。
- 実験用の PTY では、Claude Code はリサイズのたびに全描画した。SIGWINCH をブロックして起動したときだけ、実環境と同じく無反応になった。
- アプリと同じ `posix_spawn` のコードを `nonisolated async` 関数から呼ぶと、デーモンの代わりの Go プログラム → 対話 bash の子で、SIGWINCH・SIGTSTP・SIGCONT・SIGALRM・SIGUSR1/2 など 13 種がブロックされていた。メインスレッドから呼んだ場合はブロックなし。
- `POSIX_SPAWN_SETSIGMASK`（空のマスク）と `POSIX_SPAWN_SETSIGDEF` を指定すると、`async` 関数から呼んでもブロックは空になった。

縮小時に追随したように見えたのは、端末が古い内容を新しい幅で切り詰めたためである。Claude Code が描き直したのではない。

## What Changes

- `spawnDetachedProcess` で、子プロセスのシグナルマスクを空にし（`POSIX_SPAWN_SETSIGMASK`）、すべてのシグナルの扱いを既定に戻す（`POSIX_SPAWN_SETSIGDEF`）。デーモンは、どのスレッドから起動されても既定のシグナル状態で動き始める。
- 回帰テストを追加する。SIGWINCH をブロックしたスレッドから `spawnDetachedProcess` で起動した子プロセスが SIGWINCH を受け取れることを確かめる。
- 既存テスト `detachedSpawnCreatesSessionAndCapturesLogs` にある「受け継いだシグナルの設定で SIGTERM が効かないことがある」ための回避策（SIGKILL での停止）は、本変更で前提が変わる。ただし、テストの後片付けとしては SIGKILL のままで問題ないので変更しない。

## Non-goals

- Go デーモン（`daemon/`）の変更。シェルを起動する処理はデーモン自身の起動時のシグナル状態を引き継ぐので、デーモンを正しい状態で起動すれば直る。
- `fix-window-resize-sync` の変更内容（リサイズの直列化・送信順序・ライブドラッグ中の保留）の取捨。あの change とは独立した原因として扱う。
- すでに動いているデーモンの扱い。修正後のアプリを入れても、動作中のデーモンは古いシグナル状態のまま残る。反映するにはデーモンの再起動が必要で、その手順は tasks の手動確認に含める。

## Capabilities

### New Capabilities

（なし）

### Modified Capabilities

- `daemon-connection`: 「Detect or start the daemon」でアプリが起動するデーモンが、呼び出し元スレッドのシグナルマスクやシグナルの扱いを引き継がず、既定のシグナル状態で動き始める要件を足す。結果として、セッション内のプログラムが SIGWINCH（ウィンドウサイズ変更）や SIGTSTP（Ctrl+Z）などを受け取れる。

## Impact

- コード: `Sources/DesktopSupport/DesktopSupport.swift`（`spawnDetachedProcess` の `posix_spawnattr` 設定）
- テスト: `Tests/DesktopSupportTests/DesktopSupportTests.swift`（シグナル状態のリセットの回帰テスト）
- 運用: 修正版の反映にはデーモンの再起動が必要。デーモンを再起動すると、開いているセッションは終了する。
- 影響を受ける振る舞い: Tabghostty 上のすべてのセッションで、プログラムが SIGWINCH・SIGTSTP・SIGCONT・SIGTTIN・SIGTTOU・SIGALRM・SIGUSR1/2 などを受け取れるようになる（リサイズへの追随、Ctrl+Z によるジョブの一時停止など）。
