# Spec Delta

## ADDED Requirements

### Requirement: Started daemon has the default signal state

When the client starts the bundled daemon, the daemon process SHALL begin with no blocked signals and with every signal at its default disposition, regardless of the signal mask or signal dispositions of the thread or process that starts it. Programs running in sessions inherit the daemon's signal state through the session shell, so they SHALL receive window-size and job-control signals (including `SIGWINCH`, `SIGTSTP`, `SIGCONT`, `SIGTTIN`, and `SIGTTOU`) the same way they would in a shell that is not started through Tabghostty.

#### Scenario: Started from a context that blocks signals

- **WHEN** the client starts the daemon from a thread that blocks `SIGWINCH`
- **THEN** the started daemon process has an empty signal mask, and a `SIGWINCH` sent to it is delivered rather than left pending

#### Scenario: Full-screen program follows a window resize

- **WHEN** the client started the daemon, a full-screen program (such as Claude Code) is running in a session, and the user shrinks the window and then enlarges it back
- **THEN** the program receives `SIGWINCH` for each new grid size and redraws at that size, without the user pressing Ctrl+L

#### Scenario: Job control in a session

- **WHEN** the client started the daemon and the user presses Ctrl+Z while a foreground program such as `sleep 100` runs in a session
- **THEN** the program is stopped and the shell prompt returns, and `fg` resumes it
