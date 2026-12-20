import Foundation

package struct TabGroup: Codable, Equatable, Sendable {
    package let id: UUID
    package var name: String
    package var members: [String]

    package init(id: UUID = UUID(), name: String, members: [String] = []) {
        self.id = id
        self.name = name
        self.members = members
    }

    package static func validName(_ text: String) -> String? {
        let name = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard (1...30).contains(name.unicodeScalars.count), name != "未分類",
              !name.unicodeScalars.contains(where: {
                  [.control, .lineSeparator, .paragraphSeparator].contains($0.properties.generalCategory)
              }) else { return nil }
        return name
    }
}

/// 一覧と同じ時点の配置。変更時は ids を含む全体を 1 回で送る。
package struct TabLayout: Encodable, Equatable, Sendable {
    package let revision: String
    package var ids: [String]
    package var groups: [TabGroup]

    package init(revision: String, ids: [String], groups: [TabGroup]) {
        self.revision = revision
        self.ids = ids
        self.groups = groups
    }

    package func group(of id: String) -> UUID? {
        groups.first { $0.members.contains(id) }?.id
    }

    var isValid: Bool {
        guard !revision.isEmpty, Set(groups.map(\.id)).count == groups.count,
              Set(ids).count == ids.count else { return false }
        let order = Dictionary(uniqueKeysWithValues: ids.enumerated().map { ($1, $0) })
        var seen = Set<String>()
        for group in groups {
            guard TabGroup.validName(group.name) == group.name else { return false }
            var last = -1
            for id in group.members {
                guard let index = order[id], index > last, seen.insert(id).inserted else { return false }
                last = index
            }
        }
        return true
    }
}
