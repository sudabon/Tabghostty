import Foundation
import Testing
import TerminalCore
@testable import DaemonClient

@MainActor
@Suite struct TabGroupTests {
    private let group = TabGroup(name: "開発", members: ["a", "b"])

    private func coordinator(_ port: Int, api: any SessionAPI) -> SessionCoordinator {
        SessionCoordinator(connection: WSConnection(port: port, token: "test"), api: api) { sid, sink in
            try TerminalController(sid: sid, maxScrollback: 1000, colors: nil, sink: sink, clipboard: RecordingClipboard())
        }
    }

    @Test func invalidMetadataOnlyDropsLayout() throws {
        let members = ["a", "b"]
        let valid: [String: Any] = ["id": group.id.uuidString, "name": "開発", "members": members]
        let bad: [Any] = [NSNull(), "bad", [valid, valid], [["id": "bad", "name": "a", "members": []]],
            [["id": group.id.uuidString, "name": "未分類", "members": []]],
            [["id": group.id.uuidString, "name": "a", "members": ["b", "a"]]],
            [["id": group.id.uuidString, "name": "a", "members": ["c"]]],
            [valid, ["id": UUID().uuidString, "name": "b", "members": ["b"]]]]
        for groups in bad {
            let data = try JSONSerialization.data(withJSONObject: ["t": "sessions", "list": members.map { ["id": $0] },
                "tab_groups": ["revision": "r1", "groups": groups]])
            var layout: TabLayout?
            let frame = ServerFrame.decode(data, layout: &layout)
            guard case .sessions(let sessions) = frame else { Issue.record("lost list"); return }
            #expect(sessions.map(\.id) == members)
            #expect(frame == ServerFrame.decode(data))
            #expect(layout == nil)
        }
    }

    @Test func liveUpdatesAndLegacyReconnect() async throws {
        let list = [MockDaemon.session("a"), MockDaemon.session("b")]
        let daemon = try MockDaemon(sessions: list, helloCaps: { $0 == 1 ? ["tab_groups"] : nil }, onAttach: { _, _ in [] })
        try await daemon.start()
        defer { daemon.stop() }
        let c = coordinator(daemon.server.port, api: MockSessionAPI())
        await c.start()
        #expect(await waitUntil { daemon.attachCount("b") == 1 })
        c.activate("b")
        let active = c.activeController
        let generation = c.store.listGeneration
        let frame: [String: Any] = ["t": "sessions", "list": list.map(\.json),
            "tab_groups": ["revision": "r1", "groups": [["id": group.id.uuidString, "name": group.name, "members": group.members]]]]
        daemon.server.sendToLatest(json: frame)
        #expect(await waitUntil { await c.store.tabLayout != nil })
        #expect(c.store.tabLayout?.groups == [group])
        #expect(c.store.listGeneration == generation + 1)
        #expect(c.store.activeSessionID == "b")
        #expect(c.activeController === active)
        #expect(c.attachedSessionIDs == ["a", "b"])
        #expect(daemon.attachCount("a") == 1)
        daemon.server.dropAll()
        #expect(await waitUntil { daemon.attachCount("b") == 2 })
        #expect(c.store.tabLayout == nil)
        #expect(c.store.sessions.map(\.id) == ["a", "b"])
        await c.stop()
    }

    @Test func broadcastWhileRequestPending() async throws {
        let api = MockSessionAPI()
        let c = coordinator(9, api: api)
        let sessions = [SessionInfo(id: "a"), SessionInfo(id: "b")]
        let proposal = TabLayout(revision: "1", ids: ["a", "b"], groups: [group])
        let latest = TabLayout(revision: "3", ids: proposal.ids, groups: [TabGroup(name: "別の変更")])
        c.store.apply(.hello(caps: ["tab_groups"]))
        c.store.apply(.sessions(sessions), layout: TabLayout(revision: "1", ids: proposal.ids, groups: []))
        api.onLayout = { _ in
            c.store.apply(.sessions(sessions), layout: latest)
        }
        await c.updateTabGroups(proposal)
        #expect(c.store.tabLayout == latest)
    }

    @Test func putUsesOnlyConfirmedRevisionAndDoesNotRetry() async throws {
        let http = try MockHTTPServer { req in
            req.body.contains(Data("conflict".utf8)) ? .text(409, "Conflict", "") : .text(204, "No Content", "")
        }
        try await http.start()
        defer { http.stop() }
        let c = coordinator(http.port, api: RESTClient(port: http.port, token: "test"))
        var messages: [String] = []
        c.onTransientMessage = { messages.append($0) }
        let sessions = [SessionInfo(id: "a"), SessionInfo(id: "b")]
        let base = TabLayout(revision: "1", ids: ["a", "b"], groups: [])
        let proposal = TabLayout(revision: "1", ids: base.ids, groups: [group])
        await c.updateTabGroups(proposal)
        #expect(http.requests.isEmpty)
        c.store.apply(.hello(caps: ["tab_groups"]))
        c.store.apply(.sessions(sessions), layout: base)
        await c.updateTabGroups(proposal)
        #expect(c.store.tabLayout == base)
        let req = try #require(http.requests.first)
        #expect(req.method == "PUT" && req.path == "/api/tab-groups")
        #expect(req.headers["authorization"] == "Bearer test")
        let body = try #require(JSONSerialization.jsonObject(with: req.body) as? [String: Any])
        #expect(body["ids"] as? [String] == base.ids)
        #expect(body["revision"] as? String == "1")
        #expect(try JSONDecoder().decode([TabGroup].self, from: JSONSerialization.data(withJSONObject: body["groups"]!)) == [group])
        let next = TabLayout(revision: "2", ids: base.ids, groups: [group])
        c.store.apply(.sessions(sessions), layout: next)
        var conflict = next
        conflict.groups[0].name = "conflict"
        await c.updateTabGroups(conflict)
        #expect(messages.count == 1)
        #expect(c.store.tabLayout == next)
        #expect(http.requests.count == 2)
        c.store.resetCapabilities()
        await c.updateTabGroups(next)
        #expect(http.requests.count == 2)
    }
}
