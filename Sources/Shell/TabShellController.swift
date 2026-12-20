import AppKit
import DaemonClient
import DesktopSupport
import TerminalCore
import TerminalUI

/// サイドバー・端末・未読・コード・タブの操作をつなぐ（webtabinal `App.tsx` に当たる）。
///
/// - タブの一覧は、デーモンの `sessions` でだけ変わる（作る・複製・再起動は、返ってきたセッションをアクティブにするだけ）。
/// - タブの選択・新規作成・サイドバーの開閉のあとは、端末にキーボードフォーカスを戻す。
/// - 未読は `UnreadTracker`、Dock のバッジは未読の数（spec: tab-sidebar「Unread dots and Dock badge」）。
///   未読にするか・通知を出すかは `NotificationCoordinator` が決める（spec: notifications）。
/// - セッションが 1 件以上から 0 件になったら、`quit_when_no_tabs` に従って終了するか、空の画面を出す。
/// - 設定は `ConfigStore` から読み、変わったら再起動せずに反映する（phase4 design D4 の表）。
@MainActor
public final class TabShellController {
    public let coordinator: SessionCoordinator
    public let terminalView: TerminalView
    public let sidebar: SidebarViewController
    public let terminalArea: TerminalAreaViewController
    public let splitViewController: ShellSplitViewController
    public let unread = UnreadTracker()
    /// 利用者が見た done のタブ（pill を idle の見た目にする。add-program-status）。
    public let seenDone = SeenDoneTracker()
    public let chord: ChordController
    public let config: ConfigStore
    public let editor: ConfigEditor
    public let appearance: AppearanceController
    public let notifications: NotificationCoordinator
    public let imageAttach: ImageAttachService?
    /// サイドバーなど周りの UI の配色（配色を切り替えると変わる）。
    public private(set) var palette: ChromePalette {
        didSet { applyChromePalette() }
    }

    /// タブとサイドバーの設定（参照のたびに `ConfigStore` から読む）。
    public var settings: TabSettings { config.settings.tabs }

    private let dockBadge: DockBadge
    private var previousSessionCount: Int?
    /// 接続が切れたときの一覧の世代。再接続して新しい一覧が届くまで（届いたその一覧も）、タブの数の変化で終了しない。
    private var listGenerationAtDisconnect: Int?
    private var memoEditor: MemoEditorSheet?
    private var windowObservers: [NSObjectProtocol] = []
    /// 開いている対応待ちのポップオーバー（spec: attention-switcher）。
    private var attentionPopover: NSPopover?
    private var attentionController: AttentionPopoverController?
    private var attentionPopoverObserver: NSObjectProtocol?
    /// 開いている間、経過時間を進めるために 1 秒ごとに行を作り直す。
    private var attentionTimer: Timer?
    private var didReportSessionsReady = false

    /// タブが 0 件になり、`quit_when_no_tabs` が有効（アプリを終了する。デーモンは残す）。
    public var onQuitRequested: (() -> Void)?
    /// サイドバーの幅をドラッグで変えた（`PATCH /api/config` で保存する）。
    public var onSidebarWidthCommitted: ((Int) -> Void)?
    /// 一覧かアクティブセッションが変わった（ウィンドウのタイトルを変える）。
    public var onStoreChange: (() -> Void)?
    /// コードの保留中の表示（nil なら隠す）。
    public var onPendingChordChange: ((String?) -> Void)?
    /// 実行中のタブを閉じる前に確かめる（テストで差し替える）。nil なら確認のシートを出す。
    public var confirmClose: ((SessionInfo, @escaping @MainActor (Bool) -> Void) -> Void)?
    /// サイドバーの「設定」を押した。
    public var onOpenSettings: (() -> Void)?
    /// 配色が変わった（ウィンドウの背景と外観、コードの表示、設定画面に配る）。
    public var onThemeChange: ((ResolvedTheme) -> Void)?
    /// 一時的に知らせるメッセージ（設定の保存に失敗した、など）。
    public var onTransientMessage: ((String) -> Void)?
    /// 起動後、最初のセッション一覧を受け取った（通知のクリックでタブを選べるようになった）。
    public var onSessionsReady: (() -> Void)?

