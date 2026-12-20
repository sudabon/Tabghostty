# Spec Delta

## ADDED Requirements

### Requirement: Record tab group definitions and membership

The version 2 restore snapshot SHALL store the ordered named group definitions, including empty ones, as an optional top-level `tab_groups` array of `id` and `name` pairs. Each recorded shell or agent entry belonging to a group SHALL carry that group's ID as `tab_group_id`. Ungrouped entries SHALL omit that field. With no groups the snapshot SHALL omit both additions. Group definitions SHALL NOT contain session IDs or records for hidden or recently closed tabs. Local collapse state SHALL stay outside the daemon snapshot.

The group definitions, entry order and memberships SHALL describe one consistent layout. Changes to the definitions or the membership of a recorded tab alone SHALL count as changes for "Snapshot follows live tabs", including the final comparison at graceful shutdown. Existing file permissions, atomic replacement, recording eligibility and retry behavior SHALL apply.

#### Scenario: Change membership without changing order

- **WHEN** a shell and an agent have the same working directory and memo and only the agent moves to an empty named group without changing the tab order
- **THEN** the next comparison saves the group ID on the agent entry alone

#### Scenario: Rename just before shutdown

- **WHEN** a user renames an empty group after the last periodic comparison and the daemon shuts down gracefully
- **THEN** the final version 2 snapshot contains its new name and original group ID without adding any tab entries

### Requirement: Restore tab groups by recorded identity

When the daemon restores a version 2 snapshot, it SHALL restore valid group definitions in saved order, including empty groups. It SHALL assign each successfully restored session the group from that same entry before initial client synchronization. Missing, malformed, ambiguous or unknown group references SHALL yield ungrouped tabs. Invalid group metadata alone SHALL NOT invalidate otherwise usable tab entries. Version 1 snapshots SHALL ignore all group fields.

Grouping SHALL NOT change eligibility, age and count limits, relative order, saved screen association, resume command selection or execution. Skipping or failing to create a tab SHALL NOT transfer its membership to another. With session restore disabled the daemon SHALL NOT recreate a saved layout or any tab on startup. The app SHALL apply its saved fold choices to surviving group IDs, including after the daemon generates new session IDs.

#### Scenario: Restore a partially eligible project

- **WHEN** two entries with matching directories have different groups and the first is skipped by a restore limit
- **THEN** the second, if restored, has its own recorded group and the first group may remain empty

#### Scenario: Restore under a new session ID

- **WHEN** an agent in a folded group and an ungrouped shell are restored under new session IDs
- **THEN** the first synchronized list contains both in their saved order and only the agent belongs to the folded group

#### Scenario: Older or damaged metadata

- **WHEN** a valid tab entry comes from a version 1 snapshot, an older version 2 snapshot without groups, or a version 2 snapshot with an invalid group catalog
- **THEN** that tab restores ungrouped with its existing restore behavior intact

#### Scenario: Restore disabled

- **WHEN** the daemon starts with `restore.enabled` false and a saved grouped layout
- **THEN** it restores no groups or tabs and normal client startup may create an ungrouped tab
