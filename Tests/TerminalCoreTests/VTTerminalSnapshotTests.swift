// Tabghostty: snapshot-attach design D4 / tasks 6.1（spec: terminal-engine「Terminal from snapshot」）。
import Foundation
import GhosttyVt
import Testing
@testable import TerminalCore

/// Snapshot から作った `VTTerminal` が、元の端末と同じに動くこと。
@Suite struct VTTerminalSnapshotTests {
    /// 書きかけのシーケンスを記録する端末に `stream` を書き、Snapshot から端末を作る。
    private func roundTrip(
        cols: Int, rows: Int, maxScrollback: Int, _ stream: [UInt8], restoredScrollback: Int? = nil
    ) throws -> (source: VTTerminal, restored: VTTerminal) {
        let source = try VTTerminal(cols: cols, rows: rows, maxScrollback: maxScrollback)
        try enableContinuation(source)
        source.write(stream)
        _ = source.takeEffects()
        let restored = try VTTerminal(snapshot: try encodeSnapshot(source), maxScrollback: restoredScrollback ?? maxScrollback)
        return (source, restored)
    }

    // Scenario: Round trip of a recorded stream — plain も VT（extras すべて）も一致する。
    @Test(arguments: FixtureStreamTests.fixtures)
    func roundTripOfARecordedStream(fixture: FixtureStreamTests.Fixture) throws {
        let (source, restored) = try roundTrip(cols: fixture.columns, rows: fixture.rows, maxScrollback: 10_000, fixture.stream)
        #expect(restored.cols == fixture.columns && restored.rows == fixture.rows)
        #expect(try formatted(restored, vt: false) == formatted(source, vt: false))
        #expect(try formatted(restored, vt: true) == formatted(source, vt: true))
        #expect(restored.takeEffects().isEmpty)
    }

    @Test func fixturesArePresent() {
        #expect(!FixtureStreamTests.fixtures.isEmpty)
    }

    // Scenario: Unfinished sequence continues after restoring — SGR の途中と UTF-8 の途中。
    @Test(arguments: [
        ("plain \u{1b}[3", "1mred\u{1b}[0m end", "plain red end"),
        ("plain \u{1b}", "[31mred\u{1b}[0m end", "plain red end"),
    ])
    func unfinishedSGRContinues(head: String, rest: String, expected: String) throws {
        let (source, restored) = try roundTrip(cols: 40, rows: 4, maxScrollback: 100, bytes(head))
        source.write(bytes(rest))
        restored.write(bytes(rest))
        #expect(try restored.plainText() == expected)
        #expect(try formatted(restored, vt: true) == formatted(source, vt: true))
    }

    @Test func unfinishedUTF8Continues() throws {
        let 日 = Array("日".utf8)
        let (source, restored) = try roundTrip(cols: 40, rows: 4, maxScrollback: 100, bytes("plain ") + 日.prefix(2))
        source.write(日.suffix(1) + bytes(" end"))
        restored.write(日.suffix(1) + bytes(" end"))
        #expect(try restored.plainText() == "plain 日 end")
        #expect(try formatted(restored, vt: true) == formatted(source, vt: true))
    }

    // Scenario: Settings are applied after restoring — スクロールバックの上限と、書き込みの後に届く応答。
    @Test func settingsAreAppliedAfterRestoring() throws {
        let lines = (1...500).map { "line \($0)\r\n" }.joined()
        let (source, restored) = try roundTrip(cols: 40, rows: 10, maxScrollback: 1_000, bytes(lines), restoredScrollback: 100)
        #expect(source.scrollbackRows >= 490)
        #expect(restored.maxScrollback == 100)
        #expect(restored.scrollbackRows <= 100)
        #expect(restored.takeEffects().isEmpty)

        restored.write(bytes("\u{1b}[c"))
        let effects = restored.takeEffects()
        let fresh = try VTTerminal(cols: 40, rows: 10, maxScrollback: 0)
        fresh.write(bytes("\u{1b}[c"))
        guard case .ptyWrite(let expected) = try #require(fresh.takeEffects().first) else {
            Issue.record("a new terminal did not answer DA1")
            return
        }
        #expect(effects == [.ptyWrite(expected)])
    }

    @Test func cellPixelSizeIsApplied() throws {
        let source = try VTTerminal(cols: 20, rows: 5, maxScrollback: 10)
        let restored = try VTTerminal(snapshot: try encodeSnapshot(source), maxScrollback: 10, cellWidthPx: 8, cellHeightPx: 16)
        #expect(restored.cellWidthPx == 8 && restored.cellHeightPx == 16)
        #expect(restored.cols == 20 && restored.rows == 5)
        #expect(restored.takeEffects().isEmpty)
    }

    // 同期出力（DECSET 2026）の途中で取った Snapshot は、保留したままの端末になる。
    @Test func renderHoldIsReadFromTheRestoredModes() throws {
        let (_, held) = try roundTrip(cols: 20, rows: 5, maxScrollback: 10, bytes("\u{1b}[?2026hframe"))
        #expect(held.isRenderHeld)
        let (_, free) = try roundTrip(cols: 20, rows: 5, maxScrollback: 10, bytes("frame"))
        #expect(!free.isRenderHeld)
    }

    // Scenario: Search and links on a restored terminal
    @Test func searchAndLinksOnARestoredTerminal() throws {
        var stream = "first needle here\r\n"
        for index in 0..<60 { stream += "filler \(index)\r\n" }
        stream += "visit https://example.com now"
        let (source, restored) = try roundTrip(cols: 40, rows: 10, maxScrollback: 1_000, bytes(stream))

        let matches = try source.search("needle")
        #expect(!matches.isEmpty)
        #expect(try restored.search("needle") == matches)

        func link(_ terminal: VTTerminal) throws -> TerminalLink? {
            let snapshot = try terminal.makeSnapshot(forceFull: true)
            let rows = snapshot.dirtyRows.sorted { $0.y < $1.y }.map(\.cells)
            let wrapped = (0..<snapshot.rows).map { snapshot.wrappedRows.contains($0) }
            return LinkDetector.plainLink(at: GridPoint(x: 10, y: snapshot.rows - 1), rows: rows, wrapped: wrapped)
        }
        let original = try #require(try link(source))
        #expect(original.url == "https://example.com")
        #expect(try link(restored) == original)
    }

    // Scenario: Snapshot that cannot be decoded — 途中で切れたもの、でたらめなもの、空のもの。
    @Test func snapshotThatCannotBeDecoded() throws {
        let source = try VTTerminal(cols: 20, rows: 5, maxScrollback: 10)
        source.write(bytes("hello"))
        let snapshot = try encodeSnapshot(source)
        for broken in [Array(snapshot.prefix(snapshot.count / 2)), Array(repeating: 0x5A, count: 64), [UInt8]()] {
            #expect(throws: VTError.self) { try VTTerminal(snapshot: broken, maxScrollback: 10) }
        }
    }
}
