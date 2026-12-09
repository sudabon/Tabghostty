import AppKit

/// 対応待ちのポップオーバーの中身（spec: attention-switcher「Attention popover」「Attention popover keyboard operation」。design D5）。
///
/// 行は `AttentionRowModel`、キー操作は `AttentionNavigation` に任せる。表示とキーの変換だけを受け持ち、
/// 選んだ・閉じたことは `onChoose` / `onClose` で `TabShellController` に知らせる。
@MainActor
public final class AttentionPopoverController: NSViewController {
    /// 対象が無いときの文言。
    public static let emptyText = "対応待ちのタブはありません"
    static let width: CGFloat = 480
    static let rowHeight: CGFloat = 44
    static let padding: CGFloat = 6

    public var palette: ChromePalette {
        didSet { applyPalette() }
    }

    /// 行を選んだ（クリック・Enter・数字）。
    public var onChoose: ((String) -> Void)?
    /// 何も選ばずに閉じる（Escape）。
    public var onClose: (() -> Void)?
    /// 高さの上限（端末の領域に収める）。
    public var maxHeight: CGFloat = 480 {
        didSet { updatePreferredSize() }
    }

    public private(set) var rows: [AttentionRowModel] = []
    public private(set) var navigation = AttentionNavigation(ids: [])

    private let keyView = AttentionKeyView()
    private let scrollView = NSScrollView()
    private let listView = AttentionListView()
    private let emptyLabel = NSTextField(labelWithString: AttentionPopoverController.emptyText)
    private var rowViews: [AttentionRowView] = []

    public init(palette: ChromePalette) {
        self.palette = palette
        super.init(nibName: nil, bundle: nil)
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) {
        fatalError("init(coder:) is not supported")
    }

    public override func loadView() {
        keyView.onKey = { [weak self] key in self?.handle(key) }
        keyView.setAccessibilityRole(.list)
        keyView.setAccessibilityLabel("対応待ちのタブ")

        scrollView.translatesAutoresizingMaskIntoConstraints = false
        scrollView.drawsBackground = false
        scrollView.hasVerticalScroller = true
        scrollView.autohidesScrollers = true
        scrollView.documentView = listView
        keyView.addSubview(scrollView)

        emptyLabel.translatesAutoresizingMaskIntoConstraints = false
        emptyLabel.alignment = .center
        emptyLabel.font = .systemFont(ofSize: 13)
        keyView.addSubview(emptyLabel)

        NSLayoutConstraint.activate([
            scrollView.leadingAnchor.constraint(equalTo: keyView.leadingAnchor),
            scrollView.trailingAnchor.constraint(equalTo: keyView.trailingAnchor),
            scrollView.topAnchor.constraint(equalTo: keyView.topAnchor, constant: Self.padding),
            scrollView.bottomAnchor.constraint(equalTo: keyView.bottomAnchor, constant: -Self.padding),
            emptyLabel.centerXAnchor.constraint(equalTo: keyView.centerXAnchor),
            emptyLabel.centerYAnchor.constraint(equalTo: keyView.centerYAnchor),
        ])
        view = keyView
        rebuildRows()
        applyPalette()
    }

    /// キーを受けるビュー（ポップオーバーを開いたら first responder にする）。
    public var keyResponder: NSView { keyView }

    /// 選んでいる行のタブ。
    public var selectedID: String? { navigation.selectedID }

    /// 「対応待ちのタブはありません」を出している。
    public var isShowingEmptyText: Bool {
        loadViewIfNeeded()
        return !emptyLabel.isHidden
    }

    /// 行を差し替える。選んでいたタブがまだあればそれを選んだまま、無ければ先頭を選ぶ。
    public func setRows(_ rows: [AttentionRowModel]) {
        guard rows != self.rows else { return }
        let idsChanged = rows.map(\.id) != self.rows.map(\.id)
        self.rows = rows
        navigation.update(ids: rows.map(\.id))
        guard isViewLoaded else { return }
        if idsChanged || rowViews.count != rows.count {
            rebuildRows()
        } else {
            for (view, row) in zip(rowViews, rows) {
                view.model = row
            }
            applySelection()
        }
    }

    /// キーを 1 つ処理する（テストでも使う）。
    @discardableResult
    public func handle(_ key: AttentionNavigation.Key) -> AttentionNavigation.Outcome {
        let outcome = navigation.handle(key)
        switch outcome {
        case .moved:
            applySelection()
            scrollSelectionToVisible()
        case .choose(let id):
            onChoose?(id)
        case .close:
            onClose?()
        case .ignored:
            break
        }
        return outcome
    }

