// Tabghostty: snapshot-attach design D4 / tasks 7.1（spec: daemon-connection「Binary output frames」、
// terminal-session「Attach starts a fresh replay」）。
import Foundation
import GhosttyVt
import os
import Testing
@testable import TerminalCore
@testable import DaemonClient

/// テキストを書いた端末の Terminal Snapshot（デーモンが送るものと同じ形式）。
func makeTerminalSnapshot(_ text: String, cols: Int = 100, rows: Int = 30) throws -> [UInt8] {
    let terminal = try VTTerminal(cols: cols, rows: rows, maxScrollback: 1000)
    terminal.write(Array(text.utf8))
    var pointer: UnsafeMutablePointer<UInt8>?
    var length = 0
    try VTTerminal.check(ghostty_snapshot_encode_alloc(terminal.handle, nil, &pointer, &length), "ghostty_snapshot_encode_alloc")
    defer { ghostty_free(nil, pointer, length) }
    guard let pointer else { return [] }
    return Array(UnsafeBufferPointer(start: pointer, count: length))
}

/// Snapshot を 3 つに分けて、`0x04`・`0x04`・`0x05` のメッセージにする。
func snapshotMessages(_ sid: String, _ snapshot: [UInt8]) -> [Data] {
    let third = snapshot.count / 3
    return [
        MockDaemon.binary(kind: 0x04, sid, Array(snapshot[..<third])),
        MockDaemon.binary(kind: 0x04, sid, Array(snapshot[third..<(2 * third)])),
        MockDaemon.binary(kind: 0x05, sid, Array(snapshot[(2 * third)...])),
    ]
}

@Suite struct SnapshotFrameTests {
    @Test func snapshotKinds() {
        let bytes: [UInt8] = [0x47, 0x00, 0xFF]
        #expect(ServerFrame.decode(binaryMessage: MockDaemon.binary(kind: 0x04, "s1", bytes)) == .snapshot(sid: "s1", data: bytes, done: false))
        #expect(ServerFrame.decode(binaryMessage: MockDaemon.binary(kind: 0x05, "s1", bytes)) == .snapshot(sid: "s1", data: bytes, done: true))
    }

    // Scenario: attach の JSON は、版があるときだけ `snapshot` を持つ。
    @Test func attachCarriesSnapshotOnlyWithAVersion() {
        let text = { (frame: TerminalOutgoingFrame) in String(decoding: frame.encodedJSON(), as: UTF8.self) }
        #expect(text(.attach(sid: "s1")) == #"{"binary":true,"sid":"s1","t":"attach"}"#)
        #expect(text(.attach(sid: "s1", snapshot: nil)) == #"{"binary":true,"sid":"s1","t":"attach"}"#)
        #expect(text(.attach(sid: "s1", snapshot: "1.0.0")) == #"{"binary":true,"sid":"s1","snapshot":"1.0.0","t":"attach"}"#)
    }
}

/// spec: daemon-connection「Binary output frames」の Snapshot の交渉を、モックのデーモンで確かめる。
@MainActor
@Suite(.serialized) struct SnapshotAttachCoordinatorTests {
    private let grid = TerminalController.GridSize(cols: 100, rows: 30, cellWidthPx: 16, cellHeightPx: 34)
    private nonisolated static let version = GhosttySystem.libraryVersion
    /// 自分の版とは違う版。
    private nonisolated static let otherVersion = version == "1.1.0" ? "1.2.0" : "1.1.0"

    private func makeCoordinator(port: Int) -> SessionCoordinator {
        let connection = WSConnection(port: port, token: "token", sleep: { _ in try await Task.sleep(for: .milliseconds(20)) })
        let coordinator = SessionCoordinator(connection: connection, api: MockSessionAPI()) { sid, sink in
            try TerminalController(sid: sid, cols: 100, rows: 30, maxScrollback: 1000, colors: nil, sink: sink)
        }
        coordinator.viewGrid = grid
        return coordinator
    }

    private nonisolated func attaches(_ daemon: MockDaemon) -> [[String: Any]] {
        daemon.server.receivedObjects.filter { $0["t"] as? String == "attach" }
    }

