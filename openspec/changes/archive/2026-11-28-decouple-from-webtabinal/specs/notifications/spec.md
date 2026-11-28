# Spec Delta

## MODIFIED Requirements

### Requirement: Delivery and activation

Notifications SHALL be delivered through the macOS user notification system, identify their session, and be presented as a banner and in Notification Center even when Tabghostty is frontmost. Clicking a notification SHALL bring Tabghostty to the front, show its window, and make that session the active tab if it still exists; if the click arrives before the session list is loaded, the selection SHALL be applied once it is.

#### Scenario: Click selects the tab

- **WHEN** the user clicks a notification for a background session
- **THEN** Tabghostty comes to the front with that session active

#### Scenario: Session gone

- **WHEN** the user clicks a notification for a session that has since been closed
- **THEN** Tabghostty comes to the front and the active tab does not change

#### Scenario: CLI turn notification

- **WHEN** an agent's stop hook runs `tabghostty-daemon notify --title "Claude Code" --body "Turn complete"` in a Tabghostty background tab (with `TABGHOSTTY_SESSION_ID` set)
- **THEN** a notification is shown in Tabghostty and clicking it selects that tab

#### Scenario: Hook isolation from webtabinal

- **WHEN** an agent's stop hook runs `tabghostty-daemon notify` outside a Tabghostty session (for example, inside a webtabinal session where `TABGHOSTTY_SESSION_ID` is unset)
- **THEN** the command exits with status 0 without sending a notification to Tabghostty
