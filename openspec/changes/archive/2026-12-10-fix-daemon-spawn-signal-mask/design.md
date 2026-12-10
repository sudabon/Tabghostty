# Design

## Context

動機は [proposal.md](proposal.md) の「Why」、要件は `specs/daemon-connection/spec.md` を参照。

シグナル状態がデーモンからセッション内のプログラムへ伝わる経路:

- `AppDelegate.connect()`（`@MainActor`）が `DaemonLauncher(port:).ensureRunning()` を `await` で呼ぶ。`DaemonLauncher` はどのアクターにも属さない `struct` で、`ensureRunning()` は `nonisolated async` 関数である。Swift 6 の言語モード（`Package.swift` の `swiftLanguageModes: [.v6]`）では、この関数は協調スレッドプール（GCD のワーカースレッド）上で実行される。
- macOS のワーカースレッドは、同期シグナル以外のほぼすべてのシグナルをブロックした状態で動く。
- `spawnDetachedProcess` は `posix_spawnattr` に `POSIX_SPAWN_SETSID | POSIX_SPAWN_CLOEXEC_DEFAULT` だけを指定して `posix_spawn` する。`posix_spawn` は呼び出したスレッドのシグナルマスクと、無視（`SIG_IGN`）にしたシグナルの扱いを子に引き継ぐ。
- Go のデーモンは、起動時のシグナルマスクを `os/exec` の子（セッションのシェル）に渡す。対話 bash も、受け継いだマスクを子プロセスに渡す（SIGCHLD だけはブロックを外す）。

検証で確かめたこと（スクラッチの再現コードによる）:

- 同じ `posix_spawn` のコードでも、メインスレッドから呼べば子のブロックは空、`nonisolated async` 関数から呼べば 13 種がブロックされる。
- `POSIX_SPAWN_SETSIGMASK`（空のマスク）と `POSIX_SPAWN_SETSIGDEF`（全シグナル）を足すと、`async` 関数から呼んでも子のブロックは空になる。
- SIGWINCH をブロックしたスレッドから `/bin/sh -c "trap 'echo WINCH-RECEIVED' WINCH; kill -WINCH $$; sleep 0.2"` を起動すると、リセットしない場合は `WINCH-RECEIVED` が出ない。空のマスクを指定すると出る。

## Goals / Non-Goals

**Goals:**

- デーモンを、どのスレッド・どのプロセスから起動しても既定のシグナル状態で起動する。
- この性質を、呼び出し元のスレッドの状態に左右されない単体テストで固定する。

**Non-Goals:**

- `ensureRunning()` の実行コンテキスト（アクター）を変えること。
- デーモン側でシェルを起動するときのシグナル状態の扱い（下の D1 を参照）。

## Decisions

### D1. 直す場所は `spawnDetachedProcess`（起動する側）

デーモンのシグナル状態は、起動の一点で決まる。そこで既定の状態を明示すれば、呼び出し元がどのスレッドで動いていても同じ結果になる。

検討した代替案:

- **`ensureRunning()` をメインスレッドで実行する**（`@MainActor` を付ける、`spawn` だけメインアクターで呼ぶなど）: メインスレッドは今はシグナルをブロックしていないので症状は消える。ただ、メインスレッドのマスクが常に空である保証はなく、呼び出し方を変えると同じ不具合が再発する。原因を起動側の暗黙の前提に残すことになるので採らない。
- **デーモン側でシグナル状態を直す**: Go は子プロセスに「起動時のマスク」を渡すので、`main` の中でマスクを変えてもシェルには届かない。cgo の constructor で Go ランタイムより先にマスクを戻すことはできるが、仕組みが分かりにくく、ブラウザ版や CLI から起動した場合との違いも生む。起動側で直せば十分なので採らない。
- **セッションのシェル起動時に、子のマスクだけ戻す**: Go の `os/exec` には子のシグナルマスクを指定する手段がない。シェルの前にラッパーを挟む方法はプロセスが増えるので採らない。

### D2. マスクを空にするだけでなく、扱いも既定に戻す（`SETSIGMASK` と `SETSIGDEF` の両方）

マスクは、ブロックされたシグナルを届かなくする。扱いは、`SIG_IGN` にされたシグナルが exec を越えて引き継がれる。今のアプリは `SIG_IGN` を設定していないが、将来アプリやライブラリが SIGPIPE などを無視にすると、同じ経路でセッションまで伝わる。`posix_spawnattr_setsigdefault` に全シグナル（`sigfillset`）を渡し、`POSIX_SPAWN_SETSIGDEF` で既定に戻す。全シグナルを渡しても `posix_spawn` が失敗しないことは、再現コードで確かめた。

### D3. 回帰テストは、SIGWINCH をブロックした専用スレッドから起動して `/bin/sh` の `trap` で判定する

- テストランナーのスレッドの状態に左右されないように、`Thread` を 1 本作り、その中で `pthread_sigmask(SIG_BLOCK, {SIGWINCH})` してから `spawnDetachedProcess` を呼ぶ。修正前に必ず失敗する条件を、テストの中で作る。
- 子は `/bin/sh -c "trap 'echo WINCH-RECEIVED' WINCH; kill -WINCH $$; sleep 0.2"` とし、ログに `WINCH-RECEIVED` が出ることを確かめる。外部ツールに頼らず、シグナルが実際に届くかを見る（マスクの値そのものではなく、要件にある「届く」ことを確かめる）。
- 子は `setsid` で起動されるので、既存テストと同じく後片付けはプロセスグループごと SIGKILL する。

## Risks / Trade-offs

- [動作中のデーモンには効かない] アプリを更新しても、すでに動いているデーモン（とそのセッション）は古いシグナル状態のまま残る。デーモンを止めると開いているセッションも終わるので、自動では再起動しない。→ tasks の手動確認にデーモン再起動の手順を含め、リリースノートなどで「反映にはデーモンの再起動が必要」と伝える。
- [シグナルの受け取りが変わる] セッション内のプログラムが SIGTSTP・SIGCONT・SIGALRM・SIGUSR1/2 などを受け取るようになる。これは通常のターミナルと同じ振る舞いへ戻る変更で、期待どおりである。ブロックされていることを前提にした挙動は、これまでも仕様にない。
- [`fix-window-resize-sync` との関係] あちらの change は、アプリ内のリサイズ伝播の順序を直すもの。今回の原因が残っている限り、あちらの手動確認（tasks 4.2）は通らない。両方を入れたうえで手動確認する。

## Migration Plan

1. 修正版のアプリをインストールする（`make install`）。
2. 動作中のデーモンを止めてからアプリを起動し直し、アプリにデーモンを起動させる。開いているセッションは終わるので、必要なら作業を退避してから行う。
3. ロールバックは、以前のアプリに戻してデーモンを再起動すればよい。データやプロトコルの互換性への影響はない。
