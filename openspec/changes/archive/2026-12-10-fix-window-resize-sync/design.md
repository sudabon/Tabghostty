# Design

## Context

動機は [proposal.md](proposal.md) の「Why」、要件は `specs/terminal-session/spec.md`・`specs/terminal-engine/spec.md`・`specs/terminal-rendering/spec.md` を参照。

現在のリサイズ経路と制約:

- `TerminalView`（`Sources/TerminalUI/TerminalView.swift`）:
  - `setFrameSize(_:)` → `scheduleGridUpdate()` が 50 ms（`GridGeometry.debounce`）の `Task.sleep` の後に `applyGridSize()` を呼び、`appliedGrid` が変わっていれば `onGridChange?(grid)` を通知する。
  - `viewDidMoveToWindow()` で `windowObservers` に `NSWindow` の通知を登録し、付け替え・取り外し時に解放している。
  - `MetalHostView` は `TerminalView` のサブビューで `autoresizingMask = [.width, .height]` を持ち、`setFrameSize` で即座に `metalLayer.drawableSize` を更新する。
- `SessionCoordinator`（`Sources/DaemonClient/SessionCoordinator.swift`）:
  - `@MainActor` クラス。`viewGrid` の `didSet` で毎回 `Task { for controller in controllers { await controller.setViewGrid(viewGrid) } }` を起動している。
  - 新しいセッションの `attach(_:)` は `MainActor.run` で `self.viewGrid` を読み、`controller.setViewGrid(grid)` の後に `controller.attach(...)` を呼ぶ。
- `TerminalController`（`Sources/TerminalCore/TerminalController.swift`）:
  - セッションごとの `actor`。`setViewGrid(_:)` が `terminal.resize(...)` → `routeEffects()` → `updateRenderHold()` → `refreshSearchMatches()` → `markRenderPending()` → `sendViewSize()` の順で実行する。
  - `sink.enqueue(_:)`（`WSConnection`）は `AsyncStream<String>` に同期的に積むため、enqueue した順に WebSocket テキストフレームが送信される。
- `VTTerminal`（`Sources/TerminalCore/TerminalCore.swift`）:
  - `resize(cols:rows:cellWidthPx:cellHeightPx:)` が `ghostty_terminal_resize` を呼んだ後に `sizeReport` を更新している。
- Go デーモン（`daemon/internal/server/ws.go`）:
  - 1 つの WebSocket 読み取りループでクライアントからのフレームを到着順に処理し、`"resize"` で `s.Resize`（`pty.Setsize` / `TIOCSWINSZ` + `SIGWINCH`）、`"input"` で `s.Write`（PTY への書き込み）を実行する。

## Goals / Non-Goals

**Goals:**

- 複数のリサイズ要求や高負荷出力が重なっても、全セッションの `TerminalController`・`VTTerminal`・PTY が必ず最新の `SessionCoordinator.viewGrid` に収束するようにする。
- mode 2048 有効時を含め、デーモンの `TIOCSWINSZ` が mode 2048 の in-band サイズ報告（`CSI 48;...t`）より必ず先に実行される送信順序にする。
- ウィンドウのライブドラッグ中は中間の `resize` を連打せず、ドラッグ終了時に最終サイズを 1 回だけ即時適用する。

**Non-Goals:**

- WebSocket プロトコルや Go デーモン側の変更。
- `restore-tab-size` で観察された「attach 時に replay / snapshot 復元で `takeEffects()` を捨てている点」など、attach 経路の仕様変更（別課題として切り離す）。
- ライブドラッグ中の `MetalHostView` / `CoreTextRenderer` のフレーム追従を止めること（ビュー自体の描画先サイズはこれまでどおり追従させ、グリッド変更通知と PTY リサイズだけを保留する）。

## Decisions

### D1. `SessionCoordinator.viewGrid` の単一ループ直列伝播（世代番号ベース）

