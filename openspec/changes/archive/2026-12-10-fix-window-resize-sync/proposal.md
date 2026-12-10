# Proposal: ウィンドウリサイズ時のサイズ同期・通知順序・ライブドラッグ制御を直す

## Why

Claude Code を起動したままウィンドウを小さくしてから大きく戻すと、縮小には追随する一方で、拡大したときに小さいサイズの状態のまま追随しなくなることがある。リサイズ経路を調査した結果、Tabghostty のアプリ側に以下の 3 つの問題が見つかった。

1. **非直列のリサイズ適用（A）**: `SessionCoordinator.viewGrid` が更新のたびに独立した `Task` を起動するため、出力が激しい最中に複数回グリッドサイズが変わると、古い小さいサイズの `setViewGrid` が最後の大きいサイズより後に実行され、`TerminalController`・`VTTerminal`・PTY が小さいサイズのまま固着しうる。
2. **Mode 2048 通知と PTY リサイズの逆転（B）**: `TerminalController.setViewGrid` が `routeEffects()`（mode 2048 の in-band サイズ報告 `CSI 48;...t` を `input` フレームで送信）を `sendViewSize()`（`resize` フレーム → デーモンの `TIOCSWINSZ`）より先に送っているため、アプリが PTY サイズ更新前にサイズ変更通知を受け取りうる。また `VTTerminal.resize` は `ghostty_terminal_resize` の後に `sizeReport` を更新している。
3. **ライブドラッグ中の `resize` 連打（C）**: ウィンドウ枠のドラッグ中も 50 ms 止まるたびに中間サイズの `resize`（`SIGWINCH`）を送り続けるため、TUI アプリ（Claude Code の Ink レンダラなど）に連続リサイズと再描画バーストを引き起こし、最終サイズへの追随を壊しやすい。

## What Changes

- **(A) グリッドサイズ伝播の直列化と最新値収束**: `SessionCoordinator.viewGrid` の変更を全セッションへ反映する処理を直列化し、連続したサイズ変更や大量出力の処理中でも、必ず最新の `viewGrid` が最後に各 `TerminalController` へ適用されるようにする。
- **(B) PTY `resize` と Mode 2048 報告の順序修正および `sizeReport` 先行更新**:
  - `TerminalController.setViewGrid` で `sendViewSize()`（`resize` フレーム）を `routeEffects()`（mode 2048 などの `input` フレーム）より先に送る。
  - `VTTerminal.resize` で `sizeReport` を `ghostty_terminal_resize` の前に更新し、失敗した場合は元の値へ戻す。
- **(C) ライブドラッグ中のリサイズ抑制と終了時の即時確定**:
  - `TerminalView` でウィンドウのライブドラッグ（`NSWindow.willStartLiveResizeNotification` / `didEndLiveResizeNotification` および `window.inLiveResize`）を追跡し、ドラッグ中は中間サイズの `onGridChange`（`resize` 送信）を保留する。
  - ドラッグ終了時に最終のグリッドサイズを即座に適用する（追加の 50 ms デバウンスを待たない）。サイドバー開閉・フォント変更・ズーム／タイリング等のライブドラッグ以外のサイズ変化では従来どおり 50 ms デバウンスを使う。

## Non-goals

- Claude Code 側のプライマリ画面におけるハード改行済みスクロールバックの再折り返し、および Claude Code 本体側の再描画不具合そのものの解消。
- WebSocket プロトコルおよび Go デーモン（`daemon/`）の変更（デーモンは受信順に `"resize"` → `"input"` を処理する既存仕様のまま動作する）。
- リサイズ時のピクセル寸法（`ws_xpixel` / `ws_ypixel`）の WebSocket プロトコル追加。

## Capabilities

### New Capabilities

（なし）

### Modified Capabilities

- `terminal-session`: 連続・重なり合うグリッドサイズ変更（高負荷出力中を含む）でも全セッションが最新のウィンドウグリッドサイズへ収束する要件と、リサイズに伴う PTY `resize` フレームが mode 2048 などの `input` フレームより先に送られる要件を足す。
- `terminal-engine`: `resize` 実行中から `sizeReport` が新しいサイズを反映し、失敗時に元のサイズを保つ要件、および mode 2048 報告が新しいサイズを出力する要件を明記する。
- `terminal-rendering`: ライブドラッグ中は中間の `resize` を連打せず、ドラッグ終了時に最終グリッドサイズを即時適用する要件を「Grid size follows the view」へ反映する。

## Impact

- Swift アプリのみ変更（デーモン・プロトコル・設定は変更なし）:
  - `Sources/DaemonClient/SessionCoordinator.swift`（`viewGrid` の直列伝播）
  - `Sources/TerminalCore/TerminalController.swift`（`setViewGrid` の `sendViewSize()` / `routeEffects()` 順序）
  - `Sources/TerminalCore/TerminalCore.swift`（`VTTerminal.resize` の `sizeReport` 更新と失敗時復元）
  - `Sources/TerminalUI/TerminalView.swift`（ライブドラッグ中の保留と `didEndLiveResize` での即時確定）
- テスト:
  - `Tests/DaemonClientTests/AllSessionsAttachedTests.swift`（連続リサイズ・高負荷出力下での最新サイズ収束）
  - `Tests/TerminalCoreTests/TerminalControllerTests.swift`（mode 2048 有効時の `resize` → `input` 送信順序）
  - `Tests/TerminalCoreTests/VTTerminalEffectTests.swift`（mode 2048 リサイズ報告と失敗時 `sizeReport` 保持）
  - `Tests/TerminalUITests/`（ライブドラッグ中の保留・ドラッグ終了時の即時確定・非ライブ変更の 50 ms デバウンス維持）
