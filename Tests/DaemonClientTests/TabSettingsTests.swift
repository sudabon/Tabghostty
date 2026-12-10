import Foundation
import Testing
@testable import DaemonClient

/// phase3: `GET /api/config` から読む、タブとサイドバーの設定（sidebar_width、confirm_close_running、
/// quit_when_no_tabs、notification、key_bindings）。
@Suite struct TabSettingsTests {
    private func settings(_ json: String) throws -> TabSettings {
        let object = try #require(try JSONSerialization.jsonObject(with: Data(json.utf8)) as? [String: Any])
        return ClientSettings(json: object).tabs
    }

    @Test func missingKeysUseTheDaemonDefaults() throws {
        let tabs = try settings("{}")
        #expect(tabs == TabSettings())
        #expect(tabs.sidebarWidth == 240)
        #expect(tabs.confirmCloseRunning)
        #expect(tabs.quitWhenNoTabs)
        #expect(tabs.notification == NotificationSettings(enabled: true, always: false, minDurationMs: 0, commands: ["claude", "codex", "cursor-agent", "agent"]))
        #expect(tabs.keyBindings == KeyBindings(enabled: false, prefix: "ctrl+j", nextTab: "n", prevTab: "p", toggleSidebar: "j"))
    }

    @Test func valuesAreRead() throws {
        let tabs = try settings("""
        {
          "sidebar_width": 300,
          "confirm_close_running": false,
          "quit_when_no_tabs": false,
          "notification": {"enabled": false, "always": true, "min_duration_ms": 5000, "commands": ["claude"]},
          "key_bindings": {"enabled": true, "prefix": "ctrl+k", "next_tab": "l", "prev_tab": "h", "toggle_sidebar": "b"},
          "future": 1
        }
        """)
        #expect(tabs.sidebarWidth == 300)
        #expect(tabs.confirmCloseRunning == false)
        #expect(tabs.quitWhenNoTabs == false)
        #expect(tabs.notification == NotificationSettings(enabled: false, always: true, minDurationMs: 5000, commands: ["claude"]))
        #expect(tabs.keyBindings == KeyBindings(enabled: true, prefix: "ctrl+k", nextTab: "l", prevTab: "h", toggleSidebar: "b"))
    }

    @Test func invalidValuesFallBackToDefaults() throws {
        let tabs = try settings("""
        {
          "sidebar_width": -5,
          "confirm_close_running": 0,
          "quit_when_no_tabs": "no",
          "notification": {"enabled": 1, "min_duration_ms": -1},
          "key_bindings": {"enabled": "true", "prefix": "", "next_tab": 3}
        }
        """)
        #expect(tabs == TabSettings())
    }