    /// - Parameters:
    ///   - notificationService: 通知を出すもの。nil なら通知を出さない（未読とバッジは付く）
    ///   - imageUploader: 画像のアップロード。nil なら画像を添付しない
    public init(
        coordinator: SessionCoordinator,
        terminalView: TerminalView,
        config: ConfigStore,
        editor: ConfigEditor,
        appearance: AppearanceController,
        notificationService: (any NativeNotificationServicing)?,
        imageUploader: (any ImageUploadAPI)?,
        dockTile: any DockBadging
    ) {
        self.coordinator = coordinator
        self.terminalView = terminalView
        self.config = config
        self.editor = editor
        self.appearance = appearance
        palette = appearance.theme.chrome
        dockBadge = DockBadge(tile: dockTile)
        sidebar = SidebarViewController(palette: palette)
        terminalArea = TerminalAreaViewController(terminalView: terminalView, palette: palette)
        splitViewController = ShellSplitViewController(
            sidebar: sidebar, terminalArea: terminalArea, sidebarWidth: config.settings.tabs.sidebarWidth
        )
        chord = ChordController(bindings: config.settings.tabs.keyBindings)
        notifications = NotificationCoordinator(
            store: coordinator.store,
            settings: { [weak config] in config?.settings.tabs.notification ?? NotificationSettings() },
            unread: unread,
            service: notificationService
        )
        imageAttach = imageUploader.map { uploader in
            ImageAttachService(store: coordinator.store, uploader: uploader) { [weak terminalView] text in
                terminalView?.pasteText(text)
            }
        }
        let display = config.settings.display
        terminalView.inputSettings.shiftEnterNewline = display.shiftEnterNewline
        terminalView.inputSettings.copyOnSelect = display.copyOnSelect
        terminalView.dropHighlightColor = palette.accent.nsColor
        wire()
        observeConfig()
        refresh()
    }

    isolated deinit {
        windowObservers.forEach(NotificationCenter.default.removeObserver)
        attentionPopoverObserver.map(NotificationCenter.default.removeObserver)
        attentionTimer?.invalidate()
    }

    private func wire() {
        sidebar.onSelect = { [weak self] id in self?.select(id) }
        sidebar.onEditMemo = { [weak self] id in self?.editMemo(id) }
        sidebar.onNewTab = { [weak self] in self?.createTab() }
        sidebar.onNameGroup = { [weak self] id in self?.nameGroup(id) }
        sidebar.onLayout = { [weak self] layout in
            Task { await self?.coordinator.updateTabGroups(layout) }
        }
        sidebar.onReorder = { [weak self] ids in self?.reorder(ids) }
        sidebar.onMenuAction = { [weak self] id, action in self?.perform(action, on: id) }
        sidebar.onOpenSettings = { [weak self] in self?.onOpenSettings?() }
        terminalArea.onNewTab = { [weak self] in self?.createTab() }
        splitViewController.onSidebarWidthCommitted = { [weak self] width in self?.commitSidebarWidth(width) }
        splitViewController.onSidebarToggled = { [weak self] in self?.focusTerminal() }

        chord.isSuspended = { [weak self] in self?.isModalOpen ?? false }
        chord.onAction = { [weak self] action in self?.performChord(action) }
        chord.onPendingChange = { [weak self] pending in
            guard let self else { return }
            self.onPendingChordChange?(pending ? self.chord.pendingIndicatorText : nil)
        }
        terminalView.keyChordHandler = { [weak self] stroke in
            self?.chord.handle(stroke) ?? false
        }
        if let imageAttach {
            imageAttach.onFailure = { [weak self] message in self?.onTransientMessage?(message) }
            terminalView.imageAttachHandler = { [weak self] images in
                guard let self, let imageAttach = self.imageAttach else { return }
                Task { await imageAttach.attach(images) }
            }
        }

        notifications.isWindowFocused = { [weak self] in
            self?.terminalView.window?.isKeyWindow ?? false
        }
        coordinator.onActiveControllerChange = { [weak self] controller in
            self?.terminalView.controller = controller
        }
        // ほかのプログラムが求めたタブを、クリックしたときと同じに選ぶ。ウィンドウとアプリは前に出さない
        // （spec: tab-operations「Selection when other programs create tabs」、add-automation-cli design D9）。
        coordinator.onActivateRequest = { [weak self] sid in self?.select(sid) }
        coordinator.onReopened = { [weak self] id in self?.revealSelection(id) }
        coordinator.onStartupSessionFailure = { [weak self] in
            // 作れなかったことはトーストで知らせる。消えた後も空の画面のままにせず、作り直せる「新規タブ」を出す。
            guard let self, self.coordinator.store.sessions.isEmpty else { return }
            self.terminalArea.isEmptyStateVisible = true
        }
        coordinator.store.onChange = { [weak self] in self?.storeDidChange() }
        coordinator.store.onEvent = { [weak self] event in self?.notifications.handle(event) }
        unread.onChange = { [weak self] in self?.refresh() }
        appearance.onChange = { [weak self] theme in self?.applyTheme(theme) }
    }

