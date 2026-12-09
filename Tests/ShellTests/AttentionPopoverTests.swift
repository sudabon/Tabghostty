import AppKit
import DaemonClient
import Foundation
import Testing
@testable import Shell

/// spec: attention-switcher「Attention popover」「Attention popover keyboard operation」（tasks 6.2）。
@MainActor
@Suite struct AttentionPopoverControllerTests {
    private let now = Date(timeIntervalSince1970: 1_796_810_460 + 125)  // 2026-12-09T10:03:05Z

    private func rows(_ sessions: [SessionInfo], unread: Set<String> = []) -> [AttentionRowModel] {
        let byID = Dictionary(uniqueKeysWithValues: sessions.map { ($0.id, $0) })
        return Attention.order(sessions: sessions, unread: unread, activeID: nil).enumerated().map { index, entry in
            AttentionRowModel(entry: entry, session: byID[entry.sessionID]!, position: index + 1, now: now)
        }
    }

    private func blocked(_ id: String, cwd: String, since: String = "2026-12-09T10:01:00Z") -> SessionInfo {
        SessionInfo(id: id, cwd: cwd, command: "claude", agent: "claude", agentState: "blocked", agentStateSince: since)
    }

    private func event(_ characters: String, keyCode: UInt16, flags: NSEvent.ModifierFlags = []) -> NSEvent {
        NSEvent.keyEvent(
            with: .keyDown, location: .zero, modifierFlags: flags, timestamp: 0, windowNumber: 0, context: nil,
            characters: characters, charactersIgnoringModifiers: characters, isARepeat: false, keyCode: keyCode
        )!
    }

    private func makeController(_ rows: [AttentionRowModel]) -> (AttentionPopoverController, Recorder) {
        let controller = AttentionPopoverController(palette: .dark)
        let recorder = Recorder()
        controller.onChoose = { recorder.chosen.append($0) }
        controller.onClose = { recorder.closed += 1 }
        controller.setRows(rows)
        controller.loadViewIfNeeded()
        return (controller, recorder)
    }

    final class Recorder {
        var chosen: [String] = []
        var closed = 0
    }

    // Scenario: Nothing waiting
    @Test func emptyListShowsTheMessage() {
        let (controller, recorder) = makeController([])
        #expect(controller.isShowingEmptyText)
        #expect(AttentionPopoverController.emptyText == "対応待ちのタブはありません")
        #expect(controller.displayedRowCount == 0)
        // Scenario: Empty list — Enter・数字・矢印では何もしない。
        controller.keyResponder.keyDown(with: event("\r", keyCode: 0x24))
        controller.keyResponder.keyDown(with: event("1", keyCode: 0x12))
        controller.keyResponder.keyDown(with: event("\u{F701}", keyCode: 0x7D))
        #expect(recorder.chosen.isEmpty)
        #expect(recorder.closed == 0)
    }

    // Scenario: Row contents / Message from program status / Unread command completion
    @Test func rowsShowTheirContents() throws {
        var failed = SessionInfo(id: "e", cwd: "/Users/me/src/lib", agent: "codex", agentState: "error", agentStateSince: "2026-12-09T10:02:00Z")
        failed.agentStateMessage = "Tests failed"
        let finished = SessionInfo(id: "u", cwd: "/Users/me/src/web", command: "make test", agentState: "none")
        let (controller, _) = makeController(rows([finished, failed, blocked("7", cwd: "/Users/me/src/app")], unread: ["u"]))
        #expect(!controller.isShowingEmptyText)
        #expect(controller.displayedRowCount == 3)
        #expect(controller.displayedTexts(at: 0) == .init(number: "1", title: "app", detail: "Claude Code", state: "blocked", elapsed: "2:05"))
        #expect(controller.displayedTexts(at: 1) == .init(number: "2", title: "lib", detail: "Codex — Tests failed", state: "error", elapsed: "1:05"))
        #expect(controller.displayedTexts(at: 2) == .init(number: "3", title: "web", detail: "make test", state: "未読", elapsed: ""))
        #expect(controller.selectedID == "7")
    }

