import Foundation

/// 起動時に、使えるセッションを用意するための操作（spec: tab-operations「Bootstrap a usable session on startup」）。
public enum SessionBootstrapAction: Equatable, Sendable {
    /// 今の一覧のまま使える（何もしなくてよい）。`Optional.none` と紛れないよう `none` という名前は避ける。
    case useExisting
    /// セッションが 0 件なので作る。
    case create
    /// アクティブになるセッションが終了済みなので再起動する。
    case restart(id: String)
}

/// 通知の対象になるイベント（phase3 design D3）。Phase 3 では未読の判定に、Phase 4 では通知の判定に使う。
public enum SessionEvent: Equatable, Sendable {
    /// `state` フレームで `running` から `idle` に変わった（コマンドが終わった）。値は反映した後のセッション。
    case commandFinished(SessionInfo)
    /// `notify` フレーム（title か body が空でないもの）。エージェントが入力を待っている、など。
    /// `kind` はフレームの種類（`agent_done` など。無ければ nil）で、通知の文面を作るときだけ使う。
    case agentWaiting(sid: String, title: String, body: String, kind: String? = nil)

    /// イベントが起きたセッション。
    public var sid: String {
        switch self {
        case .commandFinished(let session): session.id
        case .agentWaiting(let sid, _, _, _): sid
        }
    }
}

/// セッション一覧・アクティブセッション・接続中のデーモンの対応機能（spec: daemon-connection
/// 「Session list synchronization」「Capabilities handshake」、spec: tab-operations「Active session selection」）。
///
/// アクティブセッションはこのクライアントだけのもので、ほかのクライアントには影響しない。
@MainActor
public final class SessionStore {
    /// 現在の接続で受け取った一覧に対応する有効な配置。
    package private(set) var tabLayout: TabLayout?
    /// デーモンの順序どおりのセッション一覧。
    public private(set) var sessions: [SessionInfo] = []
    /// アクティブセッションの ID。無ければ nil。
    public private(set) var activeSessionID: String?
    /// アクティブにする予定の、まだ一覧に無いセッション（作った直後など）。一覧に入ったときにアクティブになる。
    private var pendingActivationID: String?
    /// 起動してから `sessions` フレームを 1 度でも受け取ったか。
    public private(set) var hasReceivedSessions = false
    /// `sessions` フレームを受け取るたびに増える（再接続の後に、新しい一覧が届いたかを見分ける）。
    public private(set) var listGeneration = 0
    /// 現在の接続でデーモンが宣言した対応機能（`hello` を受け取る前や切断中は空）。
    public private(set) var capabilities: Set<String> = []

    /// 一覧・アクティブセッション・対応機能が変わったときに呼ぶ。
    public var onChange: (() -> Void)?
    /// 通知の対象になるイベントが起きたときに呼ぶ（`onChange` の後）。
    public var onEvent: ((SessionEvent) -> Void)?

    public init() {}

    /// アクティブセッション（一覧にあるもの）。
    public var activeSession: SessionInfo? {
        guard let activeSessionID else { return nil }
        return sessions.first { $0.id == activeSessionID }
    }

    /// `hello` / `sessions` / `state` / `agent_state` / `notify` フレームを反映する。ほかの種類は無視する。
    public func apply(_ frame: ServerFrame) {
        apply(frame, layout: nil)
    }

