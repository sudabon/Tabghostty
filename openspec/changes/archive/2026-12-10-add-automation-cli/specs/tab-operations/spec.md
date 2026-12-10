# Spec Delta

## ADDED Requirements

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