    // phase4: 設定画面で編集する項目（shell、restore.enabled、state.*）と、notification.commands の扱い。
    @Test func settingsWindowValuesAreRead() throws {
        let object = try #require(try JSONSerialization.jsonObject(with: Data("""
        {
          "shell": "/bin/bash",
          "restore": {"enabled": false, "commands": {"claude": "claude --continue"}},
          "state": {"enabled": false, "debounce_ms": 200, "quiescence_ms": 0, "bottom_lines": 30,
                    "notify_on_blocked": false, "notify_on_idle": true, "manifest_dir": "/tmp/m"},
          "notification": {"commands": []}
        }
        """.utf8)) as? [String: Any])
        let settings = ClientSettings(json: object)
        #expect(settings.general == GeneralSettings(shell: "/bin/bash", restoreEnabled: false))
        #expect(settings.state == StateSettings(
            enabled: false, debounceMs: 200, quiescenceMs: 0, bottomLines: 30,
            notifyOnBlocked: false, notifyOnIdle: true, manifestDir: "/tmp/m"
        ))
        // 空の一覧は「すべてのセッションが通知する」のまま（既定の一覧にしない）。
        #expect(settings.tabs.notification.commands.isEmpty)
    }

    @Test func missingSettingsWindowValuesUseTheDaemonDefaults() throws {
        let settings = ClientSettings(json: ["notification": ["commands": NSNull()]])
        #expect(settings.general == GeneralSettings(shell: "/bin/zsh", restoreEnabled: true))
        #expect(settings.state == StateSettings(
            enabled: true, debounceMs: 120, quiescenceMs: 1500, bottomLines: 15,
            notifyOnBlocked: true, notifyOnIdle: false, manifestDir: ""
        ))
        #expect(settings.tabs.notification.commands == NotificationSettings.defaultCommands)
    }

    @Test func configPatchEncodesOnlyTheGivenKeys() throws {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        #expect(String(decoding: try encoder.encode(ConfigPatch(sidebarWidth: 300)), as: UTF8.self) == #"{"sidebar_width":300}"#)
        #expect(String(decoding: try encoder.encode(ConfigPatch()), as: UTF8.self) == "{}")
        #expect(ConfigPatch().keys.isEmpty)
    }

    // 入れ子のオブジェクトには、変更したキーだけを入れる。commands と key_bindings は全体を送る（phase4 design D3）。
    @Test func configPatchNestsOnlyTheChangedKeys() throws {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        func json(_ patch: ConfigPatch) throws -> String {
            String(decoding: try encoder.encode(patch), as: UTF8.self)
        }
        #expect(try json(ConfigPatch(colorScheme: .dark)) == #"{"color_scheme":"dark"}"#)
        #expect(try json(ConfigPatch(notification: .init(enabled: false))) == #"{"notification":{"enabled":false}}"#)
        #expect(try json(ConfigPatch(notification: .init(commands: ["claude", "make"]))) == #"{"notification":{"commands":["claude","make"]}}"#)
        #expect(try json(ConfigPatch(notification: .init(commands: []))) == #"{"notification":{"commands":[]}}"#)
        #expect(try json(ConfigPatch(state: .init(notifyOnIdle: true, debounceMs: 200))) == #"{"state":{"debounce_ms":200,"notify_on_idle":true}}"#)
        #expect(try json(ConfigPatch(restore: .init(enabled: false))) == #"{"restore":{"enabled":false}}"#)
        #expect(try json(ConfigPatch(shell: "/bin/bash", shiftEnterNewline: false)) == #"{"shell":"\/bin\/bash","shift_enter_newline":false}"#)
        #expect(try json(ConfigPatch(keyBindings: KeyBindings(enabled: true, prefix: "ctrl+k"))) ==
            #"{"key_bindings":{"attention":"a","enabled":true,"next_tab":"n","prefix":"ctrl+k","prev_tab":"p","toggle_sidebar":"j"}}"#)
    }

    @Test func configPatchKeysAndOptimisticApply() {
        let patch = ConfigPatch(
            colorScheme: .light,
            keyBindings: KeyBindings(enabled: true),
            notification: .init(always: true, commands: ["make"]),
            state: .init(enabled: false, manifestDir: "/tmp"),
            restore: .init(enabled: false)
        )
        #expect(patch.keys == [.colorScheme, .keyBindings, .notificationAlways, .notificationCommands, .stateEnabled, .stateManifestDir, .restoreEnabled])
        var settings = ClientSettings()
        patch.apply(to: &settings)
        #expect(settings.display.colorScheme == .light)
        #expect(settings.tabs.keyBindings.enabled)
        #expect(settings.tabs.notification.always)
        #expect(settings.tabs.notification.enabled)
        #expect(settings.tabs.notification.commands == ["make"])
        #expect(!settings.state.enabled)
        #expect(settings.state.manifestDir == "/tmp")
        #expect(!settings.general.restoreEnabled)
        #expect(ConfigKey.changes(from: ClientSettings(), to: settings) == patch.keys)
    }
}

/// `restore.shell_tabs` の読み書き（restore-all-tabs tasks 3.1）。キーが無ければ古いデーモンなので nil。
@Suite struct RestoreShellTabsSettingTests {
    @Test func readTheValueOrNilWhenTheDaemonHasNoKey() {
        #expect(ClientSettings(json: ["restore": ["shell_tabs": false]]).general.restoreShellTabs == false)
        #expect(ClientSettings(json: ["restore": ["shell_tabs": true]]).general.restoreShellTabs == true)
        #expect(ClientSettings(json: ["restore": ["enabled": true]]).general.restoreShellTabs == nil)
        #expect(ClientSettings(json: [:]).general.restoreShellTabs == nil)
        #expect(ClientSettings(json: ["restore": ["shell_tabs": "no"]]).general.restoreShellTabs == nil)
        #expect(GeneralSettings().restoreShellTabs == nil)
    }

    @Test func patchSendsOnlyShellTabsAndApplies() throws {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        let patch = ConfigPatch(restore: .init(shellTabs: false))
        #expect(String(decoding: try encoder.encode(patch), as: UTF8.self) == #"{"restore":{"shell_tabs":false}}"#)
        #expect(patch.keys == [.restoreShellTabs])

        var settings = ClientSettings(general: GeneralSettings(restoreShellTabs: true))
        patch.apply(to: &settings)
        #expect(settings.general.restoreShellTabs == false)
        #expect(settings.general.restoreEnabled)
        #expect(ConfigKey.changes(from: ClientSettings(general: GeneralSettings(restoreShellTabs: true)), to: settings) == [.restoreShellTabs])
    }
}

/// `restore.scrollback` の読み書き（restore-scrollback tasks 4.1）。キーが無ければ画面を持ち越せない古いデーモンなので nil。
@Suite struct RestoreScrollbackSettingTests {
    @Test func readTheValueOrNilWhenTheDaemonHasNoKey() {
        #expect(ClientSettings(json: ["restore": ["scrollback": false]]).general.restoreScrollback == false)
        #expect(ClientSettings(json: ["restore": ["scrollback": true]]).general.restoreScrollback == true)
        #expect(ClientSettings(json: ["restore": ["enabled": true, "shell_tabs": true]]).general.restoreScrollback == nil)
        #expect(ClientSettings(json: [:]).general.restoreScrollback == nil)
        #expect(ClientSettings(json: ["restore": ["scrollback": "yes"]]).general.restoreScrollback == nil)
        #expect(GeneralSettings().restoreScrollback == nil)
    }

    @Test func patchSendsOnlyScrollbackAndApplies() throws {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        let patch = ConfigPatch(restore: .init(scrollback: true))
        #expect(String(decoding: try encoder.encode(patch), as: UTF8.self) == #"{"restore":{"scrollback":true}}"#)
        #expect(patch.keys == [.restoreScrollback])

        let before = ClientSettings(general: GeneralSettings(restoreShellTabs: true, restoreScrollback: false))
        var settings = before
        patch.apply(to: &settings)
        #expect(settings.general.restoreScrollback == true)
        #expect(settings.general.restoreEnabled)
        #expect(settings.general.restoreShellTabs == true)
        #expect(ConfigKey.changes(from: before, to: settings) == [.restoreScrollback])
    }
}

/// `state.notify_on_done` の読み書き（add-program-status tasks 7.4）。
@Suite struct NotifyOnDoneSettingTests {
    @Test func readDefaultsToTrueAndKeepsAnExplicitFalse() {
        #expect(!ClientSettings(json: ["state": ["notify_on_done": false]]).state.notifyOnDone)
        #expect(ClientSettings(json: ["state": [:] as [String: Any]]).state.notifyOnDone)
        #expect(ClientSettings(json: [:]).state.notifyOnDone)
    }

    @Test func patchEncodesAndTracksTheKey() throws {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        let data = try encoder.encode(ConfigPatch(state: .init(notifyOnDone: false)))
        #expect(String(decoding: data, as: UTF8.self) == #"{"state":{"notify_on_done":false}}"#)
        let patch = ConfigPatch(state: .init(notifyOnDone: true))
        #expect(patch.keys == [.stateNotifyOnDone])
        var settings = ClientSettings(json: ["state": ["notify_on_done": false]])
        patch.apply(to: &settings)
        #expect(settings.state.notifyOnDone)
    }
}

/// `key_bindings.attention` の読み書き（add-attention-switcher tasks 4.4。keyboard-shortcuts「Key binding notation and validation」）。
@Suite struct AttentionKeySettingTests {
    private func bindings(_ json: [String: Any]) -> KeyBindings {
        ClientSettings(json: ["key_bindings": json]).tabs.keyBindings
    }

    @Test func defaultIsA() {
        #expect(KeyBindings().attention == "a")
        #expect(KeyBindings.default.attention == "a")
        #expect(ClientSettings(json: [:]).tabs.keyBindings.attention == "a")
    }

    @Test func reportedValueIsRead() {
        #expect(bindings(["attention": "b"]).attention == "b")
        #expect(bindings(["attention": "ctrl+a"]).attention == "ctrl+a")
    }

    // Scenario: Daemon without attention — 古いデーモンは attention を返さないので、ほかの操作のキーが a でなければ a。
    @Test func daemonWithoutAttentionUsesA() {
        let old = bindings(["enabled": true, "prefix": "ctrl+j", "next_tab": "n", "prev_tab": "p", "toggle_sidebar": "j"])
        #expect(old == KeyBindings(enabled: true, attention: "a"))
        #expect(bindings(["attention": 3]).attention == "a")
    }

    // ほかの操作のキーが a なら、空（未割り当て）にして、設定全体を検証に通るままにする。
    @Test func aAlreadyUsedLeavesTheAttentionKeyEmpty() {
        #expect(bindings(["toggle_sidebar": "a"]).attention == "")
        #expect(bindings(["next_tab": "a"]).attention == "")
        #expect(bindings(["prev_tab": "a"]).attention == "")
        #expect(bindings(["toggle_sidebar": "a", "attention": ""]).attention == "")
        #expect(bindings(["toggle_sidebar": "a", "attention": "a"]).attention == "")
    }

    // 空、またはほかの操作のキーと同じなら、デーモンと同じく補う。
    @Test func emptyOrClashingAttentionIsFilled() {
        #expect(bindings(["attention": ""]).attention == "a")
        #expect(bindings(["attention": "n"]).attention == "a")
        #expect(bindings(["toggle_sidebar": "b", "attention": "b"]).attention == "a")
    }

    @Test func patchSendsTheAttentionKey() throws {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        let data = try encoder.encode(ConfigPatch(keyBindings: KeyBindings(enabled: true, attention: "b")))
        #expect(String(decoding: data, as: UTF8.self) ==
            #"{"key_bindings":{"attention":"b","enabled":true,"next_tab":"n","prefix":"ctrl+j","prev_tab":"p","toggle_sidebar":"j"}}"#)
        let empty = try encoder.encode(ConfigPatch(keyBindings: KeyBindings(toggleSidebar: "a", attention: "")))
        #expect(String(decoding: empty, as: UTF8.self).contains(#""attention":"""#))
    }
}

