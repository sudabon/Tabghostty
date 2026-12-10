import Foundation
import os
import Testing
import TerminalCore
@testable import DaemonClient

/// spec: daemon-connection「Activate frame」（add-automation-cli tasks 9.1–9.2、design D9）。
@Suite(.serialized) struct ActivateFrameTests {
    @Test func activateFrameDecodesAndMalformedOnesAreUnknown() {
        #expect(ServerFrame.decode(Data(#"{"t":"activate","sid":"s1"}"#.utf8)) == .activate(sid: "s1"))
        #expect(ServerFrame.decode(Data(#"{"t":"activate","sid":"s1","future":{"x":1}}"#.utf8)) == .activate(sid: "s1"))
        #expect(ServerFrame.decode(Data(#"{"t":"activate"}"#.utf8)) == .unknown(type: "activate"))
        #expect(ServerFrame.decode(Data(#"{"t":"activate","sid":7}"#.utf8)) == .unknown(type: "activate"))
        #expect(ServerFrame.decode(Data(#"{"t":"activate","sid":null}"#.utf8)) == .unknown(type: "activate"))
    }

    /// 一覧の反映（`SessionStore`）は `activate` で何も変えない（選ぶのは `onActivateRequest` を受けた側）。
    @MainActor @Test func theStoreIgnoresActivate() {
        let store = SessionStore()
        var changes = 0
        store.onChange = { changes += 1 }
        store.apply(.sessions([SessionInfo(id: "a"), SessionInfo(id: "b")]))
        store.apply(.activate(sid: "b"))
        #expect(store.activeSessionID == "a")
        #expect(changes == 1)
    }

    /// `activate` は `onActivateRequest` に届き、形の合わない `activate` の後の `output` も届く。
    @MainActor @Test func activateFromTheDaemonReachesTheCoordinator() async throws {
        let daemon = try MockDaemon(sessions: [MockDaemon.session("s1"), MockDaemon.session("s2")]) { sid, _ in
            [MockDaemon.replay(sid, "ready-\(sid)", done: true)]
        }
        try await daemon.start()
        defer { daemon.stop() }
        let connection = WSConnection(port: daemon.server.port, token: "token", sleep: { _ in try await Task.sleep(for: .milliseconds(20)) })
        let coordinator = SessionCoordinator(connection: connection, api: MockSessionAPI()) { sid, sink in
            try TerminalController(sid: sid, maxScrollback: 1000, colors: nil, sink: sink)
        }
        coordinator.viewGrid = TerminalController.GridSize(cols: 100, rows: 30, cellWidthPx: 16, cellHeightPx: 34)
        let requested = OSAllocatedUnfairLock(initialState: [String]())
        coordinator.onActivateRequest = { sid in requested.withLock { $0.append(sid) } }
        await coordinator.start()
        defer { Task { await coordinator.stop() } }

        #expect(await waitUntil { await coordinator.activeController?.plainText().contains("ready-s1") == true })
        daemon.server.sendToLatest(json: ["t": "activate", "sid": "s2"])
        daemon.server.sendToLatest(json: ["t": "activate"])
        daemon.server.sendToLatest(json: MockDaemon.output("s1", " live"))
        #expect(await waitUntil { await coordinator.activeController?.plainText().contains("ready-s1 live") == true })
        #expect(requested.withLock { $0 } == ["s2"])
        #expect(coordinator.isConnected)
    }
}
