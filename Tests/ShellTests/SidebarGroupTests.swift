import AppKit
import DaemonClient
import DesktopSupport
import Testing
@testable import Shell

@MainActor
@Suite(.serialized) struct SidebarGroupTests {
    private func rows(_ layout: TabLayout, folded: Set<UUID> = []) -> [SidebarRow] {
        SidebarRow.build(count: layout.ids.count, layout: layout, folded: folded)
    }

    @Test func sectionsKeepTheCompleteOrder() {
        let x = TabGroup(name: "X", members: ["a", "b"])
        let empty = TabGroup(name: "Empty")
        let y = TabGroup(name: "Y", members: ["c"])
        var l = TabLayout(revision: "r", ids: ["a", "c", "b"], groups: [])
        #expect(rows(l) == [.tab(0), .tab(1), .tab(2)])
        l.groups = [x, empty, y]
        #expect(rows(l) == [.header(x.id, 0..<1), .tab(0), .header(empty.id, 1..<1),
                            .header(y.id, 1..<2), .tab(1), .header(x.id, 2..<3), .tab(2), .header(nil, 3..<3)])
        #expect(rows(l, folded: [x.id]).filter { if case .tab = $0 { true } else { false } } == [.tab(1)])
        l.groups = [empty]
        #expect(rows(l) == [.header(empty.id, 0..<0), .header(nil, 0..<3), .tab(0), .tab(1), .tab(2)])
        l.ids = []
        #expect(rows(l) == [.header(empty.id, 0..<0), .header(nil, 0..<0)])
    }

    private func harness(_ defaults: UserDefaults) throws -> ShellHarness {
        let h = try ShellHarness()
        h.shell.sidebar.folds = GroupFolds(defaults: defaults)
        return h
    }

    private func header(_ h: ShellHarness) throws -> TabGroupHeader {
        try #require(h.shell.sidebar.tableView.view(atColumn: 0, row: 0, makeIfNecessary: true) as? TabGroupHeader)
    }

    @Test func namesCompositionCancellationAndDissolve() async throws {
        let suite = UUID().uuidString
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let h = try harness(defaults)
        let tabs = [session("a", state: "running"), session("b"), session("c")]
        let base = TabLayout(revision: "r", ids: ["a", "b", "c"], groups: [])
        await h.deliver(.hello(caps: ["tab_groups"]))
        await h.deliver(.sessions(tabs), layout: base)
        let sidebar = h.shell.sidebar
        sidebar.onNameGroup?(nil)
        let editor = try #require(h.shell.activeMemoEditor)
        for invalid in [" ", " 未分類 ", "a\nb", "a\u{0}b", String(repeating: "🙂", count: 31)] {
            editor.text = invalid
            editor.saveMemo(nil)
            #expect(editor.errorText != nil && !editor.isSaving)
        }
        let composing = NSTextView()
        composing.setMarkedText("仮", selectedRange: NSRange(location: 1, length: 0),
                               replacementRange: NSRange(location: NSNotFound, length: 0))
        #expect(!editor.control(NSTextField(), textView: composing, doCommandBy: #selector(NSResponder.insertNewline(_:))))
        editor.cancel(nil)
        #expect(h.api.calls.isEmpty)
        let name = String(repeating: "🙂", count: 30)
        let created = try #require(base.naming(nil, text: "  \(name)  "))
        #expect(created.groups.first?.name == name)
        let x = TabGroup(name: "X", members: ["a", "b"])
        var layout = base
        layout.groups = [x]
        await h.deliver(.sessions(tabs), layout: layout)
        let button = try header(h)
        #expect(button.menu?.items.map(\.title) == ["名前を変更", "グループを解除"])
        button.onRename?()
        let rename = try #require(h.shell.activeMemoEditor)
        rename.text = "  開発  "
        rename.saveMemo(nil)
        #expect(await waitUntil { h.api.updates.count == 1 })
        #expect(h.api.updates.first?.groups == [TabGroup(id: x.id, name: "開発", members: x.members)])
        let terminal = h.coordinator.controller(for: "a")
        button.onDissolve?()
        #expect(await waitUntil { h.api.updates.count == 2 })
        let dissolved = try #require(h.api.updates.last)
        #expect(dissolved.ids == ["c", "a", "b"] && dissolved.groups.isEmpty)
        await h.deliver(.sessions([tabs[2], tabs[0], tabs[1]]), layout: dissolved)
        #expect(h.store.activeSessionID == "a" && h.coordinator.controller(for: "a") === terminal)
        #expect(h.store.activeSession?.state == "running")
    }

    @Test func foldingPersistsAndOnlyExplicitSelectionReveals() async throws {
        let suite = UUID().uuidString
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let x = TabGroup(name: "X", members: ["a", "b"])
        let y = TabGroup(name: "Y", members: ["c"])
        var l = TabLayout(revision: "1", ids: ["a", "b", "c"], groups: [x, y])
        let tabs = [session("a"), SessionInfo(id: "b", agent: "claude", agentState: "blocked"), session("c")]
        let first = try harness(defaults)
        await first.deliver(.hello(caps: ["tab_groups"]))
        await first.deliver(.sessions(tabs), layout: l)
        first.shell.select("a")
        first.shell.sidebar.toggleGroup(x.id)
        #expect(first.window.firstResponder === first.terminalView)
        first.shell.toggleSidebar(animated: false)
        await first.deliver(.sessions(tabs))
        let h = try harness(defaults)
        let sidebar = h.shell.sidebar
        await h.deliver(.hello(caps: ["tab_groups", "undo_close"]))
        await h.deliver(.sessions(tabs), layout: l)
        #expect(!h.shell.splitViewController.isSidebarCollapsed)
        #expect(h.store.activeSessionID == "a" && sidebar.folds.ids == [x.id])
        h.shell.unread.markUnread("b")
        await h.deliver(.output(sid: "a", data: [65]))
        l.groups[0].name = "開発"
        await h.deliver(.sessions(tabs), layout: l)
        let button = try header(h)
        #expect(button.accessibilityLabel() == "開発、選択中、未読あり")
        #expect(!button.isAccessibilityExpanded())
        #expect(h.dock.badgeLabel == "1")
        #expect(h.shell.attentionDockItems().first?.sessionID == "b")
        sidebar.toggleGroup(y.id)
        #expect(h.shell.selectTab(atPosition: 2))
        #expect(h.store.activeSessionID == "b" && sidebar.folds.ids == [y.id])
        #expect(h.window.firstResponder === h.terminalView && h.dock.badgeLabel == nil)
        #expect(h.coordinator.attachedSessionIDs == ["a", "b", "c"])
        h.shell.chord.onAction?(.next)
        #expect(h.store.activeSessionID == "c" && sidebar.folds.ids.isEmpty)
        for action in ["previous", "attention", "dock", "notification", "cli"] {
            h.shell.select("c")
            sidebar.toggleGroup(x.id)
            let key = h.window.isKeyWindow
            switch action {
            case "previous": h.shell.chord.onAction?(.prev)
            case "attention": h.shell.selectFirstAttentionTab()
            case "dock": h.shell.select(try #require(h.shell.attentionDockItems().first?.sessionID))
            case "notification":
                let activation = NotificationActivationCoordinator()
                activation.receive(sessionID: "b") { _ in Issue.record("too early") }
                activation.markReady { h.shell.select($0) }
            default:
                await h.deliver(.activate(sid: "b"))
                #expect(h.window.isKeyWindow == key)
            }
            #expect(h.store.activeSessionID == "b" && sidebar.folds.ids.isEmpty)
            #expect(h.window.firstResponder === h.terminalView)
        }
        sidebar.toggleGroup(x.id)
        await h.coordinator.reopenClosedSession()
        #expect(sidebar.folds.ids == [x.id])
        l.ids.append("reopened")
        l.groups[0].members.append("reopened")
        await h.deliver(.sessions(tabs + [session("reopened")]), layout: l)
        #expect(h.store.activeSessionID == "reopened" && sidebar.folds.ids.isEmpty)
        sidebar.toggleGroup(x.id)
        await h.deliver(.sessions(tabs + [session("reopened")]), layout: l)
        #expect(sidebar.folds.ids == [x.id])
        l.groups.removeFirst()
        await h.deliver(.sessions(tabs + [session("reopened")]), layout: l)
        #expect(GroupFolds(defaults: defaults).ids.isEmpty)
    }
}