/// `automation.enabled` の読み書き（add-automation-cli tasks 9.3、design D12）。キーが無ければ古いデーモンなので nil。
@Suite struct AutomationSettingTests {
    @Test func readTheValueOrNilWhenTheDaemonHasNoKey() {
        #expect(ClientSettings(json: ["automation": ["enabled": false]]).general.automationEnabled == false)
        #expect(ClientSettings(json: ["automation": ["enabled": true]]).general.automationEnabled == true)
        #expect(ClientSettings(json: ["automation": [:] as [String: Any]]).general.automationEnabled == nil)
        #expect(ClientSettings(json: [:]).general.automationEnabled == nil)
        #expect(ClientSettings(json: ["automation": ["enabled": "x"]]).general.automationEnabled == nil)
        #expect(GeneralSettings().automationEnabled == nil)
    }

    @Test func patchSendsOnlyAutomationEnabledAndApplies() throws {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        let patch = ConfigPatch(automation: .init(enabled: false))
        #expect(String(decoding: try encoder.encode(patch), as: UTF8.self) == #"{"automation":{"enabled":false}}"#)
        #expect(patch.keys == [.automationEnabled])

        let before = ClientSettings(general: GeneralSettings(automationEnabled: true))
        var settings = before
        patch.apply(to: &settings)
        #expect(settings.general.automationEnabled == false)
        #expect(ConfigKey.changes(from: before, to: settings) == [.automationEnabled])
    }
}
