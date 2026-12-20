# tab-operations Specification

## Purpose
Defines which session is active in the client and how sessions are created and changed through the daemon's REST API.

## Requirements

### Requirement: Active session selection

The client SHALL have at most one active session, shown in the main window. When a `sessions` list arrives, the active session SHALL stay active if it is still listed; otherwise the first session in the list SHALL become active, or none if the list is empty. This selection is local to the client and SHALL NOT affect other clients connected to the same daemon.

#### Scenario: Active session removed elsewhere

- **WHEN** the active session is closed from the browser client
- **THEN** the first remaining session in the daemon's order becomes active in Tabghostty

#### Scenario: Independent clients

- **WHEN** the browser client and Tabghostty show different sessions
- **THEN** neither client's active session changes because of the other

### Requirement: Bootstrap a usable session on startup

After the first `sessions` list following launch, the client SHALL ensure there is a usable session: if the list is empty it SHALL create one with `POST /api/sessions`; if the session that would become active has exited, it SHALL restart it with `POST /api/sessions/{id}/restart`. The resulting session SHALL become active. This SHALL happen only once per launch, not on reconnects.

#### Scenario: No sessions

- **WHEN** the app launches against a daemon with no sessions
- **THEN** a new session is created in the home directory and shown

#### Scenario: Exited first session

- **WHEN** the app launches and the first session has exited
- **THEN** that session is restarted and the new session is shown

#### Scenario: Reconnect does not create sessions

- **WHEN** the connection drops and reconnects while the daemon has no sessions
- **THEN** no session is created by the reconnect

### Requirement: Select a tab

Clicking a tab SHALL make it the active session, show its terminal immediately without replaying history, clear its unread mark, and give its terminal keyboard focus.

#### Scenario: Switch tabs

- **WHEN** the user clicks a background tab that has received output since it was last shown
- **THEN** its terminal is shown with the latest output at once and has keyboard focus

### Requirement: Create, duplicate, and restart tabs

"＋ 新規タブ" and Command-N SHALL create a session with `POST /api/sessions` (home directory) and make it active with keyboard focus. The context menu's duplicate item SHALL call `POST /api/sessions/{id}/duplicate` and its restart item SHALL call `POST /api/sessions/{id}/restart`; in both cases the returned session SHALL become active. Restart SHALL be available only for exited sessions. The tab list itself SHALL change only when the daemon broadcasts `sessions`.

#### Scenario: New tab

- **WHEN** the user presses Command-N
- **THEN** a new session starts in the home directory, appears in the sidebar after the daemon's broadcast, and becomes active

#### Scenario: Restart unavailable

- **WHEN** the user opens the context menu on a running session
- **THEN** the restart item is disabled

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

### Requirement: Reorder tabs by dragging

The user SHALL be able to drag a tab to a new position (a drag starts after the pointer moves 6 points). When no groups exist or grouping is unavailable, dropping a tab at a new position SHALL send `PUT /api/sessions/order` with the complete list of session ids in the new order. The client SHALL NOT sort tabs automatically.

When groups exist, a drag SHALL move one tab within or between groups, including to or from 「未分類」. Dropping on a header SHALL append to that section, including its folded members, without changing the fold state. Dropping before a tab SHALL insert before it with its membership. A gap at the end of a section SHALL append to that section. The client SHALL indicate the destination before the drop.

For a changed grouped drop the client SHALL send one atomic layout update (tab-groups), including every listed session ID exactly once, even for folded groups, and no headers or sessions hidden by undo-close. Moving a tab SHALL retain the tab's ID, running program, terminal content, memo, mute, unread and selection state. The relative order of other tabs SHALL stay unchanged. A cancelled drag, a no-op, or a drop whose source or target disappeared SHALL send no update.

#### Scenario: Reorder visible in browser

- **WHEN** the user drags the third tab to the top
- **THEN** the order is saved and the browser client shows the same order after the daemon's broadcast

#### Scenario: Move to a folded group

- **WHEN** A and B are in folded group X, C and D are in Y, and D is dropped on X
- **THEN** the committed order is A, B, D, C with A, B, D in X, X stays folded, and D keeps its running program

#### Scenario: Only membership changes

