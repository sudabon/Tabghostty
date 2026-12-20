import Foundation
import os
import TerminalCore

/// タブの操作に使う REST（テストで差し替える）。
public protocol SessionAPI: Sendable {
    func createSession(cwd: String?) async throws -> SessionInfo
    func restartSession(id: String) async throws -> SessionInfo
    func duplicateSession(id: String) async throws -> SessionInfo
    func deleteSession(id: String) async throws
    /// 最も新しく閉じたタブを戻す（add-undo-close-tab）。戻せるものが無ければ 404 の `RESTError` を投げる。
    func reopenClosedSession() async throws -> SessionInfo
    @discardableResult
    func updateSessionMemo(id: String, memo: String) async throws -> SessionInfo
    @discardableResult
    func setSessionNotificationsMuted(id: String, muted: Bool) async throws -> SessionInfo
    func reorderSessions(ids: [String]) async throws
}

package protocol TabGroupAPI: Sendable {
    func updateTabGroups(_ layout: TabLayout) async throws
}

extension RESTClient: SessionAPI, TabGroupAPI {}

/// 一覧にあるセッションの `TerminalController`。受信ループから同期的に引けるよう、ロックで守る。
final class ControllerRegistry: Sendable {
    private let controllers = OSAllocatedUnfairLock(initialState: [String: TerminalController]())

    subscript(sid: String) -> TerminalController? {
        controllers.withLock { $0[sid] }
    }

    var all: [TerminalController] {
        controllers.withLock { Array($0.values) }
    }

    var sids: Set<String> {
        controllers.withLock { Set($0.keys) }
    }

    func insert(_ controller: TerminalController) {
        controllers.withLock { $0[controller.sid] = controller }
    }

    func remove(_ sid: String) {
        _ = controllers.withLock { $0.removeValue(forKey: sid) }
    }
}

/// WebSocket・セッション一覧・各セッションの端末をつなぐ。
///
/// - 一覧にあるセッションはすべて attach し、裏のタブも端末を更新し続ける（spec: terminal-session
///   「All sessions stay attached」、phase3 design D1）。タブを切り替えても replay はしない。
/// - `replay` / `output` / Terminal Snapshot / `attach_overflow` は、受信ループから直接、そのセッションの `TerminalController` に渡す。
/// - attach（新しいセッション、再接続、`attach_overflow`）では、接続の `caps` に自分の libghostty-vt と同じ版の
///   `snapshot:<版>` があるときだけ Snapshot を求める（spec: daemon-connection「Binary output frames」、snapshot-attach design D4）。
/// - デーモンの対応機能（`hello` の `caps`）は接続ごとに入れ直す。接続の始まりと終わりで空に戻し、
///   届いた `hello` を `SessionStore` に反映する（spec: daemon-connection「Capabilities handshake」）。
/// - `activate` は `onActivateRequest` に渡す（add-automation-cli design D9）。予定のアクティブ化
///   （`SessionStore.activate` の `pendingActivationID`）は使わないので、一覧に無いセッションが後で現れても選ばない。
/// - `sessions` / `state` / `agent_state` / `notify` は `SessionStore` に反映する。`sessions` を受け取ったら、
///   一覧との差分でコントローラを作って attach し、一覧から消えたセッションのコントローラは手放す。
/// - グリッドのサイズはウィンドウで 1 つ。変わったら全セッションに反映する（spec: terminal-session
///   「All sessions share the window's grid size」）。
/// - 再接続したら、次の `sessions` で一覧に残っているセッションをリセットして attach し直す
///   （spec: terminal-session「Re-attach after reconnect」）。
/// - 起動後最初の `sessions` で、使えるセッションを用意する（spec: tab-operations「Bootstrap a usable session on startup」）。
@MainActor
public final class SessionCoordinator {
    public typealias ControllerFactory = @MainActor (_ sid: String, _ sink: any TerminalFrameSink) throws -> TerminalController

