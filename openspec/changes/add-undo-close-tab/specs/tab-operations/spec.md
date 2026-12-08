# Spec Delta

## MODIFIED Requirements

### Requirement: Close a tab

The context menu's close item SHALL close the session with `DELETE /api/sessions/{id}`. When `confirm_close_running` is true (the default) and the session's state is `running`, the client SHALL first ask "このタブは実行中です。閉じますか？" and send the request only if the user confirms; the confirmation SHALL be the same whether the daemon then ends the session or keeps it reopenable for a while (undo-close-tab). The tab SHALL leave the sidebar when the daemon's `sessions` broadcast no longer lists it. When the active tab is closed, the active session SHALL be chosen by the active-session selection rule.

#### Scenario: Confirm running

- **WHEN** the user closes a tab running `npm run dev`
- **THEN** a confirmation sheet appears and the close request is sent only after the user confirms

#### Scenario: Idle tab

- **WHEN** the user closes an idle tab
- **THEN** it is closed without confirmation

#### Scenario: Closed tab can be reopened

- **WHEN** the connected daemon announces `undo_close` and the user closes a running tab after confirming
- **THEN** the tab leaves the sidebar, and choosing 閉じたタブを開く within the grace period brings it back with its processes still running

### Requirement: Behavior when the last tab closes

When the number of sessions changes from one or more to zero and `quit_when_no_tabs` is true (the default), the app SHALL close its window and quit, leaving the daemon running. When `quit_when_no_tabs` is false, the window SHALL show "すべてのタブを閉じました" with a "＋ 新規タブ" action. Quitting this way SHALL NOT end sessions that the daemon keeps hidden after the close (undo-close-tab). When the app launches again, it SHALL NOT reopen hidden or recently closed tabs on its own: the startup bootstrap SHALL consider only the listed sessions, and the user SHALL be able to bring closed tabs back with 閉じたタブを開く.

#### Scenario: Quit on last close

- **WHEN** the user closes the only tab and `quit_when_no_tabs` is true
- **THEN** the app quits and the daemon keeps running

#### Scenario: Empty state

- **WHEN** the last tab closes and `quit_when_no_tabs` is false
- **THEN** the empty state is shown and "＋ 新規タブ" creates a session

#### Scenario: Relaunch within the grace period

- **WHEN** the user closes the only tab, the app quits, and the user launches the app again within the grace period
- **THEN** a new session is created in the home directory as on any launch with no sessions, the closed tab is not shown, and choosing 閉じたタブを開く brings it back with its earlier output

#### Scenario: Reopen from the empty state

- **WHEN** `quit_when_no_tabs` is false, the last tab is closed, and the user chooses 閉じたタブを開く
- **THEN** the closed tab returns, becomes active, and the empty state is hidden
