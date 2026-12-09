# Spec Delta

## ADDED Requirements

### Requirement: Recording resume commands

When the daemon records a tab as an agent entry (see "Recording agent tabs") and the tab's session holds a resume record (see `agent-resume` "Session resume record"), the entry SHALL also carry the record's `argv` as `argv` and the record's source as `resume_source`. The entry's `cwd` SHALL remain the tab's working directory. An entry for a tab that holds no resume record SHALL carry neither key. Holding a resume record SHALL NOT make a tab recorded as an agent entry, and only agent entries SHALL carry `argv` and `resume_source`. A change in a recorded tab's resume record, including its removal, SHALL count as a difference for "Snapshot follows live tabs". Because the final comparison at a graceful shutdown happens while the sessions are still alive, the snapshot written at shutdown SHALL carry the resume records held at that moment.

#### Scenario: Record written to the snapshot

- **WHEN** a `claude` tab at `/Users/me/proj` holds the hook record `claude --resume 0f1c2d3e-0000-4000-8000-000000000001` and the daemon records
- **THEN** its entry has `cwd: "/Users/me/proj"`, `argv: ["claude", "--resume", "0f1c2d3e-0000-4000-8000-000000000001"]`, and `resume_source: "hook:claude"`

#### Scenario: Conversation changes

- **WHEN** the tab's record changes to conversation ID `9e8d7c6b-0000-4000-8000-000000000003` after `/clear`
- **THEN** the next comparison rewrites the snapshot, and the entry's `argv` carries `9e8d7c6b-0000-4000-8000-000000000003`

#### Scenario: Record removed

- **WHEN** a recorded tab's resume record is removed while its agent is still detected
- **THEN** the next comparison rewrites the snapshot, and the entry has no `argv` and no `resume_source`

#### Scenario: Shutdown keeps the record

- **WHEN** a `claude` tab holds a hook record and the daemon is stopped gracefully before the next periodic comparison
- **THEN** the `restore.json` written at shutdown has that tab's entry with the record's `argv`

#### Scenario: Tab that is not an agent tab

- **WHEN** a tab with no detected agent holds an OSC 7577 record `pi --session 6a7b8c9d-0000-4000-8000-000000000002`
- **THEN** the snapshot has no `agent` entry for that tab, and no entry in the snapshot carries that `argv`

### Requirement: Restoring entries from recorded argv

The trust check named in "Recorded argv requires a trust check" SHALL be the trust rules of `agent-resume` ("Resume trust rules" and "User resume trust configuration"), using the configuration at the time of the restore and the entry's `cwd` as the directory the command resumes in. For an agent entry that has `argv`, the daemon SHALL first skip the entry, with the same reasons as "Restoring agent entries", when its agent's resume command does not resolve, when its working directory no longer exists, when it is older than `restore.max_age_hours`, or when `restore.max_sessions` has been reached. Otherwise, when `argv` passes the trust check, the daemon SHALL create a tab at the entry's working directory with the entry's memo and SHALL type the recorded command into it (see "Typing a recorded argv"). When `argv` does not pass the trust check, the daemon SHALL log the reason and SHALL restore the entry with its agent's resolved resume command as described in "Restoring agent entries". Entries restored from `argv` SHALL count toward `restore.max_sessions` together with the other agent entries. The restore log for an entry restored from `argv` SHALL name the agent, the directory, and that the recorded command was used, and SHALL NOT contain the `argv` elements.

#### Scenario: Trusted argv is used

- **WHEN** the snapshot has a `claude` entry at an existing directory with `argv: ["claude", "--resume", "0f1c2d3e-0000-4000-8000-000000000001"]`
- **THEN** the restored tab runs `claude --resume 0f1c2d3e-0000-4000-8000-000000000001` instead of `claude --continue`

#### Scenario: No longer trusted

- **WHEN** the same entry is restored after the user added `claude` to `restore.trust_disabled`
- **THEN** the log says the recorded command is not trusted, and the restored tab runs `claude --continue`

#### Scenario: Agent disabled by configuration

- **WHEN** an entry has a trusted `argv` and `restore.commands` maps its agent to an empty string
- **THEN** the entry is skipped with a log saying its resume command is disabled

#### Scenario: Snapshot without argv

- **WHEN** the snapshot is a `version: 1` file with a `claude` entry
- **THEN** the restored tab runs `claude --continue`

#### Scenario: Restore log hides argv

- **WHEN** an entry is restored from `argv`
- **THEN** the restore log names the agent and directory and does not contain `0f1c2d3e-0000-4000-8000-000000000001`

### Requirement: Typing a recorded argv

When the daemon types a recorded `argv` into a restored tab, it SHALL enclose each element in single quotes, writing each `'` inside an element as `'\''`, and SHALL join the quoted elements with single spaces. A POSIX shell that reads the typed line SHALL see exactly the recorded elements as its arguments, one argument per element. A newline SHALL follow the line only when the entry runs (see "Entries with the same recorded argv run once").

#### Scenario: Round trip

- **WHEN** a recorded `argv` holds the elements `a b`, `it's`, `日本語`, and an empty string, and the typed line is passed to `sh -c 'printf "%s\n" "$@"' _`
- **THEN** the output is the four elements, one per line, unchanged

#### Scenario: Typed form

- **WHEN** the recorded `argv` is `["claude", "--resume", "0f1c2d3e-0000-4000-8000-000000000001"]` and the entry runs
- **THEN** the tab receives `'claude' '--resume' '0f1c2d3e-0000-4000-8000-000000000001'` followed by a newline

### Requirement: Entries with the same recorded argv run once

Among the entries restored from `argv`, an entry SHALL run its command unless an earlier entry by `order` that was also restored from `argv` has an identical `argv` (the same elements in the same order), whatever their working directories. A later entry with an identical `argv` SHALL receive the typed line without a newline, so it does not run until the user presses Enter. Entries restored from `argv` SHALL NOT take part in "Same agent in the same directory runs once", which keeps applying to the entries restored with the resolved resume command, including entries whose `argv` did not pass the trust check.

#### Scenario: Two Claude Code tabs in one directory

- **WHEN** two `claude` entries share the working directory `/Users/me/proj` with `argv` `claude --resume 0f1c2d3e-0000-4000-8000-000000000001` and `claude --resume 9e8d7c6b-0000-4000-8000-000000000003`
- **THEN** both tabs run their own `claude --resume` command

#### Scenario: Identical argv

- **WHEN** two entries have the identical `argv` `claude --resume 0f1c2d3e-0000-4000-8000-000000000001`
- **THEN** the first tab runs it, and the second shows it on its input line without running it

#### Scenario: Recorded and resolved commands in one directory

- **WHEN** a `claude` entry with a trusted `argv` and a `claude` entry without `argv` share a working directory
- **THEN** the first tab runs its `claude --resume` command and the second runs `claude --continue`

#### Scenario: Untrusted argv joins the directory rule

- **WHEN** two `claude` entries share a working directory, the first has no `argv`, and the second has an `argv` that does not pass the trust check
- **THEN** the first tab runs `claude --continue`, and the second shows `claude --continue` on its input line without running it
