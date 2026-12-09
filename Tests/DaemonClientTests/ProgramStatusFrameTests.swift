import Foundation
import Testing
@testable import DaemonClient

/// spec: daemon-connection「Agent state message and progress」と、`notify` の `kind` の受け渡し（add-program-status tasks 7.1）。
@MainActor
@Suite struct ProgramStatusFrameTests {
    private func frame(_ json: String) -> ServerFrame {
        guard let frame = ServerFrame.decode(Data(json.utf8)) else {
            Issue.record("not a frame: \(json)")
            return .unknown(type: "")
        }
        return frame
    }

    private func storeWithSession() -> SessionStore {
        let store = SessionStore()
        store.apply(.sessions([SessionInfo(id: "a", state: "running")]))
        return store
    }

    // Scenario: Message and progress
    @Test func agentStateFrameCarriesMessageAndProgress() {
        let store = storeWithSession()
        store.apply(frame(#"{"t":"agent_state","sid":"a","agent":"claude","agent_state":"working","agent_state_since":"2026-12-09T00:00:00Z","agent_state_signal":"program","agent_state_message":"Running tests","agent_state_progress":40}"#))
        let session = store.sessions[0]
        #expect(session.agentState == "working")
        #expect(session.agentStateSignal == "program")
        #expect(session.agentStateMessage == "Running tests")
        #expect(session.agentStateProgress == 40)
    }

    // Scenario: Fields removed
    @Test func aFrameWithoutTheFieldsClearsThem() {
        let store = storeWithSession()
        store.apply(frame(#"{"t":"agent_state","sid":"a","agent":"claude","agent_state":"working","agent_state_message":"Running tests","agent_state_progress":40}"#))
        store.apply(frame(#"{"t":"agent_state","sid":"a","agent":"claude","agent_state":"done","agent_state_signal":"program"}"#))
        let session = store.sessions[0]
        #expect(session.agentState == "done")
        #expect(session.agentStateMessage == nil)
        #expect(session.agentStateProgress == nil)
    }

    // Scenario: Reconnect — the sessions frame sets both fields from its entries.
    @Test func sessionsFrameSetsTheFieldsAgain() {
        let store = storeWithSession()
        store.apply(frame(#"{"t":"agent_state","sid":"a","agent":"claude","agent_state":"working","agent_state_message":"old","agent_state_progress":10}"#))
        store.apply(frame(#"{"t":"sessions","list":[{"id":"a","state":"running","agent":"claude","agent_state":"working","agent_state_signal":"program","agent_state_progress":70}]}"#))
        let session = store.sessions[0]
        #expect(session.agentStateProgress == 70)
        #expect(session.agentStateMessage == nil)
    }

    // Scenario: Older daemon — frames without the fields still decode, and both stay empty.
    @Test func framesWithoutTheFieldsStillDecode() throws {
        let sessions = frame(#"{"t":"sessions","list":[{"id":"a","state":"running","agent":"codex","agent_state":"blocked","agent_state_since":"","agent_state_signal":"screen","agent_state_detail":"pattern=approval line=3"}]}"#)
        guard case .sessions(let list) = sessions else {
            Issue.record("expected a sessions frame: \(sessions)")
            return
        }
        let session = try #require(list.first)
        #expect(session.agentStateMessage == nil)
        #expect(session.agentStateProgress == nil)
        #expect(session.agentStateDetail == "pattern=approval line=3")

        let update = frame(#"{"t":"agent_state","sid":"a","agent":"codex","agent_state":"idle"}"#)
        guard case .agentState(let state) = update else {
            Issue.record("expected an agent_state frame: \(update)")
            return
        }
        #expect(state.agentStateMessage == nil)
        #expect(state.agentStateProgress == nil)
    }

    @Test func notifyKindIsDecodedAndReachesTheEvent() {
        #expect(frame(#"{"t":"notify","sid":"a","title":"Claude Code","body":"Done","kind":"agent_done","source":"program"}"#)
            == .notify(sid: "a", title: "Claude Code", body: "Done", kind: "agent_done"))
        #expect(frame(#"{"t":"notify","sid":"a","title":"make","body":"ok"}"#)
            == .notify(sid: "a", title: "make", body: "ok", kind: nil))

        let store = storeWithSession()
        var events: [SessionEvent] = []
        store.onEvent = { events.append($0) }
        store.apply(frame(#"{"t":"notify","sid":"a","title":"Claude Code","body":"Error","kind":"agent_error"}"#))
        store.apply(frame(#"{"t":"notify","sid":"a","title":"Codex","body":"Waiting for input"}"#))
        #expect(events == [
            .agentWaiting(sid: "a", title: "Claude Code", body: "Error", kind: "agent_error"),
            .agentWaiting(sid: "a", title: "Codex", body: "Waiting for input", kind: nil),
        ])
    }

    @Test func unknownAgentStatesStillDecode() {
        let store = storeWithSession()
        store.apply(frame(#"{"t":"agent_state","sid":"a","agent":"x","agent_state":"paused","agent_state_progress":5}"#))
        #expect(store.sessions[0].agentState == "paused")
        #expect(store.sessions[0].agentStateProgress == 5)
    }
}