    // MARK: - 設定の反映（phase4 design D4）

    private func observeConfig() {
        config.observe([.colorScheme]) { [weak self] settings, _ in
            self?.appearance.scheme = settings.display.colorScheme
        }
        config.observe([.fontFamily, .fontSize]) { [weak self] settings, _ in
            self?.terminalView.setFont(family: settings.display.fontFamily, size: CGFloat(settings.display.fontSize))
        }
        config.observe([.shiftEnterNewline, .copyOnSelect]) { [weak self] settings, _ in
            self?.terminalView.inputSettings.shiftEnterNewline = settings.display.shiftEnterNewline
            self?.terminalView.inputSettings.copyOnSelect = settings.display.copyOnSelect
        }
        config.observe([.keyBindings]) { [weak self] settings, _ in
            self?.chord.bindings = settings.tabs.keyBindings
        }
        config.observe([.sidebarWidth]) { [weak self] settings, _ in
            self?.splitViewController.applyConfiguredWidth(settings.tabs.sidebarWidth)
        }
        config.observe([.scrollbackLines]) { [weak self] settings, _ in
            guard let self else { return }
            let lines = settings.display.scrollbackLines
            for controller in self.coordinator.allControllers {
                Task { await controller.setMaxScrollback(lines) }
            }
        }
    }

    /// 配色を切り替える（spec: color-scheme「Scheme applies everywhere」）。
    private func applyTheme(_ theme: ResolvedTheme) {
        terminalView.setPalette(theme.palette)
        let colors = theme.palette.terminalColors
        for controller in coordinator.allControllers {
            Task { await controller.setColors(colors) }
        }
        palette = theme.chrome
        onThemeChange?(theme)
    }

    private func applyChromePalette() {
        sidebar.palette = palette
        attentionController?.palette = palette
        attentionPopover?.appearance = palette.appearance
        terminalArea.palette = palette
        splitViewController.applyPalette(palette)
        terminalView.dropHighlightColor = palette.accent.nsColor
        terminalView.window?.backgroundColor = palette.background.nsColor
    }

    private func commitSidebarWidth(_ width: Int) {
        onSidebarWidthCommitted?(width)
        Task {
            do {
                try await editor.apply(ConfigPatch(sidebarWidth: width))
            } catch {
                onTransientMessage?(ConfigEditor.message(for: error))
            }
        }
    }

    /// メインウィンドウに載せた。ウィンドウがフォーカスを失ったときと、シートを開いたときに、保留中のコードを取り消す。
    public func attach(to window: NSWindow) {
        windowObservers.forEach(NotificationCenter.default.removeObserver)
        windowObservers = [NSWindow.didResignKeyNotification, NSWindow.willBeginSheetNotification].map { name in
            NotificationCenter.default.addObserver(forName: name, object: window, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated { self?.chord.cancel() }
            }
        }
    }

    /// 開いているメモの編集シート（テスト用）。
    var activeMemoEditor: MemoEditorSheet? { memoEditor }

    /// メモの編集シートや確認のシートを開いている。
    public var isModalOpen: Bool {
        memoEditor != nil || terminalView.window?.attachedSheet != nil
    }

    // MARK: - 一覧の変化

    private func storeDidChange() {
        let store = coordinator.store
        // 一覧から消えたセッションは未読から取り除く（`unread.onChange` で表示も変わる）。
        unread.retain(only: store.sessions.map(\.id))
        seenDone.update(sessions: store.sessions, activeID: store.activeSessionID)
        refresh()
        applyLastTabPolicy()
        onStoreChange?()
        if store.hasReceivedSessions, !didReportSessionsReady {
            didReportSessionsReady = true
            onSessionsReady?()
        }
    }

    private func refresh() {
        let store = coordinator.store
        sidebar.update(sessions: store.sessions, activeID: store.activeSessionID, unread: unread.unreadIDs, seenDone: seenDone.seenIDs, layout: store.tabLayout)
        dockBadge.update(count: unread.count)
        refreshAttentionPopover()
    }

    /// デーモンとの接続が切れた / つながった。
    public func connectionDidChange(connected: Bool) {
        if !connected, listGenerationAtDisconnect == nil {
            listGenerationAtDisconnect = coordinator.store.listGeneration
        }
    }