- `SessionCoordinator` に次の状態を持たせる（いずれも `@MainActor` で管理）:
  - `private var gridGeneration: UInt64 = 0`
  - `private var appliedGridGeneration: UInt64 = 0`
  - `private var gridPropagationTask: Task<Void, Never>?`
- `viewGrid` の `didSet` で `viewGrid != oldValue` のとき `gridGeneration &+= 1` し、`gridPropagationTask == nil` なら単一の伝播タスクを起動する。
- 伝播タスクのループ:
  ```swift
  while appliedGridGeneration != gridGeneration {
      let generation = gridGeneration
      guard let target = viewGrid else {
          appliedGridGeneration = generation
          break
      }
      for controller in registry.all {
          await controller.setViewGrid(target)
          if gridGeneration != generation { break }
      }
      if gridGeneration == generation {
          appliedGridGeneration = generation
      }
  }
  gridPropagationTask = nil
  ```
- **なぜ「毎回前の `Task` を `cancel()` して新しい `Task` を作る」方式を採らないか**:
  - `Task.cancel()` は既に `await controller.setViewGrid(oldGrid)` で actor 待ちに入っている処理を中断しない。そのためキャンセルされた古い `Task` と新しい `Task` が同じ `TerminalController` actor の待ち行列で並走し、順序逆転を防ぎきれない。
  - 単一タスクのループなら同時に走る `setViewGrid` 呼び出しが高々 1 つになり、**厳密な直列実行**が保証される。
- **なぜ値の比較（`lastPropagatedGrid != viewGrid`）ではなく世代番号（`gridGeneration`）を使うか**:
  - 複数タブがある状態で `120×40 → 60×20 → 120×40` と変わったとき、タブ 1 に `60×20` を適用した直後に `120×40` へ戻って `for` ループを途中脱出すると、`lastPropagatedGrid` ベースの比較では `120×40` が「適用済み」と誤認され、タブ 1 が `60×20` に取り残される恐れがある。
  - 世代番号なら途中脱出した世代は `appliedGridGeneration` を進めないため、次の周回で必ず最新世代（`120×40`）が全タブへ適用される。
- `stop()` 時に残っている伝播タスクがあっても、切断後は `TerminalController.phase == .detached` になるため不要な `resize` フレームは送られない（タスクも `[weak self]` で安全に終了する）。

### D2. `TerminalController.setViewGrid` の送信順序と `VTTerminal.resize` の `sizeReport` 更新

- `TerminalController.setViewGrid(_:)`（`Sources/TerminalCore/TerminalController.swift`）で、`terminal.resize(...)` が成功して `viewGrid = grid` を更新した後、**`routeEffects()` より前に `sendViewSize()` を呼ぶ**:
  1. `try terminal.resize(...)`（失敗時は何も変更せず `return` — 既存の失敗時不変条件を維持）
  2. `viewGrid = grid`
  3. `let gridChanged = previous?.cols != grid.cols || previous?.rows != grid.rows`
  4. `if phase == .live, gridChanged { sendViewSize() }`
  5. `routeEffects()`
  6. `updateRenderHold()`
  7. `if gridChanged { refreshSearchMatches() }`
  8. `markRenderPending()`
- **根拠**: `WSConnection.enqueue` は FIFO でテキストフレームを送り、デーモンの `handleClient` も到着順に処理する。`resize` フレームを `input` フレームより先に積むことで、mode 2048 の `CSI 48;rows;cols;height;width t` が PTY に書かれる前に `pty.Setsize`（`TIOCSWINSZ`）が完了する。
- セルのピクセルサイズだけが変わった場合（Retina ↔ 非 Retina 移動で `cols` / `rows` は不変）は、`gridChanged == false` なので従来どおり `resize` フレームは送らず、`routeEffects()` で必要な mode 2048 応答だけを流す（既存の `resizeIsSentOnlyWhenLiveAndChanged` テストと整合）。
- `VTTerminal.resize`（`Sources/TerminalCore/TerminalCore.swift`）では、`Self.checkGrid` の後・`ghostty_terminal_resize` の前に `sizeReport` を新しい値へ更新し、`ghostty_terminal_resize` が失敗したら `catch` で前の `sizeReport` に戻して再スローする。これにより、将来の libghostty-vt が `ghostty_terminal_resize` 中に `GHOSTTY_TERMINAL_OPT_SIZE` コールバックを呼ぶようになっても古いサイズを返さない。

