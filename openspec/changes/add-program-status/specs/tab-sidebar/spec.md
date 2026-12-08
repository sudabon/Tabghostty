# Spec Delta

## MODIFIED Requirements

### Requirement: Agent state pill

The row SHALL show a pill when the session's `agent_state` is `idle`, `working`, `blocked`, `done`, or `error`, and SHALL show no pill when it is `none`, missing, or any other value. The pill's text SHALL be the lowercase agent state, with these exceptions:

- When the state is `blocked`, `agent_state_signal` is `program`, and `agent_state_detail` is `permission`, `question`, or `auth`, the text SHALL be `許可待ち`, `質問`, or `認証` respectively.
- When `agent_state_progress` is present and the state is `working` or `blocked`, the text SHALL be followed by a space and the percentage, for example `working 50%`.

`working` SHALL use the accent style with a rotating indicator, which SHALL be static when the system's Reduce Motion setting is on; `blocked` and `error` SHALL use the danger style; `done` SHALL use the accent style without the indicator; `idle` SHALL use the muted style. The pill's accessibility label SHALL name the agent (Claude Code, Codex, Generic TUI, or the agent id) and the pill's text. When `agent_state_message` is not empty, the pill's tooltip SHALL show that message; otherwise the tooltip SHALL show the accessibility label.

A `done` pill SHALL look exactly like an `idle` pill (muted style, text `idle`) after the user selects that tab while its state is `done`, or selects another tab while that tab is active and `done`, until the session's `agent_state` changes. The client SHALL NOT tell the daemon about this, and SHALL NOT change any record. Pill changes SHALL NOT reorder tabs.

#### Scenario: Claude Code waiting for approval

- **WHEN** an `agent_state` frame sets a session to `blocked` with agent `claude`
- **THEN** that row shows a danger-styled `blocked` pill whose accessibility label is `Claude Code blocked`

#### Scenario: Reported permission wait

- **WHEN** an `agent_state` frame sets a session to `blocked` with agent `claude`, `agent_state_signal` `program`, and `agent_state_detail` `permission`
- **THEN** that row shows a danger-styled `許可待ち` pill whose accessibility label is `Claude Code 許可待ち`

#### Scenario: Screen-detected detail is not reworded

- **WHEN** a session is `blocked` with `agent_state_signal` `screen` and `agent_state_detail` `pattern=approval line=3`
- **THEN** the pill's text is `blocked`

#### Scenario: Progress

- **WHEN** a session is `working` with `agent_state_progress` 50
- **THEN** the pill's text is `working 50%`

#### Scenario: Message tooltip

- **WHEN** a session is `working` with `agent_state_message` `Running tests`
- **THEN** the pill's tooltip is `Running tests`

#### Scenario: Done and error

- **WHEN** one session's `agent_state` is `done` and another's is `error`
- **THEN** the first row shows an accent-styled `done` pill without the rotating indicator, and the second shows a danger-styled `error` pill

#### Scenario: Selected done tab

- **WHEN** a background tab becomes `done` and the user selects it
- **THEN** its pill looks like an `idle` pill, stays that way after the user selects another tab, and shows `working` again when the session next reports `working`

#### Scenario: Done while active

- **WHEN** the active tab becomes `done`
- **THEN** its pill shows `done` until the user selects another tab, and then looks like an `idle` pill

#### Scenario: No agent

- **WHEN** a session's `agent_state` is `none`
- **THEN** its row shows no pill

#### Scenario: Unknown state

- **WHEN** a session's `agent_state` is a value the client does not know, such as `paused`
- **THEN** its row shows no pill
