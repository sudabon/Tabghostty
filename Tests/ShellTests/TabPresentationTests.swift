import AppKit
import DaemonClient
import Testing
@testable import Shell

/// spec: tab-sidebar（tasks 3.1 / 3.3 / 3.4）。
@MainActor
@Suite struct TabPresentationTests {
    // MARK: - 3.1 chrome トークンと cwdBasename

    @Test func chromeTokensMatchTheWebVersion() {
        #expect(ChromePalette.dark.sidebar == ChromeColor(hex: 0x252526))
        #expect(ChromePalette.light.sidebar == ChromeColor(hex: 0xf3f3f3))
        #expect(ChromePalette.dark.active == ChromeColor(hex: 0x2a2d2e))
        #expect(ChromePalette.light.active == ChromeColor(hex: 0xe4e6f1))
        #expect(ChromePalette.dark.accent == ChromeColor(hex: 0x89d185))
        #expect(ChromePalette.light.danger == ChromeColor(hex: 0xcd3131))
        #expect(ChromePalette.dark.overlay == ChromeColor(hex: 0, alpha: 0.55))
        #expect(ChromePalette.resolve(colorScheme: "light", systemIsDark: true) == .light)
        #expect(ChromePalette.resolve(colorScheme: "dark", systemIsDark: false) == .dark)
        #expect(ChromePalette.resolve(colorScheme: "system", systemIsDark: true) == .dark)
        #expect(ChromePalette.resolve(colorScheme: "system", systemIsDark: false) == .light)
    }

    // webtabinal `util.ts` の `cwdBasename` と同じ結果になること。
    @Test(arguments: [
        ("", "~"),
        ("/", "/"),
        ("//", "/"),
        ("/Users/me", "~"),
        ("/Users/me/", "~"),
        ("/home/me", "~"),
        ("/Users", "Users"),
        ("/Users/me/app", "app"),
        ("/Users/me/app/", "app"),
        ("/Users/me/work/tabghostty", "tabghostty"),
        ("/tmp", "tmp"),
        ("/private/var/tmp", "tmp"),
        ("relative/dir", "dir"),
    ])
    func cwdBasenameMatchesTheWebVersion(cwd: String, expected: String) {
        #expect(cwdBasename(cwd) == expected)
    }

    @Test func elapsedIsFormattedAsMinutesAndSeconds() {
        #expect(formatElapsed(nil) == "0:00")
        #expect(formatElapsed(0) == "0:00")
        #expect(formatElapsed(-5) == "0:00")
        #expect(formatElapsed(999) == "0:00")
        #expect(formatElapsed(75_000) == "1:15")
        #expect(formatElapsed(605_400) == "10:05")
    }

    // MARK: - 3.3 行の表示内容

    // Scenario: Running command
    @Test func runningCommand() {
        let model = TabRowModel(
            session: SessionInfo(id: "s", cwd: "/Users/me/app", command: "npm test", state: "running", integrated: true, runMs: 75_000),
            isActive: true,
            isUnread: false
        )
        #expect(model.title == "app")
        #expect(model.command == "npm test")
        #expect(model.commandToolTip == "npm test")
        #expect(model.stateText == "● running 1:15")
        #expect(model.stateStyle == .running)
        #expect(model.isCommandDimmed == false)
        #expect(model.showsNoIntegration == false)
        #expect(model.isActive)
        #expect(model.isExited == false)
    }

    @Test func exitedWithAndWithoutACode() {
        let failed = TabRowModel(session: SessionInfo(id: "s", cwd: "/tmp", state: "exited", exit: 2), isActive: false, isUnread: false)
        #expect(failed.stateText == "■ exit 2")
        #expect(failed.stateStyle == .error)
        #expect(failed.isExited)
        #expect(failed.isCommandDimmed)

        let unknown = TabRowModel(session: SessionInfo(id: "s", state: "exited", exit: nil), isActive: false, isUnread: false)
        #expect(unknown.stateText == "■ exit ?")
        #expect(unknown.stateStyle == .muted)

        let clean = TabRowModel(session: SessionInfo(id: "s", state: "exited", exit: 0), isActive: false, isUnread: false)
        #expect(clean.stateText == "■ exit 0")
        #expect(clean.stateStyle == .muted)
    }