    /// 受け取った対応機能（`hello` の `caps`）を残す（`log stream --level debug` で、版ずれのときに
    /// `snapshot:` が無いことを確かめられる。snapshot-attach tasks 11）。
    private nonisolated static let log = Logger(subsystem: "com.tabghostty.app", category: "connection")

    public let store: SessionStore
    public let connection: WSConnection
    private let api: any SessionAPI
    private let makeController: ControllerFactory
    private nonisolated let registry = ControllerRegistry()

    /// アクティブセッションの端末。
    public private(set) var activeController: TerminalController?
    public var isConnected: Bool { reportedConnection == true }
    /// 最後に `onConnectionChange` で知らせた接続状態。まだ知らせていなければ nil
    /// （最初の接続に失敗したときも、つながっていないことを知らせる）。
    private var reportedConnection: Bool?
    /// ウィンドウの端末領域のグリッドサイズ。全セッションの端末に反映する。
    public var viewGrid: TerminalController.GridSize? {
        didSet {
            guard viewGrid != oldValue else { return }
            gridGeneration &+= 1
            startGridPropagationIfNeeded()
        }
    }
    /// `viewGrid` が変わるたびに進める世代番号（伝播ループの途中脱出・最新値収束に使う）。
    private var gridGeneration: UInt64 = 0
    /// 全セッションへ適用し終えた最新の世代番号。
    private var appliedGridGeneration: UInt64 = 0
    /// `viewGrid` を全セッションへ直列に伝播する単一タスク。
    private var gridPropagationTask: Task<Void, Never>?

    private var didBootstrap = false
    /// 接続し直したので、次の `sessions` で一覧に残っているセッションを attach し直す。
    private var needsReattach = false

    /// アクティブセッションの端末が変わった。
    public var onActiveControllerChange: ((TerminalController?) -> Void)?
    /// 一時的に知らせるメッセージ（error フレーム、失敗したリクエスト）。
    public var onTransientMessage: ((String) -> Void)?
    /// 接続状態が変わった。
    public var onConnectionChange: ((Bool) -> Void)?
    /// デーモンが接続要求を拒否した（HTTP 401 / 403。トークンが変わったなど）。
    public var onConnectionRejected: ((Int) -> Void)?
    /// 起動時に（セッションが 1 つも無いので）作ったセッションの作成に失敗した。失敗の文は `onTransientMessage` で知らせる。
    public var onStartupSessionFailure: (() -> Void)?
    /// デーモンが `activate` フレームでセッションを選ぶよう求めた（spec: daemon-connection「Activate frame」）。
    /// タブを選んだときと同じにするのは受け取る側（`TabShellController.select`）。一覧に無いセッションは無視する。
    public var onActivateRequest: ((String) -> Void)?
    /// 閉じたタブが一覧に復帰し、選択が確定した。
    package var onReopened: ((String) -> Void)?
    private var pendingReopen: String?

    public init(
        connection: WSConnection,
        api: any SessionAPI,
        store: SessionStore = SessionStore(),
        makeController: @escaping ControllerFactory
    ) {
        self.connection = connection
        self.api = api
        self.store = store
        self.makeController = makeController
    }

    /// 接続を始める。
    public func start() async {
        await connection.startWithLayout { [weak self] event, layout in
            await self?.handle(event, layout: layout)
        }
    }

    /// 接続をやめる（デーモンとセッションはそのまま残る）。
    public func stop() async {
        await connection.stop()
    }

    /// セッションの端末（一覧にあるものだけ）。
    public func controller(for sid: String) -> TerminalController? {
        registry[sid]
    }

    /// 端末を持っているセッションの ID。
    public var attachedSessionIDs: Set<String> {
        registry.sids
    }

    /// 一覧にあるすべてのセッションの端末（設定の変更を反映するのに使う）。
    public var allControllers: [TerminalController] {
        registry.all
    }

    // MARK: - 受信

