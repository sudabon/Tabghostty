# Spec Delta

## ADDED Requirements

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