    // Scenario: Failed command — idle で、最後の終了コードが 0 以外なら danger の色。
    @Test func failedCommandWhileIdleUsesTheDangerColor() {
        let model = TabRowModel(session: SessionInfo(id: "s", command: "make", state: "idle", exit: 2), isActive: false, isUnread: false)
        #expect(model.stateText == "○ idle")
        #expect(model.stateStyle == .error)
    }

    @Test func startingIdleEmptyCommandAndNoIntegration() {
        let starting = TabRowModel(session: SessionInfo(id: "s", cwd: "", state: "starting"), isActive: false, isUnread: true)
        #expect(starting.title == "~")
        #expect(starting.stateText == "○ starting")
        #expect(starting.command == "zsh")
        #expect(starting.commandToolTip == nil)
        #expect(starting.isCommandDimmed)
        #expect(starting.showsNoIntegration)
        #expect(starting.isUnread)

        let idle = TabRowModel(session: SessionInfo(id: "s", state: "idle", integrated: true, memo: "  レビュー対応  "), isActive: false, isUnread: false)
        #expect(idle.stateText == "○ idle")
        #expect(idle.stateStyle == .muted)
        #expect(idle.memo == "レビュー対応")
        // 未知の状態も idle と同じに表示する。
        let unknown = TabRowModel(session: SessionInfo(id: "s", state: "zombie"), isActive: false, isUnread: false)
        #expect(unknown.stateText == "○ idle")
    }

    // MARK: - 3.4 状態 pill（webtabinal `agent-state-pill.test.ts` の移植）

    // agent pill omits none and labels idle working blocked
    @Test func agentPillOmitsNoneAndLabelsIdleWorkingBlocked() {
        #expect(AgentPillModel(agent: "", state: "none") == nil)
        #expect(AgentPillModel(agent: "codex", state: "") == nil)

        let working = AgentPillModel(agent: "codex", state: "working")
        #expect(working?.accessibilityLabel == "Codex working")
        #expect(working?.kind == .working)
        #expect(working?.showsSpinner == true)

        // Scenario: Claude Code waiting for approval
        let blocked = AgentPillModel(agent: "claude", state: "blocked")
        #expect(blocked?.accessibilityLabel == "Claude Code blocked")
        #expect(blocked?.kind == .blocked)
        #expect(blocked?.showsSpinner == false)
        #expect(blocked?.text == "blocked")

        let idle = AgentPillModel(agent: "codex", state: "idle")
        #expect(idle?.accessibilityLabel == "Codex idle")
        #expect(idle?.kind == .idle)

        #expect(agentStateLabel(agent: "claude", state: "blocked") == "Claude Code blocked")
        #expect(agentStateLabel(agent: "generic", state: "idle") == "Generic TUI idle")
        #expect(agentStateLabel(agent: "cursor-agent", state: "working") == "cursor-agent working")
        #expect(agentStateLabel(agent: "", state: "working") == "Agent working")
        #expect(agentStateLabel(agent: "claude", state: "none") == "")
    }