    private func applyLastTabPolicy() {
        let store = coordinator.store
        guard store.hasReceivedSessions else { return }
        let count = store.sessions.count
        if let generation = listGenerationAtDisconnect {
            // 再接続した後の最初の一覧が届くまでは、何もしない。
            guard store.listGeneration != generation else { return }
            listGenerationAtDisconnect = nil
            // 再接続した後の最初の一覧は、利用者がタブを閉じた結果ではない（デーモンが起動し直して、
            // セッションが無くなっていることもある）。終了はせず、空なら「すべてのタブを閉じました」を出す。
            terminalArea.isEmptyStateVisible = count == 0
            if count == 0, let previousSessionCount, previousSessionCount > 0 {
                onTransientMessage?("Reconnected to the daemon, but its previous sessions are gone (the daemon was restarted).")
            }
            previousSessionCount = count
            return
        }
        switch TabPolicy.lastTabOutcome(previousCount: previousSessionCount, currentCount: count, quitWhenNoTabs: settings.quitWhenNoTabs) {
        case .quit:
            onQuitRequested?()
        case .showEmptyState:
            terminalArea.isEmptyStateVisible = true
        case .none:
            break
        }
        if count > 0 {
            terminalArea.isEmptyStateVisible = false
        }
        previousSessionCount = count
    }

    // MARK: - タブの操作（spec: tab-operations）

    /// タブを選ぶ: アクティブにし（replay しない）、未読を消し、端末にフォーカスを移す。
    public func select(_ id: String) {
        guard coordinator.store.sessions.contains(where: { $0.id == id }) else { return }
        coordinator.activate(id)
        revealSelection(id)
    }

    private func revealSelection(_ id: String) {
        sidebar.reveal(id)
        unread.markRead(id)
        focusTerminal()
    }

    /// その位置（1 から）のタブを選ぶ。無ければ何もしない。選んだら true。
    @discardableResult
    public func selectTab(atPosition position: Int) -> Bool {
        guard canSelectTab(atPosition: position) else { return false }
        select(coordinator.store.sessions[position - 1].id)
        return true
    }

    /// その位置（1 から）にタブがあるか。
    public func canSelectTab(atPosition position: Int) -> Bool {
        position >= 1 && position <= coordinator.store.sessions.count
    }

    /// 新しいタブをホームディレクトリで作り、アクティブにして端末にフォーカスを移す。
    public func createTab() {
        focusTerminal()
        Task {
            await coordinator.createSession()
            focusTerminal()
        }
    }

    public func duplicate(_ id: String) {
        Task {
            await coordinator.duplicateSession(id)
            focusTerminal()
        }
    }

    /// 終了済みのタブを再起動する（終了していなければ何もしない）。
    public func restart(_ id: String) {
        Task {
            await coordinator.restartSession(id)
            focusTerminal()
        }
    }

    /// 「閉じたタブを開く」が使えるか: 接続が `undo_close` を宣言していて、メモの編集シートや確認のシートを開いていない
    /// （spec: keyboard-shortcuts「Reopen closed tab shortcut」）。戻せるタブがあるかはデーモンに聞くまで分からないので見ない。
    public var canReopenClosedTab: Bool {
        coordinator.canReopenClosedSession && !isModalOpen
    }

    /// 最も新しく閉じたタブを戻し、アクティブにして端末にフォーカスを移す（spec: undo-close-tab「Reopen a closed tab
    /// from the app」）。使えないときは何も送らない。
    public func reopenClosedTab() {
        guard canReopenClosedTab else { return }
        Task {
            await coordinator.reopenClosedSession()
            focusTerminal()
        }
    }

    /// タブを閉じる。`confirm_close_running` が有効で実行中なら、先に確かめる。
    public func requestClose(_ id: String) {
        guard let session = coordinator.store.sessions.first(where: { $0.id == id }) else { return }
        guard TabPolicy.needsCloseConfirmation(session, confirmCloseRunning: settings.confirmCloseRunning) else {
            Task { await coordinator.closeSession(id) }
            return
        }
        let close: @MainActor (Bool) -> Void = { [weak self] confirmed in
            guard confirmed, let self else { return }
            Task { await self.coordinator.closeSession(id) }
        }
        if let confirmClose {
            confirmClose(session, close)
        } else {
            presentCloseConfirmation(close)
        }
    }

