# Spec Delta

## MODIFIED Requirements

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