    @Test func pillViewFollowsReduceMotionAndExposesTheLabel() {
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 200, height: 40), styleMask: [.titled], backing: .buffered, defer: true)
        window.isReleasedWhenClosed = false
        let pill = AgentStatePillView(palette: .dark)
        var reduceMotion = false
        pill.reduceMotion = { reduceMotion }
        window.contentView?.addSubview(pill)

        pill.model = AgentPillModel(agent: "claude", state: "working")
        #expect(!pill.isHidden)
        #expect(pill.text == "working")
        #expect(pill.accessibilityLabel() == "Claude Code working")
        #expect(pill.showsSpinner)
        #expect(pill.isSpinnerAnimating)

        // 「視差効果を減らす」が有効なら止める（印は出したまま）。
        reduceMotion = true
        pill.reduceMotion = { reduceMotion }
        #expect(pill.showsSpinner)
        #expect(!pill.isSpinnerAnimating)

        pill.model = AgentPillModel(agent: "claude", state: "blocked")
        #expect(!pill.showsSpinner)
        #expect(pill.accessibilityLabel() == "Claude Code blocked")

        // Scenario: No agent
        pill.model = nil
        #expect(pill.isHidden)
    }

    // Pill changes SHALL NOT reorder tabs.
    @Test func sidebarKeepsTheDaemonOrderWhenPillsChange() {
        let sidebar = SidebarViewController(palette: .dark)
        sidebar.loadView()
        let working = SessionInfo(id: "b", agent: "claude", agentState: "working")
        sidebar.update(sessions: [SessionInfo(id: "a"), working, SessionInfo(id: "c")], activeID: "a", unread: ["c"])
        #expect(sidebar.rows.map(\.id) == ["a", "b", "c"])
        var blocked = working
        blocked.agentState = "blocked"
        sidebar.update(sessions: [SessionInfo(id: "a"), blocked, SessionInfo(id: "c")], activeID: "a", unread: ["c"])
        #expect(sidebar.rows.map(\.id) == ["a", "b", "c"])
        #expect(sidebar.rows[1].pill?.kind == .blocked)
        #expect(sidebar.rows[2].isUnread)
        #expect(sidebar.rows[0].isActive)
    }
}

/// spec: tab-sidebar「Agent state pill」の、申告による状態（add-program-status tasks 7.2）。
@MainActor
@Suite(.serialized) struct ProgramStatusPillTests {
    // MARK: - pill の文言・種類・回る印・ラベル

    @Test func doneAndErrorPills() throws {
        let done = try #require(AgentPillModel(agent: "claude", state: "done", signal: "program"))
        #expect(done.kind == .done)
        #expect(done.text == "done")
        #expect(!done.showsSpinner)
        #expect(done.accessibilityLabel == "Claude Code done")

        let error = try #require(AgentPillModel(agent: "terraform", state: "error", signal: "program"))
        #expect(error.kind == .error)
        #expect(error.text == "error")
        #expect(!error.showsSpinner)
        #expect(error.accessibilityLabel == "terraform error")
    }

    // Scenario: Reported permission wait（と question・auth）
    @Test func reportedBlockedIsRewordedByKind() {
        for (detail, text) in [("permission", "許可待ち"), ("question", "質問"), ("auth", "認証")] {
            let pill = AgentPillModel(agent: "claude", state: "blocked", signal: "program", detail: detail)
            #expect(pill?.kind == .blocked)
            #expect(pill?.text == text)
            #expect(pill?.accessibilityLabel == "Claude Code \(text)")
        }
        #expect(AgentPillModel(agent: "claude", state: "blocked", signal: "program")?.text == "blocked")
        #expect(AgentPillModel(agent: "claude", state: "blocked", signal: "program", detail: "payment")?.text == "blocked")
    }

    // Scenario: Screen-detected detail is not reworded
    @Test func screenDetectedBlockedIsNotReworded() {
        #expect(AgentPillModel(agent: "claude", state: "blocked", signal: "screen", detail: "pattern=approval line=3")?.text == "blocked")
        #expect(AgentPillModel(agent: "claude", state: "blocked", signal: "screen", detail: "permission")?.text == "blocked")
        #expect(AgentPillModel(agent: "claude", state: "blocked", signal: "", detail: "auth")?.text == "blocked")
    }

