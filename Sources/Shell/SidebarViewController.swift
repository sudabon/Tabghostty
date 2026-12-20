import AppKit
import DaemonClient

/// 左のサイドバー（spec: tab-sidebar「Sidebar layout」、phase3 design D2）。
///
/// デーモンの順序どおりにタブを並べる（自動では並べ替えない）。下に「＋ 新規タブ」と「設定」を置く。
/// 行の操作（選択、メモ、並べ替え、右クリックメニュー）は、コールバックで呼び出し側に任せる。
@MainActor
public final class SidebarViewController: NSViewController, NSTableViewDataSource, NSTableViewDelegate, TabRowViewDelegate {
    /// メモのツールチップを出すまでの時間（1 秒）。
    public static let memoTooltipDelay: TimeInterval = 1

    public var onSelect: ((String) -> Void)?
    public var onEditMemo: ((String) -> Void)?
    public var onNewTab: (() -> Void)?
    public var onOpenSettings: (() -> Void)?
    /// 並べ替えた後の、すべてのセッションの ID。
    public var onReorder: (([String]) -> Void)?
    public var onMenuAction: ((String, TabMenuItemState.Action) -> Void)?
    var onNameGroup: ((UUID?) -> Void)?
    var onLayout: ((TabLayout) -> Void)?
    var folds = GroupFolds()
    private(set) var displayRows: [SidebarRow] = []
    private(set) var layout: TabLayout?
    public var onCollapse: (() -> Void)?

    public var palette: ChromePalette {
        didSet { applyPalette() }
    }

    /// メモの編集シートを開いている（ツールチップを出さない）。
    public var isMemoEditorOpen = false {
        didSet {
            if isMemoEditorOpen { hideMemoTooltip() }
        }
    }

    public private(set) var sessions: [SessionInfo] = []
    public private(set) var rows: [TabRowModel] = []

    let tableView = NSTableView()
    private let scrollView = NSScrollView()
    private let groupButton = NSButton(title: "新規グループ", target: nil, action: nil)
    private let collapseButton = NSButton()
    private let newTabButton = DashedButton(title: "＋ 新規タブ")
    private let settingsButton = NSButton()
    private let tooltip: MemoTooltip
    private var tooltipWork: DispatchWorkItem?
    private var drag: (id: String, revision: String?, rows: [SidebarRow], ids: [String])?
    private var hoveredRowID: String?
    private var observers: [NSObjectProtocol] = []
    private var windowResizeObserver: NSObjectProtocol?

    public init(palette: ChromePalette) {
        self.palette = palette
        tooltip = MemoTooltip(palette: palette)
        super.init(nibName: nil, bundle: nil)
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) {
        fatalError("init(coder:) is not supported")
    }

    isolated deinit {
        observers.forEach(NotificationCenter.default.removeObserver)
        if let windowResizeObserver {
            NotificationCenter.default.removeObserver(windowResizeObserver)
        }
    }

    // MARK: - ビュー