    nonisolated func handle(_ event: WSConnection.Event, layout: TabLayout? = nil) async {
        switch event {
        case .connected:
            // デーモンは接続の直後に `hello`（あれば）と `sessions` を送る。対応機能は接続ごとに空へ戻して受け直し、
            // 一覧に残っているセッションだけを `sessions` のときに attach し直す
            // （デーモンが再起動して消えたセッションに attach しない）。
            await MainActor.run {
                self.store.resetCapabilities()
                self.needsReattach = true
                self.setConnected(true)
            }
        case .disconnected:
            for controller in registry.all {
                await controller.connectionLost()
            }
            await MainActor.run {
                self.store.resetCapabilities()
                self.setConnected(false)
            }
        case .rejected(let status):
            await MainActor.run { self.onConnectionRejected?(status) }
        case .frame(let frame):
            await route(frame, layout: layout)
        }
    }

    private nonisolated func route(_ frame: ServerFrame, layout: TabLayout?) async {
        switch frame {
        case .replay(let sid, let data, let done):
            // 書き込みは待たない。大量の出力を書き込んでいるセッションがあっても、次のフレーム（ほかのセッションの
            // エコーなど）をすぐに読む。セッションごとの順序は、そのセッションの端末が保つ（phase5 design D2）。
            registry[sid]?.enqueueReplay(data, done: done)
        case .output(let sid, let data):
            registry[sid]?.enqueueOutput(data)
        case .snapshot(let sid, let data, let done):
            // replay と同じく、書き込み（差し替え）は待たない。チャンクの順序はそのセッションの端末が保つ。
            registry[sid]?.enqueueSnapshot(data, done: done)
        case .error(let sid, let code, let message):
            if code == "attach_overflow", let sid, let controller = registry[sid] {
                let snapshot = await MainActor.run { self.snapshotVersion }
                await controller.handleAttachOverflow(snapshot: snapshot)
            }
            await MainActor.run { self.onTransientMessage?(message) }
        case .hello, .sessions, .state, .agentState, .notify:
            if case .hello(let caps) = frame {
                Self.log.debug("hello caps=\(caps.sorted().joined(separator: ","), privacy: .public)")
            }
            // 新しく attach するセッションは、次のフレームを処理する前に attach しておく。
            let work = await MainActor.run { self.apply(frame, layout: layout) }
            for controller in work.attach {
                await attach(controller)
            }
            if let activated = work.activated {
                await activated.resendViewSize()
            }
        case .activate(let sid):
            await MainActor.run { self.onActivateRequest?(sid) }
        case .unknown:
            break
        }
    }

    // MARK: - セッション一覧とアクティブセッション

    /// フレームを反映したあとにすること。
    private struct ListWork {
        /// attach する端末。
        var attach: [TerminalController] = []
        /// 新しくアクティブになった、既にある端末（サイズを送り直す）。
        var activated: TerminalController?
    }

    private func apply(_ frame: ServerFrame, layout: TabLayout?) -> ListWork {
        store.apply(frame, layout: layout)
        guard case .sessions = frame else { return ListWork() }
        var work = ListWork()
        work.attach = syncControllers()
        if let activated = updateActiveController(), !work.attach.contains(where: { $0 === activated }) {
            work.activated = activated
        }
        revealReopenedIfReady()
        bootstrapIfNeeded()
        return work
    }

    /// 一覧との差分で端末を作り、消えたセッションの端末を手放す。attach する端末を返す。
    private func syncControllers() -> [TerminalController] {
        let ids = store.sessions.map(\.id)
        let listed = Set(ids)
        for sid in registry.sids where !listed.contains(sid) {
            registry.remove(sid)
        }

        var attach: [TerminalController] = []
        if needsReattach {
            needsReattach = false
            attach = ids.compactMap { registry[$0] }
        }
        for sid in ids where registry[sid] == nil {
            do {
                let controller = try makeController(sid, connection)
                registry.insert(controller)
                attach.append(controller)
            } catch {
                onTransientMessage?("Failed to create a terminal for the session: \(error.localizedDescription)")
            }
        }
        return attach
    }

