import DaemonClient
import Foundation
import Testing
@testable import Shell

/// spec: attention-switcher「Attention order」（add-attention-switcher tasks 2.1、design D1〜D4）。
@Suite struct AttentionOrderTests {
    private func tab(_ id: String, _ state: String = "", since: String = "", agent: String = "claude") -> SessionInfo {
        SessionInfo(id: id, agent: agent, agentState: state, agentStateSince: since)
    }

    private func order(_ sessions: [SessionInfo], unread: Set<String> = [], active: String? = nil) -> [String] {
        Attention.order(sessions: sessions, unread: unread, activeID: active).map(\.sessionID)
    }

    private struct Row {
        var name: String
        var sessions: [SessionInfo]
        var unread: Set<String> = []
        var active: String?
        var expected: [String]
    }

    @Test func orderFollowsTheGroupsAndTimes() {
        let rows: [Row] = [
            // Scenario: Oldest blocked first
            Row(name: "oldest blocked first", sessions: [
                tab("1"), tab("2", "blocked", since: "2026-12-09T10:05:00Z"), tab("3", "working"),
                tab("4"), tab("5", "blocked", since: "2026-12-09T10:01:00Z"),
            ], expected: ["5", "2", "3"]),
            // Scenario: Group precedence
            Row(name: "group precedence", sessions: [
                tab("1", "working", since: "2026-12-09T09:00:00Z"),
                tab("2", "none"),
                tab("3", "done", since: "2026-12-09T09:00:00Z"),
                tab("4", "error", since: "2026-12-09T10:00:00Z"),
                tab("5", "blocked", since: "2026-12-09T11:00:00Z"),
            ], unread: ["2", "3"], expected: ["5", "4", "3", "2", "1"]),
            Row(name: "error oldest first", sessions: [
                tab("a", "error", since: "2026-12-09T10:02:00Z"), tab("b", "error", since: "2026-12-09T10:01:00Z"),
            ], expected: ["b", "a"]),
            Row(name: "unread done oldest first", sessions: [
                tab("a", "done", since: "2026-12-09T10:02:00Z"), tab("b", "done", since: "2026-12-09T10:01:00Z"),
            ], unread: ["a", "b"], expected: ["b", "a"]),
            Row(name: "missing or unparsable time goes last", sessions: [
                tab("a", "blocked"), tab("b", "blocked", since: "yesterday"), tab("c", "blocked", since: "2026-12-09T10:01:00Z"),
            ], expected: ["c", "a", "b"]),
            Row(name: "fractional seconds are read", sessions: [
                tab("a", "blocked", since: "2026-12-09T10:01:00.500Z"), tab("b", "blocked", since: "2026-12-09T10:01:00Z"),
            ], expected: ["b", "a"]),
            Row(name: "equal times keep the sidebar order", sessions: [
                tab("a", "blocked", since: "2026-12-09T10:01:00Z"), tab("b", "blocked", since: "2026-12-09T10:01:00Z"),
            ], expected: ["a", "b"]),
            Row(name: "unread and working keep the sidebar order", sessions: [
                tab("a", "working", since: "2026-12-09T10:05:00Z"), tab("b", "idle"), tab("c", "working", since: "2026-12-09T10:01:00Z"),
                tab("d", "none"),
            ], unread: ["d", "b"], expected: ["b", "d", "a", "c"]),
            // Scenario: Read done and idle tabs are left out
            Row(name: "read done, idle, none, empty, unknown are left out", sessions: [
                tab("a", "done", since: "2026-12-09T10:01:00Z"), tab("b", "idle"), tab("c", "none"), tab("d", ""), tab("e", "thinking"),
            ], expected: []),
            Row(name: "unread idle and none are in the unread group", sessions: [
                tab("a", "working"), tab("b", "idle"), tab("c", "none"), tab("d", "", agent: ""), tab("e", "thinking"),
            ], unread: ["b", "c", "d", "e"], expected: ["b", "c", "d", "e", "a"]),
            // Scenario: One row per tab
            Row(name: "blocked and unread is listed once", sessions: [
                tab("1", "working"), tab("4", "blocked", since: "2026-12-09T10:01:00Z"),
            ], unread: ["4"], expected: ["4", "1"]),
            // Scenario: Active tab is left out
            Row(name: "active tab is left out", sessions: [
                tab("a", "blocked", since: "2026-12-09T10:01:00Z"), tab("b", "blocked", since: "2026-12-09T10:02:00Z"),
            ], active: "a", expected: ["b"]),
            // Scenario: Daemon without program status
            Row(name: "daemon without program status", sessions: [
                tab("1", "idle"), tab("2", "working"), tab("3", "none"), tab("4", "blocked", since: "2026-12-09T10:01:00Z"),
            ], unread: ["3"], expected: ["4", "3", "2"]),
            Row(name: "empty list", sessions: [], expected: []),
        ]
        for row in rows {
            #expect(order(row.sessions, unread: row.unread, active: row.active) == row.expected, "\(row.name)")
        }
    }