    private func screen(_ coordinator: SessionCoordinator, _ sid: String) async -> String {
        await coordinator.controller(for: sid)?.plainText() ?? ""
    }

    // Scenario: Matching snapshot capability / Snapshot then live
    @Test func matchingCapabilityAsksForASnapshot() async throws {
        let snapshot = try makeTerminalSnapshot("restored from the daemon")
        let daemon = try MockDaemon(
            sessions: [MockDaemon.session("s1")],
            helloCaps: { _ in ["program_status", "snapshot:\(Self.version)"] }
        ) { sid, _ in
            snapshotMessages(sid, snapshot).map(MockDaemon.Message.binary)
                + [.binary(MockDaemon.binary(kind: 0x01, sid, Array(" + live".utf8)))]
        }
        try await daemon.start()
        defer { daemon.stop() }
        let coordinator = makeCoordinator(port: daemon.server.port)
        await coordinator.start()
        defer { Task { await coordinator.stop() } }

        #expect(await waitUntil { await self.screen(coordinator, "s1") == "restored from the daemon + live" })
        let attach = try #require(attaches(daemon).first)
        #expect(attach["binary"] as? Bool == true)
        #expect(attach["snapshot"] as? String == Self.version)
        #expect(daemon.server.receivedTypes == ["attach", "resize"])
        #expect(await coordinator.controller(for: "s1")?.phase == .live)
    }

    // Scenario: Snapshot capability with another version / Daemon without the snapshot capability
    @Test(arguments: ["other version", "no hello", "pure Go"])
    func noMatchingCapabilityStartsFromTheReplay(daemonKind: String) async throws {
        let caps: (@Sendable (Int) -> [String]?)? = switch daemonKind {
        case "other version": { _ in ["program_status", "snapshot:\(Self.otherVersion)"] }
        case "pure Go": { _ in ["program_status"] }
        default: nil
        }
        let daemon = try MockDaemon(sessions: [MockDaemon.session("s1")], helloCaps: caps) { sid, _ in
            [MockDaemon.replay(sid, "from the replay", done: true)]
        }
        try await daemon.start()
        defer { daemon.stop() }
        let coordinator = makeCoordinator(port: daemon.server.port)
        await coordinator.start()
        defer { Task { await coordinator.stop() } }

        #expect(await waitUntil { await self.screen(coordinator, "s1") == "from the replay" })
        let attach = try #require(attaches(daemon).first)
        #expect(attach["binary"] as? Bool == true)
        #expect(attach["snapshot"] == nil)
    }

    // Scenario: Snapshot messages reach the session in order — ほかのセッションの 0x01 と混ざっても、順に 1 つの Snapshot になる。
    @Test func snapshotChunksInterleavedWithAnotherSessionsOutput() async throws {
        let snapshot = try makeTerminalSnapshot("s1 restored")
        let chunks = snapshotMessages("s1", snapshot)
        let daemon = try MockDaemon(
            sessions: [MockDaemon.session("s1"), MockDaemon.session("s2")],
            helloCaps: { _ in ["snapshot:\(Self.version)"] }
        ) { sid, _ in
            // s1 の Snapshot は、s2 の attach への応答の中に、s2 の出力と混ぜて送る。
            guard sid == "s2" else { return [] }
            return [
                .binary(MockDaemon.binary(kind: 0x03, "s2", [])),
                .binary(chunks[0]),
                .binary(MockDaemon.binary(kind: 0x01, "s2", Array("a".utf8))),
                .binary(chunks[1]),
                .binary(MockDaemon.binary(kind: 0x01, "s2", Array("b".utf8))),
                .binary(chunks[2]),
            ]
        }
        try await daemon.start()
        defer { daemon.stop() }
        let coordinator = makeCoordinator(port: daemon.server.port)
        await coordinator.start()
        defer { Task { await coordinator.stop() } }

        #expect(await waitUntil {
            let first = await self.screen(coordinator, "s1")
            let second = await self.screen(coordinator, "s2")
            return first == "s1 restored" && second == "ab"
        })
        #expect(await coordinator.controller(for: "s1")?.phase == .live)
    }
}
