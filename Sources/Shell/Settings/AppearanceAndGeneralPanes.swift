import AppKit
import DaemonClient

/// 「外観」（spec: settings-window「Appearance category」、color-scheme）。テーマを選ぶと、すぐに保存して切り替える。
/// 素早く切り替えたときの競合は `ConfigEditor` が扱う（古い応答で巻き戻さない）。
@MainActor
final class AppearancePaneController: SettingsPaneController {
    static let options: [(scheme: ColorSchemeSetting, title: String, hint: String)] = [
        (.light, "ライト", "常に明るいテーマ"),
        (.dark, "ダーク", "常に暗いテーマ"),
        (.system, "自動", "OS の設定に合わせる"),
    ]

    private(set) var radios: [ColorSchemeSetting: NSButton] = [:]
    let errorLabel: NSTextField

    init(config: ConfigStore, editor: ConfigEditor) {
        errorLabel = NSTextField(wrappingLabelWithString: "")
        super.init(config: config, editor: editor, title: "外観")
    }

    override func buildContent() {
        addHeading("テーマ")
        for option in Self.options {
            let radio = NSButton(radioButtonWithTitle: option.title, target: self, action: #selector(chooseScheme(_:)))
            radio.identifier = NSUserInterfaceItemIdentifier(option.scheme.rawValue)
            radios[option.scheme] = radio
            let hint = makeHint(option.hint)
            let row = NSStackView(views: [radio, hint])
            row.spacing = 12
            row.alignment = .firstBaseline
            stack.addArrangedSubview(row)
        }
        errorLabel.textColor = .systemRed
        errorLabel.isHidden = true
        addFullWidth(errorLabel)
        observe([.colorScheme])
    }

    override func refresh(from settings: ClientSettings) {
        for (scheme, radio) in radios {
            radio.state = scheme == settings.display.colorScheme ? .on : .off
        }
    }

    @objc private func chooseScheme(_ sender: NSButton) {
        guard let raw = sender.identifier?.rawValue, let scheme = ColorSchemeSetting(rawValue: raw) else { return }
        Task { await choose(scheme) }
    }

    /// テーマを選ぶ（保存が終わるまで待つ）。
    func choose(_ scheme: ColorSchemeSetting) async {
        setError(errorLabel, nil)
        do {
            try await editor.apply(ConfigPatch(colorScheme: scheme))
        } catch {
            setError(errorLabel, ConfigEditor.message(for: error))
        }
    }
}

/// 「一般」（spec: settings-window「General category」「Shell tab restore option in the General category」
/// 「Scrollback restore option in the General category」「Automation permission in the General category」）。
/// 起動シェル、セッションの復元、外部のプログラムからの操作。
@MainActor
final class GeneralPaneController: SettingsPaneController, NSTextFieldDelegate {
    let shellField = NSTextField()
    private(set) var restoreCheckbox: NSButton!
    /// 「シェルのタブも復元する」（`restore.shell_tabs`。restore-all-tabs）。
    private(set) var restoreShellTabsCheckbox: NSButton!
    /// 古いデーモンにつないでいる間だけ出すヒント。
    private(set) var restoreShellTabsHint: NSTextField!
    /// 「画面とスクロールバックも復元する」（`restore.scrollback`。restore-scrollback design D7）。
    private(set) var restoreScrollbackCheckbox: NSButton!
    /// 古いデーモンにつないでいる間だけ出すヒント。
    private(set) var restoreScrollbackHint: NSTextField!
    /// 「外部のプログラムからのタブの操作を許可する」（`automation.enabled`。add-automation-cli design D12）。
    private(set) var automationCheckbox: NSButton!
    /// 古いデーモンにつないでいる間だけ出すヒント。
    private(set) var automationHint: NSTextField!
    let shellError: NSTextField
    let restoreError: NSTextField
    let automationError: NSTextField
    private var shellInFlight = false
    /// 保存している間に確定した起動シェル（保存が終わってから保存する）。
    private var pendingShellText: String?
    private var restoreInFlight = false
    private var restoreShellTabsInFlight = false
    private var restoreScrollbackInFlight = false
    private var automationInFlight = false

    init(config: ConfigStore, editor: ConfigEditor) {
        shellError = NSTextField(wrappingLabelWithString: "")
        restoreError = NSTextField(wrappingLabelWithString: "")
        automationError = NSTextField(wrappingLabelWithString: "")
        super.init(config: config, editor: editor, title: "一般")
    }