    public override func loadView() {
        let root = SidebarBackgroundView()
        root.color = palette.sidebar

        collapseButton.image = NSImage(systemSymbolName: "sidebar.left", accessibilityDescription: "サイドバーを閉じる")
        collapseButton.isBordered = false
        collapseButton.imagePosition = .imageOnly
        collapseButton.setAccessibilityLabel("サイドバーを閉じる")
        collapseButton.toolTip = "サイドバーを閉じる"
        collapseButton.target = self
        collapseButton.action = #selector(collapse)
        collapseButton.refusesFirstResponder = true

        groupButton.image = NSImage(systemSymbolName: "folder.badge.plus", accessibilityDescription: nil)
        groupButton.imagePosition = .imageLeading
        groupButton.imageHugsTitle = true
        groupButton.isBordered = false
        groupButton.font = .systemFont(ofSize: 12)
        groupButton.refusesFirstResponder = true
        groupButton.target = self
        groupButton.action = #selector(newGroup)
        groupButton.isHidden = layout == nil

        let column = NSTableColumn(identifier: NSUserInterfaceItemIdentifier("tab"))
        column.resizingMask = .autoresizingMask
        tableView.addTableColumn(column)
        tableView.headerView = nil
        tableView.style = .plain
        tableView.backgroundColor = .clear
        tableView.selectionHighlightStyle = .none
        tableView.intercellSpacing = NSSize(width: 0, height: 4)
        tableView.rowHeight = TabRowView.height
        tableView.columnAutoresizingStyle = .uniformColumnAutoresizingStyle
        tableView.focusRingType = .none
        tableView.refusesFirstResponder = true
        tableView.dataSource = self
        tableView.delegate = self
        tableView.registerForDraggedTypes([.tabghosttySessionID])
        tableView.draggingDestinationFeedbackStyle = layout?.groups.isEmpty == false ? .regular : .gap
        tableView.setAccessibilityLabel("タブ")

        scrollView.documentView = tableView
        scrollView.drawsBackground = false
        scrollView.hasVerticalScroller = true
        scrollView.autohidesScrollers = true
        scrollView.automaticallyAdjustsContentInsets = false
        scrollView.contentInsets = NSEdgeInsets(top: 8, left: 0, bottom: 8, right: 0)
        scrollView.contentView.postsBoundsChangedNotifications = true

        newTabButton.target = self
        newTabButton.action = #selector(newTab)
        newTabButton.refusesFirstResponder = true

        settingsButton.title = "設定"
        settingsButton.image = NSImage(systemSymbolName: "gearshape", accessibilityDescription: nil)
        settingsButton.imagePosition = .imageLeading
        settingsButton.imageHugsTitle = true
        settingsButton.isBordered = false
        settingsButton.font = .systemFont(ofSize: 13)
        settingsButton.target = self
        settingsButton.action = #selector(openSettings)
        settingsButton.refusesFirstResponder = true

        for view in [groupButton, collapseButton, scrollView, newTabButton, settingsButton] {
            view.translatesAutoresizingMaskIntoConstraints = false
            root.addSubview(view)
        }
        NSLayoutConstraint.activate([
            groupButton.leadingAnchor.constraint(equalTo: root.leadingAnchor, constant: 8),
            groupButton.centerYAnchor.constraint(equalTo: collapseButton.centerYAnchor),
            groupButton.trailingAnchor.constraint(lessThanOrEqualTo: collapseButton.leadingAnchor, constant: -4),
            collapseButton.topAnchor.constraint(equalTo: root.topAnchor, constant: 6),
            collapseButton.trailingAnchor.constraint(equalTo: root.trailingAnchor, constant: -8),
            collapseButton.widthAnchor.constraint(equalToConstant: 24),
            collapseButton.heightAnchor.constraint(equalToConstant: 24),

            scrollView.topAnchor.constraint(equalTo: collapseButton.bottomAnchor),
            scrollView.leadingAnchor.constraint(equalTo: root.leadingAnchor),
            scrollView.trailingAnchor.constraint(equalTo: root.trailingAnchor),

            newTabButton.topAnchor.constraint(equalTo: scrollView.bottomAnchor, constant: 8),
            newTabButton.leadingAnchor.constraint(equalTo: root.leadingAnchor, constant: 8),
            newTabButton.trailingAnchor.constraint(equalTo: root.trailingAnchor, constant: -8),
            newTabButton.heightAnchor.constraint(equalToConstant: 38),

            settingsButton.topAnchor.constraint(equalTo: newTabButton.bottomAnchor, constant: 8),
            settingsButton.leadingAnchor.constraint(equalTo: root.leadingAnchor, constant: 8),
            settingsButton.trailingAnchor.constraint(equalTo: root.trailingAnchor, constant: -8),
            settingsButton.heightAnchor.constraint(equalToConstant: 34),
            settingsButton.bottomAnchor.constraint(equalTo: root.bottomAnchor, constant: -8),
        ])
        view = root
        applyPalette()

        // スクロールしたらツールチップを隠す。
        observers.append(NotificationCenter.default.addObserver(
            forName: NSView.boundsDidChangeNotification, object: scrollView.contentView, queue: .main
        ) { [weak self] _ in
            MainActor.assumeIsolated { self?.hideMemoTooltip() }
        })
    }

    public override func viewDidAppear() {
        super.viewDidAppear()
        if let windowResizeObserver {
            NotificationCenter.default.removeObserver(windowResizeObserver)
        }
        // ウィンドウの大きさが変わったらツールチップを隠す（位置がずれるため）。
        windowResizeObserver = NotificationCenter.default.addObserver(
            forName: NSWindow.didResizeNotification, object: view.window, queue: .main
        ) { [weak self] _ in
            MainActor.assumeIsolated { self?.hideMemoTooltip() }
        }
    }