    @Test func entriesCarryTheirGroup() {
        let entries = Attention.order(sessions: [
            tab("w", "working"), tab("u", "idle"), tab("d", "done"), tab("e", "error"), tab("b", "blocked"),
        ], unread: ["u", "d"], activeID: nil)
        #expect(entries == [
            AttentionEntry(sessionID: "b", group: .blocked),
            AttentionEntry(sessionID: "e", group: .error),
            AttentionEntry(sessionID: "d", group: .doneUnread),
            AttentionEntry(sessionID: "u", group: .unread),
            AttentionEntry(sessionID: "w", group: .working),
        ])
    }

    // F1 の無いデーモン（idle / working / blocked / none だけ）では、error と done の群が空。
    @Test func daemonWithoutProgramStatusHasNoErrorOrDoneGroup() {
        let states = ["idle", "working", "blocked", "none"]
        let sessions = (0..<12).map { tab("t\($0)", states[$0 % states.count], since: "2026-12-09T10:0\($0 % 10):00Z") }
        let groups = Set(Attention.order(sessions: sessions, unread: ["t0", "t3", "t5"], activeID: "t1").map(\.group))
        #expect(!groups.contains(.error))
        #expect(!groups.contains(.doneUnread))
        #expect(groups == [.blocked, .unread, .working])
    }

    @Test func sinceIsReadAsRFC3339() {
        #expect(Attention.parseSince("2026-12-09T10:01:00Z") == Date(timeIntervalSince1970: 1_796_810_460))
        #expect(Attention.parseSince("2026-12-09T19:01:00+09:00") == Date(timeIntervalSince1970: 1_796_810_460))
        #expect(Attention.parseSince("") == nil)
        #expect(Attention.parseSince("2026-12-09") == nil)
        #expect(Attention.parseSince("soon") == nil)
    }
}

/// spec: attention-switcher「Attention popover」の行の内容（tasks 2.3、design D10）。
@Suite struct AttentionRowModelTests {
    private let now = Date(timeIntervalSince1970: 1_796_810_460 + 125)  // 2026-12-09T10:03:05Z
    private let since = "2026-12-09T10:01:00Z"

    private func row(
        _ session: SessionInfo,
        group: AttentionGroup = .blocked,
        position: Int = 1
    ) -> AttentionRowModel {
        AttentionRowModel(entry: AttentionEntry(sessionID: session.id, group: group), session: session, position: position, now: now)
    }

    // Scenario: Row contents
    @Test func rowShowsNumberDirectoryAgentStateAndElapsed() {
        let model = row(SessionInfo(
            id: "7", cwd: "/Users/me/src/app", command: "claude", agent: "claude", agentState: "blocked", agentStateSince: since
        ), position: 7)
        #expect(model.id == "7")
        #expect(model.number == 7)
        #expect(model.title == "app")
        #expect(model.program == "Claude Code")
        #expect(model.state == "blocked")
        #expect(model.message == nil)
        #expect(model.elapsed == "2:05")
    }

    @Test func numbersStopAfterNine() {
        let session = SessionInfo(id: "a", agent: "claude", agentState: "working", agentStateSince: since)
        #expect(row(session, group: .working, position: 1).number == 1)
        #expect(row(session, group: .working, position: 9).number == 9)
        #expect(row(session, group: .working, position: 10).number == nil)
        #expect(row(session, group: .working, position: 12).number == nil)
    }

