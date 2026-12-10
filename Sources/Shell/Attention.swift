import DaemonClient
import Foundation

/// 対応待ちの群（spec: attention-switcher「Attention order」）。並べる順に宣言する。
public enum AttentionGroup: Int, Comparable, Sendable, CaseIterable {
    /// `agent_state` が `blocked`。
    case blocked
    /// `agent_state` が `error`（add-program-status）。
    case error
    /// `agent_state` が `done` で、未読（add-program-status）。
    case doneUnread
    /// 未読のドットがある（上の群に当たらないもの）。
    case unread
    /// `agent_state` が `working`。
    case working

    public static func < (lhs: AttentionGroup, rhs: AttentionGroup) -> Bool {
        lhs.rawValue < rhs.rawValue
    }

    /// 群の中を `agent_state_since` の古い順に並べるか（design D4）。未読と `working` はサイドバーの順。
    var isOrderedByTime: Bool {
        switch self {
        case .blocked, .error, .doneUnread: true
        case .unread, .working: false
        }
    }
}

/// 対応待ちの順序の 1 行。
public struct AttentionEntry: Equatable, Sendable {
    public var sessionID: String
    public var group: AttentionGroup

    public init(sessionID: String, group: AttentionGroup) {
        self.sessionID = sessionID
        self.group = group
    }
}

/// 対応待ちの順序（spec: attention-switcher「Attention order」。design D1〜D4）。UI から切り離した純粋な関数。
public enum Attention {
    /// 対応待ちの順序を、今の一覧と未読の集合から求める。
    ///
    /// - アクティブなタブと、どの群にも当たらないタブ（既読の `done`、未読でない `idle`・`none`・空・未知の値）は並べない。
    /// - 「群の順 → 群の中の並び → サイドバーでの位置」で並べる。`blocked`・`error`・未読の `done` は
    ///   `agent_state_since` の古い順で、時刻が無い・読めないものは時刻のあるものの後ろに置く。
    /// - Parameters:
    ///   - sessions: タブの一覧（サイドバーの順）
    ///   - unread: 未読のタブの ID
    ///   - activeID: アクティブなタブの ID
    public static func order(sessions: [SessionInfo], unread: Set<String>, activeID: String?) -> [AttentionEntry] {
        struct Candidate {
            var entry: AttentionEntry
            var position: Int
            var since: Date?
        }
        let candidates = sessions.enumerated().compactMap { position, session -> Candidate? in
            guard session.id != activeID,
                  let group = group(of: session, isUnread: unread.contains(session.id))
            else { return nil }
            return Candidate(
                entry: AttentionEntry(sessionID: session.id, group: group),
                position: position,
                since: group.isOrderedByTime ? parseSince(session.agentStateSince) : nil
            )
        }
        return candidates.sorted { lhs, rhs in
            if lhs.entry.group != rhs.entry.group { return lhs.entry.group < rhs.entry.group }
            switch (lhs.since, rhs.since) {
            case let (l?, r?) where l != r: return l < r
            case (.some, nil): return true
            case (nil, .some): return false
            default: return lhs.position < rhs.position
            }
        }.map(\.entry)
    }

    /// 群を決める（spec の 1〜5 の順に最初に当たったもの）。どれにも当たらなければ nil。
    static func group(of session: SessionInfo, isUnread: Bool) -> AttentionGroup? {
        switch session.agentState {
        case "blocked": return .blocked
        case "error": return .error
        case "done" where isUnread: return .doneUnread
        default: break
        }
        if isUnread { return .unread }
        if session.agentState == "working" { return .working }
        return nil
    }

    /// `agent_state_since`（RFC 3339。デーモンは UTC の秒まで）を読む。空・読めなければ nil。
    public static func parseSince(_ text: String) -> Date? {
        guard !text.isEmpty else { return nil }
        return (try? Date(text, strategy: .iso8601))
            ?? (try? Date(text, strategy: Date.ISO8601FormatStyle(includingFractionalSeconds: true)))
    }

    /// Dock のメニューの項目（spec: attention-switcher「Attention Dock menu」。add-attention-dock-menu design D1）。
    ///
    /// 対応待ちの順序のうち `blocked` の群だけを、同じ順で返す（並びの規則は `order` のもの）。
    public static func dockItems(sessions: [SessionInfo], unread: Set<String>, activeID: String?) -> [AttentionDockItem] {
        let byID = Dictionary(sessions.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        return order(sessions: sessions, unread: unread, activeID: activeID)
            .filter { $0.group == .blocked }
            .compactMap { entry in
                byID[entry.sessionID].map { AttentionDockItem(sessionID: $0.id, title: "\(title(of: $0)) — \(program(of: $0))") }
            }
    }

    /// ポップオーバーの行と Dock の項目の題: メモの 1 行目（前後の空白を削る）。メモが空白だけなら作業ディレクトリの最後の要素。
    static func title(of session: SessionInfo) -> String {
        let memo = session.memo.trimmingCharacters(in: .whitespacesAndNewlines)
        if let firstLine = memo.split(whereSeparator: \.isNewline).first {
            return firstLine.trimmingCharacters(in: .whitespaces)
        }
        return cwdBasename(session.cwd)
    }

    /// エージェントの表示名。`agent_state` が `none`・空ならコマンド（空なら `zsh`）。
    static func program(of session: SessionInfo) -> String {
        if session.agentState.isEmpty || session.agentState == "none" {
            return session.command.isEmpty ? "zsh" : session.command
        }
        return agentDisplayName(session.agent)
    }
}

/// Dock のメニューの項目 1 つ（add-attention-dock-menu design D1）。
public struct AttentionDockItem: Equatable, Sendable {
    public var sessionID: String
    /// 「メモか作業ディレクトリ — エージェント名」。
    public var title: String

