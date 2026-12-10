import Foundation
import GhosttyVt
import Testing
@testable import TerminalCore

/// spec: terminal-session と terminal-input のうち、コントローラ単体で確かめられるもの。
@Suite struct TerminalControllerTests {
    private let grid = TerminalController.GridSize(cols: 100, rows: 30, cellWidthPx: 16, cellHeightPx: 34)

    private func makeController(_ sink: RecordingSink) throws -> TerminalController {
        try TerminalController(sid: "s1", maxScrollback: 1000, colors: nil, sink: sink)
    }

    private func key(_ character: String, keyCode: UInt16, modifiers: KeyInput.Modifiers = []) -> KeyInput {
        KeyInput.mac(
            keyCode: keyCode,
            characters: character,
            charactersIgnoringModifiers: character,
            unshiftedCharacters: character,
            modifiers: modifiers
        )!
    }

    // Requirement: Attach starts a fresh replay — Scenario: Replay then live
    @Test func replayThenLive() async throws {
        let sink = RecordingSink()
        let controller = try makeController(sink)
        await controller.setViewGrid(grid)
        #expect(sink.frames.isEmpty)

        #expect(await controller.attach())
        #expect(await controller.phase == .replaying)
        await controller.receiveReplay(bytes("one\r\n"), done: false)
        await controller.receiveReplay(bytes("two\r\n"), done: false)
        #expect(sink.frames == [.attach(sid: "s1")])
        await controller.receiveReplay(bytes("three"), done: true)
        #expect(await controller.phase == .live)
        await controller.receiveOutput(bytes("\r\nlive"))

        #expect(await controller.plainText() == "one\ntwo\nthree\nlive")
        #expect(sink.frames == [.attach(sid: "s1"), .resize(sid: "s1", cols: 100, rows: 30)])
    }

    // Scenario: Empty ring buffer
    @Test func emptyReplayGoesLive() async throws {
        let sink = RecordingSink()
        let controller = try makeController(sink)
        await controller.setViewGrid(grid)
        await controller.attach()
        await controller.receiveReplay([], done: true)
        #expect(await controller.phase == .live)
        #expect(await controller.plainText() == "")
        #expect(sink.frames.last == .resize(sid: "s1", cols: 100, rows: 30))
    }

    // attach すると前の内容は消える（reset してから replay を書く）。
    @Test func attachResetsTheTerminal() async throws {
        let sink = RecordingSink()
        let controller = try makeController(sink)
        await controller.attach()
        await controller.receiveReplay(bytes("old content"), done: true)
        await controller.attach()
        #expect(await controller.plainText() == "")
        await controller.receiveReplay(bytes("new content"), done: true)
        #expect(await controller.plainText() == "new content")
    }

    // Requirement: No terminal responses during replay — Scenario: Historical query in replay / Same query when live
    @Test func responsesAreSuppressedDuringReplayAndSentWhenLive() async throws {
        let sink = RecordingSink()
        let controller = try makeController(sink)
        await controller.attach()
        await controller.receiveReplay(bytes("$ \u{1b}[c\u{1b}[6n"), done: false)
        await controller.receiveReplay(bytes("\u{1b}[16t\u{1b}[>c"), done: true)
        #expect(sink.inputFrames.isEmpty)

        await controller.receiveOutput(bytes("\u{1b}[c"))
        #expect(sink.inputFrames == [bytes("\u{1b}[?62;22c")])
    }

    // add-program-status design D2: live の出力でアプリが答えるのは DA の問い合わせだけ。
    // OSC 7501 の問い合わせにはデーモンが答えるので、二重に答えない。
    @Test func programStatusQueryGetsNoReplyFromTheApp() async throws {
        let sink = RecordingSink()
        let controller = try makeController(sink)
        await controller.attach()
        await controller.receiveReplay([], done: true)
        sink.removeAll()
        await controller.receiveOutput(bytes("\u{1b}]7501;?\u{07}\u{1b}]7501;state=done\u{1b}\\\u{1b}[c"))
        #expect(sink.inputFrames == [bytes("\u{1b}[?62;22c")])
    }

