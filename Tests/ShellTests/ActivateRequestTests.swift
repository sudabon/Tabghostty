import AppKit
import DaemonClient
import Testing
@testable import Shell

/// spec: tab-operations「Selection when other programs create tabs」、daemon-connection「Activate frame」
/// （add-automation-cli tasks 9.2、design D9）。
@MainActor
@Suite(.serialized) struct ActivateRequestTests {
    private func complete(_ harness: ShellHarness, _ sid: String) {
        harness.store.apply(harness.frame(#"{"t":"state","sid":"\#(sid)","cwd":"/tmp","cmd":"make","state":"running","exit":null,"integrated":true,"run_ms":0}"#))
        harness.store.apply(harness.frame(#"{"t":"state","sid":"\#(sid)","cwd":"/tmp","cmd":"make","state":"idle","exit":0,"integrated":true,"run_ms":5}"#))
    }

    // Scenario: Focus requested / Activate a listed session
    @Test func activateSelectsTheTabLikeAClickWithoutBringingTheWindowForward() async throws {
        let harness = try ShellHarness()
        await harness.liveSessions([session("a"), session("b"), session("c")])
        #expect(harness.store.activeSessionID == "a")
        complete(harness, "b")
        #expect(harness.shell.unread.unreadIDs == ["b"])
        harness.window.makeFirstResponder(nil)

        await harness.deliver(.activate(sid: "b"))
        #expect(harness.store.activeSessionID == "b")
        #expect(harness.terminalView.controller?.sid == "b")
        #expect(harness.shell.unread.unreadIDs.isEmpty)
        #expect(harness.window.firstResponder === harness.terminalView)
        #expect(harness.window.isVisible == false)
    }

    // Scenario: Session not in the list
    @Test func activateForAnUnlistedSessionIsIgnoredNowAndWhenItAppears() async throws {
        let harness = try ShellHarness()
        await harness.liveSessions([session("a"), session("b")])
        await harness.deliver(.activate(sid: "later"))
        #expect(harness.store.activeSessionID == "a")
        await harness.deliver(.sessions([session("a"), session("b"), session("later")]))
        #expect(harness.store.activeSessionID == "a")
        #expect(harness.terminalView.controller?.sid == "a")
    }

    // Scenario: Malformed frame
    @Test func aMalformedActivateChangesNothing() async throws {
        let harness = try ShellHarness()
        await harness.liveSessions([session("a"), session("b")])
        await harness.deliver(harness.frame(#"{"t":"activate"}"#))
        await harness.deliver(harness.frame(#"{"t":"activate","sid":2}"#))
        #expect(harness.store.activeSessionID == "a")
    }

    // Scenario: Command-line tab does not take the selection
    @Test func aTabCreatedByAnotherProgramKeepsTheSelectionAndFocus() async throws {
        let harness = try ShellHarness()
        await harness.liveSessions([session("a"), session("b")])
        harness.shell.select("b")
        #expect(harness.window.firstResponder === harness.terminalView)

        await harness.deliver(.sessions([session("a"), session("b"), session("cli")]))
        #expect(harness.store.activeSessionID == "b")
        #expect(harness.terminalView.controller?.sid == "b")
        #expect(harness.window.firstResponder === harness.terminalView)
        #expect(harness.shell.sidebar.rows.map(\.id) == ["a", "b", "cli"])
    }
}