    // 10 行目からは番号を出さない。
    @Test func rowsAfterTheNinthHaveNoNumber() {
        let sessions = (1...11).map { blocked("t\($0)", cwd: "/Users/me/t\($0)", since: String(format: "2026-12-09T10:%02d:00Z", $0)) }
        let (controller, recorder) = makeController(rows(sessions))
        #expect(controller.displayedRowCount == 11)
        #expect(controller.displayedTexts(at: 8)?.number == "9")
        #expect(controller.displayedTexts(at: 9)?.number == "")
        #expect(controller.displayedTexts(at: 10)?.number == "")
        // 高さは上限に収める。
        controller.maxHeight = 200
        #expect(controller.preferredContentSize.height <= 200)
        // Scenario: Digit — 数字で 9 行目を選ぶ。テンキーの数字も同じ。
        controller.keyResponder.keyDown(with: event("9", keyCode: 0x19))
        controller.keyResponder.keyDown(with: event("2", keyCode: 0x54, flags: .numericPad))
        #expect(recorder.chosen == ["t9", "t2"])
    }

    // Scenario: Arrows / Two keystrokes / Digit without a row / Escape
    @Test func keysMoveChooseAndClose() {
        let sessions = [blocked("a", cwd: "/a", since: "2026-12-09T10:01:00Z"), blocked("b", cwd: "/b", since: "2026-12-09T10:02:00Z"),
                        blocked("c", cwd: "/c", since: "2026-12-09T10:03:00Z")]
        let (controller, recorder) = makeController(rows(sessions))
        let down = event("\u{F701}", keyCode: 0x7D, flags: [.numericPad, .function])
        controller.keyResponder.keyDown(with: down)
        controller.keyResponder.keyDown(with: down)
        controller.keyResponder.keyDown(with: down)
        #expect(controller.selectedID == "c")
        controller.keyResponder.keyDown(with: event("\r", keyCode: 0x24))
        #expect(recorder.chosen == ["c"])

        controller.keyResponder.keyDown(with: event("\u{F700}", keyCode: 0x7E, flags: [.numericPad, .function]))
        #expect(controller.selectedID == "b")
        // テンキーの Enter。
        controller.keyResponder.keyDown(with: event("\u{3}", keyCode: 0x4C, flags: .numericPad))
        #expect(recorder.chosen == ["c", "b"])

        // 無い番号・修飾キー付きの数字・ほかのキーは何もしない（捨てる）。
        controller.keyResponder.keyDown(with: event("5", keyCode: 0x17))
        controller.keyResponder.keyDown(with: event("1", keyCode: 0x12, flags: .command))
        controller.keyResponder.keyDown(with: event("!", keyCode: 0x12, flags: .shift))
        controller.keyResponder.keyDown(with: event("x", keyCode: 0x07))
        #expect(recorder.chosen == ["c", "b"])
        #expect(recorder.closed == 0)

        controller.keyResponder.keyDown(with: event("\u{1b}", keyCode: 0x35))
        #expect(recorder.closed == 1)
        controller.keyResponder.cancelOperation(nil)
        #expect(recorder.closed == 2)
    }

    // 行のクリックで、その行のタブを選ぶ。
    @Test func clickingARowChoosesIt() {
        let (controller, recorder) = makeController(rows([blocked("a", cwd: "/a"), blocked("b", cwd: "/b", since: "2026-12-09T10:02:00Z")]))
        controller.clickRow(at: 1)
        #expect(recorder.chosen == ["b"])
        #expect(controller.selectedID == "b")
    }

    // Scenario: List changes while open — 行が消えても、選んでいたタブはそのまま。
    @Test func rowsFollowChangesAndKeepTheSelection() {
        let a = blocked("a", cwd: "/a", since: "2026-12-09T10:01:00Z")
        let b = blocked("b", cwd: "/b", since: "2026-12-09T10:02:00Z")
        let (controller, _) = makeController(rows([a, b]))
        controller.handle(.down)
        #expect(controller.selectedID == "b")
        var idle = a
        idle.agentState = "idle"
        controller.setRows(rows([idle, b]))
        #expect(controller.displayedRowCount == 1)
        #expect(controller.displayedTexts(at: 0)?.title == "b")
        #expect(controller.selectedID == "b")
        controller.setRows([])
        #expect(controller.isShowingEmptyText)
    }

