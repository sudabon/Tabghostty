import GhosttyVt
import os
@testable import TerminalCore

/// 送信されたフレームを記録するだけの sink。`connected` を false にすると切断中として扱う。
final class RecordingSink: TerminalFrameSink, @unchecked Sendable {
    private let state = OSAllocatedUnfairLock(initialState: (frames: [TerminalOutgoingFrame](), connected: true))

    var frames: [TerminalOutgoingFrame] { state.withLock { $0.frames } }

    var connected: Bool {
        get { state.withLock { $0.connected } }
        set { state.withLock { $0.connected = newValue } }
    }

    var inputFrames: [[UInt8]] {
        frames.compactMap { frame in
            if case .input(_, let bytes) = frame { return bytes }
            return nil
        }
    }

    func removeAll() {
        state.withLock { $0.frames.removeAll() }
    }

    @discardableResult
    func enqueue(_ frame: TerminalOutgoingFrame) -> Bool {
        state.withLock { state in
            guard state.connected else { return false }
            state.frames.append(frame)
            return true
        }
    }
}

func bytes(_ string: String) -> [UInt8] { Array(string.utf8) }

// MARK: - Terminal Snapshot（snapshot-attach）

/// デーモンの端末と同じく、書きかけのシーケンスを記録する（continuation の上限はデーモンと同じ 64 KiB）。
func enableContinuation(_ terminal: VTTerminal) throws {
    var limit = UInt(64 * 1024)
    try VTTerminal.check(
        ghostty_terminal_set(terminal.handle, GHOSTTY_TERMINAL_OPT_CONTINUATION_MAX_BYTES, &limit),
        "ghostty_terminal_set(CONTINUATION_MAX_BYTES)"
    )
}

/// 端末の Snapshot をエンコードする（デーモンの `EncodeTerminalSnapshot` と同じ関数）。
func encodeSnapshot(_ terminal: VTTerminal) throws -> [UInt8] {
    var pointer: UnsafeMutablePointer<UInt8>?
    var length = 0
    try VTTerminal.check(ghostty_snapshot_encode_alloc(terminal.handle, nil, &pointer, &length), "ghostty_snapshot_encode_alloc")
    defer { ghostty_free(nil, pointer, length) }
    guard let pointer else { return [] }
    return Array(UnsafeBufferPointer(start: pointer, count: length))
}

/// フォーマッタの出力（画面とスクロールバックの全体。VT なら extras をすべて含める）。
func formatted(_ terminal: VTTerminal, vt: Bool) throws -> String {
    let bytes = try SnapshotReplayMeasurementTests.format(
        terminal.handle,
        emit: vt ? GHOSTTY_FORMATTER_FORMAT_VT : GHOSTTY_FORMATTER_FORMAT_PLAIN,
        extras: vt ? 0xFFF : nil // GHOSTTY_FORMATTER_EXTRAS_ALL
    )
    return String(decoding: bytes, as: UTF8.self)
}
