# agent-state-detection Specification

## Purpose
Defines how the daemon recognizes which coding agent runs in a session and decides that session's agent state (`idle`, `working`, or `blocked`) from the agent's screen and output, starting with the Antigravity CLI (`agy`).

## Requirements

### Requirement: Antigravity CLI recognition

The daemon SHALL identify a session as the agent `agy` (display name `Antigravity`) when the session's foreground process, or one of its ancestors, is an executable named `agy`, or when the session's command line starts with `agy` or a path ending in `/agy` followed by whitespace or the end of the line, unless a local manifest matches at the same precedence rank. When a local manifest (even with a different manifest id such as `antigravity`) matches at the same rank as the bundled `agy` manifest, the local manifest SHALL take precedence over the bundled manifest. Such a session SHALL NOT be identified as `generic`. The `agent_state` frames for a session matched by the bundled `agy` manifest SHALL carry the agent id `agy`, and the daemon's screen-sourced `notify` frames for it SHALL use the title `Antigravity`.

#### Scenario: Launched from the shell

- **WHEN** the user runs `agy` in a session
- **THEN** the session's `agent_state` frames carry the agent `agy`, not `generic`

#### Scenario: Launched by path

- **WHEN** the session's command is `/Users/someone/.local/bin/agy --resume`
- **THEN** the session is identified as `agy`

#### Scenario: Similar name

- **WHEN** the session's command is `agyx` or `magy`
- **THEN** the session is not identified as `agy`

#### Scenario: Path appears as an argument

- **WHEN** the session's command is `vim /opt/tools/bin/agy` with foreground process `vim`
- **THEN** the session is not identified as `agy` and falls back to `generic`

#### Scenario: Local manifest takes precedence over bundled agy

- **WHEN** a local manifest with id `antigravity` matches executable `agy` and the user runs `agy`
- **THEN** the session is identified as `antigravity`, not `agy`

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

### Requirement: Antigravity CLI turn states without background tasks

Apart from background tasks, an `agy` session SHALL be reported as `working` while it produces at least 32 bytes of output within 1 s, and as `idle` after it has been quiet for the quiescence period. The daemon SHALL NOT report an `agy` session as `blocked`.

#### Scenario: Streaming a response

- **WHEN** an `agy` session keeps printing a response without a background-task row
- **THEN** its `agent_state` is `working`

#### Scenario: Turn ends

- **WHEN** the response ends, no background-task row is shown, and the session stays quiet for 1.5 s
- **THEN** its `agent_state` becomes `idle`

### Requirement: Program status takes precedence over screen inference

While a session has a program status (program-status「Session program status aggregate」), the daemon SHALL set the session's `agent_state` to that status's state, its `agent_state_signal` to `program`, and its `agent_state_detail` to the status's `kind` when the state is `blocked` and a kind was reported, with no detail otherwise. Meanwhile, screen patterns, output activity, quiescence, and OSC 9/99/777 notifications SHALL NOT change the session's agent state. This SHALL also apply when no manifest identifies the session's agent; the `agent` in the session's `agent_state` frames SHALL then be, in order, the agent identified by a manifest, the status's `app`, or `program`. The daemon SHALL apply a report to the agent state as soon as it reads the report, without waiting for the debounce or quiescence period. Sessions that never report SHALL be judged exactly as before.

#### Scenario: Pause for thinking

- **WHEN** a Claude Code session reports `state=working` and then prints nothing for 10 s
- **THEN** its `agent_state` stays `working` with `agent_state_signal` `program`, and no `Ready for input` `notify` frame is sent

#### Scenario: Screen pattern is ignored

- **WHEN** a Claude Code session has reported `state=working` and its screen shows text that matches the manifest's `blocked` pattern
- **THEN** its `agent_state` stays `working`

#### Scenario: Kind of wait

- **WHEN** a session reports `state=blocked:kind=permission`
- **THEN** its `agent_state` is `blocked`, `agent_state_signal` is `program`, and `agent_state_detail` is `permission`

#### Scenario: Program without a manifest

- **WHEN** a session running `./deploy.sh`, which no manifest identifies, reports `state=working:app=terraform`
- **THEN** its `agent_state` frame has `agent` `terraform` and `agent_state` `working`, instead of `none`

#### Scenario: Program without a manifest or app

- **WHEN** a session that no manifest identifies reports `state=working` without `app`
- **THEN** its `agent_state` frame has `agent` `program`

#### Scenario: Agent that does not report

- **WHEN** a cursor-agent session never prints a program status report
- **THEN** its agent state, signal, and detail are decided by screen inference exactly as before, and the recorded fixture tests give the same results

### Requirement: Done and error states

The `agent_state` of a session SHALL be `done` or `error` only while its program status has that state. Screen inference SHALL NOT produce `done` or `error`. `agent_state_since` SHALL change only when the session's `agent_state` or `agent` changes.

#### Scenario: Reported completion

- **WHEN** a session reports `state=done`
- **THEN** its `agent_state` frame has `agent_state` `done` and `agent_state_signal` `program`

#### Scenario: Screen inference never says done

- **WHEN** a Codex session that does not report finishes a turn and stays quiet for 1.5 s
- **THEN** its `agent_state` becomes `idle`, not `done`

### Requirement: Screen inference resumes without program status

When a session's program status goes away, because its last record that is not seen is removed or seen, or program status is turned off, the daemon SHALL decide the session's agent state from screen inference again at once, as if the session had never reported. When no manifest identifies the session's agent at that moment, its `agent_state` SHALL become `none`.

#### Scenario: Cleared while the agent runs

- **WHEN** a Claude Code session that reported `state=working` reports `state=clear` and its screen then stays quiet for 1.5 s
- **THEN** its `agent_state_signal` is no longer `program` and its `agent_state` is decided from its screen as before (for example `idle`)

#### Scenario: Script finished at the prompt

- **WHEN** a session that no manifest identifies reported `state=working:app=terraform`, and the script exits and the shell prints its prompt with OSC 133 `A`
- **THEN** the session's `agent_state` becomes `none`

### Requirement: Program status changes refresh the agent state

While a session's agent state comes from program status, the daemon SHALL send an `agent_state` frame whenever the status's state, kind, progress, message, or the resulting `agent` changes, even when the state itself stays the same. A frame sent only because the kind, progress, or message changed SHALL keep the previous `agent_state_since`.

#### Scenario: Progress moves

- **WHEN** a session reports `state=working:progress=10` and then `state=working:progress=50`
- **THEN** a second `agent_state` frame is sent with `agent_state_progress` 50 and the same `agent_state_since` as the first

#### Scenario: Same report again

- **WHEN** a session sends the same report twice
- **THEN** only one `agent_state` frame is sent for them