### D3. `TerminalView` のライブドラッグ中保留と終了時即時適用

- `TerminalView`（`Sources/TerminalUI/TerminalView.swift`）に `private var isInLiveResize = false` を追加する。
- `viewDidMoveToWindow()` で既存の `windowObservers` に以下を追加する:
  - `NSWindow.willStartLiveResizeNotification` → `liveResizeDidStart()`
  - `NSWindow.didEndLiveResizeNotification` → `liveResizeDidEnd()`
  - ウィンドウに載った直後は `isInLiveResize = window.inLiveResize`、外れたときは `isInLiveResize = false` にリセットする。
- 振る舞い:
  - `liveResizeDidStart()`: `isInLiveResize = true` にし、`resizeTask?.cancel()`・`resizeTask = nil` で進行中のデバウンスを止める。
  - `scheduleGridUpdate()`: `if isInLiveResize || window?.inLiveResize == true` なら `resizeTask?.cancel()`・`resizeTask = nil` のみ行って戻る（中間サイズで `applyGridSize()` を呼ばない）。
  - `liveResizeDidEnd()`: `isInLiveResize = false` にし、`resizeTask?.cancel()`・`resizeTask = nil` の後、即座に `applyGridSize()` を呼ぶ。
- **代替案との比較**:
  - ライブドラッグ中も 200〜300 ms など長めのデバウンスで送る案 → ドラッグを少し止めるたびに結局中間 `SIGWINCH` が発生し、Claude Code のような TUI で縮小→拡大途中の再描画バーストを避けられない。
  - `didEndLiveResize` 後にもう一度 50 ms デバウンスする案 → ドラッグ終了時点でもうサイズは確定しており、即座に適用する方が応答が速く spec の 100 ms 以内要件にも余裕がある。
- **非ライブのリサイズ経路への影響**:
  - サイドバーの折りたたみ／展開（アニメーション有無とも）、フォントサイズ変更、ウィンドウのズーム／タイリング、テストでの `window.setFrame` / `view.frame` 変更はいずれも `inLiveResize == false` のため、従来の 50 ms デバウンス経路がそのまま動く。
  - テストでは `NotificationCenter.default.post(name: NSWindow.willStartLiveResizeNotification, object: window)` / `didEndLiveResizeNotification` を送ることで、テスト専用フックを増やさずに本番と同一の通知経路を検証できる。

## Risks / Trade-offs

- **[ライブドラッグ中はテキストのリフローがドラッグ終了まで止まる]** → ドラッグ中は `MetalHostView` の `drawableSize` が追従し背景は正しく広がるためウィンドウの崩れはなく、指を離した瞬間に 1 回で最新サイズへリフロー・再描画される。TUI への中間 `SIGWINCH` 連打を防げるメリットの方が大きい。
- **[`SessionCoordinator` で全セッションを順に `await` する間、大量出力中の裏タブがあると表タブへの反映が遅れる可能性]** → `TerminalController.write` は 64 KiB ごとに `Task.yield()` して actor を手放す設計のため、1 チャンク以内で `setViewGrid` が割り込める。さらに優先度を上げたい場合は `activeController` を先頭に並べてから残りの `registry.all` を回ることで、表示中のタブが常に最優先で最新サイズを受け取れる（D1 のループで `activeController` を先頭にする）。
- **[Claude Code 本体側の TUI 不具合が残る場合]** → 本変更は Tabghostty 側にある 3 つの問題（競合・順序・`SIGWINCH` 連打）を解消する。Claude Code 自体のプライマリ画面ハード改行や本体固有の再描画バグが別途ある場合は、手動確認時に `stty size` と切り分けて確認する。
