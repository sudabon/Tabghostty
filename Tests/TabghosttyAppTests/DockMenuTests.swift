import AppKit
import Shell
import Testing
@testable import TabghosttyApp

/// spec: attention-switcher「Attention Dock menu」— Dock のメニューの組み立て（add-attention-dock-menu tasks 2.1、design D2）。
@MainActor
@Suite struct DockMenuTests {
    private let items = [
        AttentionDockItem(sessionID: "s5", title: "app — Claude Code"),
        AttentionDockItem(sessionID: "s2", title: "API の修正 — Codex"),
    ]

    // Scenario: Nothing blocked — 項目が無ければ何も足さない（Dock の標準の項目だけ）。
    @Test func emptyItemsGiveNoMenu() {
        #expect(DockMenu.make(items: [], isEnabled: true, target: NSObject()) == nil)
        #expect(DockMenu.make(items: [], isEnabled: false, target: NSObject()) == nil)
    }

    // Scenario: Oldest blocked first — 無効の見出しの後に、項目が同じ順で並ぶ。
    @Test func headingThenItemsInOrder() throws {
        let target = NSObject()
        let menu = try #require(DockMenu.make(items: items, isEnabled: true, target: target))
        #expect(!menu.autoenablesItems)
        #expect(menu.items.count == 3)

        let heading = try #require(menu.items.first)
        #expect(heading.title == "入力待ちのタブ")
        #expect(!heading.isEnabled)
        #expect(heading.action == nil)

        let tabItems = Array(menu.items.dropFirst())
        #expect(tabItems.map(\.title) == ["app — Claude Code", "API の修正 — Codex"])
        #expect(tabItems.map { $0.representedObject as? String } == ["s5", "s2"])
        for item in tabItems {
            #expect(item.action == #selector(DockMenuActions.selectTabFromDockMenu(_:)))
            #expect(item.target === target)
            #expect(item.isEnabled)
            #expect(item.keyEquivalent == "")
        }
    }

    // Scenario: Startup failure screen — 起動中・起動失敗の画面（`shell` が無い）では何も足さない。
    @Test func noDockMenuBeforeConnecting() {
        #expect(AppDelegate().applicationDockMenu(NSApplication.shared) == nil)
    }

    // Scenario: Sheet open — シートを開いている間は、項目を出すが無効にする。
    @Test func itemsAreDisabledWhenNotEnabled() throws {
        let menu = try #require(DockMenu.make(items: items, isEnabled: false, target: NSObject()))
        #expect(!menu.autoenablesItems)
        #expect(menu.items.count == 3)
        #expect(menu.items.allSatisfy { !$0.isEnabled })
        #expect(menu.items.dropFirst().map(\.title) == ["app — Claude Code", "API の修正 — Codex"])
    }
}