    // Scenario: Memo is preferred — 1 行目を前後の空白を削って出す。空白だけのメモはディレクトリ。
    @Test func memoFirstLineIsPreferredOverTheDirectory() {
        func title(_ memo: String) -> String {
            row(SessionInfo(id: "a", cwd: "/Users/me/src/app", memo: memo, agent: "claude", agentState: "blocked")).title
        }
        #expect(title(" API の修正 ") == "API の修正")
        #expect(title("API の修正\n2 行目") == "API の修正")
        #expect(title("\n  先頭の空行  \n次") == "先頭の空行")
        #expect(title("   \n ") == "app")
        #expect(title("") == "app")
        #expect(row(SessionInfo(id: "h", cwd: "/Users/me", agent: "claude", agentState: "blocked")).title == "~")
    }

    // エージェントの状態があればエージェント名、none・空ならコマンド（空なら zsh）。
    @Test func agentNameOrCommand() {
        #expect(row(SessionInfo(id: "a", command: "codex", agent: "codex", agentState: "working"), group: .working).program == "Codex")
        #expect(row(SessionInfo(id: "a", agent: "generic", agentState: "blocked")).program == "Generic TUI")
        #expect(row(SessionInfo(id: "a", agent: "aider", agentState: "blocked")).program == "aider")
        #expect(row(SessionInfo(id: "a", command: "make test", agent: "", agentState: "none"), group: .unread).program == "make test")
        #expect(row(SessionInfo(id: "a", command: "make test", agent: "", agentState: ""), group: .unread).program == "make test")
        #expect(row(SessionInfo(id: "a", command: "", agentState: "none"), group: .unread).program == "zsh")
    }

    // 状態: 群が blocked / error / done / working なら agent_state の値、未読の群は「未読」。
    @Test func stateIsTheAgentStateOrUnread() {
        #expect(row(SessionInfo(id: "a", agentState: "error", agentStateSince: since), group: .error).state == "error")
        #expect(row(SessionInfo(id: "a", agentState: "done", agentStateSince: since), group: .doneUnread).state == "done")
        #expect(row(SessionInfo(id: "a", agentState: "working", agentStateSince: since), group: .working).state == "working")
        #expect(row(SessionInfo(id: "a", agentState: "idle"), group: .unread).state == "未読")
    }

    // Scenario: Message from program status / No message
    @Test func messageIsShownOnlyWhenNotBlank() {
        let failed = SessionInfo(id: "a", agent: "claude", agentState: "error", agentStateSince: since, agentStateMessage: " Tests failed ")
        #expect(row(failed, group: .error).message == "Tests failed")
        #expect(row(SessionInfo(id: "a", agentState: "error", agentStateMessage: "  "), group: .error).message == nil)
        #expect(row(SessionInfo(id: "a", agentState: "error", agentStateMessage: nil), group: .error).message == nil)
    }

    // Scenario: Unread command completion — 未読の群は経過時間を出さない。時刻が無い・読めないときも出さない。
    @Test func elapsedIsOmittedForUnreadAndMissingTimes() {
        let unread = row(SessionInfo(id: "3", command: "make test", agentState: "none", agentStateSince: since), group: .unread)
        #expect(unread.program == "make test")
        #expect(unread.state == "未読")
        #expect(unread.elapsed == nil)
        #expect(row(SessionInfo(id: "a", agentState: "blocked", agentStateSince: "")).elapsed == nil)
        #expect(row(SessionInfo(id: "a", agentState: "blocked", agentStateSince: "later")).elapsed == nil)
        #expect(row(SessionInfo(id: "a", agentState: "working", agentStateSince: since), group: .working).elapsed == "2:05")
        // 時計がずれて未来の時刻なら 0:00。
        #expect(row(SessionInfo(id: "a", agentState: "blocked", agentStateSince: "2026-12-09T11:00:00Z")).elapsed == "0:00")
    }
}

/// spec: attention-switcher「Attention Dock menu」の項目（add-attention-dock-menu tasks 1.1、design D1）。
@Suite struct AttentionDockItemTests {
    private func tab(
        _ id: String,
        _ state: String = "",
        since: String = "",
        agent: String = "claude",
        cwd: String = "/Users/me/src/app",
        memo: String = ""
    ) -> SessionInfo {
        SessionInfo(id: id, cwd: cwd, memo: memo, agent: agent, agentState: state, agentStateSince: since)
    }