    // Requirement: Effects handled by other components are ignored
    @Test func bellTitleAndNotificationsAreNotForwarded() async throws {
        let sink = RecordingSink()
        let controller = try makeController(sink)
        await controller.attach()
        await controller.receiveReplay([], done: true)
        sink.removeAll()
        await controller.receiveOutput(bytes("\u{1b}]9;done\u{07}\u{1b}]777;notify;t;b\u{07}\u{1b}]2;title\u{07}\u{07}x"))
        #expect(sink.frames.isEmpty)
        #expect(await controller.plainText() == "x")
    }

    // output は live のときだけ書く（attach より前にデーモンが送り出したものは replay に含まれている）。
    @Test func outputIsIgnoredUntilLive() async throws {
        let sink = RecordingSink()
        let controller = try makeController(sink)
        await controller.receiveOutput(bytes("before attach"))
        await controller.attach()
        await controller.receiveOutput(bytes("stale"))
        await controller.receiveReplay(bytes("replayed"), done: true)
        await controller.receiveOutput(bytes(" live"))
        #expect(await controller.plainText() == "replayed live")
    }

    // Grid size follows the view: live でサイズが変わったときだけ resize を送る。
    @Test func resizeIsSentOnlyWhenLiveAndChanged() async throws {
        let sink = RecordingSink()
        let controller = try makeController(sink)
        await controller.setViewGrid(grid)
        await controller.attach()
        await controller.setViewGrid(.init(cols: 90, rows: 30, cellWidthPx: 16, cellHeightPx: 34))
        #expect(sink.frames == [.attach(sid: "s1")])
        await controller.receiveReplay([], done: true)
        #expect(sink.frames.last == .resize(sid: "s1", cols: 90, rows: 30))

        sink.removeAll()
        // セルのピクセルサイズだけが変わった（ディスプレイの移動）: PTY のサイズは変わらないので送らない。
        await controller.setViewGrid(.init(cols: 90, rows: 30, cellWidthPx: 8, cellHeightPx: 17))
        #expect(sink.frames.isEmpty)
        await controller.setViewGrid(.init(cols: 91, rows: 30, cellWidthPx: 8, cellHeightPx: 17))
        #expect(sink.frames == [.resize(sid: "s1", cols: 91, rows: 30)])
    }

    // 端末のリサイズに失敗したら（ここでは範囲外の列数）、前のサイズのままにする。そのサイズを PTY に送ると、
    // シェルと端末の大きさが食い違う。
    @Test func aFailedResizeKeepsThePreviousGrid() async throws {
        let sink = RecordingSink()
        let controller = try makeController(sink)
        await controller.setViewGrid(.init(cols: 90, rows: 30, cellWidthPx: 8, cellHeightPx: 17))
        await controller.attach()
        await controller.receiveReplay([], done: true)
        sink.removeAll()

        await controller.setViewGrid(.init(cols: 70_000, rows: 30, cellWidthPx: 8, cellHeightPx: 17))
        #expect(await controller.viewGrid == .init(cols: 90, rows: 30, cellWidthPx: 8, cellHeightPx: 17))
        await controller.resendViewSize()
        #expect(sink.frames == [.resize(sid: "s1", cols: 90, rows: 30)])
    }

