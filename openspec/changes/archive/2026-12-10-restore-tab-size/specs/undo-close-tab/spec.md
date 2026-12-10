# Spec Delta

## ADDED Requirements

### Requirement: Reopened tabs keep their size

Reopening an entry of the recently closed list (see "Reopening from the recently closed list") SHALL create the new session's terminal at the size the closed tab had when it was closed, before the new session's shell starts, so a command run or typed into it sees that size from the start. When that size is not known, or either dimension is outside 1 to 10000, the new session SHALL be created at the default size of a new session, 120 columns and 40 rows. Reopening a hidden session during its grace period SHALL keep that session and its size as they are.

#### Scenario: Resume record runs at the closed tab's size

- **WHEN** a `claude` tab of 176 columns and 63 rows whose resume record is `claude --resume 0f1c…` is closed, its grace period passes, and the user reopens it
- **THEN** the new session's terminal is 176 columns and 63 rows from the moment its shell starts, and the `claude --resume` command runs at that size

#### Scenario: Plain shell tab

- **WHEN** a tab with no detected agent and a size of 150 columns and 50 rows is closed, its grace period passes, and the user reopens it
- **THEN** the new session's terminal is 150 columns and 50 rows

#### Scenario: Reopened during the grace period

- **WHEN** a tab of 176 columns and 63 rows is closed and reopened before its grace period passes
- **THEN** the same session comes back at 176 columns and 63 rows
