# tab-groups Specification

## Purpose
Lets users organize terminal tabs by project in named, collapsible sidebar groups and keep their work running while moving tabs between groups.

## Requirements

### Requirement: Named tab groups

The sidebar SHALL offer 「新規グループ」 and each named group's header SHALL offer 「名前を変更」 and 「グループを解除」. Creating a group SHALL append an empty, expanded group to the named groups. A group SHALL have a stable ID independent of its name. Each listed tab SHALL belong to at most one named group. All other tabs SHALL be 「未分類」. Groups SHALL have one level. Empty groups SHALL remain available until dissolved.

Creation and rename SHALL accept a single line of 1 to 30 Unicode code points after trimming surrounding whitespace. A blank name, a control character in the trimmed name, or the reserved label 「未分類」 SHALL be rejected. Cancelling or submitting an invalid name SHALL leave the layout unchanged. Renaming SHALL preserve membership, position and collapse state. Dissolving a group SHALL move its members to the end of 「未分類」 in their prior relative order and remove only that group. No group operation SHALL close, restart or create a terminal.

#### Scenario: Create and rename

- **WHEN** a user creates 「  API  」 and renames it to 「バックエンド」 after adding a tab
- **THEN** the same group has the trimmed name 「API」 before the rename and 「バックエンド」 afterwards, with the same tab still in it

#### Scenario: Reject an invalid name

- **WHEN** the user submits only spaces or a 31-code-point name for a group
- **THEN** the editor shows the validation error and no change is sent

#### Scenario: Dissolve a project while a command runs

- **WHEN** the user dissolves a collapsed group holding A and B while A is running and C is ungrouped
- **THEN** the ungrouped order is C, A, B, A continues running with its original session ID, and the active tab is unchanged

### Requirement: Folding groups and finding tabs

The user SHALL be able to collapse and expand each named group independently. The app SHALL remember the choice per group ID locally across launches. Folding SHALL change only sidebar visibility. It SHALL preserve the active terminal, input focus, session attachments, unread marks, Dock badge, and eligibility and order for the attention switcher, Dock menu and notifications. Restoring a selection on initial sync or refreshing session state SHALL NOT undo a saved collapse.

Command-1 through Command-9 and next/previous navigation SHALL count the complete daemon list, including folded tabs and excluding headers. Explicitly selecting a folded tab through navigation, attention, Dock, notification, reopen or an accepted activation request SHALL expand its group and reveal the row when the sidebar is visible. Other groups and the visibility of the whole sidebar SHALL be unchanged. Existing focus, foreground and unread rules SHALL still apply.

#### Scenario: Fold the active group

- **WHEN** the active tab runs a shell in group A and the user folds A
- **THEN** the shell stays visible in the terminal area and receives the next keystroke, and A stays folded when output arrives

#### Scenario: Select by number

- **WHEN** the daemon order is A, B, C with A and B folded together, C active and B unread, and the user presses Command-2
- **THEN** B becomes active, its group expands, its unread mark clears and the terminal receives focus

#### Scenario: Jump to waiting work

- **WHEN** a background tab in a folded group is blocked and the user chooses it from 「対応待ちのタブ」 or the Dock menu
- **THEN** its group expands and the same session becomes active without expanding any other group

#### Scenario: Local state survives relaunch

- **WHEN** the user folds A, leaves B expanded, hides the sidebar and relaunches against the same daemon
- **THEN** the sidebar is visible, A remains folded and B expanded, including when the first active session belongs to A

### Requirement: Membership when tabs change

New tabs, including Command-N and tabs created by automation, and duplicates SHALL start ungrouped. Restarting an exited tab SHALL transfer its membership to the replacement. Closing the final member SHALL leave an empty group. An unrelated session SHALL NOT inherit membership by matching a memo, path, name or list position.

#### Scenario: New tab and duplicate

- **WHEN** the user duplicates a grouped tab and then presses Command-N
- **THEN** both new sessions are ungrouped and the original session retains its group

#### Scenario: Restart an exited member

- **WHEN** an exited grouped tab is restarted successfully
- **THEN** the new session occupies the old tab's place in that group

### Requirement: Tab groups capability and synchronization

A supporting daemon SHALL announce `tab_groups` in both `hello.caps` and `GET /api/capabilities`. Its initial and subsequent `sessions` frames SHALL include the complete existing `list` and a matching `tab_groups` object containing an opaque `revision` and an ordered `groups` array. Each group SHALL contain a unique stable UUID `id`, a `name` and a `members` array of session IDs in list order. Membership SHALL refer only to listed sessions. The revision SHALL change whenever listed IDs, order, groups or membership change. A client SHALL apply a list and its layout together.

Without the capability or with missing or invalid group metadata, the client SHALL still display the usable session list flat, without sending group updates or erasing stored collapse choices. Legacy `PUT /api/sessions/order` requests SHALL continue to set the requested full order and preserve membership. A layout-only change SHALL NOT emit session creation or closure events.

#### Scenario: Empty catalog on first connection

- **WHEN** the client connects to a supporting daemon with three tabs and no groups
- **THEN** the initial list has three sessions and the layout has a revision and an empty groups array, so the first group can be created

#### Scenario: Reconnect to an older daemon

- **WHEN** the app reconnects to a daemon without `tab_groups`
- **THEN** it ignores prior group metadata, shows all listed tabs in daemon order, and uses the existing reorder request

#### Scenario: Old client reorders sessions

- **WHEN** an older client sends the order A, C, B with A and B in one group and C in another
- **THEN** all clients receive A, C, B and both memberships are intact

### Requirement: Atomic layout updates

The daemon SHALL accept an authenticated `PUT /api/tab-groups` with the base `revision`, the complete ordered `ids` of listed sessions, and the proposed `groups` in the synchronization format. A valid update SHALL commit order, names and membership together, return `204` and broadcast the resulting `sessions` even when only a name or an empty group changed. A stale revision SHALL return `409`. Invalid names, duplicate group IDs, incomplete or duplicate session IDs, references to unknown or closed sessions, or conflicting memberships SHALL return `400` for the current revision. A rejected request SHALL leave the layout unchanged.

The app SHALL display committed changes from the authoritative broadcast. On failure it SHALL report the failure and use the latest confirmed layout without silently overwriting another change. A change affecting membership alone SHALL be saved even if the full tab order is unchanged.

#### Scenario: Concurrent changes

- **WHEN** two clients start with the same revision, one renames a group and the other submits a move against the prior revision
- **THEN** the rename remains, the move receives `409` and the second client can retry from the current layout

#### Scenario: Invalid membership

- **WHEN** a request lists a session in two groups or includes a session hidden by undo-close
- **THEN** it receives `400` and neither the order nor any group changes

#### Scenario: Name change reaches peers

- **WHEN** one client renames an empty group
- **THEN** another connected client receives the new name without any change to the session list or its own fold choices