    private func applyPalette() {
        guard isViewLoaded else { return }
        (view as? SidebarBackgroundView)?.color = palette.sidebar
        view.appearance = palette.appearance
        groupButton.contentTintColor = palette.muted.nsColor
        collapseButton.contentTintColor = palette.muted.nsColor
        newTabButton.palette = palette
        settingsButton.contentTintColor = palette.muted.nsColor
        settingsButton.attributedTitle = NSAttributedString(string: "設定", attributes: [
            .foregroundColor: palette.muted.nsColor,
            .font: NSFont.systemFont(ofSize: 13),
        ])
        tooltip.palette = palette
        refreshVisibleRows()
    }

    // MARK: - 表示内容

    public func update(sessions: [SessionInfo], activeID: String?, unread: Set<String>, seenDone: Set<String> = []) {
        update(sessions: sessions, activeID: activeID, unread: unread, seenDone: seenDone, layout: nil)
    }

    func update(sessions: [SessionInfo], activeID: String?, unread: Set<String>, seenDone: Set<String>, layout: TabLayout?) {
        self.sessions = sessions
        self.layout = layout
        if let layout { folds.retain(layout) }
        groupButton.isHidden = layout == nil
        let oldIDs = rows.map(\.id)
        rows = sessions.map {
            TabRowModel(session: $0, isActive: $0.id == activeID, isUnread: unread.contains($0.id), isDoneSeen: seenDone.contains($0.id))
        }
        rebuildRows(orderChanged: oldIDs != rows.map(\.id))
    }

    private func rebuildRows(orderChanged: Bool = false) {
        let next = SidebarRow.build(count: rows.count, layout: layout, folded: folds.ids)
        let reload = orderChanged || next != displayRows
        displayRows = next
        guard isViewLoaded else { return }
        if reload {
            tableView.draggingDestinationFeedbackStyle = layout?.groups.isEmpty == false ? .regular : .gap
            hideMemoTooltip()
            tableView.reloadData()
        } else {
            refreshVisibleRows()
        }
        if tooltip.isVisible, let hoveredRowID, let model = rows.first(where: { $0.id == hoveredRowID }), model.memo != tooltip.text {
            hideMemoTooltip()
        }
    }

    private func refreshVisibleRows() {
        for (row, item) in displayRows.enumerated() {
            guard let view = tableView.view(atColumn: 0, row: row, makeIfNecessary: false) else { continue }
            switch item {
            case .tab(let index):
                let tab = view as? TabRowView
                tab?.palette = palette
                tab?.configure(rows[index])
            case .header(let id, _):
                if let header = view as? TabGroupHeader { configure(header, id: id) }
            }
        }
    }

    private func configure(_ header: TabGroupHeader, id: UUID?) {
        let group = layout?.groups.first { $0.id == id }
        let folded = id.map(folds.ids.contains) ?? false
        let members = Set(group?.members ?? [])
        header.configure(group: group, folded: folded,
                         active: rows.contains { $0.isActive && members.contains($0.id) },
                         unread: rows.contains { $0.isUnread && members.contains($0.id) }, palette: palette)
        header.onToggle = { [weak self] in
            if let id { self?.toggleGroup(id) }
        }
        header.onRename = { [weak self] in self?.onNameGroup?(id) }
        header.onDissolve = { [weak self] in
            guard let self, let id, let next = self.layout?.dissolving(id) else { return }
            self.onLayout?(next)
        }
    }

    @objc private func newGroup() { onNameGroup?(nil) }

    func toggleGroup(_ id: UUID) {
        guard layout?.groups.contains(where: { $0.id == id }) == true else { return }
        folds.toggle(id)
        rebuildRows()
    }

    func reveal(_ id: String) {
        if let group = layout?.group(of: id), folds.ids.contains(group) { toggleGroup(group) }
        guard isViewLoaded, let index = rows.firstIndex(where: { $0.id == id }),
              let row = displayRows.firstIndex(of: .tab(index)) else { return }
        tableView.scrollRowToVisible(row)
    }

    /// 行の表示（テスト用）。
    func rowView(at index: Int) -> TabRowView? {
        tableView.view(atColumn: 0, row: index, makeIfNecessary: true) as? TabRowView
    }

    // MARK: - テーブル

    public func numberOfRows(in tableView: NSTableView) -> Int {
        displayRows.count
    }

