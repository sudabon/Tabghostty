# Proposal: セッションの一覧の取得でデーモンが固まる不具合を直す

## Why

`session.Manager.List` は、`m.mu` の読み取りロックを持ったまま、各セッションの `enrich` → `AgentSnapshot` → `currentEngine` で同じ `m.mu` の読み取りロックをもう一度取る。Go の `sync.RWMutex` は、書き込みロックを待つゴルーチンがいると新しい読み取りロックを待たせるので、1 回目と 2 回目の間に `Delete`・`Create`・`Reorder` などが書き込みロックを待ち始めると、`List` と書き込み側が互いを待ち続け、以後 `m.mu` に触れるすべての処理（一覧の API、WebSocket の `sessions`、タブを閉じる、記録の保存など）が止まる。

`add-precise-agent-resume` の手動確認（tasks 8.7）の後片付けで、タブを API で続けて閉じたときに再現した。デーモンは応答しなくなり、`SIGQUIT` のゴルーチンのダンプで、`List`（`broadcastSessions` から。自分で終了したタブの `handleExit` → `Delete` → 変更の通知）が 2 回目の `RLock` で、別のタブを閉じる `Delete` が `Lock` で、残りのすべてが `RLock` で止まっていることを確かめた。タブを閉じると、そのタブのシェルの終了でも一覧の送信が起きるので、アプリでタブを続けて閉じるだけでも起こりうる。止まったデーモンは、止めて起動し直すしかなく、その間の記録（`restore.json`）も保存されない。

## What Changes

- `Manager.List` が `m.mu` を持ったまま `m.mu` を取り直さないようにする。一覧に載せるセッションとその情報は今までどおり `m.mu` の中で 1 回で読み、エージェントの状態を足す処理（`enrich`）はロックを放してから行う。
- `m.mu` を持ったまま、`m.mu` を取る `Manager` のメソッドを（直接・間接に）呼ぶ箇所がほかに無いことを確かめ、同じ形の再発をテストで防ぐ。
- 一覧の中身（項目、順序、各フィールドの意味）は変えない。

## Capabilities

### New Capabilities

（なし）

### Modified Capabilities

- `bundled-daemon`: 「セッションの一覧の取得が、同時に行われるタブの作成・削除・並べ替えなどを止めず、自分も止まらない」ことを要件として足す（ADDED）。

## Impact

- デーモン（`daemon/`）
  - `internal/session/manager.go`（`List`）とテスト
  - `daemon/UPSTREAM.md`（「Tabghostty で加えた変更」の表）。取り込み元の webtabinal にも同じ形があるので、取り込み直すときに当て直す。
- API・WebSocket のフレーム・設定・アプリ（Swift）は変えない。
- 依存: なし。`add-precise-agent-resume` が `manager.go` を変えているので、先に入った側に合わせて当て直す。
