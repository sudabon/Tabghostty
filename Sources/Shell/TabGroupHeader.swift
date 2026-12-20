import AppKit
import DaemonClient

@MainActor
final class TabGroupHeader: NSButton {
    static let reuseID = NSUserInterfaceItemIdentifier("TabGroupHeader")
    var onToggle: (() -> Void)?
    var onRename: (() -> Void)?
    var onDissolve: (() -> Void)?

    func configure(group: TabGroup?, folded: Bool, active: Bool, unread: Bool, palette: ChromePalette) {
        identifier = Self.reuseID
        isBordered = false
        refusesFirstResponder = true
        alignment = .left
        lineBreakMode = .byTruncatingTail
        font = .systemFont(ofSize: 12, weight: .semibold)
        let name = group?.name ?? "未分類"
        let selected = folded && active
        let marked = folded && unread
        title = (selected ? "✓ " : "") + (marked ? "● " : "") + name
        let tint = selected || marked ? palette.accent.nsColor : palette.muted.nsColor
        contentTintColor = tint
        attributedTitle = NSAttributedString(string: title, attributes: [.foregroundColor: tint])
        setAccessibilityLabel(name + (selected ? "、選択中" : "") + (marked ? "、未読あり" : ""))
        target = self
        action = #selector(toggleGroup)
        imagePosition = .imageLeading
        image = NSImage(systemSymbolName: group == nil ? "tray" : (folded ? "chevron.right" : "chevron.down"),
                        accessibilityDescription: nil)
        imageHugsTitle = true
        setAccessibilityExpanded(!folded)
        toolTip = name
        isEnabled = group != nil
        if group == nil {
            menu = nil
        } else if menu == nil {
            let actions = NSMenu()
            actions.addItem(withTitle: "名前を変更", action: #selector(renameGroup), keyEquivalent: "").target = self
            actions.addItem(withTitle: "グループを解除", action: #selector(dissolveGroup), keyEquivalent: "").target = self
            menu = actions
        }
    }

    @objc private func toggleGroup() { onToggle?() }
    @objc private func renameGroup() { onRename?() }
    @objc private func dissolveGroup() { onDissolve?() }
}