    // Control 付きのキーは受けて捨てる（端末に届かない）。Command 付きのキーはメニューに任せる。
    @Test func controlKeysAreSwallowedButCommandKeysAreNot() {
        let (controller, _) = makeController([])
        #expect(controller.keyResponder.performKeyEquivalent(with: event("\u{3}", keyCode: 0x08, flags: .control)))
        #expect(!controller.keyResponder.performKeyEquivalent(with: event(".", keyCode: 0x2F, flags: .command)))
    }
}

/// spec: attention-switcher「Attention popover」の開閉と追従（tasks 6.3、design D5）。
@MainActor
@Suite(.serialized) struct AttentionPopoverShellTests {
    private func agentTab(_ id: String, _ state: String, since: String = "2026-12-09T10:01:00Z") -> SessionInfo {
        var info = session(id, state: "running")
        info.agent = "claude"
        info.agentState = state
        info.agentStateSince = since
        return info
    }

    private func pressCtrlJ(_ harness: ShellHarness) {
        harness.terminalView.keyDown(with: harness.key("\n", keyCode: 0x26, ignoring: "j", flags: .control))
    }

    // Scenario: Pending chord — 開くと保留中のコードを取り消す。
    @Test func openingCancelsThePendingChord() async throws {
        let harness = try ShellHarness(settings: TabSettings(keyBindings: KeyBindings(enabled: true)))
        await harness.liveSessions([agentTab("a", "idle"), agentTab("b", "blocked")])
        var indicator: [String?] = []
        harness.shell.onPendingChordChange = { indicator.append($0) }
        pressCtrlJ(harness)
        #expect(harness.shell.chord.isPending)

        harness.shell.toggleAttentionPopover()
        #expect(harness.shell.isAttentionPopoverShown)
        #expect(!harness.shell.chord.isPending)
        #expect(indicator == ["Ctrl+J …", nil])
        harness.shell.closeAttentionPopover()
    }

    // Scenario: Open / Close with Command-.（メニューから toggle する）。閉じてもアクティブなタブは変わらない。
    @Test func toggleOpensAndClosesWithoutChangingTheActiveTab() async throws {
        let harness = try ShellHarness()
        await harness.liveSessions([agentTab("a", "idle"), agentTab("b", "blocked"), agentTab("c", "working")])
        harness.shell.toggleAttentionPopover()
        let popover = try #require(harness.shell.activeAttentionPopover)
        #expect(popover.rows.map(\.id) == ["b", "c"])
        #expect(popover.selectedID == "b")
        harness.shell.toggleAttentionPopover()
        #expect(!harness.shell.isAttentionPopoverShown)
        #expect(harness.store.activeSessionID == "a")
        #expect(harness.window.firstResponder === harness.terminalView)
    }

    // Scenario: Two keystrokes to the longest-waiting tab — 開いて Enter で、最も長く待っているタブへ移り、閉じる。
    @Test func enterSelectsTheLongestWaitingTabAndCloses() async throws {
        let harness = try ShellHarness()
        var sessions = (1...12).map { agentTab("t\($0)", "idle") }
        sessions[10] = agentTab("t11", "blocked", since: "2026-12-09T09:00:00Z")
        sessions[3] = agentTab("t4", "blocked", since: "2026-12-09T10:00:00Z")
        await harness.liveSessions(sessions)
        harness.shell.unread.markUnread("t11")
        harness.sink.removeAll()

        harness.shell.toggleAttentionPopover()
        let popover = try #require(harness.shell.activeAttentionPopover)
        popover.keyResponder.keyDown(with: harness.key("\r", keyCode: 0x24))
        #expect(harness.store.activeSessionID == "t11")
        #expect(!harness.shell.unread.contains("t11"))
        #expect(!harness.shell.isAttentionPopoverShown)
        #expect(harness.window.firstResponder === harness.terminalView)
        try await Task.sleep(for: .milliseconds(60))
        #expect(harness.sink.inputBytes.isEmpty)
    }