    private struct Row {
        var name: String
        var sessions: [SessionInfo]
        var unread: Set<String> = []
        var active: String?
        var expected: [AttentionDockItem]
    }

    private func item(_ id: String, _ title: String) -> AttentionDockItem {
        AttentionDockItem(sessionID: id, title: title)
    }

    @Test func itemsAreTheBlockedTabsInTheAttentionOrder() {
        let rows: [Row] = [
            // Scenario: Oldest blocked first — working・未読は出ない。
            Row(name: "oldest blocked first", sessions: [
                tab("1"), tab("2", "blocked", since: "2026-12-09T10:05:00Z"), tab("3", "working"),
                tab("4", "idle"), tab("5", "blocked", since: "2026-12-09T10:01:00Z"),
            ], unread: ["4"], expected: [item("5", "app — Claude Code"), item("2", "app — Claude Code")]),
            Row(name: "error, unread done, unread and working are left out", sessions: [
                tab("e", "error", since: "2026-12-09T10:00:00Z"),
                tab("d", "done", since: "2026-12-09T10:00:00Z"),
                tab("u", "none"),
                tab("w", "working", since: "2026-12-09T10:00:00Z"),
                tab("b", "blocked", since: "2026-12-09T11:00:00Z"),
            ], unread: ["d", "u"], expected: [item("b", "app — Claude Code")]),
            Row(name: "missing or unparsable time goes last", sessions: [
                tab("a", "blocked"), tab("b", "blocked", since: "yesterday"), tab("c", "blocked", since: "2026-12-09T10:01:00Z"),
            ], expected: [item("c", "app — Claude Code"), item("a", "app — Claude Code"), item("b", "app — Claude Code")]),
            Row(name: "equal times keep the sidebar order", sessions: [
                tab("a", "blocked", since: "2026-12-09T10:01:00Z", cwd: "/x/one"),
                tab("b", "blocked", since: "2026-12-09T10:01:00Z", cwd: "/x/two"),
            ], expected: [item("a", "one — Claude Code"), item("b", "two — Claude Code")]),
            // Scenario: Active tab is left out
            Row(name: "active tab is left out", sessions: [
                tab("a", "blocked", since: "2026-12-09T10:01:00Z"), tab("b", "working"),
            ], active: "a", expected: []),
            // Scenario: Item title — メモが無ければ作業ディレクトリの最後の要素。
            Row(name: "title from the directory", sessions: [
                tab("7", "blocked", since: "2026-12-09T10:01:00Z", cwd: "/Users/me/src/app"),
            ], expected: [item("7", "app — Claude Code")]),
            // Scenario: Memo is preferred — 1 行目を前後の空白を削って使う。
            Row(name: "memo is preferred", sessions: [
                tab("m", "blocked", agent: "codex", memo: " API の修正 "),
                tab("n", "blocked", agent: "codex", memo: "\n  2 行目が先頭  \n3 行目"),
                tab("o", "blocked", agent: "codex", memo: "   \n "),
            ], expected: [item("m", "API の修正 — Codex"), item("n", "2 行目が先頭 — Codex"), item("o", "app — Codex")]),
            Row(name: "agent names", sessions: [
                tab("a", "blocked", agent: "claude"), tab("b", "blocked", agent: "codex"),
                tab("c", "blocked", agent: "generic"), tab("d", "blocked", agent: "aider"),
            ], expected: [
                item("a", "app — Claude Code"), item("b", "app — Codex"),
                item("c", "app — Generic TUI"), item("d", "app — aider"),
            ]),
            // Scenario: Nothing blocked
            Row(name: "nothing blocked", sessions: [
                tab("a", "working"), tab("b", "idle"), tab("c", "error"), tab("d", "done"),
            ], unread: ["b", "d"], expected: []),
            // Scenario: Daemon without program status（brief §1.2）
            Row(name: "daemon without program status", sessions: [
                tab("1", "idle"), tab("2", "working"), tab("3", "none"), tab("4", "blocked", since: "2026-12-09T10:01:00Z"),
            ], unread: ["3"], expected: [item("4", "app — Claude Code")]),
            Row(name: "empty list", sessions: [], expected: []),
        ]
        for row in rows {
            let items = Attention.dockItems(sessions: row.sessions, unread: row.unread, activeID: row.active)
            #expect(items == row.expected, "\(row.name)")
        }
    }