- **WHEN** X contains A, B and Y contains C, and B is dropped immediately before C in Y
- **THEN** the resulting order is still A, B, C and the update moves B into Y

#### Scenario: Move to an empty section and back

- **WHEN** the only tab is dropped on an empty group and then on the empty 「未分類」 header
- **THEN** both changes are saved, the tab becomes ungrouped again, and the named group remains available

#### Scenario: Target removed during a drag

- **WHEN** the destination group is dissolved by another client before the drop
- **THEN** the app cancels the drag without reinterpreting its old row index

### Requirement: Edit a tab memo

Double-clicking a tab SHALL make it active and open a memo editor sheet titled "タブメモ" containing the current memo, a remaining-character counter ("残り N"), and the placeholder "用途を短くメモ（任意）". Input SHALL be limited to 30 Unicode code points. Enter (when not composing with an input method) or the save button SHALL save the trimmed value with `PATCH /api/sessions/{id}` (`memo`); an empty value SHALL clear the memo. Escape or cancel SHALL close the sheet without saving. If saving fails, the sheet SHALL stay open and show the error.

#### Scenario: Save memo

- **WHEN** the user double-clicks a tab, types `  レビュー対応  `, and presses Enter
- **THEN** the memo `レビュー対応` is saved and the browser client shows it after the broadcast

#### Scenario: Limit

- **WHEN** the user tries to type a 31st code point
- **THEN** the field does not accept it

#### Scenario: Enter during conversion

- **WHEN** the user presses Enter to confirm an input-method conversion in the memo field
- **THEN** the conversion is committed and the memo is not saved yet

### Requirement: Tab context menu

Right-clicking a tab SHALL open a context menu with these items:

- 複製
- 再起動 (enabled only when exited)
- 閉じる
- 通知 (a checkmark item, checked when the tab is not muted)

Only one context menu SHALL be open at a time, and opening it SHALL NOT start a drag.

#### Scenario: Menu items

- **WHEN** the user right-clicks an exited tab that is not muted
- **THEN** the menu shows 複製, an enabled 再起動, 閉じる, and a checked 通知

### Requirement: Per-tab notification mute

Choosing 通知 in the context menu SHALL toggle the session's `notifications_muted` with `PATCH /api/sessions/{id}`, updating the menu state immediately and reverting it with an error message if the request fails.

#### Scenario: Mute

- **WHEN** the user unchecks 通知 for a tab
- **THEN** the tab is muted, and the browser client shows it muted after the broadcast

#### Scenario: Failure

- **WHEN** the PATCH request fails
- **THEN** the checkmark returns to its previous state and an error message is shown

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

### Requirement: Selection when other programs create tabs

When a `sessions` list adds a session that this client did not create or ask to activate — for example one created by `tabghostty-daemon new` or by another client — the client SHALL keep its active session and its keyboard focus unchanged, as long as the active session is still listed. Such a session SHALL become active only through「Active session selection」when no active session remains, through the user selecting it, or through an `activate` frame (daemon-connection「Activate frame」). Handling an `activate` frame SHALL have the same effect as the user clicking that tab in「Select a tab」(its terminal is shown at once, its unread mark is cleared, and its terminal gets keyboard focus within the window), except that the client SHALL NOT bring its window or the application to the front.

#### Scenario: Command-line tab does not take the selection

- **WHEN** the user is typing in tab A and `tabghostty-daemon new --memo dev -- npm run dev` creates tab B
- **THEN** tab B appears in the sidebar, tab A stays active, and keystrokes keep going to tab A

#### Scenario: Focus requested

- **WHEN** tab B has unread output and `tabghostty-daemon focus dev` resolves to tab B while Tabghostty is in the background
- **THEN** tab B becomes active in Tabghostty's window with its unread mark cleared, and Tabghostty stays in the background

#### Scenario: User and command line create tabs at the same time

- **WHEN** the user presses Command-N and, before the daemon's broadcast arrives, `tabghostty-daemon new` creates another tab
- **THEN** the tab created by Command-N becomes active and the other tab does not

#### Scenario: No tab to keep

- **WHEN** the app shows no sessions and `tabghostty-daemon new` creates one
- **THEN** that session becomes active by「Active session selection」
