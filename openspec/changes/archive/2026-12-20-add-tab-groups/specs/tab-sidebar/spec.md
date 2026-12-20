# Spec Delta

## MODIFIED Requirements

### Requirement: Sidebar layout

The main window SHALL show a sidebar on the left listing sessions in the daemon's order, with no top tab bar. Only tab rows in collapsed groups SHALL be hidden from the list. The sidebar width SHALL start at `sidebar_width` (default 240 points). The user SHALL be able to drag the sidebar edge to resize it within 160–480 points. The new width SHALL be saved with `PATCH /api/config` when the drag ends. Below the list the sidebar SHALL show a "＋ 新規タブ" action and a "設定" action. The sidebar SHALL use the color tokens of the active color scheme (dark sidebar `#252526`, light `#f3f3f3`, active row dark `#2a2d2e`, light `#e4e6f1`).

When there are no groups, all sessions SHALL appear without section headers. When groups exist, each run of tabs with the same membership SHALL have a header with the group name or 「未分類」. Empty named groups and an empty 「未分類」 SHALL also have drop targets. Normally named groups appear in creation order followed by 「未分類」. If an external reorder or reopening at a former position splits a group, its runs SHALL share the same group identity and fold state, preserving the daemon's order. With all groups expanded, each listed session SHALL appear exactly once.

A named header SHALL expose its name and expanded state to accessibility tools. A collapsed group SHALL indicate whether it contains the active tab and whether it contains unread tabs. Headers SHALL NOT be selectable as terminals. Expanding a group SHALL restore its tab rows with their latest state and active highlight.

#### Scenario: Resize persists

- **WHEN** the user drags the sidebar edge to 300 points and releases
- **THEN** `PATCH /api/config` is sent with `sidebar_width: 300` and the browser client uses 300 the next time it loads its configuration

#### Scenario: Clamp

- **WHEN** the user drags the sidebar edge beyond 480 points
- **THEN** the sidebar stops at 480 points

#### Scenario: First group and empty targets

- **WHEN** two tabs exist and the user creates the first group
- **THEN** its empty header appears above 「未分類」 containing both tabs, and 「未分類」 remains a drop target after both tabs have moved out

#### Scenario: A hidden tab receives an unread mark

- **WHEN** a background tab in the active tab's collapsed group becomes unread
- **THEN** the header indicates both the active tab and unread work, and on expansion the active row is highlighted and the background row shows its unread dot

#### Scenario: A legacy reorder separates members

- **WHEN** a grouped client receives A, C, B with only A and B in group G
- **THEN** the expanded rows remain A, C, B and folding G from either occurrence hides A and B together
