// Tabghostty: snapshot-attach design D5 / tasks 8.2（spec: terminal-engine「Terminal from snapshot」、
// terminal-session「Attach starts a fresh replay」）。
import Foundation
import Testing
@testable import TerminalCore

/// 同梱のデーモンがエンコードした Terminal Snapshot を、アプリが同じ画面に復元できること。
///
/// 基準のファイル（`daemon/internal/server/testdata/snapshot_attach/vectors.json`）は、デーモンの Go のテスト
/// （`snapshot_vectors_test.go` の `TestSnapshotAttachVectors`）が `-update-snapshot-vectors` で書く。
/// alternate screen の中・SGR の途中・UTF-8 の途中でデーモンの画面モデルがエンコードした Snapshot、その後のバイト列、
/// 期待する plain の画面、エンコードした libghostty-vt の版が入っている。
@Suite struct SnapshotAttachVectorTests {
    struct VectorFile: Decodable {
        let libghosttyVtVersion: String
        let vectors: [Vector]

        enum CodingKeys: String, CodingKey {
            case libghosttyVtVersion = "libghostty_vt_version"
            case vectors
        }
    }

    struct Vector: Decodable, CustomTestStringConvertible, Sendable {
        let name: String
        let cols: Int
        let rows: Int
        /// base64（Go の `[]byte` の JSON）。
        let snapshot: Data
        let after: Data
        let plain: String

        var testDescription: String { name }
    }

    static let vectorsURL = URL(fileURLWithPath: #filePath)
        .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
        .appendingPathComponent("daemon/internal/server/testdata/snapshot_attach/vectors.json")

    static let file: VectorFile? = try? JSONDecoder().decode(VectorFile.self, from: Data(contentsOf: vectorsURL))

    /// 基準のファイルを作った版と、リンクしている版が違うときのメッセージ（同じなら nil）。
    static func versionMismatch(recorded: String, linked: String) -> String? {
        guard recorded != linked else { return nil }
        return "vectors.json は libghostty-vt \(recorded) で生成されたが、Tabghostty がリンクしているのは libghostty-vt \(linked)。"
            + "daemon/ で `go test -tags ghostty ./internal/server -run TestSnapshotAttachVectors -update-snapshot-vectors` を実行して作り直す"
    }

    @Test func vectorsArePresentAndFromTheLinkedVersion() throws {
        let file = try #require(Self.file, "\(Self.vectorsURL.path) が無いか、読めない")
        #expect(file.vectors.count >= 3)
        let mismatch = Self.versionMismatch(recorded: file.libghosttyVtVersion, linked: GhosttySystem.libraryVersion)
        #expect(mismatch == nil, "\(mismatch ?? "")")
    }

    // 版が違えば、作り直しを促すメッセージで失敗する。
    @Test func aVersionMismatchAsksToRegenerate() throws {
        #expect(Self.versionMismatch(recorded: "1.0.0", linked: "1.0.0") == nil)
        let message = try #require(Self.versionMismatch(recorded: "1.0.0", linked: "1.1.0-dev+abc1234"))
        #expect(message.contains("-update-snapshot-vectors"))
        #expect(message.contains("1.0.0") && message.contains("1.1.0-dev+abc1234"))
    }

    @Test(arguments: file?.vectors ?? [])
    func restoredSnapshotContinuesLikeTheDaemon(vector: Vector) throws {
        let file = try #require(Self.file)
        try #require(Self.versionMismatch(recorded: file.libghosttyVtVersion, linked: GhosttySystem.libraryVersion) == nil)
        let terminal = try VTTerminal(snapshot: Array(vector.snapshot), maxScrollback: 10_000)
        #expect(terminal.cols == vector.cols && terminal.rows == vector.rows)
        terminal.write(Array(vector.after))
        #expect(try terminal.plainText() == vector.plain)
    }
}