    /// アクティブセッションの端末に切り替える。切り替えたらその端末を返す。
    @discardableResult
    private func updateActiveController() -> TerminalController? {
        let next = store.activeSessionID.flatMap { registry[$0] }
        guard next !== activeController else { return nil }
        activeController = next
        onActiveControllerChange?(next)
        return next
    }

    private nonisolated func attach(_ controller: TerminalController) async {
        let (grid, snapshot) = await MainActor.run { (self.viewGrid, self.snapshotVersion) }
        if let grid {
            await controller.setViewGrid(grid)
        }
        await controller.attach(snapshot: snapshot)
    }

    /// attach で求める Terminal Snapshot の版。今の接続の `caps` に、自分の libghostty-vt と完全に同じ版の
    /// `snapshot:<版>` があるときだけ、その版を返す（`hello` を送らないデーモン、純 Go のデーモン、版の違うデーモンなら nil）。
    var snapshotVersion: String? {
        let version = GhosttySystem.libraryVersion
        return store.capabilities.contains("snapshot:" + version) ? version : nil
    }

    /// 指定したセッションをアクティブにする。端末が既にあれば replay せずにそのまま表示し、
    /// ほかのクライアントが PTY のサイズを変えているかもしれないので、グリッドサイズを送り直す。
    /// まだ一覧に無いセッション（作った直後）は、一覧に入ったときにアクティブになる。
    public func activate(_ id: String) {
        pendingReopen = nil
        store.activate(id)
        if let activated = updateActiveController() {
            Task { await activated.resendViewSize() }
        }
    }

    // MARK: - タブの操作（spec: tab-operations）

    /// 新しいセッションをホームディレクトリで作り、アクティブにする。一覧はデーモンの `sessions` で変わる。
    public func createSession() async {
        await runActivating { try await self.api.createSession(cwd: nil) }
    }

    /// セッションを複製し、できたセッションをアクティブにする。
    public func duplicateSession(_ id: String) async {
        await runActivating { try await self.api.duplicateSession(id: id) }
    }

    /// 終了済みのセッションを再起動し、できたセッションをアクティブにする。終了していなければ何もしない。
    public func restartSession(_ id: String) async {
        guard store.sessions.first(where: { $0.id == id })?.isExited == true else { return }
        await runActivating { try await self.api.restartSession(id: id) }
    }

    /// セッションを閉じる（確認は呼び出し側で行う）。アクティブなら、一覧が変わったときに選び直す。
    public func closeSession(_ id: String) async {
        do {
            try await api.deleteSession(id: id)
        } catch {
            onTransientMessage?(error.localizedDescription)
        }
    }

    /// 閉じたタブを戻せる接続か（`hello` の `caps` に `undo_close` がある。spec: undo-close-tab「Undo close capability
    /// value」）。`hello` を送らないデーモンと、切断している間は false。
    public var canReopenClosedSession: Bool {
        store.capabilities.contains(Self.undoCloseCapability)
    }

    /// 閉じたタブを戻す機能の値。
    public nonisolated static let undoCloseCapability = "undo_close"

    /// デーモンに戻せる閉じたタブが無かったときに知らせる文。
    public nonisolated static let nothingToReopenMessage = "戻せる閉じたタブはありません"

    /// 最も新しく閉じたタブを戻し、戻ったセッションを一覧に入った時点でアクティブにする（複製と同じ。spec: undo-close-tab
    /// 「Reopen a closed tab from the app」）。接続が `undo_close` を宣言していなければ何も送らない。戻せるものが無い（404）
    /// ときはアクティブを変えずに短く知らせ、それ以外の失敗はエラーを知らせる。
    public func reopenClosedSession() async {
        guard canReopenClosedSession else { return }
        do {
            let session = try await api.reopenClosedSession()
            activate(session.id)
            pendingReopen = session.id
            revealReopenedIfReady()
        } catch let error as RESTError where error.status == 404 {
            onTransientMessage?(Self.nothingToReopenMessage)
        } catch {
            onTransientMessage?(error.localizedDescription)
        }
    }

