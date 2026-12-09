# attention-switcher Specification

## Purpose
Lets the user find and switch to the tabs that are waiting for attention (blocked, failed, finished, unread, or still working) from one ordered list, without searching the sidebar.

## Requirements

### Requirement: Attention order

Tabghostty SHALL derive the attention order from the session list, the set of unread tabs, and the active tab. Every session other than the active tab SHALL be placed in the first of these groups that it matches:

1. its `agent_state` is `blocked`;
2. its `agent_state` is `error`;
3. its `agent_state` is `done` and the tab is unread;
4. the tab is unread (it shows the unread dot);
5. its `agent_state` is `working`.

A session that matches no group SHALL NOT be listed; this covers `idle`, `none`, an empty or unknown `agent_state`, and `done` once the tab has been read, when the tab is not unread. Within groups 1, 2, and 3, sessions SHALL be ordered by `agent_state_since`, oldest first, and sessions whose `agent_state_since` is missing or unparsable SHALL follow those that have one. Sessions with equal times, and all sessions in groups 4 and 5, SHALL keep their sidebar order. The order SHALL be computed from the current session list and unread set each time it is used. When the daemon never reports `done` or `error`, groups 2 and 3 SHALL be empty and the other groups SHALL be ordered the same way.

#### Scenario: Oldest blocked first

- **WHEN** tab 2 has been `blocked` since 10:05, tab 5 has been `blocked` since 10:01, and tab 3 is `working`
- **THEN** the order is tab 5, tab 2, tab 3

#### Scenario: Group precedence

- **WHEN** tab 1 is `working`, tab 2 is unread with `agent_state` `none`, tab 3 is `done` and unread, tab 4 is `error`, and tab 5 is `blocked`, and none of them is active
- **THEN** the order is tab 5, tab 4, tab 3, tab 2, tab 1

#### Scenario: Read done and idle tabs are left out

- **WHEN** tab 2 is `done` and has been selected since it became `done`, and tab 3 is `idle` and not unread
- **THEN** neither tab is listed

#### Scenario: One row per tab

- **WHEN** tab 4 is `blocked` and also unread
- **THEN** tab 4 is listed once, in the `blocked` group

#### Scenario: Active tab is left out

- **WHEN** the active tab is `blocked`
- **THEN** it is not listed

#### Scenario: Daemon without program status

- **WHEN** the daemon reports only `idle`, `working`, `blocked`, and `none`, tab 2 is `working`, tab 3 is unread after a command finished, and tab 4 is `blocked`
- **THEN** the order is tab 4, tab 3, tab 2

### Requirement: Attention popover

Tabghostty SHALL show the attention popover over the main window when the attention switcher shortcut is used (keyboard-shortcuts). The popover SHALL show one row per tab in the attention order. Each row SHALL show:

- the row number 1 through 9 for the first nine rows, and no number for later rows;
- the tab's memo (its first line, trimmed) when the memo is not blank, otherwise the last path component of its working directory as in the sidebar;
- the agent's display name (Claude Code, Codex, Generic TUI, or the agent id) when `agent_state` is neither `none` nor empty, otherwise the tab's command (`zsh` when empty);
- the state: the `agent_state` value for the `blocked`, `error`, `done`, and `working` groups, and 未読 for the unread group;
- the session's `agent_state_message` when the daemon reports one that is not blank;
- the elapsed time since `agent_state_since` as `m:ss` for the `blocked`, `error`, `done`, and `working` groups, and nothing for the unread group or when the time is missing or unparsable.

When no tab is listed, the popover SHALL show 「対応待ちのタブはありません」 instead of rows. While the popover is open, its rows SHALL follow changes to the session list and the unread set; the selected tab SHALL stay selected while it is still listed, and otherwise the first row SHALL be selected. Opening the popover SHALL cancel a pending chord. Clicking a row SHALL select that row's tab. Selecting a tab from the popover SHALL behave like selecting it in the sidebar (it becomes active, its unread mark clears, and the terminal receives keyboard focus) and SHALL close the popover. Clicking outside the popover SHALL close it without changing the active tab.

#### Scenario: Row contents

- **WHEN** tab 7 runs `claude` in `/Users/me/src/app`, has no memo, and has been `blocked` for 2 minutes 5 seconds
- **THEN** its row shows its number, `app`, `Claude Code`, `blocked`, and `2:05`

#### Scenario: Memo is preferred

- **WHEN** a listed tab has the memo ` API の修正 `
- **THEN** its row shows `API の修正` instead of the directory

#### Scenario: Message from program status

- **WHEN** a listed tab is `error` and the daemon reports `agent_state_message` `Tests failed`
- **THEN** its row shows `Tests failed`

#### Scenario: No message

- **WHEN** the daemon does not report `agent_state_message`
- **THEN** the rows show no message and nothing else changes

#### Scenario: Unread command completion

- **WHEN** tab 3 is unread because `make test` finished and its `agent_state` is `none`
- **THEN** its row shows `make test` and 未読, and no elapsed time

#### Scenario: Nothing waiting

- **WHEN** the popover opens and no tab is listed
- **THEN** it shows 「対応待ちのタブはありません」

#### Scenario: List changes while open

- **WHEN** the popover is open with the second row selected and the first row's tab becomes `idle`
- **THEN** that row disappears and the previously selected tab stays selected

#### Scenario: Pending chord

- **WHEN** the user presses Control-J and then opens the popover
- **THEN** the pending chord indicator disappears

### Requirement: Attention popover keyboard operation

When the popover opens, its first row SHALL be selected. While it is open:

- Up Arrow and Down Arrow SHALL move the selection by one row, stopping at the first and last rows;
- Enter SHALL select the tab of the selected row;
- a digit from 1 through 9 SHALL select the tab of the row with that number at once, and SHALL do nothing when there is no such row;
- Escape SHALL close the popover without changing the active tab.

When the list is empty, the arrows, Enter, and digits SHALL do nothing. No key pressed while the popover is open SHALL be sent to any session.

#### Scenario: Two keystrokes to the longest-waiting tab

- **WHEN** 12 tabs exist, tab 11 has been `blocked` the longest, and the user presses the attention switcher shortcut and then Enter
- **THEN** tab 11 becomes active and the popover closes

#### Scenario: Digit

- **WHEN** the popover lists four rows and the user presses 3
- **THEN** the tab of the third row becomes active and the popover closes

#### Scenario: Digit without a row

- **WHEN** the popover lists two rows and the user presses 5
- **THEN** the popover stays open, the active tab does not change, and nothing is sent to any session

#### Scenario: Arrows

- **WHEN** the popover lists three rows and the user presses Down Arrow three times and then Enter
- **THEN** the tab of the third row becomes active

#### Scenario: Escape

- **WHEN** the user presses Escape while the popover is open
- **THEN** the popover closes, the active tab does not change, and nothing is sent to any session

#### Scenario: Empty list

- **WHEN** the popover shows 「対応待ちのタブはありません」 and the user presses Enter or 1
- **THEN** the active tab does not change