    public init(sessionID: String, title: String) {
        self.sessionID = sessionID
        self.title = title
    }
}

/// ポップオーバーの行 1 つの表示内容（spec: attention-switcher「Attention popover」。design D1・D10）。
///
/// 題は `cwdBasename`、経過時間は `formatElapsed`、名前は `agentDisplayName` を使い、サイドバーの表示とそろえる。
public struct AttentionRowModel: Equatable, Sendable {
    public var id: String
    public var group: AttentionGroup
    /// 行の番号（1〜9）。10 行目からは nil（数字キーで選べない）。
    public var number: Int?
    /// メモの 1 行目（前後の空白を削る）。メモが空白だけなら作業ディレクトリの最後の要素。
    public var title: String
    /// エージェントの表示名。`agent_state` が `none`・空ならコマンド（空なら `zsh`）。
    public var program: String
    /// `agent_state` の値。未読の群は「未読」。
    public var state: String
    /// `agent_state_message`（前後の空白を削る）。無い・空白だけなら nil。
    public var message: String?
    /// `agent_state_since` からの経過時間（`m:ss`）。未読の群と、時刻が無い・読めないときは nil。
    public var elapsed: String?

    /// 未読の群の状態の文言。
    public static let unreadStateText = "未読"

    /// - Parameters:
    ///   - position: ポップオーバーでの行の位置（1 から。番号はサイドバーの位置ではなく行の位置。design D10）
    ///   - now: 経過時間を数える時刻
    public init(entry: AttentionEntry, session: SessionInfo, position: Int, now: Date) {
        id = session.id
        group = entry.group
        number = (1...9).contains(position) ? position : nil
        title = Attention.title(of: session)
        program = Attention.program(of: session)
        state = entry.group == .unread ? Self.unreadStateText : session.agentState
        let trimmedMessage = session.agentStateMessage?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        message = trimmedMessage.isEmpty ? nil : trimmedMessage
        if entry.group != .unread, let since = Attention.parseSince(session.agentStateSince) {
            elapsed = formatElapsed(Int64((now.timeIntervalSince(since) * 1000).rounded(.down)))
        } else {
            elapsed = nil
        }
    }
}

/// ポップオーバーのキー操作（spec: attention-switcher「Attention popover keyboard operation」。design D5）。
///
/// 行の ID の並びと選んでいる位置だけを持つ。ビューはキーを `Key` に直して渡し、結果に従う。
public struct AttentionNavigation: Equatable, Sendable {
    public enum Key: Equatable, Sendable {
        case up
        case down
        /// Enter（テンキーの Enter を含む）。
        case enter
        /// 修飾キーの無い数字（テンキーを含む）。
        case digit(Int)
        /// Escape と `cancelOperation:`。
        case escape
    }

    public enum Outcome: Equatable, Sendable {
        /// 選択が動いた。
        case moved
        /// この ID のタブを選ぶ（ポップオーバーを閉じる）。
        case choose(String)
        /// 何も選ばずに閉じる。
        case close
        /// 何もしない（端で止まった、無い番号、空の一覧）。
        case ignored
    }

    public private(set) var ids: [String]
    /// 選んでいる行の位置（0 から）。一覧が空なら nil。
    public private(set) var selectedIndex: Int?

    /// 開いたときは先頭を選ぶ。
    public init(ids: [String]) {
        self.ids = ids
        selectedIndex = ids.isEmpty ? nil : 0
    }

    public var selectedID: String? {
        selectedIndex.map { ids[$0] }
    }

    /// 行が変わった。選んでいたタブがまだあればそれを選んだまま、無ければ先頭を選ぶ。
    public mutating func update(ids: [String]) {
        let previous = selectedID
        self.ids = ids
        if let previous, let index = ids.firstIndex(of: previous) {
            selectedIndex = index
        } else {
            selectedIndex = ids.isEmpty ? nil : 0
        }
    }

    /// その ID の行を選ぶ（無ければ何もしない）。
    public mutating func select(id: String) {
        guard let index = ids.firstIndex(of: id) else { return }
        selectedIndex = index
    }

    public mutating func handle(_ key: Key) -> Outcome {
        switch key {
        case .escape:
            return .close
        case .up, .down:
            guard let index = selectedIndex else { return .ignored }
            let next = key == .up ? index - 1 : index + 1
            guard ids.indices.contains(next) else { return .ignored }
            selectedIndex = next
            return .moved
        case .enter:
            return selectedID.map(Outcome.choose) ?? .ignored
        case .digit(let number):
            // 番号の付いた先頭 9 行だけ。
            guard (1...9).contains(number), ids.indices.contains(number - 1) else { return .ignored }
            return .choose(ids[number - 1])
        }
    }
}