    // REST と一覧のどちらが先でも、復帰したタブが選択された時点で 1 回だけ知らせる。
    private func revealReopenedIfReady() {
        guard let id = pendingReopen, store.activeSessionID == id else { return }
        pendingReopen = nil
        onReopened?(id)
    }

    /// メモを保存する（失敗したら投げる。メモの編集シートを開いたままにするため）。
    public func updateMemo(_ id: String, memo: String) async throws {
        do {
            try await api.updateSessionMemo(id: id, memo: memo)
        } catch {
            onTransientMessage?(error.localizedDescription)
            throw error
        }
    }

    /// 通知のミュートを切り替える。すぐにこのクライアントの表示を変え、失敗したら戻してメッセージを出す。
    public func toggleNotificationsMuted(_ id: String) async {
        guard let current = store.sessions.first(where: { $0.id == id }) else { return }
        let muted = !current.notificationsMuted
        store.setNotificationsMuted(id, muted)
        do {
            try await api.setSessionNotificationsMuted(id: id, muted: muted)
        } catch {
            store.setNotificationsMuted(id, !muted)
            onTransientMessage?(error.localizedDescription)
        }
    }

    /// 並べ替えた順序を保存する。ローカルの並びは変えず、デーモンの `sessions` を待つ。
    public func reorderSessions(_ ids: [String]) async {
        do {
            try await api.reorderSessions(ids: ids)
        } catch {
            onTransientMessage?(error.localizedDescription)
        }
    }

    package func updateTabGroups(_ layout: TabLayout) async {
        guard let current = store.tabLayout, let api = api as? any TabGroupAPI else { return }
        let conflict = "タブの配置が変更されました。最新の一覧で操作し直してください。"
        guard current.revision == layout.revision else {
            onTransientMessage?(conflict)
            return
        }
        do {
            try await api.updateTabGroups(layout)
        } catch let error as RESTError where error.status == 409 {
            onTransientMessage?(conflict)
        } catch {
            onTransientMessage?(error.localizedDescription)
        }
    }

    private func runActivating(
        _ request: @escaping @Sendable () async throws -> SessionInfo,
        onFailure: (() -> Void)? = nil
    ) async {
        do {
            let session = try await request()
            activate(session.id)
        } catch {
            onTransientMessage?(error.localizedDescription)
            onFailure?()
        }
    }

    // MARK: - 起動時のセッション確保

    private func bootstrapIfNeeded() {
        guard !didBootstrap, let action = store.bootstrapAction() else { return }
        // 起動後に 1 回だけ。再接続では行わない。
        didBootstrap = true
        switch action {
        case .useExisting:
            return
        case .create:
            Task {
                await self.runActivating({ try await self.api.createSession(cwd: nil) }, onFailure: { self.onStartupSessionFailure?() })
            }
        case .restart(let id):
            Task { await self.runActivating { try await self.api.restartSession(id: id) } }
        }
    }

    private func setConnected(_ connected: Bool) {
        guard reportedConnection != connected else { return }
        reportedConnection = connected
        onConnectionChange?(connected)
    }

    private func startGridPropagationIfNeeded() {
        guard gridPropagationTask == nil else { return }
        gridPropagationTask = Task { [weak self] in
            while let self, self.appliedGridGeneration != self.gridGeneration {
                let generation = self.gridGeneration
                guard let target = self.viewGrid else {
                    self.appliedGridGeneration = generation
                    break
                }
                for controller in self.controllersForGridPropagation() {
                    await controller.setViewGrid(target)
                    if self.gridGeneration != generation { break }
                }
                if self.gridGeneration == generation {
                    self.appliedGridGeneration = generation
                }
            }
            self?.gridPropagationTask = nil
        }
    }

    /// グリッドサイズ伝播の対象一覧。表示中のセッションを先頭にして優先的に反映する。
    private func controllersForGridPropagation() -> [TerminalController] {
        let all = registry.all
        guard let active = activeController, all.contains(where: { $0 === active }) else {
            return all
        }
        return [active] + all.filter { $0 !== active }
    }
}
