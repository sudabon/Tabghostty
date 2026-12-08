# Spec Delta

## ADDED Requirements

### Requirement: Attention Dock menu

Tabghostty SHALL add the tabs in the `blocked` group of the attention order (Attention order) to the menu of its Dock icon, in the same order (oldest `agent_state_since` first). The added part SHALL start with the disabled heading 「入力待ちのタブ」, followed by one item per tab. Each item's title SHALL be the tab's title as shown in the attention popover (the memo's first line, trimmed, when the memo is not blank, otherwise the last path component of its working directory), followed by ` — ` and the agent's display name (Claude Code, Codex, Generic TUI, or the agent id).

Tabs in the other groups of the attention order SHALL NOT be added, and the active tab SHALL NOT be added because the attention order leaves it out. When no tab is in the `blocked` group, or while the main window shows no session list (while connecting and on the startup failure screen), Tabghostty SHALL add nothing, so the Dock menu shows only its standard items. The items SHALL be computed from the current session list, unread set, and active tab each time the Dock menu is opened. While a sheet is open on the main window (such as the memo editor or a confirmation), the tab items SHALL be shown but disabled. When the daemon never reports `done` or `error`, the Dock menu SHALL behave the same, because `blocked` does not depend on them.

#### Scenario: Oldest blocked first

- **WHEN** tab 2 has been `blocked` since 10:05, tab 5 has been `blocked` since 10:01, tab 3 is `working`, tab 4 is unread, none of them is active, and the user opens the Dock menu
- **THEN** the Dock menu shows 「入力待ちのタブ」, then the item for tab 5, then the item for tab 2, and no items for tabs 3 and 4

#### Scenario: Item title

- **WHEN** tab 7 runs `claude` in `/Users/me/src/app`, has no memo, and is `blocked`
- **THEN** its Dock menu item is titled `app — Claude Code`

#### Scenario: Memo is preferred

- **WHEN** a `blocked` tab running `codex` has the memo ` API の修正 `
- **THEN** its Dock menu item is titled `API の修正 — Codex`

#### Scenario: Active tab is left out

- **WHEN** the only `blocked` tab is the active tab and the user opens the Dock menu
- **THEN** the Dock menu shows only its standard items

#### Scenario: Nothing blocked

- **WHEN** no tab is `blocked` and the user opens the Dock menu
- **THEN** the Dock menu shows only its standard items

#### Scenario: Startup failure screen

- **WHEN** the main window shows the startup failure screen and the user opens the Dock menu
- **THEN** the Dock menu shows only its standard items

#### Scenario: Reflects the current state

- **WHEN** the Dock menu listed tab 2, tab 2 then becomes `working`, and the user opens the Dock menu again
- **THEN** tab 2 is not listed

#### Scenario: Sheet open

- **WHEN** the memo editor is open on the main window, tab 5 is `blocked`, and the user opens the Dock menu
- **THEN** the item for tab 5 is shown disabled

#### Scenario: Daemon without program status

- **WHEN** the daemon reports only `idle`, `working`, `blocked`, and `none`, and tab 4 is `blocked`
- **THEN** the Dock menu lists tab 4

### Requirement: Attention Dock menu selection

Choosing a tab item in the Dock menu SHALL activate Tabghostty, bring the main window to the front (restoring it when it is minimized), and select that tab in the same way as selecting it in the sidebar (it becomes active, its unread mark clears, and the terminal receives keyboard focus). When the tab no longer exists by the time its item is chosen, Tabghostty SHALL still activate and bring the main window to the front, and the active tab SHALL NOT change. Choosing an item SHALL NOT send anything to any session.

#### Scenario: From another app

- **WHEN** another app is frontmost, tab 5 is `blocked`, and the user chooses its item in the Dock menu
- **THEN** Tabghostty becomes the frontmost app, tab 5 becomes active, and the terminal has keyboard focus

#### Scenario: Minimized window

- **WHEN** the main window is minimized and the user chooses a tab item in the Dock menu
- **THEN** the main window is restored and that tab becomes active

#### Scenario: Tab closed before choosing

- **WHEN** the user opens the Dock menu, tab 5 is closed in the browser client, and the user then chooses the item for tab 5
- **THEN** Tabghostty becomes the frontmost app and the active tab does not change