    private func presentCloseConfirmation(_ completion: @escaping @MainActor (Bool) -> Void) {
        guard let window = terminalView.window else {
            completion(false)
            return
        }
        let alert = NSAlert()
        alert.alertStyle = .warning
        alert.messageText = TabPolicy.closeConfirmationMessage
        alert.addButton(withTitle: "閉じる")
        let cancel = alert.addButton(withTitle: "キャンセル")
        cancel.keyEquivalent = "\u{1b}"
        alert.beginSheetModal(for: window) { [weak self] response in
            MainActor.assumeIsolated {
                completion(response == .alertFirstButtonReturn)
                self?.focusTerminal()
            }
        }
    }

    /// ダブルクリック: タブをアクティブにして、メモの編集シートを開く。
    public func editMemo(_ id: String) {
        guard memoEditor == nil, let session = coordinator.store.sessions.first(where: { $0.id == id }) else { return }
        select(id)
        guard let window = terminalView.window else { return }
        chord.cancel()
        let editor = MemoEditorSheet(initialMemo: session.memo, palette: palette) { [weak self] memo in
            guard let self else { return }
            try await self.coordinator.updateMemo(id, memo: memo)
        }
        presentEditor(editor, for: window)
    }

    private func nameGroup(_ id: UUID?) {
        guard !isModalOpen, let window = terminalView.window, let layout = coordinator.store.tabLayout else { return }
        let group = layout.groups.first { $0.id == id }
        guard id == nil || group != nil else { return }
        chord.cancel()
        let editor = MemoEditorSheet(initialMemo: group?.name ?? "", groupTitle: id == nil ? "新規グループ" : "名前を変更",
                                     palette: palette) { [weak self] text in
            guard let next = layout.naming(id, text: text) else { return }
            await self?.coordinator.updateTabGroups(next)
        }
        presentEditor(editor, for: window)
    }

    private func presentEditor(_ editor: MemoEditorSheet, for window: NSWindow) {
        memoEditor = editor
        sidebar.isMemoEditorOpen = true
        editor.begin(for: window) { [weak self] in
            guard let self else { return }
            self.memoEditor = nil
            self.sidebar.isMemoEditorOpen = false
            self.focusTerminal()
        }
    }

    public func toggleNotificationsMuted(_ id: String) {
        Task { await coordinator.toggleNotificationsMuted(id) }
    }

    public func reorder(_ ids: [String]) {
        Task { await coordinator.reorderSessions(ids) }
    }

    /// 右クリックメニューの項目。
    public func perform(_ action: TabMenuItemState.Action, on id: String) {
        switch action {
        case .duplicate: duplicate(id)
        case .restart: restart(id)
        case .close: requestClose(id)
        case .toggleNotifications: toggleNotificationsMuted(id)
        }
    }

    // MARK: - サイドバーとコード

    /// サイドバーを隠す・表示する（状態は保存しない）。切り替えたら端末にフォーカスを戻す。
    public func toggleSidebar(animated: Bool = true) {
        splitViewController.toggleSidebarVisibility(animated: animated)
    }

    private func performChord(_ action: ChordAction) {
        switch action {
        case .toggleSidebar:
            toggleSidebar()
        case .next, .prev:
            let sessions = coordinator.store.sessions
            let activeIndex = sessions.firstIndex { $0.id == coordinator.store.activeSessionID } ?? -1
            let index = Keymap.neighbourTabIndex(count: sessions.count, activeIndex: activeIndex, direction: action == .next ? .next : .prev)
            if index >= 0 {
                select(sessions[index].id)
            }
        case .attention:
            selectFirstAttentionTab()
        case .none, .arm, .cancel:
            break
        }
    }

    // MARK: - 対応待ちのタブ（spec: attention-switcher）

    /// 対応待ちの順序。今の一覧と未読の集合から、使うたびに求める。
    public func attentionOrder() -> [AttentionEntry] {
        let store = coordinator.store
        return Attention.order(sessions: store.sessions, unread: unread.unreadIDs, activeID: store.activeSessionID)
    }

    /// Dock のメニューに並べる入力待ちのタブ（spec: attention-switcher「Attention Dock menu」）。
    /// 今の一覧・未読・アクティブなタブから、開くたびに求める。
    public func attentionDockItems() -> [AttentionDockItem] {
        let store = coordinator.store
        return Attention.dockItems(sessions: store.sessions, unread: unread.unreadIDs, activeID: store.activeSessionID)
    }

    /// 対応待ちの先頭のタブへ移る（コードの `attention`。ポップオーバーは開かない）。対象が無ければ何もしない。
    public func selectFirstAttentionTab() {
        guard let first = attentionOrder().first else { return }
        select(first.sessionID)
    }

