# Design

## Context

動機と再現の経緯は proposal.md「Why」、要件は `specs/bundled-daemon/spec.md`「Session listing never stalls the daemon」を参照。

今の作り（`daemon/internal/session/`）:

- `Manager.mu` は `sync.RWMutex`。`sessions`・`order`・`engine`・フック（`onChange` など）を守る。
- `List` は `m.mu.RLock()` と `defer m.mu.RUnlock()` の中で、`order` の順に `m.enrich(s.Info())` を呼ぶ。`s.Info()` はセッションの `s.mu` を取る（`m.mu` → `s.mu` の順。`reindexLocked` と同じ順）。
- `enrich` → `AgentSnapshot` → `currentEngine` が `m.mu.RLock()` を取る。`List` の中では、これが同じゴルーチンでの 2 回目の読み取りロックになる。Go の `RWMutex` は、書き込みロックを待つゴルーチンがいると新しい `RLock` を待たせる（再帰的な読み取りロックを禁じている）ので、間に `Lock` が入ると止まる。
- `SessionInfo` も `enrich` を呼ぶが、`m.mu` を持たずに呼ぶので問題ない。
- `List` の呼び出し元: `GET /api/sessions`、`PUT /api/sessions/order` の応答、WebSocket の初期同期と `broadcastSessions`（`onChange`。`Create`・`Delete`・`Restart`・`Reorder`・`PatchSession`・`handleExit` のあと、`m.mu` を放してから呼ばれる）、`restore` の `Recorder`（5 秒ごと）、`runRestore`。
- 調べた範囲（`internal/session` の `Manager` のメソッドを、`m.mu` を取るものへの呼び出しで推移的にたどった）では、`m.mu` を持ったまま `m.mu` を取り直すのは `List` だけだった。`server.Hub` は自分の `h.mu` を持ったまま `Manager` を呼ばない。
- 修正の後の確認（tasks 1.5）: `m.mu` を持つすべての区間（`manager.go`・`detect.go`・`undo.go`・`resume.go`・`resume_flags.go`）をたどり直した。区間の中で呼ぶのは、`*Locked` の補助（`reindexLocked`・`removeFromOrderLocked`・`moveToLocked`・`forgetClosedLocked`。取るのは `s.mu` だけ）、`closedList` のメソッド、`hiddenSession.stopTimer`（`time.Timer.Stop` はコールバックの終わりを待たない）、`s.mu` だけを取る `Session.Info` に限られ、`m.mu` を（直接にも呼び出しの先でも）取り直す箇所は **0 件** だった。`Session` から `Manager` へのコールバック（`onOutput`・`onEvent`・`onExit`）は `s.mu` を持たずに呼ばれるので、`m.mu` → `s.mu` の順を逆にする箇所も無い。

## Goals / Non-Goals

**Goals:**

- `List` が `m.mu` を持ったまま `m.mu` を取らないようにする。
- 一覧の一貫性（同じ時点の `order` と各セッションの情報、各タブがちょうど 1 回）を今までどおりに保つ。
- 同じ形の止まり方を、時間に頼らない（決定的な）テストで捕まえる。

**Non-Goals:**

- `m.mu` の設計の見直し（細かいロックへの分割、ロックを使わない構造への置き換え）。
- エージェントの状態（`agentdetect.Engine`）と一覧の間の一貫性の強化。今もエンジンは自分のロックで動いており、一覧との間に原子性は無い。
- webtabinal（取り込み元）への修正の提供。

## Decisions

### D1. 情報はロックの中で読み、エージェントの状態はロックの外で足す

- `List` は `m.mu.RLock()` の中で、`order` の順に `s.Info()` を集めた `[]Info` を作り、ロックを放してから、それぞれに `enrich` を当てる。
- 一覧に載るタブの集まり・順序・`Order` の値・各セッションの基本の情報は、今までどおり 1 回のロックの中で読むので、並べ替えと重なっても「すべて古い順」か「すべて新しい順」のどちらかになる（spec「Listing during a reorder」）。
- 代わりの案:
  - `enrich` にエンジンを引数で渡し（`List` がロックの中で `m.engine` を読む）、ロックの中で足し続ける → 2 回目の `RLock` は消えるが、`m.mu` を持ったまま検出器のロックを取る順序が残る。採らない。
  - `s.Info()` もロックの外で読む → ロックを持つ時間は最短になるが、`order` と `Order` の値が食い違った一覧がありうる。採らない。
  - `engine` を `atomic.Pointer` にして `currentEngine` のロックをなくす → この箇所は直るが、`SetEngine`・`ApplyStateConfig` など触る範囲が広がり、`List` が `m.mu` を持ったまま検出器のロックを取ることも変わらない。採らない。

### D2. ロックの外で足すことの影響

- 一覧を作る途中でタブが閉じられると、そのタブは一覧に載ったまま、エージェントの状態が `none` で出ることがある。今も `Delete` は `m.mu` を取る前に検出器を外す（`dropDetector`）ので、同じことは今でも起こりうる。直後の `onChange` で正しい一覧が送り直される。

### D3. 決定的な回帰のテスト

- テストは、`List` を `m.mu` の読み取りロックの中で止め、その間に書き込みロックを待つゴルーチンを作ってから、`List` を進める。
  - 止める: テストがセッションの `s.mu` を持つ。`List` はロックの中の `s.Info()` で待つ。
  - 書き込みを待たせる: 別のゴルーチンで `m.mu` の書き込みロックを取る `Manager` のメソッド（`SetHooks` など）を呼ぶ。
  - 待っていることを確かめる: `m.mu.TryRLock()` が `false` を返すまで待つ（書き込みが待っていると新しい読み取りは取れない。`true` が返ったらすぐ `RUnlock` してやり直す）。眠りの長さに頼らない。
  - `s.mu` を放し、`List` と書き込み側の両方が数秒以内に終わることを確かめる。今のコードでは `List` の 2 回目の `RLock` で止まり、テストは期限で失敗する。
- これとは別に、本物の `Manager`（`/bin/sh`）で、シェルが終わるタブを続けて閉じながら一覧を取り続け、すべてが期限内に終わることを確かめる（報告された再現の形）。こちらは時間に左右されるので、捕まえ損ねることはあっても、誤って失敗することは無い形にする。

### D4. 作法

- `manager.go` は取り込み元のファイルなので、`daemon/UPSTREAM.md`「変更したファイル」の表に、変更の内容と change 名を足す。新しいテストのファイルには `// Tabghostty:` の見出しを付ける。

## Risks / Trade-offs

- [一覧のエージェントの状態が、基本の情報より少し新しい（または古い）ことがある] → 今もエンジンとの間に原子性は無く（Context）、表示への影響は次の一覧の送信で消える。
- [`TryRLock` を使うテストは、`RWMutex` の「書き込みが待っていると読み取りを待たせる」性質に頼る] → 標準ライブラリの文書に書かれた性質で、Go 1.18 以降の `TryRLock` も同じ判定をする。
- [`add-precise-agent-resume` と同じファイル（`manager.go`）を変える] → 後から入る側が当て直す。`List` は `add-precise-agent-resume` では変えていない。

## Migration Plan

- 移行の手順は不要。デーモンを入れ替えれば直る（README「更新の手順」）。
- 戻すときは、この change のコミットを戻す。