    // Scenario: Digit / Escape — 数字で直接選ぶ。Escape はタブを変えずに閉じる。
    @Test func digitSelectsAndEscapeCloses() async throws {
        let harness = try ShellHarness()
        await harness.liveSessions([agentTab("a", "idle"), agentTab("b", "blocked"), agentTab("c", "working"), agentTab("d", "working")])
        harness.shell.toggleAttentionPopover()
        try #require(harness.shell.activeAttentionPopover).keyResponder.keyDown(with: harness.key("\u{1b}", keyCode: 0x35))
        #expect(!harness.shell.isAttentionPopoverShown)
        #expect(harness.store.activeSessionID == "a")

        harness.shell.toggleAttentionPopover()
        try #require(harness.shell.activeAttentionPopover).keyResponder.keyDown(with: harness.key("3", keyCode: 0x14))
        #expect(harness.store.activeSessionID == "d")
        #expect(!harness.shell.isAttentionPopoverShown)
    }

    // Scenario: List changes while open — 一覧と未読の変化で行が変わり、選んでいたタブはそのまま。
    @Test func rowsFollowTheListAndTheUnreadSet() async throws {
        let harness = try ShellHarness()
        let a = agentTab("a", "idle")
        let b = agentTab("b", "blocked", since: "2026-12-09T10:01:00Z")
        let c = agentTab("c", "blocked", since: "2026-12-09T10:02:00Z")
        await harness.liveSessions([a, b, c])
        harness.shell.toggleAttentionPopover()
        let popover = try #require(harness.shell.activeAttentionPopover)
        #expect(popover.rows.map(\.id) == ["b", "c"])
        popover.handle(.down)
        #expect(popover.selectedID == "c")

        var idle = b
        idle.agentState = "idle"
        await harness.deliver(.sessions([a, idle, c]))
        #expect(popover.rows.map(\.id) == ["c"])
        #expect(popover.selectedID == "c")

        harness.shell.unread.markUnread("b")
        #expect(popover.rows.map(\.id) == ["c", "b"])
        #expect(popover.rows.last?.state == "未読")
        #expect(popover.selectedID == "c")
        harness.shell.closeAttentionPopover()
    }

    // Scenario: Nothing waiting — 開いて「対応待ちのタブはありません」。Enter・1 でタブは変わらない。
    @Test func emptyPopoverDoesNothing() async throws {
        let harness = try ShellHarness()
        await harness.liveSessions([agentTab("a", "blocked"), agentTab("b", "idle")])
        harness.shell.toggleAttentionPopover()
        let popover = try #require(harness.shell.activeAttentionPopover)
        #expect(popover.isShowingEmptyText)
        popover.keyResponder.keyDown(with: harness.key("\r", keyCode: 0x24))
        popover.keyResponder.keyDown(with: harness.key("1", keyCode: 0x12))
        #expect(harness.shell.isAttentionPopoverShown)
        #expect(harness.store.activeSessionID == "a")
        harness.shell.closeAttentionPopover()
    }

    // Scenario: Memo editor open — メモの編集シートを開いている間は開かない。
    @Test func memoEditorBlocksThePopover() async throws {
        let harness = try ShellHarness()
        await harness.liveSessions([agentTab("a", "idle"), agentTab("b", "blocked")])
        harness.shell.editMemo("a")
        let editor = try #require(harness.shell.activeMemoEditor)
        #expect(harness.shell.isModalOpen)
        harness.shell.toggleAttentionPopover()
        #expect(!harness.shell.isAttentionPopoverShown)
        editor.cancel(nil)
        #expect(!harness.shell.isModalOpen)
    }

    // 開いている間だけ、1 秒ごとに経過時間を進める。
    @Test func elapsedTimeAdvancesWhileOpen() async throws {
        let harness = try ShellHarness()
        let since = Date(timeIntervalSinceNow: -65).formatted(.iso8601)
        await harness.liveSessions([agentTab("a", "idle"), agentTab("b", "blocked", since: since)])
        harness.shell.toggleAttentionPopover()
        let popover = try #require(harness.shell.activeAttentionPopover)
        let first = try #require(popover.rows.first?.elapsed)
        #expect(await waitUntil(timeout: .seconds(3)) { popover.rows.first?.elapsed != first })
        harness.shell.closeAttentionPopover()
    }
}