    override func buildContent() {
        addHeading("起動シェル")
        shellField.placeholderString = "/bin/zsh または /bin/bash"
        shellField.setAccessibilityLabel("起動シェル")
        shellField.delegate = self
        shellField.isAutomaticTextCompletionEnabled = false
        addFullWidth(shellField)
        addFullWidth(makeHint("zsh / bash ではサイドバーのカレントディレクトリとコマンドがライブ更新されます。新しいタブから適用されます"))
        for label in [shellError, restoreError, automationError] {
            label.textColor = .systemRed
            label.isHidden = true
        }
        addFullWidth(shellError)

        addHeading("セッションの復元")
        let (checkbox, row) = makeCheckbox(
            "エージェントセッションを復元する",
            hint: "復元したタブでは resume コマンド（claude --continue など）が自動実行されます",
            action: #selector(toggleRestore(_:))
        )
        checkbox.setAccessibilityLabel("エージェントセッションを復元")
        restoreCheckbox = checkbox
        addFullWidth(row)
        let (shellTabsCheckbox, shellTabsRow) = makeCheckbox(
            "シェルのタブも復元する", hint: nil, action: #selector(toggleRestoreShellTabs(_:))
        )
        restoreShellTabsCheckbox = shellTabsCheckbox
        addFullWidth(shellTabsRow)
        restoreShellTabsHint = makeHint("デーモンを更新すると使えます")
        addFullWidth(restoreShellTabsHint)
        // 端末の中身が平文でディスクに残ることを、選ぶ場所で説明する（restore-scrollback design D7、A14）。
        let (scrollbackCheckbox, scrollbackRow) = makeCheckbox(
            "画面とスクロールバックも復元する",
            hint: "オンにすると、デーモンの停止時に各タブの画面とスクロールバック（1 タブ 2 MiB まで）を"
                + " ~/Library/Application Support/Tabghostty/restore-screens に平文で保存し、"
                + "次の起動で区切りの行の上に表示します。保存したファイルは次の起動の後に削除します",
            action: #selector(toggleRestoreScrollback(_:))
        )
        restoreScrollbackCheckbox = scrollbackCheckbox
        addFullWidth(scrollbackRow)
        restoreScrollbackHint = makeHint("デーモンを更新すると使えます")
        addFullWidth(restoreScrollbackHint)
        addFullWidth(restoreError)
        addFullWidth(makeHint(
            "デーモンの停止時に開いていたタブを、次回の起動でカレントディレクトリ・メモ・通知のミュートごと開き直します。"
                + "エージェントのタブでは resume コマンドを実行し、ほかのタブはコマンドを実行せずにシェルだけを開きます。"
                + "エージェントごとの resume コマンドの変更は config.json の restore.commands で行います"
        ))

        addHeading("外部のプログラム")
        let (automation, automationRow) = makeCheckbox(
            "外部のプログラムからのタブの操作を許可する",
            hint: "オフにすると、tabghostty-daemon の new・send・capture・wait・events・focus を拒否します。"
                + "アプリと ls はそのまま使えます。設定ファイルを読めるプログラムは、この設定を戻せます",
            action: #selector(toggleAutomation(_:))
        )
        automationCheckbox = automation
        addFullWidth(automationRow)
        automationHint = makeHint("この機能を使うにはデーモンを更新してください")
        addFullWidth(automationHint)
        addFullWidth(automationError)
        observe([.shell, .restoreEnabled, .restoreShellTabs, .restoreScrollback, .automationEnabled])
    }

    override func refresh(from settings: ClientSettings) {
        // 入力中の欄は書き換えない（確定したときに、編集されていなければ新しい値を出す）。
        show(settings.general.shell, in: shellField)
        restoreCheckbox.state = settings.general.restoreEnabled ? .on : .off
        // nil は restore.shell_tabs を知らない古いデーモン。送っても保存されないので選べなくする。
        let shellTabs = settings.general.restoreShellTabs
        restoreShellTabsCheckbox.state = shellTabs == true ? .on : .off
        restoreShellTabsCheckbox.isEnabled = settings.general.restoreEnabled && shellTabs != nil
        restoreShellTabsHint.isHidden = shellTabs != nil
        // nil は restore.scrollback を知らない古いデーモン。restore.shell_tabs と同じく選べなくする。
        let scrollback = settings.general.restoreScrollback
        restoreScrollbackCheckbox.state = scrollback == true ? .on : .off
        restoreScrollbackCheckbox.isEnabled = settings.general.restoreEnabled && scrollback != nil
        restoreScrollbackHint.isHidden = scrollback != nil
        // nil は automation.enabled を知らない古いデーモン（caps の automation では決めない。無効の間は caps に無いため）。
        let automation = settings.general.automationEnabled
        automationCheckbox.state = automation == true ? .on : .off
        automationCheckbox.isEnabled = automation != nil
        automationHint.isHidden = automation != nil
    }

    // MARK: - 起動シェル（フォーカスを失ったときか Enter で確定する。変換中の Enter は確定しない）

