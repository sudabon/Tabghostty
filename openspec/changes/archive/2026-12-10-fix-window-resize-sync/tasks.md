# Tasks

> 対象の spec: `terminal-session`、`terminal-engine`、`terminal-rendering`。方針は `design.md` の D1〜D3。テストは `make test`（`swift test`）および対象フィルタで実行する。

## 1. エンジン・コントローラのリサイズ順序修正（D2: B）

- [x] 1.1 `Tests/TerminalCoreTests/VTTerminalEffectTests.swift` に、`ESC[?2048h` 有効時に `VTTerminal.resize` が新サイズとデバイスピクセルの `ESC[48;40;120;1360;1920t` を出すこと、および不正なサイズ（0 列・70000 列）の `resize` がエラーを投げた後に `ESC[18t` と `ESC[16t` が元のサイズを返すことのテストを追加し、`swift test --filter VTTerminalEffectTests` を実行して現状の振る舞いを確認する
- [x] 1.2 `Sources/TerminalCore/TerminalCore.swift` の `VTTerminal.resize(cols:rows:cellWidthPx:cellHeightPx:)` で `sizeReport` を `ghostty_terminal_resize` の前に更新し、失敗時に前の値へ戻すように変更し、`swift test --filter VTTerminalEffectTests` が通ることを確かめる
- [x] 1.3 `Tests/TerminalCoreTests/TerminalControllerTests.swift` に、live セッションで `ESC[?2048h` が有効な状態で `setViewGrid` により `60×20 → 120×40` へ変更したとき、`.resize(sid:cols:rows:)` が mode 2048 の `.input(sid:bytes:)` より**前**の順序で `sink.frames` に積まれることを検証するテストを追加し、修正前に失敗することを `swift test --filter TerminalControllerTests` で確かめる
- [x] 1.4 `Sources/TerminalCore/TerminalController.swift` の `setViewGrid(_:)` で `sendViewSize()` を `routeEffects()` より前に移動し、`swift test --filter TerminalControllerTests`（既存の `resizeIsSentOnlyWhenLiveAndChanged`・`aFailedResizeKeepsThePreviousGrid` を含む）がすべて通ることを確かめる

## 2. `SessionCoordinator` のグリッドサイズ伝播直列化（D1: A）

- [x] 2.1 `Tests/DaemonClientTests/AllSessionsAttachedTests.swift` に、複数セッションかつ大量出力を処理中の live セッションに対して `coordinator.viewGrid` を `120×40 → 60×20 → 120×40`（および複数回の連続更新）で切り替えたとき、収束後に全セッションの `TerminalController.viewGrid`・`VTTerminal` の `(cols, rows)`・最後に送られた `resize` フレームがいずれも最終サイズ `120×40` になることを検証するテストを追加する
- [x] 2.2 `Sources/DaemonClient/SessionCoordinator.swift` に `gridGeneration`・`appliedGridGeneration`・単一の `gridPropagationTask` ループ（`activeController` 優先で `registry.all` を順に適用し、途中で世代が進んだら最初から最新世代を適用し直す）を実装し、`swift test --filter AllSessionsAttachedTests` が通ることを確かめる

## 3. `TerminalView` のライブドラッグ中保留と終了時即時確定（D3: C）

- [x] 3.1 `Tests/TerminalUITests/`（`GridGeometryTests.swift` または新規の `TerminalViewResizeTests.swift`）に次の 3 つのテストを追加し、修正前にライブドラッグのテストが失敗することを `swift test --filter TerminalUITests` で確かめる
  - (a) ウィンドウの `willStartLiveResizeNotification` から `didEndLiveResizeNotification` の間にビューのサイズを複数回変更し途中で 50 ms 以上経過しても `onGridChange` が呼ばれず、`didEndLiveResizeNotification` を受けた直後に最終グリッドで 1 回だけ呼ばれる
  - (b) ライブドラッグ中にサイズを縮小してから元のグリッドと同じサイズへ戻して `didEndLiveResizeNotification` を受けたときは `onGridChange` が一度も呼ばれない
  - (c) ライブドラッグ外でのサイズ変更では従来どおり 50 ms デバウンス後に `onGridChange` が呼ばれる
- [x] 3.2 `Sources/TerminalUI/TerminalView.swift` に `isInLiveResize` と `NSWindow.willStartLiveResizeNotification` / `didEndLiveResizeNotification` の監視を `viewDidMoveToWindow()` の `windowObservers` に追加し、ライブドラッグ中は `scheduleGridUpdate()` で保留し、終了時に `applyGridSize()` を即時実行するように実装して、`swift test --filter TerminalUITests` と `swift test --filter TabOperationsTests`・`swift test --filter AppearanceTests` がすべて通ることを確かめる

## 4. 全体の検証と手動確認

- [x] 4.1 `make test`（全 Swift テスト）と `openspec validate fix-window-resize-sync --strict` がすべて通ることを確かめる
- [x] 4.2 手動確認（要手動確認）: `make install` 後、Claude Code を起動した状態でウィンドウをドラッグして縮小→拡大を繰り返し、縮小・拡大のどちらでも最終的にウィンドウ幅へ追随すること、および通常シェル（`stty size`）でもサイズずれが起きないことを確認する