    /// キーイベントを `AttentionNavigation.Key` に直す。ほかのキーは nil（捨てる）。
    ///
    /// - 矢印・Enter（テンキーを含む）・Escape は、Command・Control・Option の無いとき。
    /// - 数字は修飾キーの無い `1`〜`9`（テンキーを含む）。
    public static func key(for event: NSEvent) -> AttentionNavigation.Key? {
        guard event.type == .keyDown else { return nil }
        let flags = event.modifierFlags.intersection(.deviceIndependentFlagsMask)
        let commandLike = flags.intersection([.command, .control, .option])
        switch event.keyCode {
        case 0x35: return .escape
        case 0x7E: return commandLike.isEmpty ? .up : nil
        case 0x7D: return commandLike.isEmpty ? .down : nil
        case 0x24, 0x4C: return commandLike.isEmpty ? .enter : nil
        default: break
        }
        guard commandLike.isEmpty, !flags.contains(.shift),
              let characters = event.charactersIgnoringModifiers, characters.count == 1,
              let digit = Int(characters), (1...9).contains(digit)
        else { return nil }
        return .digit(digit)
    }

    // MARK: - 表示

    private func rebuildRows() {
        rowViews.forEach { $0.removeFromSuperview() }
        rowViews = rows.map { row in
            let view = AttentionRowView(model: row, palette: palette)
            view.onClick = { [weak self] id in
                self?.navigation.select(id: id)
                self?.applySelection()
                self?.onChoose?(id)
            }
            return view
        }
        listView.setRows(rowViews, rowHeight: Self.rowHeight, width: Self.width)
        emptyLabel.isHidden = !rows.isEmpty
        scrollView.isHidden = rows.isEmpty
        applySelection()
        updatePreferredSize()
    }

    private func applySelection() {
        for (index, view) in rowViews.enumerated() {
            view.isSelected = index == navigation.selectedIndex
        }
    }

    private func scrollSelectionToVisible() {
        guard let index = navigation.selectedIndex, rowViews.indices.contains(index) else { return }
        listView.scrollToVisible(rowViews[index].frame)
    }

    private func updatePreferredSize() {
        let contentHeight = rows.isEmpty ? 64 : CGFloat(rows.count) * Self.rowHeight + Self.padding * 2
        preferredContentSize = NSSize(width: Self.width, height: min(contentHeight, max(maxHeight, Self.rowHeight * 3)))
    }

    private func applyPalette() {
        guard isViewLoaded else { return }
        emptyLabel.textColor = palette.muted.nsColor
        rowViews.forEach { $0.palette = palette }
    }

    // MARK: - テスト用

    /// 行のビューに出している文字列（番号・題・2 段目・状態・経過時間）。
    func displayedTexts(at index: Int) -> AttentionRowView.Texts? {
        loadViewIfNeeded()
        return rowViews.indices.contains(index) ? rowViews[index].texts : nil
    }

    var displayedRowCount: Int {
        loadViewIfNeeded()
        return rowViews.count
    }

    /// 行をクリックしたことにする。
    func clickRow(at index: Int) {
        loadViewIfNeeded()
        guard rowViews.indices.contains(index) else { return }
        rowViews[index].onClick?(rowViews[index].model.id)
    }
}

/// ポップオーバーの一番外のビュー。キーを受け、`AttentionNavigation.Key` に直して渡す。ほかのキーは捨てる。
@MainActor
final class AttentionKeyView: NSView {
    var onKey: ((AttentionNavigation.Key) -> Void)?

    override var acceptsFirstResponder: Bool { true }

    override func keyDown(with event: NSEvent) {
        // ほかのキーは捨てる（ポップオーバーを開いている間、どのセッションにも送らない）。
        guard let key = AttentionPopoverController.key(for: event) else { return }
        onKey?(key)
    }

    override func cancelOperation(_ sender: Any?) {
        onKey?(.escape)
    }

    override func performKeyEquivalent(with event: NSEvent) -> Bool {
        // Control 付きのキーは、端末の `performKeyEquivalent` に届かないようにここで受けて捨てる。
        // Command 付きのキーはメニュー（Command-. で閉じる、など）に任せる。
        let flags = event.modifierFlags.intersection(.deviceIndependentFlagsMask)
        if event.type == .keyDown, flags.contains(.control), !flags.contains(.command) {
            return true
        }
        return super.performKeyEquivalent(with: event)
    }
}

/// 行を上から並べるビュー（スクロールビューの中身）。
@MainActor
final class AttentionListView: NSView {
    override var isFlipped: Bool { true }

    func setRows(_ rows: [NSView], rowHeight: CGFloat, width: CGFloat) {
        subviews.forEach { $0.removeFromSuperview() }
        for (index, row) in rows.enumerated() {
            row.frame = NSRect(x: 0, y: CGFloat(index) * rowHeight, width: width, height: rowHeight)
            row.autoresizingMask = [.width]
            addSubview(row)
        }
        frame = NSRect(x: 0, y: 0, width: width, height: CGFloat(rows.count) * rowHeight)
    }
}

