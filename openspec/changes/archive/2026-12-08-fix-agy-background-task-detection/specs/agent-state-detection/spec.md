# Spec Delta

## MODIFIED Requirements

### Requirement: Antigravity CLI background tasks keep the session working

While the bottom 30 rows of an `agy` session's active screen contain a background-task status line or a running task-details status line, the daemon SHALL report the session as `working`, even when the session produces no output. A background-task status line is a row consisting of an optional selection marker `>`, a bullet `●`, a start time in brackets as `[HH:MM:SS]`, the task's command, and the word `running` at the end of the row. A running task-details status line is a row consisting of the label `Status:`, a bullet `●`, and the word `running` at the end of the row, as shown when the user opens a task's details. When no such row remains, or the row no longer ends with `running`, the session SHALL return to `idle` once it has been quiet for the quiescence period (1.5 s by default). When `state.enabled` and `state.notify_on_idle` are both enabled (`state.notify_on_idle` defaults to `false`), the daemon SHALL then send its `Ready for input` `notify` frame; when `state.notify_on_idle` is `false`, no `Ready for input` `notify` frame is sent. The same text in the session of any other agent SHALL NOT change that session's state.

#### Scenario: Waiting for a background command

- **WHEN** an `agy` session shows `● [22:37:41] make daemon-test running` below its input box and produces no output for 10 s
- **THEN** its `agent_state` stays `working` and no `Ready for input` `notify` frame is sent

#### Scenario: Background task row is selected

- **WHEN** an `agy` session shows `> ● [10:51:34] go test ./internal/... running` below its input box and produces no output for 10 s
- **THEN** its `agent_state` stays `working`

#### Scenario: Task details are open

- **WHEN** an `agy` session shows the details of a running task, including the row `Status:  ● running`, and produces no output for 10 s
- **THEN** its `agent_state` stays `working`, even when blank rows below the agent's status bar push that row above the bottom 15 rows

#### Scenario: Background command finishes

- **WHEN** that row disappears or no longer ends with `running`, and the session then stays quiet for 1.5 s
- **THEN** its `agent_state` becomes `idle`, and if `state.enabled` and `state.notify_on_idle` are both `true`, one `Ready for input` `notify` frame is sent (with the default `state.notify_on_idle: false`, no `Ready for input` `notify` frame is sent)

#### Scenario: Other agents are unaffected

- **WHEN** a `generic` session shows `● [22:37:41] make test running`, `> ● [10:51:34] make test running`, or `Status:  ● running` and stays quiet for 1.5 s
- **THEN** its `agent_state` becomes `idle`
