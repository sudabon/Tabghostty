import DaemonClient
import Foundation

/// タブの添字と区間は折りたたみ前の全一覧を指す。nil の見出しは未分類。
enum SidebarRow: Equatable {
    case header(UUID?, Range<Int>)
    case tab(Int)

    static func build(count: Int, layout: TabLayout?, folded: Set<UUID>) -> [SidebarRow] {
        guard let layout, !layout.groups.isEmpty else { return (0..<count).map(Self.tab) }
        var membership: [String: UUID] = [:]
        for group in layout.groups {
            for id in group.members { membership[id] = group.id }
        }
        // 旧クライアントによる並べ替えでも、同じ所属が続く区間だけをまとめる。
        var sections: [(id: UUID?, range: Range<Int>)] = []
        for (index, id) in layout.ids.enumerated() {
            let group = membership[id]
            if let last = sections.last, last.id == group {
                sections[sections.count - 1].range = last.range.lowerBound..<(index + 1)
            } else {
                sections.append((group, index..<(index + 1)))
            }
        }
        if !sections.contains(where: { $0.id == nil }) {
            sections.append((nil, count..<count))
        }
        // 空の見出しは定義順で次のグループの前、なければ末尾の未分類の前。
        var insertion = sections.last?.id == nil ? sections.count - 1 : sections.count
        for group in layout.groups.reversed() {
            if let first = sections.firstIndex(where: { $0.id == group.id }) {
                insertion = first
            } else {
                let index = insertion < sections.count ? sections[insertion].range.lowerBound : count
                sections.insert((group.id, index..<index), at: insertion)
            }
        }
        var rows: [SidebarRow] = []
        for section in sections {
            rows.append(.header(section.id, section.range))
            if let id = section.id, folded.contains(id) { continue }
            rows.append(contentsOf: section.range.map(Self.tab))
        }
        return rows
    }
}

extension TabLayout {
    func naming(_ id: UUID?, text: String) -> TabLayout? {
        guard let name = TabGroup.validName(text) else { return nil }
        var next = self
        if let id {
            guard let index = groups.firstIndex(where: { $0.id == id }) else { return nil }
            next.groups[index].name = name
        } else {
            next.groups.append(TabGroup(name: name))
        }
        return next == self ? nil : next
    }

    func dissolving(_ id: UUID) -> TabLayout? {
        guard let index = groups.firstIndex(where: { $0.id == id }) else { return nil }
        var next = self
        let former = next.groups.remove(at: index).members
        let moved = Set(former)
        next.ids.removeAll { moved.contains($0) }
        next.ids.append(contentsOf: former)
        return next
    }
}

/// アプリごとの開閉状態。接続や配置が無効な間は保存内容に触らない。
@MainActor
final class GroupFolds {
    private let defaults: UserDefaults
    private static let key = "foldedTabGroups"
    private(set) var ids: Set<UUID> {
        didSet {
            if ids != oldValue { defaults.set(ids.map(\.uuidString), forKey: Self.key) }
        }
    }

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        ids = Set((defaults.stringArray(forKey: Self.key) ?? []).compactMap(UUID.init(uuidString:)))
    }

    func retain(_ layout: TabLayout) {
        ids.formIntersection(layout.groups.map(\.id))
    }

    func toggle(_ id: UUID) {
        if ids.remove(id) == nil { ids.insert(id) }
    }
}

/// 見出し・行間のどちらも、全一覧にある次のタブを挿入位置の目印にする。
struct TabDrop: Equatable {
    let group: UUID?
    let before: String?
}

extension TabLayout {
    func destination(in rows: [SidebarRow], row: Int, onHeader: Bool) -> TabDrop? {
        guard (0...rows.count).contains(row), !groups.isEmpty else { return nil }
        func end(_ section: SidebarRow) -> TabDrop? {
            switch section {
            case .header(let id, let range):
                return TabDrop(group: id, before: range.upperBound < ids.count ? ids[range.upperBound] : nil)
            case .tab(let i):
                return TabDrop(group: group(of: ids[i]), before: i + 1 < ids.count ? ids[i + 1] : nil)
            }
        }
        if row < rows.count {
            switch rows[row] {
            case .tab(let i):
                return TabDrop(group: group(of: ids[i]), before: ids[i])
            case .header(let id, _):
                if onHeader { return end(rows[row]) }
                if row == 0 { return TabDrop(group: id, before: ids.first) }
            }
        }
        return row > 0 ? end(rows[row - 1]) : nil
    }

    func moving(_ id: String, to drop: TabDrop) -> TabLayout? {
        guard let from = ids.firstIndex(of: id) else { return nil }
        if let target = drop.group, !groups.contains(where: { $0.id == target }) { return nil }
        var index = ids.count
        if let before = drop.before {
            guard let i = ids.firstIndex(of: before) else { return nil }
            index = i
        }
        var next = self
        next.ids.remove(at: from)
        if from < index { index -= 1 }
        next.ids.insert(id, at: index)
        for i in next.groups.indices {
            next.groups[i].members.removeAll { $0 == id }
            if next.groups[i].id == drop.group {
                let members = Set(next.groups[i].members)
                let position = next.ids.prefix(index).filter(members.contains).count
                next.groups[i].members.insert(id, at: position)
            }
        }
        return next == self ? nil : next
    }
}