    /// 対応待ちのポップオーバーを開いている。
    public var isAttentionPopoverShown: Bool { attentionController != nil }

    /// 開いているポップオーバーの中身（テスト用）。
    var activeAttentionPopover: AttentionPopoverController? { attentionController }

    /// 対応待ちのポップオーバーを開く。開いていれば閉じる（メニューの「対応待ちのタブ…」）。
    public func toggleAttentionPopover() {
        if isAttentionPopoverShown {
            closeAttentionPopover()
        } else {
            showAttentionPopover()
        }
    }

    /// 端末の領域の上端中央に出す（サイドバーを隠していても出せる。design D5）。
    private func showAttentionPopover() {
        let anchor = terminalArea.view
        guard let window = anchor.window, !isModalOpen else { return }
        chord.cancel()
        // 設定画面など、ほかのウィンドウが前面にあっても、メインウィンドウの上に出す。
        if !window.isKeyWindow, window.isVisible {
            window.makeKeyAndOrderFront(nil)
        }
        let controller = AttentionPopoverController(palette: palette)
        controller.maxHeight = max(anchor.bounds.height - 48, 0)
        controller.onChoose = { [weak self] id in self?.chooseAttentionTab(id) }
        controller.onClose = { [weak self] in self?.closeAttentionPopover() }
        controller.setRows(attentionRows())
        attentionController = controller

        let popover = NSPopover()
        popover.behavior = .transient
        popover.appearance = palette.appearance
        popover.contentViewController = controller
        attentionPopover = popover
        // 外をクリックして閉じたときも、後片付けをする。
        attentionPopoverObserver = NotificationCenter.default.addObserver(
            forName: NSPopover.didCloseNotification, object: popover, queue: .main
        ) { [weak self] _ in
            MainActor.assumeIsolated { self?.attentionPopoverDidClose(popover) }
        }
        let bounds = anchor.bounds
        let top = anchor.isFlipped ? bounds.minY : bounds.maxY - 1
        popover.show(
            relativeTo: NSRect(x: bounds.midX - 1, y: top, width: 2, height: 1),
            of: anchor,
            preferredEdge: anchor.isFlipped ? .maxY : .minY
        )
        controller.view.window?.makeFirstResponder(controller.keyResponder)

        let timer = Timer(timeInterval: 1, repeats: true) { [weak self] _ in
            MainActor.assumeIsolated { self?.refreshAttentionPopover() }
        }
        RunLoop.main.add(timer, forMode: .common)
        attentionTimer = timer
    }

    /// ポップオーバーを閉じる（タブは変えない）。端末にフォーカスを戻す。
    public func closeAttentionPopover() {
        guard let popover = attentionPopover else { return }
        popover.close()
        // `close()` は通知を送るが、表示していなかった（ウィンドウが画面に無い）ときにも片付ける。
        attentionPopoverDidClose(popover)
        focusTerminal()
    }

    private func attentionPopoverDidClose(_ popover: NSPopover) {
        guard popover === attentionPopover else { return }
        attentionPopoverObserver.map(NotificationCenter.default.removeObserver)
        attentionPopoverObserver = nil
        attentionTimer?.invalidate()
        attentionTimer = nil
        attentionPopover = nil
        attentionController = nil
    }

    /// ポップオーバーで選んだ: サイドバーで選んだのと同じにして（アクティブにし、未読を消し、端末にフォーカス）、閉じる。
    private func chooseAttentionTab(_ id: String) {
        closeAttentionPopover()
        select(id)
    }

    /// 開いている間、一覧・未読の変化と 1 秒ごとに行を作り直す（選択は ID で引き継ぐ）。
    private func refreshAttentionPopover() {
        guard let attentionController else { return }
        attentionController.setRows(attentionRows())
    }

    /// 今の対応待ちの順序の行。
    func attentionRows(now: Date = Date()) -> [AttentionRowModel] {
        let byID = Dictionary(coordinator.store.sessions.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        return attentionOrder().enumerated().compactMap { index, entry in
            byID[entry.sessionID].map { AttentionRowModel(entry: entry, session: $0, position: index + 1, now: now) }
        }
    }

    /// 端末にキーボードフォーカスを移す（シートを開いているときは、閉じたときに移す）。
    public func focusTerminal() {
        guard let window = terminalView.window, window.attachedSheet == nil else { return }
        window.makeFirstResponder(terminalView)
    }
}