    public func tableView(_ tableView: NSTableView, heightOfRow row: Int) -> CGFloat {
        if case .header = displayRows[row] { return 28 }
        return TabRowView.height
    }

    public func tableView(_ tableView: NSTableView, viewFor tableColumn: NSTableColumn?, row: Int) -> NSView? {
        if case .header(let id, _) = displayRows[row] {
            let header = (tableView.makeView(withIdentifier: TabGroupHeader.reuseID, owner: self) as? TabGroupHeader)
                ?? TabGroupHeader(frame: .zero)
            configure(header, id: id)
            return header
        }
        guard case .tab(let index) = displayRows[row] else { return nil }
        let view = (tableView.makeView(withIdentifier: TabRowView.identifier, owner: self) as? TabRowView)
            ?? TabRowView(palette: palette)
        view.palette = palette
        view.delegate = self
        view.configure(rows[index])
        return view
    }

    public func tableView(_ tableView: NSTableView, shouldSelectRow row: Int) -> Bool {
        false
    }

    // MARK: - 並べ替え（spec: tab-operations「Reorder tabs by dragging」）

    public func tableView(
        _ tableView: NSTableView,
        validateDrop info: NSDraggingInfo,
        proposedRow row: Int,
        proposedDropOperation dropOperation: NSTableView.DropOperation
    ) -> NSDragOperation {
        guard info.draggingSource is TabRowView, let id = Self.sessionID(from: info), currentDrag(id) else { return [] }
        tableView.setDropRow(row, dropOperation: dropFeedback(row: row, proposed: dropOperation))
        return .move
    }

    public func tableView(
        _ tableView: NSTableView,
        acceptDrop info: NSDraggingInfo,
        row: Int,
        dropOperation: NSTableView.DropOperation
    ) -> Bool {
        guard info.draggingSource is TabRowView, let id = Self.sessionID(from: info) else { return false }
        return commitDrop(id, row: row, operation: dropOperation)
    }

    func dropFeedback(row: Int, proposed: NSTableView.DropOperation) -> NSTableView.DropOperation {
        if proposed == .on, displayRows.indices.contains(row), case .header = displayRows[row] { return .on }
        return .above
    }

    private func currentDrag(_ id: String) -> Bool {
        guard let drag else { return false }
        return drag.id == id && drag.revision == layout?.revision && drag.rows == displayRows && drag.ids == rows.map(\.id)
    }

    func commitDrop(_ id: String, row: Int, operation: NSTableView.DropOperation) -> Bool {
        defer { drag = nil }
        guard currentDrag(id) else { return false }
        // ローカルの並びは変えず、デーモンの sessions を待つ。
        if let layout, !layout.groups.isEmpty {
            guard let target = layout.destination(in: displayRows, row: row, onHeader: operation == .on),
                  let next = layout.moving(id, to: target) else { return false }
            onLayout?(next)
        } else {
            guard let order = Self.reorderedIDs(rows.map(\.id), moving: id, toRow: row) else { return false }
            onReorder?(order)
        }
        return true
    }

    private static func sessionID(from info: NSDraggingInfo) -> String? {
        info.draggingPasteboard.string(forType: .tabghosttySessionID)
    }

    /// `id` を、行 `row` の前（`row == ids.count` なら末尾）に動かした順序。動かないなら nil。
    nonisolated static func reorderedIDs(_ ids: [String], moving id: String, toRow row: Int) -> [String]? {
        guard let from = ids.firstIndex(of: id) else { return nil }
        var to = min(max(row, 0), ids.count)
        if to > from { to -= 1 }
        guard to != from else { return nil }
        var next = ids
        next.remove(at: from)
        next.insert(id, at: to)
        return next
    }

    // MARK: - 行の操作

    func tabRowClicked(_ row: TabRowView) {
        guard let id = row.model?.id else { return }
        onSelect?(id)
    }

    func tabRowDoubleClicked(_ row: TabRowView) {
        guard let id = row.model?.id else { return }
        hideMemoTooltip()
        onEditMemo?(id)
    }

    func tabRowWillBeginDrag(_ row: TabRowView) {
        hideMemoTooltip()
        guard let id = row.model?.id else { return }
        drag = (id, layout?.revision, displayRows, rows.map(\.id))
    }