    // ポップオーバーの行と同じ題とエージェント名になる。
    @Test func titleMatchesThePopoverRow() {
        let session = tab("7", "blocked", since: "2026-12-09T10:01:00Z", memo: "直す\n詳細")
        let row = AttentionRowModel(
            entry: AttentionEntry(sessionID: "7", group: .blocked), session: session, position: 1, now: Date()
        )
        let items = Attention.dockItems(sessions: [session], unread: [], activeID: nil)
        #expect(items == [item("7", "\(row.title) — \(row.program)")])
    }
}

/// spec: attention-switcher「Attention popover keyboard operation」（tasks 6.1、design D5）。
@Suite struct AttentionNavigationTests {
    // 開いたとき先頭を選ぶ。
    @Test func openingSelectsTheFirstRow() {
        #expect(AttentionNavigation(ids: ["a", "b"]).selectedID == "a")
        #expect(AttentionNavigation(ids: []).selectedID == nil)
    }

    // Scenario: Arrows — ↑↓ は 1 行ずつ動き、端で止まる。
    @Test func arrowsMoveAndStopAtTheEnds() {
        var nav = AttentionNavigation(ids: ["a", "b", "c"])
        #expect(nav.handle(.up) == .ignored)
        #expect(nav.selectedID == "a")
        #expect(nav.handle(.down) == .moved)
        #expect(nav.handle(.down) == .moved)
        #expect(nav.selectedID == "c")
        #expect(nav.handle(.down) == .ignored)
        #expect(nav.selectedID == "c")
        #expect(nav.handle(.enter) == .choose("c"))
        #expect(nav.handle(.up) == .moved)
        #expect(nav.selectedID == "b")
    }

    // Scenario: Digit / Digit without a row
    @Test func digitsChooseTheNumberedRow() {
        var nav = AttentionNavigation(ids: ["a", "b", "c", "d"])
        #expect(nav.handle(.digit(3)) == .choose("c"))
        #expect(nav.handle(.digit(1)) == .choose("a"))
        #expect(nav.handle(.digit(5)) == .ignored)
        #expect(nav.handle(.digit(0)) == .ignored)
        #expect(nav.selectedID == "a")
        let twelve = AttentionNavigation(ids: (1...12).map { "t\($0)" })
        var many = twelve
        #expect(many.handle(.digit(9)) == .choose("t9"))
        #expect(many.handle(.digit(10)) == .ignored)
    }

    // Scenario: Escape（cancelOperation: も同じ）。
    @Test func escapeCloses() {
        var nav = AttentionNavigation(ids: ["a"])
        #expect(nav.handle(.escape) == .close)
        var empty = AttentionNavigation(ids: [])
        #expect(empty.handle(.escape) == .close)
    }

    // Scenario: Empty list — Enter・数字・矢印は何もしない。
    @Test func emptyListIgnoresEverythingButEscape() {
        var nav = AttentionNavigation(ids: [])
        for key: AttentionNavigation.Key in [.enter, .digit(1), .up, .down] {
            #expect(nav.handle(key) == .ignored)
        }
        #expect(nav.selectedID == nil)
    }

    // Scenario: List changes while open — 選択は ID で引き継ぎ、消えたら先頭。
    @Test func selectionFollowsTheIDWhenTheRowsChange() {
        var nav = AttentionNavigation(ids: ["a", "b", "c"])
        _ = nav.handle(.down)
        #expect(nav.selectedID == "b")
        nav.update(ids: ["b", "c"])
        #expect(nav.selectedID == "b")
        #expect(nav.selectedIndex == 0)
        nav.update(ids: ["x", "c", "b"])
        #expect(nav.selectedID == "b")
        nav.update(ids: ["x", "c"])
        #expect(nav.selectedID == "x")
        nav.update(ids: [])
        #expect(nav.selectedID == nil)
        nav.update(ids: ["y"])
        #expect(nav.selectedID == "y")
    }

    // クリックで選んだ行に合わせる（無い ID は無視）。
    @Test func selectingAnIDMovesTheSelection() {
        var nav = AttentionNavigation(ids: ["a", "b"])
        nav.select(id: "b")
        #expect(nav.selectedID == "b")
        nav.select(id: "zzz")
        #expect(nav.selectedID == "b")
    }
}
