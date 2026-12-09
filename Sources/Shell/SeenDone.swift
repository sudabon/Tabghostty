import DaemonClient

/// 利用者が見た `done` のタブ（spec: tab-sidebar「Agent state pill」。add-program-status design D8）。
///
/// `done` のタブを選んだとき、または `done` のアクティブなタブから離れたときに、そのタブを「見た」にする。
/// 見た `done` の pill は idle と同じ見た目にする。セッションの `agent_state` が変わったら（`done` でなくなる、
/// または `agent_state_since` や `agent` が変わる）外し、一覧から消えたセッションも外す。
/// デーモンには何も送らず、レコードも変えない（表示だけの扱い）。
/// アクティブなまま `done` になっただけでは見たことにしないので、見ている間は `done` が出る。
@MainActor
public final class SeenDoneTracker {
    /// 見たときの `done` の印（状態が変わったかを見分ける）。
    private struct Mark: Equatable {
        var agent: String
        var since: String
    }

    private var marks: [String: Mark] = [:]
    private var activeID: String?

    public init() {}

    /// 見た `done` のセッションの ID。
    public var seenIDs: Set<String> { Set(marks.keys) }

    public func contains(_ id: String) -> Bool {
        marks[id] != nil
    }

    /// 一覧とアクティブなタブを反映する（一覧かアクティブなタブが変わるたびに呼ぶ）。
    public func update(sessions: [SessionInfo], activeID: String?) {
        let byID = Dictionary(sessions.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        // 状態が変わったセッションと、一覧から消えたセッションを外す。
        marks = marks.filter { id, mark in
            guard let session = byID[id] else { return false }
            return session.agentState == "done" && Self.mark(of: session) == mark
        }
        if activeID != self.activeID {
            // 離れたタブと、選んだタブのうち done のもの。
            for id in [self.activeID, activeID].compactMap({ $0 }) {
                if let session = byID[id], session.agentState == "done" {
                    marks[id] = Self.mark(of: session)
                }
            }
            self.activeID = activeID
        }
    }

    private static func mark(of session: SessionInfo) -> Mark {
        Mark(agent: session.agent, since: session.agentStateSince)
    }
}