    func controlTextDidEndEditing(_ notification: Notification) {
        guard (notification.object as? NSTextField) === shellField else { return }
        Task { await commitShell(shellField.stringValue) }
    }

    /// 起動シェルを確定する。前後の空白を削り、空か変わっていなければ戻す。デーモンに拒否されたら戻してエラーを出す。
    /// 保存している間に確定したら、保存が終わってから保存する。
    func commitShell(_ text: String) async {
        // 何も入力していなければ保存しない（編集中にほかのクライアントで変わった値を、古い値で上書きしない）。
        if isUnedited(shellField, text) {
            setFieldValue(config.settings.general.shell, shellField)
            return
        }
        let persisted = config.committed.general.shell
        switch SettingsRules.shellCommit(text, persisted: persisted) {
        case .revert:
            setFieldValue(persisted, shellField)
        case .save(let shell):
            guard !shellInFlight else {
                pendingShellText = text
                return
            }
            shellInFlight = true
            setError(shellError, nil)
            do {
                try await editor.apply(ConfigPatch(shell: shell))
            } catch {
                setError(shellError, ConfigEditor.message(for: error))
            }
            shellInFlight = false
            if let pending = pendingShellText {
                pendingShellText = nil
                await commitShell(pending)
                return
            }
            setFieldValue(config.settings.general.shell, shellField)
        }
    }

    // MARK: - セッションの復元

    @objc private func toggleRestore(_ sender: NSButton) {
        let enabled = sender.state == .on
        Task { await setRestoreEnabled(enabled) }
    }

    func setRestoreEnabled(_ enabled: Bool) async {
        guard !restoreInFlight else {
            refresh(from: config.settings)
            return
        }
        restoreInFlight = true
        defer { restoreInFlight = false }
        setError(restoreError, nil)
        do {
            try await editor.apply(ConfigPatch(restore: .init(enabled: enabled)))
        } catch {
            setError(restoreError, ConfigEditor.message(for: error))
        }
    }

    @objc private func toggleRestoreShellTabs(_ sender: NSButton) {
        let enabled = sender.state == .on
        Task { await setRestoreShellTabs(enabled) }
    }

    /// 「シェルのタブも復元する」を保存する。保存中と、古いデーモンにつないでいる間は、表示を戻すだけで何も送らない。
    func setRestoreShellTabs(_ enabled: Bool) async {
        guard !restoreShellTabsInFlight, config.settings.general.restoreShellTabs != nil else {
            refresh(from: config.settings)
            return
        }
        restoreShellTabsInFlight = true
        defer { restoreShellTabsInFlight = false }
        setError(restoreError, nil)
        do {
            try await editor.apply(ConfigPatch(restore: .init(shellTabs: enabled)))
        } catch {
            setError(restoreError, ConfigEditor.message(for: error))
        }
    }

    @objc private func toggleRestoreScrollback(_ sender: NSButton) {
        let enabled = sender.state == .on
        Task { await setRestoreScrollback(enabled) }
    }

    /// 「画面とスクロールバックも復元する」を保存する。保存中と、古いデーモンにつないでいる間は、表示を戻すだけで何も送らない。
    /// 失敗したら元に戻してエラーを出す（`ConfigEditor` が戻す）。restore-scrollback design D7。
    func setRestoreScrollback(_ enabled: Bool) async {
        guard !restoreScrollbackInFlight, config.settings.general.restoreScrollback != nil else {
            refresh(from: config.settings)
            return
        }
        restoreScrollbackInFlight = true
        defer { restoreScrollbackInFlight = false }
        setError(restoreError, nil)
        do {
            try await editor.apply(ConfigPatch(restore: .init(scrollback: enabled)))
        } catch {
            setError(restoreError, ConfigEditor.message(for: error))
        }
    }

    // MARK: - 外部のプログラムからの操作（add-automation-cli design D12）

    @objc private func toggleAutomation(_ sender: NSButton) {
        let enabled = sender.state == .on
        Task { await setAutomationEnabled(enabled) }
    }

    /// 「外部のプログラムからのタブの操作を許可する」を保存する。保存中と、古いデーモンにつないでいる間は、
    /// 表示を戻すだけで何も送らない。失敗したら元に戻してエラーを出す（`ConfigEditor` が戻す）。
    func setAutomationEnabled(_ enabled: Bool) async {
        guard !automationInFlight, config.settings.general.automationEnabled != nil else {
            refresh(from: config.settings)
            return
        }
        automationInFlight = true
        defer { automationInFlight = false }
        setError(automationError, nil)
        do {
            try await editor.apply(ConfigPatch(automation: .init(enabled: enabled)))
        } catch {
            setError(automationError, ConfigEditor.message(for: error))
        }
    }
}