    // Scenario: Progress
    @Test func progressIsShownForWorkingAndBlockedOnly() {
        #expect(AgentPillModel(agent: "claude", state: "working", signal: "program", progress: 50)?.text == "working 50%")
        #expect(AgentPillModel(agent: "claude", state: "working", signal: "program", progress: 50)?.accessibilityLabel == "Claude Code working 50%")
        #expect(AgentPillModel(agent: "claude", state: "blocked", signal: "program", detail: "permission", progress: 30)?.text == "許可待ち 30%")
        #expect(AgentPillModel(agent: "claude", state: "working", signal: "program", progress: 0)?.text == "working 0%")
        #expect(AgentPillModel(agent: "claude", state: "done", signal: "program", progress: 100)?.text == "done")
        #expect(AgentPillModel(agent: "claude", state: "idle", signal: "program", progress: 10)?.text == "idle")
    }

    // Scenario: Message tooltip
    @Test func messageIsTheTooltip() {
        #expect(AgentPillModel(agent: "claude", state: "working", signal: "program", message: "Running tests")?.toolTip == "Running tests")
        #expect(AgentPillModel(agent: "claude", state: "working", signal: "program")?.toolTip == "Claude Code working")
        #expect(AgentPillModel(agent: "claude", state: "working", signal: "program", message: "  ")?.toolTip == "Claude Code working")
    }

    // Scenario: Unknown state / No agent
    @Test func unknownAndNoneStatesShowNoPill() {
        #expect(AgentPillModel(agent: "x", state: "paused", signal: "program") == nil)
        #expect(AgentPillModel(agent: "", state: "none") == nil)
        #expect(TabRowModel(session: SessionInfo(id: "s", agent: "x", agentState: "paused"), isActive: false, isUnread: false).pill == nil)
    }

    @Test func seenDoneLooksLikeIdle() throws {
        let seen = try #require(AgentPillModel(agent: "claude", state: "done", signal: "program", message: "Finished", doneSeen: true))
        let idle = try #require(AgentPillModel(agent: "claude", state: "idle", signal: "program", message: "Finished"))
        #expect(seen == idle)
        #expect(seen.kind == .idle)
        #expect(seen.text == "idle")
        // done 以外は、見たかどうかで変わらない。
        #expect(AgentPillModel(agent: "claude", state: "error", signal: "program", doneSeen: true)?.kind == .error)
    }

    @Test func rowModelPassesTheProgramFieldsToThePill() {
        let session = SessionInfo(
            id: "s", agent: "claude", agentState: "blocked", agentStateSignal: "program",
            agentStateDetail: "question", agentStateMessage: "Which branch?", agentStateProgress: 20
        )
        let row = TabRowModel(session: session, isActive: false, isUnread: false)
        #expect(row.pill?.text == "質問 20%")
        #expect(row.pill?.toolTip == "Which branch?")
    }

    // MARK: - pill のビュー（色・回る印・ツールチップ）

