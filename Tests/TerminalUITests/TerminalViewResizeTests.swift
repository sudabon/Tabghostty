import AppKit
import Testing
import TerminalCore
@testable import TerminalUI

/// spec: terminal-rendering「Grid size follows the view」— ライブドラッグ中の保留と終了時即時確定、非ライブ変更の 50 ms デバウンス。
@MainActor
@Suite struct TerminalViewResizeTests {
    private struct Fixture {
        let window: NSWindow
        let view: TerminalView
    }

    private func viewSize(cols: Int, rows: Int, for view: TerminalView) -> NSSize {
        NSSize(
            width: 2 * GridGeometry.padding + CGFloat(cols) * view.metrics.width,
            height: 2 * GridGeometry.padding + CGFloat(rows) * view.metrics.height
        )
    }

    private func makeFixture(cols: Int = 100, rows: Int = 30) async throws -> Fixture {
        let view = TerminalView(fontFamily: "Menlo", fontSize: 14, palette: .dark, renderer: .coreText)
        let window = NSWindow(
            contentRect: NSRect(x: 0, y: 0, width: 800, height: 500),
            styleMask: [.titled, .resizable],
            backing: .buffered,
            defer: true
        )
        window.isReleasedWhenClosed = false
        window.contentView = view
        let initialSize = viewSize(cols: cols, rows: rows, for: view)
        view.setFrameSize(initialSize)
        let expected = GridGeometry.terminalGrid(viewSize: initialSize, cell: view.metrics)
        #expect(await waitUntil { view.appliedGrid == expected })
        return Fixture(window: window, view: view)
    }

    private func waitUntil(_ condition: @MainActor () -> Bool) async -> Bool {
        for _ in 0..<200 {
            if condition() { return true }
            try? await Task.sleep(for: .milliseconds(5))
        }
        return condition()
    }

    // Scenario: Live window drag defers intermediate resizes until drag ends
    @Test func liveDragDefersIntermediateResizesAndAppliesFinalGridImmediately() async throws {
        let fixture = try await makeFixture(cols: 100, rows: 30)
        var recorded: [TerminalController.GridSize] = []
        fixture.view.onGridChange = { recorded.append($0) }

        let center = NotificationCenter.default
        center.post(name: NSWindow.willStartLiveResizeNotification, object: fixture.window)

        fixture.view.setFrameSize(viewSize(cols: 80, rows: 24, for: fixture.view))
        try await Task.sleep(for: .milliseconds(120))
        fixture.view.setFrameSize(viewSize(cols: 60, rows: 20, for: fixture.view))
        try await Task.sleep(for: .milliseconds(120))
        fixture.view.setFrameSize(viewSize(cols: 120, rows: 40, for: fixture.view))
        try await Task.sleep(for: .milliseconds(120))
        #expect(recorded.isEmpty)

        // ドラッグ終了直後に 50 ms 待たず最終サイズで 1 回だけ呼ばれる。
        center.post(name: NSWindow.didEndLiveResizeNotification, object: fixture.window)
        #expect(recorded.count == 1)
        #expect(recorded.first?.cols == 120)
        #expect(recorded.first?.rows == 40)

        // 追加のデバウンス通知が重複して出ないことも確かめる。
        try await Task.sleep(for: .milliseconds(120))
        #expect(recorded.count == 1)
    }

    // Scenario: Live drag returning to the starting grid sends no resize
    @Test func liveDragReturningToStartingGridDoesNotNotify() async throws {
        let fixture = try await makeFixture(cols: 100, rows: 30)
        var recorded: [TerminalController.GridSize] = []
        fixture.view.onGridChange = { recorded.append($0) }

        let center = NotificationCenter.default
        center.post(name: NSWindow.willStartLiveResizeNotification, object: fixture.window)

        fixture.view.setFrameSize(viewSize(cols: 60, rows: 20, for: fixture.view))
        try await Task.sleep(for: .milliseconds(120))
        fixture.view.setFrameSize(viewSize(cols: 100, rows: 30, for: fixture.view))
        try await Task.sleep(for: .milliseconds(120))
        #expect(recorded.isEmpty)

        center.post(name: NSWindow.didEndLiveResizeNotification, object: fixture.window)
        try await Task.sleep(for: .milliseconds(120))
        #expect(recorded.isEmpty)
        #expect(fixture.view.appliedGrid?.cols == 100)
        #expect(fixture.view.appliedGrid?.rows == 30)
    }

    // Scenario: Non-live resize keeps the 50 ms debounce
    @Test func nonLiveResizeAppliesAfterDebounce() async throws {
        let fixture = try await makeFixture(cols: 100, rows: 30)
        var recorded: [TerminalController.GridSize] = []
        fixture.view.onGridChange = { recorded.append($0) }

        fixture.view.setFrameSize(viewSize(cols: 80, rows: 24, for: fixture.view))
        // 50 ms デバウンス直後はまだ呼ばれない。
        #expect(recorded.isEmpty)

        #expect(await waitUntil { recorded.count == 1 })
        #expect(recorded.count == 1)
        #expect(recorded.first?.cols == 80)
        #expect(recorded.first?.rows == 24)
    }
}