    // Requirement: All sessions share the window's grid size — Scenario: Resize frame precedes mode 2048 report
    @Test func resizeFramePrecedesMode2048InBandReport() async throws {
        let sink = RecordingSink()
        let controller = try makeController(sink)
        await controller.setViewGrid(.init(cols: 60, rows: 20, cellWidthPx: 16, cellHeightPx: 34))
        await controller.attach()
        await controller.receiveReplay([], done: true)
        await controller.receiveOutput(bytes("\u{1b}[?2048h"))
        sink.removeAll()

        await controller.setViewGrid(.init(cols: 120, rows: 40, cellWidthPx: 16, cellHeightPx: 34))
        #expect(sink.frames == [
            .resize(sid: "s1", cols: 120, rows: 40),
            .input(sid: "s1", bytes: bytes("\u{1b}[48;40;120;1360;1920t")),
        ])
    }

    // Requirement: Input batching and gating — Scenario: Fast typing
    @MainActor
    @Test func keysInOneRunLoopTurnAreSentAsOneFrame() async throws {
        let sink = RecordingSink()
        let controller = try makeController(sink)
        await controller.attach()
        await controller.receiveReplay([], done: true)
        sink.removeAll()

        controller.enqueueKey(key("l", keyCode: 0x25))
        controller.enqueueKey(key("s", keyCode: 0x01))
        controller.enqueueKey(key("\r", keyCode: 0x24))
        #expect(await waitFor { !sink.inputFrames.isEmpty })
        try await Task.sleep(for: .milliseconds(50))
        #expect(sink.inputFrames == [bytes("ls\r")])

        // Scenario: Interrupt
        controller.enqueueKey(key("c", keyCode: 0x08, modifiers: .control))
        #expect(await waitFor { sink.inputFrames.count == 2 })
        #expect(sink.inputFrames.last == [0x03])
    }

    // Scenario: Typing during replay
    @MainActor
    @Test func keysDuringReplayAreDropped() async throws {
        let sink = RecordingSink()
        let controller = try makeController(sink)
        await controller.attach()
        controller.enqueueKey(key("x", keyCode: 0x07))
        try await Task.sleep(for: .milliseconds(50))
        await controller.flushInput()
        await controller.receiveReplay([], done: true)
        await controller.flushInput()
        #expect(sink.inputFrames.isEmpty)
    }

    // Scenario: Disconnected
    @MainActor
    @Test func keysWhileDisconnectedAreDroppedNotQueued() async throws {
        let sink = RecordingSink()
        let controller = try makeController(sink)
        await controller.attach()
        await controller.receiveReplay([], done: true)
        sink.removeAll()

        sink.connected = false
        await controller.connectionLost()
        controller.enqueueKey(key("x", keyCode: 0x07))
        try await Task.sleep(for: .milliseconds(50))

        // 再接続しても、切断中の入力は届かない。
        sink.connected = true
        await controller.attach()
        await controller.receiveReplay([], done: true)
        await controller.flushInput()
        #expect(sink.inputFrames.isEmpty)
        #expect(sink.frames == [.attach(sid: "s1")])
    }

    private func waitFor(_ condition: @Sendable () -> Bool) async -> Bool {
        for _ in 0..<200 {
            if condition() { return true }
            try? await Task.sleep(for: .milliseconds(5))
        }
        return condition()
    }
}

// MARK: - Snapshot での attach（snapshot-attach design D4 / tasks 7.3）

extension TerminalControllerTests {
    /// 書きかけのシーケンスを記録する端末に `stream` を書いた Snapshot。
    private func snapshot(_ stream: String, cols: Int = 100, rows: Int = 30) throws -> [UInt8] {
        let source = try VTTerminal(cols: cols, rows: rows, maxScrollback: 1000)
        try enableContinuation(source)
        source.write(bytes(stream))
        return try encodeSnapshot(source)
    }

    /// Snapshot を 3 つのチャンク（`0x04`・`0x04`・`0x05`）に分けて渡す。
    private func receive(_ snapshot: [UInt8], into controller: TerminalController, beforeLast: (@Sendable () async -> Void)? = nil) async {
        let third = snapshot.count / 3
        await controller.receiveSnapshot(Array(snapshot[..<third]), done: false)
        await controller.receiveSnapshot(Array(snapshot[third..<(2 * third)]), done: false)
        await beforeLast?()
        await controller.receiveSnapshot(Array(snapshot[(2 * third)...]), done: true)
    }

    // Scenario: Snapshot then live — 0x05 までは端末に書かず、0x05 の後に resize を送る。
    @Test func snapshotThenLive() async throws {
        let sink = RecordingSink()
        let controller = try makeController(sink)
        await controller.setViewGrid(grid)
        #expect(await controller.attach(snapshot: "1.0.0"))
        #expect(sink.frames == [.attach(sid: "s1", snapshot: "1.0.0")])

        await receive(try snapshot("restored"), into: controller) {
            #expect(await controller.phase == .replaying)
            #expect(await controller.plainText() == "")
            #expect(sink.frames == [.attach(sid: "s1", snapshot: "1.0.0")])
        }
        #expect(await controller.phase == .live)
        #expect(await controller.plainText() == "restored")
        #expect(sink.frames == [.attach(sid: "s1", snapshot: "1.0.0"), .resize(sid: "s1", cols: 100, rows: 30)])

        await controller.receiveOutput(bytes(" + live"))
        #expect(await controller.plainText() == "restored + live")
    }