    @Test func pillViewColorsForDoneAndError() {
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 200, height: 40), styleMask: [.titled], backing: .buffered, defer: true)
        window.isReleasedWhenClosed = false
        let pill = AgentStatePillView(palette: .dark)
        pill.reduceMotion = { false }
        window.contentView?.addSubview(pill)

        pill.model = AgentPillModel(agent: "claude", state: "done", signal: "program", message: "Refactor finished")
        #expect(pill.text == "done")
        #expect(!pill.showsSpinner)
        #expect(!pill.isSpinnerAnimating)
        #expect(pill.textColor == ChromePalette.dark.accent.nsColor)
        #expect(pill.toolTip == "Refactor finished")
        #expect(pill.accessibilityLabel() == "Claude Code done")

        pill.model = AgentPillModel(agent: "claude", state: "error", signal: "program")
        #expect(pill.text == "error")
        #expect(!pill.showsSpinner)
        #expect(pill.textColor == ChromePalette.dark.dangerText.nsColor)
        #expect(pill.toolTip == "Claude Code error")

        pill.model = AgentPillModel(agent: "claude", state: "blocked", signal: "program", detail: "permission")
        #expect(pill.text == "許可待ち")
        #expect(pill.textColor == ChromePalette.dark.dangerText.nsColor)

        pill.model = AgentPillModel(agent: "claude", state: "working", signal: "program", progress: 50)
        #expect(pill.text == "working 50%")
        #expect(pill.showsSpinner)
        #expect(pill.isSpinnerAnimating)
        #expect(pill.textColor == ChromePalette.dark.accent.nsColor)

        pill.model = AgentPillModel(agent: "claude", state: "done", signal: "program", doneSeen: true)
        #expect(pill.text == "idle")
        #expect(pill.textColor == ChromePalette.dark.muted.nsColor)
    }

    // MARK: - 見た done（SeenDoneTracker と TabShellController）

    private func agentState(_ harness: ShellHarness, _ sid: String, _ state: String, since: String) {
        harness.store.apply(harness.frame(
            #"{"t":"agent_state","sid":"\#(sid)","agent":"claude","agent_state":"\#(state)","agent_state_since":"\#(since)","agent_state_signal":"program"}"#
        ))
    }

    private func pill(_ harness: ShellHarness, _ sid: String) -> AgentPillModel? {
        harness.shell.sidebar.rows.first { $0.id == sid }?.pill
    }

    // Scenario: Selected done tab
    @Test func selectedDoneTabLooksIdleUntilItsStateChanges() async throws {
        let harness = try ShellHarness()
        await harness.liveSessions([session("a"), session("b")])
        agentState(harness, "b", "working", since: "2026-12-09T00:00:00Z")
        agentState(harness, "b", "done", since: "2026-12-09T00:01:00Z")
        #expect(pill(harness, "b")?.text == "done")

        harness.shell.select("b")
        #expect(pill(harness, "b")?.kind == .idle)
        #expect(pill(harness, "b")?.text == "idle")

        harness.shell.select("a")
        #expect(pill(harness, "b")?.text == "idle")

        agentState(harness, "b", "working", since: "2026-12-09T00:02:00Z")
        #expect(pill(harness, "b")?.text == "working")
        agentState(harness, "b", "done", since: "2026-12-09T00:03:00Z")
        #expect(pill(harness, "b")?.text == "done")
    }

    // Scenario: Done while active
    @Test func doneWhileActiveStaysDoneUntilTheUserLeaves() async throws {
        let harness = try ShellHarness()
        await harness.liveSessions([session("a"), session("b")])
        #expect(harness.store.activeSessionID == "a")
        agentState(harness, "a", "working", since: "2026-12-09T00:00:00Z")
        agentState(harness, "a", "done", since: "2026-12-09T00:01:00Z")
        #expect(pill(harness, "a")?.text == "done")

        harness.shell.select("b")
        #expect(pill(harness, "a")?.text == "idle")
        #expect(pill(harness, "a")?.kind == .idle)
    }

    @Test func seenDoneIsForgottenWhenTheSessionGoes() async throws {
        let harness = try ShellHarness()
        await harness.liveSessions([session("a"), session("b")])
        agentState(harness, "b", "done", since: "2026-12-09T00:01:00Z")
        harness.shell.select("b")
        #expect(harness.shell.seenDone.contains("b"))
        await harness.deliver(.sessions([session("a")]))
        #expect(!harness.shell.seenDone.contains("b"))
    }

    @Test func trackerMarksOnlyDoneTabsOnActiveChanges() {
        let tracker = SeenDoneTracker()
        var done = SessionInfo(id: "d", agent: "claude", agentState: "done", agentStateSince: "t1")
        let working = SessionInfo(id: "w", agent: "claude", agentState: "working", agentStateSince: "t1")
        tracker.update(sessions: [done, working], activeID: "w")
        #expect(tracker.seenIDs.isEmpty)
        tracker.update(sessions: [done, working], activeID: "d")
        #expect(tracker.seenIDs == ["d"])
        // 同じ done のまま一覧が届き直しても（再接続など）、見たままにする。
        tracker.update(sessions: [done, working], activeID: "d")
        #expect(tracker.seenIDs == ["d"])
        // since が変われば（次の done）、見ていないことにする。
        done.agentStateSince = "t2"
        tracker.update(sessions: [done, working], activeID: "d")
        #expect(tracker.seenIDs.isEmpty)
    }
}
