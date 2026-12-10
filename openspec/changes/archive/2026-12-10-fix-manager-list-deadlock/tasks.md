# Tasks

> 対象の spec: `bundled-daemon`「Session listing never stalls the daemon」（ADDED）。方針は design D1〜D4。テストは先に書き、今のコードで失敗することを確かめてから直す。テストのコマンドは `cd daemon && go test ./<パッケージ> -run <名前>`。

## 1. 回帰のテストと `List` の修正

- [x] 1.1 `internal/session/manager_list_test.go`（先頭に `// Tabghostty:` の見出しと `openspec/changes/fix-manager-list-deadlock`）に、design D3 の決定的なテストを書く: セッションの `s.mu` を持って `List` をロックの中で止め、別のゴルーチンで書き込みロックを取るメソッド（`SetHooks` など）を呼び、`m.mu.TryRLock()` が `false` になる（書き込みが待っている）のを確かめてから `s.mu` を放し、`List` と書き込み側の両方が 3 秒以内に終わることを確かめる。今のコードで `go test ./internal/session -run ListDoesNotStall` が期限で失敗することを確かめる（spec「A close arrives while a listing is in progress」）
- [x] 1.2 `internal/session/manager.go` の `List` を design D1 のとおりに直す（`order` の順の `s.Info()` は `m.mu` の中で集め、`enrich` はロックを放してから当てる）。`go test ./internal/session -run ListDoesNotStall` と `go test ./internal/session` 全体が通ることを確かめる
- [x] 1.3 `manager_list_test.go` に、並べ替えと重なった一覧のテストを足す: 2 つのゴルーチンで `Reorder`（2 通りの順を交互に）と `List` を繰り返し、すべての一覧で、各タブがちょうど 1 回、`Order` が 0 から順に並び、並びが古い順か新しい順のどちらかであることを確かめる。`go test ./internal/session -run ListDuringReorder` が通ることを確かめる（spec「Listing during a reorder」）
- [x] 1.4 `internal/server` のテスト（`internal/server/list_stall_test.go`、先頭に `// Tabghostty:`）に、報告された再現の形を足す: 本物の `Manager`（シェルは `/bin/sh`）で 4 つのタブを作り、`exit 0` で終わるタブを含めて、`DELETE /api/sessions/{id}` を間を置かずに 4 回送りながら、別のゴルーチンで `GET /api/sessions` と `broadcastSessions` を繰り返す。すべての要求に 5 秒以内に応答があり、最後の `GET /api/sessions` が残りのタブを返すことを確かめ、`go test ./internal/server -run ListStall` が通ることを確かめる（spec「Closing tabs one after another」）
- [x] 1.5 `internal/session` の `Manager` のメソッドについて、`m.mu` を持ったまま、`m.mu` を（直接または呼び出しの先で）取るメソッドを呼ぶ箇所が `List` のほかに無いことを、修正の後にもう一度確かめる（design の Context に書いた、メソッドの呼び出しを推移的にたどる確認）。見つかったら、この change の中で同じ方針で直してテストを足す。結果（0 件であること）を design の Context に書き足す

## 2. 作法と文書

- [x] 2.1 `daemon/UPSTREAM.md` の「追加したファイル」に `internal/session/manager_list_test.go`・`internal/server/list_stall_test.go` を、「変更したファイル」に `internal/session/manager.go`（`List` がロックの中で `m.mu` を取り直さないようにした。取り込み元にも同じ形がある）を、change 名つきで足す。モジュールのパスと `cmd/webtabinal/` の構成を変えていないことを `git diff --stat` で確かめる

## 3. 検証

- [x] 3.1 `make daemon-test`（既定のビルドと `-race -tags ghostty` のビルド）がすべて通ることを確かめる
- [x] 3.2 `openspec validate fix-manager-list-deadlock --strict` が通ることを確かめる
- [x] 3.3 （要手動確認）`make install` の後、README「更新の手順」でデーモンを入れ替える。シェルのタブを 5 つほど開き、サイドバーのタブを右クリックして「閉じる」を続けて選ぶ操作（何も実行していないタブなら確かめのシートは出ない）と、いくつかのタブのシェルで `exit` を打って閉じる操作を、数回くり返しても、アプリのタブの一覧が更新され続け、`tabghostty-daemon state snapshot <残ったタブの ID>` と `GET /api/sessions` に応答があることを確かめる