    package func apply(_ frame: ServerFrame, layout: TabLayout?) {
        var event: SessionEvent?
        switch frame {
        case .hello(let caps):
            guard capabilities != caps else { return }
            capabilities = caps
            if !caps.contains("tab_groups") { tabLayout = nil }
        case .sessions(let list):
            // 一覧は丸ごと置き換える。
            sessions = list
            tabLayout = capabilities.contains("tab_groups") ? layout : nil
            hasReceivedSessions = true
            listGeneration += 1
            selectActiveAfterListChange()
        case .state(let update):
            guard let index = sessions.firstIndex(where: { $0.id == update.sid }) else { return }
            let previousState = sessions[index].state
            sessions[index].cwd = update.cwd
            sessions[index].command = update.cmd
            sessions[index].state = update.state
            sessions[index].exit = update.exit
            sessions[index].integrated = update.integrated
            sessions[index].runMs = update.runMs
            // 完了イベント: running → idle（webtabinal `App.tsx` と同じ条件）。
            if previousState == "running" && update.state == "idle" {
                event = .commandFinished(sessions[index])
            }
        case .agentState(let update):
            guard let index = sessions.firstIndex(where: { $0.id == update.sid }) else { return }
            sessions[index].agent = update.agent
            sessions[index].agentState = update.agentState
            sessions[index].agentStateSince = update.agentStateSince
            sessions[index].agentStateSignal = update.agentStateSignal
            sessions[index].agentStateDetail = update.agentStateDetail
            // フレームに無ければ消す（spec: daemon-connection「Agent state message and progress」）。
            sessions[index].agentStateMessage = update.agentStateMessage
            sessions[index].agentStateProgress = update.agentStateProgress
        case .notify(let sid, let title, let body, let kind):
            // 待ちイベント: title か body が空でないもの（webtabinal `agentWaitContent` と同じ条件）。一覧は変わらない。
            guard sessions.contains(where: { $0.id == sid }), !Self.isBlank(title) || !Self.isBlank(body) else { return }
            onEvent?(.agentWaiting(sid: sid, title: title, body: body, kind: kind))
            return
        default:
            return
        }
        onChange?()
        if let event {
            onEvent?(event)
        }
    }

    /// 現在の接続の対応機能を空に戻す（接続の始まりと終わりで呼ぶ）。
    public func resetCapabilities() {
        guard !capabilities.isEmpty else { return }
        tabLayout = nil
        capabilities.removeAll()
        onChange?()
    }

    /// セッションの `notifications_muted` をこのクライアントの中だけで変える（楽観的な更新と、失敗したときの取り消し）。
    /// デーモンの `sessions` が届けば、その値で置き換わる。
    public func setNotificationsMuted(_ id: String, _ muted: Bool) {
        guard let index = sessions.firstIndex(where: { $0.id == id }), sessions[index].notificationsMuted != muted else { return }
        sessions[index].notificationsMuted = muted
        onChange?()
    }

    /// 指定したセッションをアクティブにする（タブを選んだ、作った・複製した・再起動したなど）。
    ///
    /// まだ一覧に無いセッション（作った直後）は、一覧に入ったときにアクティブにし、それまでは今のアクティブセッションを保つ。
    /// REST の応答と `sessions` フレームは別の接続で届くので、作る前の一覧が応答の後に届くことがある。
    /// そのような一覧を受け取っても、アクティブにする予定は残す。
    public func activate(_ id: String) {
        if sessions.contains(where: { $0.id == id }) {
            pendingActivationID = nil
            activeSessionID = id
        } else {
            pendingActivationID = id
        }
        onChange?()
    }

    /// 起動時のセッション確保で何をするか。最初の `sessions` を受け取る前は nil。
    public func bootstrapAction() -> SessionBootstrapAction? {
        guard hasReceivedSessions else { return nil }
        guard let first = sessions.first else { return .create }
        let active = activeSession ?? first
        return active.isExited ? .restart(id: active.id) : .useExisting
    }

    private static func isBlank(_ text: String) -> Bool {
        text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    /// アクティブにする予定のセッションが一覧に入ればそれに、そうでなければ今のものが一覧に残っていればそのまま、
    /// 無ければ先頭（空なら無し）にする。
    private func selectActiveAfterListChange() {
        if let pendingActivationID, sessions.contains(where: { $0.id == pendingActivationID }) {
            self.pendingActivationID = nil
            activeSessionID = pendingActivationID
            return
        }
        if let activeSessionID, sessions.contains(where: { $0.id == activeSessionID }) {
            return
        }
        activeSessionID = sessions.first?.id
    }
}