    // 受信中の output は捨てる（Snapshot に含まれている）。
    @Test func outputWhileASnapshotArrivesIsDiscarded() async throws {
        let sink = RecordingSink()
        let controller = try makeController(sink)
        await controller.attach(snapshot: "1.0.0")
        await receive(try snapshot("restored"), into: controller) {
            await controller.receiveOutput(bytes("stale"))
        }
        #expect(await controller.plainText() == "restored")
    }

    // Scenario: Typing while a snapshot arrives
    @MainActor
    @Test func keysWhileASnapshotArrivesAreDropped() async throws {
        let sink = RecordingSink()
        let controller = try makeController(sink)
        await controller.attach(snapshot: "1.0.0")
        await receive(try snapshot("restored"), into: controller) {
            controller.enqueueKey(key("x", keyCode: 0x07))
            try? await Task.sleep(for: .milliseconds(50))
            await controller.flushInput()
        }
        await controller.flushInput()
        #expect(sink.inputFrames.isEmpty)
    }

    // Scenario: No responses from restoring a snapshot / Clipboard write before a snapshot attach
    @Test func restoringASnapshotSendsNoResponsesOrClipboardWrites() async throws {
        let sink = RecordingSink()
        let clipboard = RecordingClipboard()
        let controller = try TerminalController(sid: "s1", maxScrollback: 1000, colors: nil, sink: sink, clipboard: clipboard)
        let copied = Data("from history".utf8).base64EncodedString()
        await controller.attach(snapshot: "1.0.0")
        await receive(try snapshot("$ \u{1b}[c\u{1b}[6n\u{1b}]52;c;\(copied)\u{07}"), into: controller)
        #expect(await controller.phase == .live)
        #expect(sink.inputFrames.isEmpty)
        #expect(clipboard.writes.isEmpty)

        // 差し替えた端末でも、live の問い合わせには答える。
        await controller.receiveOutput(bytes("\u{1b}[c"))
        #expect(sink.inputFrames == [bytes("\u{1b}[?62;22c")])
    }

    // Scenario: Snapshot that cannot be decoded — snapshot 無しで attach し直し、以後は求めない。
    @Test func aSnapshotThatCannotBeDecodedFallsBackToTheReplay() async throws {
        let sink = RecordingSink()
        let controller = try makeController(sink)
        await controller.setViewGrid(grid)
        await controller.attach(snapshot: "1.0.0")
        await controller.receiveSnapshot(Array(repeating: 0x5A, count: 64), done: true)
        #expect(await controller.phase == .replaying)
        #expect(sink.frames == [.attach(sid: "s1", snapshot: "1.0.0"), .attach(sid: "s1", snapshot: nil)])

        await controller.receiveReplay(bytes("from the replay"), done: true)
        #expect(await controller.phase == .live)
        #expect(await controller.plainText() == "from the replay")

        // 再接続しても、attach_overflow でも、このセッションでは Snapshot を求めない。
        sink.removeAll()
        await controller.connectionLost()
        await controller.attach(snapshot: "1.0.0")
        await controller.handleAttachOverflow(snapshot: "1.0.0")
        #expect(sink.frames == [.attach(sid: "s1", snapshot: nil), .attach(sid: "s1", snapshot: nil)])
    }

    // Scenario: Daemon answers a snapshot request with a replay
    @Test func aReplayAnswerToASnapshotRequestGoesLive() async throws {
        let sink = RecordingSink()
        let controller = try makeController(sink)
        await controller.setViewGrid(grid)
        await controller.attach(snapshot: "1.0.0")
        await controller.receiveReplay(bytes("from the replay"), done: true)
        #expect(await controller.phase == .live)
        #expect(await controller.plainText() == "from the replay")
        #expect(sink.frames.last == .resize(sid: "s1", cols: 100, rows: 30))
    }

    // Scenario: Overflow after a snapshot — 同じ条件で Snapshot を求め直し、内容は重複しない。
    @Test func overflowAfterASnapshotAsksForASnapshotAgain() async throws {
        let sink = RecordingSink()
        let controller = try makeController(sink)
        let first = try snapshot("first")
        await controller.attach(snapshot: "1.0.0")
        await receive(first, into: controller)
        #expect(await controller.plainText() == "first")

        await controller.handleAttachOverflow(snapshot: "1.0.0")
        #expect(sink.frames.last == .attach(sid: "s1", snapshot: "1.0.0"))
        #expect(await controller.plainText() == "")
        await receive(try snapshot("first second"), into: controller)
        #expect(await controller.plainText() == "first second")
    }