    func tabRowMenu(_ row: TabRowView) -> NSMenu? {
        hideMemoTooltip()
        guard let id = row.model?.id, let session = sessions.first(where: { $0.id == id }) else { return nil }
        return TabContextMenu.makeMenu(for: session) { [weak self] action in
            self?.onMenuAction?(id, action)
        }
    }

    func tabRow(_ row: TabRowView, hoverChanged hovering: Bool) {
        guard let id = row.model?.id else { return }
        if hovering {
            hideMemoTooltip()
            hoveredRowID = id
            scheduleMemoTooltip(for: row, id: id)
        } else if hoveredRowID == id {
            hideMemoTooltip()
            hoveredRowID = nil
        }
    }

    // MARK: - メモのツールチップ（spec: tab-sidebar「Memo tooltip」）

    /// ツールチップを出しているか（テスト用）。
    var isMemoTooltipVisible: Bool { tooltip.isVisible }
    var memoTooltipText: String { tooltip.text }

    private func scheduleMemoTooltip(for row: TabRowView, id: String) {
        guard !isMemoEditorOpen, let memo = rows.first(where: { $0.id == id })?.memo, !memo.isEmpty else { return }
        let work = DispatchWorkItem { [weak self, weak row] in
            MainActor.assumeIsolated {
                guard let self, let row, self.hoveredRowID == id, row.model?.id == id, !self.isMemoEditorOpen,
                      let memo = self.rows.first(where: { $0.id == id })?.memo, !memo.isEmpty else { return }
                self.tooltipWork = nil
                self.tooltip.show(memo, beside: row, rowContentRect: row.bounds.insetBy(dx: TabRowView.horizontalInset, dy: 0))
            }
        }
        tooltipWork = work
        DispatchQueue.main.asyncAfter(deadline: .now() + Self.memoTooltipDelay, execute: work)
    }

    /// ツールチップを隠す（ポインタが離れた、メモの編集、ドラッグ、スクロール、ウィンドウの大きさの変更、メニュー）。
    public func hideMemoTooltip() {
        tooltipWork?.cancel()
        tooltipWork = nil
        tooltip.hide()
    }

    // MARK: - ボタン

    @objc private func collapse() {
        onCollapse?()
    }

    @objc private func newTab() {
        onNewTab?()
    }

    @objc private func openSettings() {
        onOpenSettings?()
    }
}

/// サイドバーの背景（chrome トークンの sidebar 色）。
@MainActor
private final class SidebarBackgroundView: NSView {
    var color = ChromePalette.dark.sidebar {
        didSet { needsDisplay = true }
    }

    override var isOpaque: Bool { true }

    override func draw(_ dirtyRect: NSRect) {
        color.nsColor.setFill()
        dirtyRect.fill()
    }
}

/// 点線の枠のボタン（「＋ 新規タブ」。Web 版の `.new-tab`）。
@MainActor
final class DashedButton: NSButton {
    var palette = ChromePalette.dark {
        didSet { applyPalette() }
    }

    private var trackingArea: NSTrackingArea?
    private var isHovered = false {
        didSet { needsDisplay = true }
    }

    init(title: String) {
        super.init(frame: .zero)
        self.title = title
        isBordered = false
        setButtonType(.momentaryChange)
        font = .systemFont(ofSize: 13)
        applyPalette()
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) {
        fatalError("init(coder:) is not supported")
    }

    private func applyPalette() {
        attributedTitle = NSAttributedString(string: title, attributes: [
            .foregroundColor: palette.text.nsColor,
            .font: font ?? NSFont.systemFont(ofSize: 13),
        ])
        needsDisplay = true
    }

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        if let trackingArea { removeTrackingArea(trackingArea) }
        let area = NSTrackingArea(rect: .zero, options: [.mouseEnteredAndExited, .activeInActiveApp, .inVisibleRect], owner: self)
        addTrackingArea(area)
        trackingArea = area
    }

    override func mouseEntered(with event: NSEvent) { isHovered = true }
    override func mouseExited(with event: NSEvent) { isHovered = false }

    override func draw(_ dirtyRect: NSRect) {
        let path = NSBezierPath(roundedRect: bounds.insetBy(dx: 0.5, dy: 0.5), xRadius: 6, yRadius: 6)
        path.lineWidth = 1
        path.setLineDash([4, 3], count: 2, phase: 0)
        (isHovered ? palette.accent : palette.border).nsColor.setStroke()
        path.stroke()
        super.draw(dirtyRect)
    }
}
