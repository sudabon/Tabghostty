# Spec Delta

## ADDED Requirements

### Requirement: Reopened tabs retain group membership

The daemon SHALL remember a closed tab's group ID alongside its former position during the grace period and in the in-memory recently closed list. Reopening SHALL use the existing position rule and rejoin that group if it still exists. If the group has been dissolved, or the tab was ungrouped, the tab SHALL reopen ungrouped. Recreating a group with the same name SHALL NOT reassign the tab. A hidden or recently closed tab SHALL NOT appear in the live group membership or the restore file.

#### Scenario: Reopen in the grace period

- **WHEN** the user closes the only tab of a group, renames the empty group and reopens the tab within the grace period
- **THEN** the same session and running processes return in the renamed group

#### Scenario: Reopen after the grace period

- **WHEN** a grouped tab is reopened from the recently closed list after its grace period
- **THEN** the new session rejoins the original group if it still exists and follows the existing recently closed command rules

#### Scenario: Group no longer exists

- **WHEN** a user closes a tab, dissolves its group, creates a group with the same name and reopens the tab
- **THEN** the tab reopens under 「未分類」