    // live のときに届いた Snapshot（前の attach の残り）は捨てる。
    @Test func aSnapshotWhileLiveIsIgnored() async throws {
        let sink = RecordingSink()
        let controller = try makeController(sink)
        await controller.attach()
        await controller.receiveReplay(bytes("live content"), done: true)
        await receive(try snapshot("stale snapshot"), into: controller)
        #expect(await controller.plainText() == "live content")
    }

    // 差し替えた端末に、ビューのグリッド・スクロールバックの上限・配色を当て直し、検索し直す。
    @Test func theRestoredTerminalTakesTheViewsSettings() async throws {
        let sink = RecordingSink()
        let colors = TerminalColorConfiguration(
            foreground: ColorRGB(hex: 0x112233),
            background: ColorRGB(hex: 0x445566),
            cursor: ColorRGB(hex: 0x778899),
            palette: (0..<256).map { ColorRGB(hex: UInt32($0)) }
        )
        let controller = try TerminalController(sid: "s1", maxScrollback: 777, colors: colors, sink: sink)
        await controller.setViewGrid(grid)
        _ = await controller.search("needle")
        await controller.attach(snapshot: "1.0.0")
        await receive(try snapshot("one needle\r\ntwo needle", cols: 120, rows: 40), into: controller)

        let (cols, rows, maxScrollback, cellWidth) = await controller.withTerminal { ($0.cols, $0.rows, $0.maxScrollback, $0.cellWidthPx) }
        #expect(cols == 100 && rows == 30 && cellWidth == 16)
        #expect(maxScrollback == 777)
        let foreground = await controller.withTerminal { terminal -> ColorRGB? in
            var color = GhosttyColorRgb()
            guard ghostty_terminal_get(terminal.handle, GHOSTTY_TERMINAL_DATA_COLOR_FOREGROUND_DEFAULT, &color) == GHOSTTY_SUCCESS else { return nil }
            return ColorRGB(r: color.r, g: color.g, b: color.b)
        }
        #expect(foreground == ColorRGB(hex: 0x112233))
        #expect(await controller.searchNext().total == 2)
    }
}

// MARK: - Snapshot と live の出力の一致（snapshot-attach design D5 / tasks 8.3）

extension TerminalControllerTests {
    // フィクスチャの途中（シーケンスや UTF-8 の途中のこともある）で取った Snapshot と、その後の出力をコントローラに渡した
    // 最終画面が、すべてのバイトを書いた端末の画面と同じになる（EngineParityTests と同じ正規化で比べる）。
    @Test(arguments: FixtureStreamTests.fixtures)
    func snapshotPlusLiveOutputMatchesTheWholeStream(fixture: FixtureStreamTests.Fixture) async throws {
        let whole = try VTTerminal(cols: fixture.columns, rows: fixture.rows, maxScrollback: 10_000)
        whole.write(fixture.stream)
        let expected = whole.normalizedScreenLines()

        for split in [fixture.stream.count / 3, fixture.stream.count / 2, fixture.stream.count * 4 / 5] {
            let source = try VTTerminal(cols: fixture.columns, rows: fixture.rows, maxScrollback: 10_000)
            try enableContinuation(source)
            source.write(fixture.stream[..<split])
            let snapshot = try encodeSnapshot(source)

            let sink = RecordingSink()
            let controller = try TerminalController(
                sid: "s1", cols: fixture.columns, rows: fixture.rows, maxScrollback: 10_000, colors: nil, sink: sink
            )
            await controller.setViewGrid(.init(cols: fixture.columns, rows: fixture.rows, cellWidthPx: 16, cellHeightPx: 34))
            await controller.attach(snapshot: GhosttySystem.libraryVersion)
            await controller.receiveSnapshot(snapshot, done: true)
            #expect(await controller.phase == .live)
            await controller.receiveOutput(Array(fixture.stream[split...]))

            let actual = await controller.withTerminal { $0.normalizedScreenLines() }
            #expect(actual == expected, "\(fixture.name): split at \(split) of \(fixture.stream.count)")
        }
    }
}