/// ポップオーバーの行 1 つ。
///
/// ```
/// 1  題（メモか作業ディレクトリ）                    状態   経過時間
///    エージェント名かコマンド — メッセージ
/// ```
@MainActor
final class AttentionRowView: NSView {
    struct Texts: Equatable {
        var number: String
        var title: String
        var detail: String
        var state: String
        var elapsed: String
    }

    var model: AttentionRowModel {
        didSet { applyModel() }
    }

    var palette: ChromePalette {
        didSet { applyColors() }
    }

    var isSelected = false {
        didSet {
            guard isSelected != oldValue else { return }
            applyColors()
        }
    }

    var onClick: ((String) -> Void)?

    private let numberLabel = NSTextField(labelWithString: "")
    private let titleLabel = NSTextField(labelWithString: "")
    private let detailLabel = NSTextField(labelWithString: "")
    private let stateLabel = NSTextField(labelWithString: "")
    private let elapsedLabel = NSTextField(labelWithString: "")

    init(model: AttentionRowModel, palette: ChromePalette) {
        self.model = model
        self.palette = palette
        super.init(frame: .zero)
        wantsLayer = true
        layer?.cornerRadius = 6

        numberLabel.font = .monospacedDigitSystemFont(ofSize: 12, weight: .medium)
        numberLabel.alignment = .right
        titleLabel.font = .systemFont(ofSize: 13, weight: .semibold)
        detailLabel.font = .systemFont(ofSize: 11)
        stateLabel.font = .systemFont(ofSize: 11, weight: .medium)
        stateLabel.alignment = .right
        elapsedLabel.font = .monospacedDigitSystemFont(ofSize: 11, weight: .regular)
        elapsedLabel.alignment = .right
        for label in [titleLabel, detailLabel] {
            label.lineBreakMode = .byTruncatingTail
            label.cell?.truncatesLastVisibleLine = true
            label.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        }
        for label in [numberLabel, titleLabel, detailLabel, stateLabel, elapsedLabel] {
            label.translatesAutoresizingMaskIntoConstraints = false
            addSubview(label)
        }
        NSLayoutConstraint.activate([
            numberLabel.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 8),
            numberLabel.widthAnchor.constraint(equalToConstant: 16),
            numberLabel.firstBaselineAnchor.constraint(equalTo: titleLabel.firstBaselineAnchor),

            titleLabel.leadingAnchor.constraint(equalTo: numberLabel.trailingAnchor, constant: 8),
            titleLabel.topAnchor.constraint(equalTo: topAnchor, constant: 5),
            titleLabel.trailingAnchor.constraint(lessThanOrEqualTo: stateLabel.leadingAnchor, constant: -8),

            detailLabel.leadingAnchor.constraint(equalTo: titleLabel.leadingAnchor),
            detailLabel.topAnchor.constraint(equalTo: titleLabel.bottomAnchor, constant: 1),
            detailLabel.trailingAnchor.constraint(lessThanOrEqualTo: elapsedLabel.leadingAnchor, constant: -8),

            stateLabel.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -12),
            stateLabel.firstBaselineAnchor.constraint(equalTo: titleLabel.firstBaselineAnchor),
            elapsedLabel.trailingAnchor.constraint(equalTo: stateLabel.trailingAnchor),
            elapsedLabel.firstBaselineAnchor.constraint(equalTo: detailLabel.firstBaselineAnchor),
        ])
        applyModel()
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) {
        fatalError("init(coder:) is not supported")
    }

    var texts: Texts {
        Texts(
            number: numberLabel.stringValue,
            title: titleLabel.stringValue,
            detail: detailLabel.stringValue,
            state: stateLabel.stringValue,
            elapsed: elapsedLabel.stringValue
        )
    }

    override func mouseDown(with event: NSEvent) {
        onClick?(model.id)
    }

    override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }

    private func applyModel() {
        numberLabel.stringValue = model.number.map(String.init) ?? ""
        titleLabel.stringValue = model.title
        detailLabel.stringValue = [model.program, model.message].compactMap { $0 }.joined(separator: " — ")
        stateLabel.stringValue = model.state
        elapsedLabel.stringValue = model.elapsed ?? ""
        toolTip = model.message
        setAccessibilityElement(true)
        setAccessibilityRole(.button)
        setAccessibilityLabel(
            [model.number.map(String.init), model.title, model.program, model.state, model.message, model.elapsed]
                .compactMap { $0 }.joined(separator: ", ")
        )
        applyColors()
    }

    private func applyColors() {
        layer?.backgroundColor = isSelected ? palette.accent.withAlpha(0.18).cgColor : NSColor.clear.cgColor
        numberLabel.textColor = palette.muted.nsColor
        titleLabel.textColor = palette.text.nsColor
        detailLabel.textColor = palette.muted.nsColor
        elapsedLabel.textColor = palette.muted.nsColor
        switch model.group {
        case .blocked, .error:
            stateLabel.textColor = palette.danger.nsColor
        case .doneUnread, .unread, .working:
            stateLabel.textColor = palette.accent.nsColor
        }
    }
}
