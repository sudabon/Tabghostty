# session-restore Specification

## Purpose
The bundled daemon records the tabs that are open while it runs and, on its next start, brings them back. This capability covers the on-disk restore snapshot (`restore.json`), what is recorded and when, and how a recorded entry is turned into a restored tab.

## Requirements

### Requirement: Snapshot file storage

The daemon SHALL keep the restore snapshot in `restore.json` in its support directory (`~/Library/Application Support/Tabghostty`), creating the directory when it is missing. The file SHALL be readable and writable by its owner only (mode `0600`), because entries can hold an agent's command-line flags in plain text. Every write SHALL replace the file atomically: a reader SHALL see either the whole previous snapshot or the whole new one, never a partial file, and a write SHALL leave no temporary files behind in the directory.

#### Scenario: Owner-only permissions

- **WHEN** the daemon writes `restore.json`
- **THEN** the file's permissions are `0600`

#### Scenario: Concurrent reader

- **WHEN** the snapshot is read while the daemon is replacing it
- **THEN** the read returns either the complete previous snapshot or the complete new one

#### Scenario: Missing support directory

- **WHEN** the daemon writes the snapshot and its support directory does not exist
- **THEN** the directory is created, `restore.json` is written, and no temporary file remains next to it

### Requirement: Snapshot format version

The snapshot SHALL be a JSON object with `version`, `updated_at`, and `sessions` (the list of entries). The daemon SHALL always write `version: 2`. When reading, the daemon SHALL accept version `1` and version `2`. Each entry of a version `1` snapshot SHALL be read as kind `agent` with no `argv`, no `resume_source`, and `notifications_muted` false, whatever the file contains for those keys. A snapshot whose version is anything else (including a missing version), a missing file, an unreadable file, and unparsable JSON SHALL each be treated as an empty snapshot: the daemon SHALL log the reason and SHALL continue starting up.

#### Scenario: Written as version 2

- **WHEN** the daemon writes the snapshot
- **THEN** the file's `version` is `2`

#### Scenario: First start after an update reads version 1

- **WHEN** `restore.json` was written by an earlier daemon with `version: 1` and one entry for `claude` at an existing directory `/Users/me/proj`, recorded within `restore.max_age_hours`, and the updated daemon starts with restore enabled and no sessions
- **THEN** a tab is created at `/Users/me/proj` and `claude --continue` is run in it, and the next time the daemon writes the snapshot it writes `version: 2`

#### Scenario: Version 1 entries are agent entries

- **WHEN** a `version: 1` snapshot's entry contains an `argv` or a `kind` key
- **THEN** the entry is read as kind `agent` with no `argv`, and that `argv` is never typed into a tab

#### Scenario: Unknown version

- **WHEN** `restore.json` has `version: 3`, or has no `version`
- **THEN** the daemon logs that the snapshot's version is not supported, restores no tabs from it, and starts normally

#### Scenario: Unusable file

- **WHEN** `restore.json` is missing, or contains truncated or invalid JSON
- **THEN** the daemon logs the reason, restores no tabs, and starts normally

### Requirement: Snapshot entry fields

Each entry SHALL carry `order` (the tab's position), `cwd` (the tab's working directory), `memo` (the tab's memo), `agent` (the detected agent ID), and `seen_at` (the time of the recording that wrote the entry). An entry MAY also carry the following optional fields, each of which SHALL be omitted from the file when it is empty or false:

- `kind`: the kind of tab the entry describes. `agent` is a coding-agent tab. An entry without `kind` SHALL be read as kind `agent`.
- `argv`: a resume command recorded as an argument list.
- `resume_source`: where `argv` was obtained.
- `notifications_muted`: whether the tab's notifications were muted.

Writing a snapshot and reading it back SHALL return every field of every entry unchanged.

#### Scenario: Round trip

- **WHEN** the daemon writes an entry with `order`, `cwd`, `memo`, `agent`, `seen_at`, `kind: "agent"`, `argv: ["claude", "--resume", "0f1c"]`, `resume_source`, and `notifications_muted: true`, then reads the snapshot
- **THEN** the entry read back has the same values for all nine fields

#### Scenario: Optional fields left out

- **WHEN** the daemon writes an entry with no `argv`, no `resume_source`, and `notifications_muted` false
- **THEN** the entry in the file has no `argv`, `resume_source`, or `notifications_muted` key

#### Scenario: Entry without kind

- **WHEN** a `version: 2` snapshot contains an entry with no `kind`
- **THEN** the entry is read as kind `agent`

### Requirement: Recording agent tabs

The daemon SHALL record, as an entry of kind `agent`, each live tab that has a detected agent whose resume command resolves (see "Resume command resolution") and a non-empty working directory. The entry SHALL carry the tab's order, working directory, memo, and agent ID, and the time of the recording as `seen_at`. A tab with an empty working directory SHALL NOT be recorded.

#### Scenario: Agent tabs recorded

- **WHEN** a `claude` tab at `/a` with memo `one` and a `codex` tab at `/d` are open and the daemon records
- **THEN** the snapshot has an entry of kind `agent` for each, carrying that tab's order, directory, memo, and agent

#### Scenario: Agent without a resume command

- **WHEN** a tab's detected agent is `generic`, which has no resume command, or is an agent whose resume command `restore.commands` sets to an empty string
- **THEN** the snapshot has no `agent` entry for that tab

#### Scenario: No working directory

- **WHEN** a `claude` tab has an empty working directory
- **THEN** the snapshot has no entry for that tab

### Requirement: Snapshot follows live tabs

While running, the daemon SHALL compare the entries it would record against the entries it last wrote every 5 seconds, and SHALL write the snapshot only when they differ, ignoring `seen_at`. The first comparison after the daemon starts SHALL always write, so a snapshot left by the previous run that no longer matches the live tabs is replaced, even by an empty one. When the daemon shuts down gracefully, it SHALL make one final comparison while its sessions are still alive. A failed write SHALL be logged and retried at the next comparison.

#### Scenario: Nothing changed

- **WHEN** the recorded tabs are unchanged between two comparisons
- **THEN** the daemon does not rewrite `restore.json`

#### Scenario: Last tab closed

- **WHEN** the only open tab, a recorded `claude` tab, is closed
- **THEN** at the next comparison the snapshot is rewritten with no entries

#### Scenario: Change just before shutdown

- **WHEN** a recordable tab appears and the daemon is stopped gracefully before the next periodic comparison
- **THEN** the snapshot written at shutdown includes that tab

### Requirement: Restore on daemon start

When the daemon starts with `restore.enabled` true and no existing sessions, it SHALL read the snapshot and recreate the restorable entries as tabs before it starts accepting client connections. When any session already exists, the daemon SHALL log that restore was skipped and SHALL create no tabs. When `restore.enabled` is false, the daemon SHALL create no tabs. Reading the snapshot SHALL NOT remove or rewrite it. A tab that fails to be created SHALL be logged and SHALL NOT stop the remaining entries from being restored.

#### Scenario: Restore before clients attach

- **WHEN** the daemon starts with restore enabled, no sessions, and a snapshot with two restorable entries
- **THEN** both tabs exist by the time the first client connects

#### Scenario: Sessions already exist

- **WHEN** the daemon starts and a session already exists
- **THEN** no tab is created from the snapshot and the log says restore was skipped because sessions exist

#### Scenario: Restore disabled

- **WHEN** the daemon starts with `restore.enabled: false`
- **THEN** no tab is created from the snapshot, and the restore pass leaves `restore.json` as it was

#### Scenario: One tab fails to start

- **WHEN** creating the tab for the first of two restorable entries fails
- **THEN** the failure is logged and the second tab is still created

### Requirement: Resume command resolution

The daemon SHALL resolve an agent's resume command from the built-in table (`claude` → `claude --continue`, `codex` → `codex resume --last`, `cursor-agent` → `cursor-agent resume`) and `restore.commands`. A `restore.commands` entry SHALL take precedence over the built-in command, and MAY name an agent that has no built-in command. A `restore.commands` entry that is empty or whitespace-only SHALL disable restore for that agent. A command containing a line break or longer than 512 characters SHALL NOT resolve. An agent with neither a built-in command nor a `restore.commands` entry SHALL NOT resolve. Agent detection manifests SHALL NOT supply resume commands.

#### Scenario: Override wins

- **WHEN** `restore.commands` maps `claude` to `claude --continue --model opus`
- **THEN** a restored `claude` tab runs `claude --continue --model opus`

#### Scenario: Agent disabled by configuration

- **WHEN** `restore.commands` maps `codex` to an empty string
- **THEN** `codex` does not resolve, and a `codex` entry is skipped with a log saying its resume command is disabled

#### Scenario: Unmapped agent

- **WHEN** an entry's agent is `generic` and `restore.commands` has no entry for it
- **THEN** the entry is skipped with a log saying the agent has no resume command

### Requirement: Restoring agent entries

The daemon SHALL consider entries in ascending `order`. For each entry of kind `agent` that is not restored from its `argv` (see "Recorded argv requires a trust check"), the daemon SHALL create a tab at the entry's working directory with the entry's memo and SHALL type the agent's resolved resume command into it. The daemon SHALL skip such an entry, logging the reason, when its agent's resume command does not resolve, when its working directory no longer exists, when `restore.max_age_hours` is greater than zero and the entry's `seen_at` is older than that many hours, or when the number of agent entries already restored in this pass has reached `restore.max_sessions`. Skipped entries SHALL NOT count toward `restore.max_sessions`.

#### Scenario: Recorded order and memo

- **WHEN** the snapshot has a `codex` entry with `order: 1` before a `claude` entry with `order: 0` and memo `レビュー`
- **THEN** the `claude` tab is created first with memo `レビュー` and runs `claude --continue`, then the `codex` tab runs `codex resume --last`

#### Scenario: Directory gone

- **WHEN** an agent entry's working directory no longer exists
- **THEN** the entry is skipped and the log names the directory

#### Scenario: Entry too old

- **WHEN** `restore.max_age_hours` is 72 and an agent entry's `seen_at` is 80 hours ago
- **THEN** the entry is skipped with a log saying it is older than the limit

#### Scenario: Age check disabled

- **WHEN** `restore.max_age_hours` is 0 and an agent entry's `seen_at` is a year ago
- **THEN** the entry is restored

#### Scenario: Session cap

- **WHEN** `restore.max_sessions` is 2 and the snapshot has three restorable agent entries
- **THEN** the first two by `order` are restored and the third is skipped with a log saying the limit was reached

### Requirement: Same agent in the same directory runs once

Among agent entries restored with the resolved resume command, only the first entry, by `order`, for each pair of agent ID and working directory SHALL run the command. Every later entry for the same pair SHALL receive the same command on its input line without a newline, so it is not run until the user presses Enter, because the resolved commands resume the most recent conversation in the directory and running two of them would open the same conversation twice. Entries that differ in agent or in working directory SHALL each run their command.

#### Scenario: Two claude tabs in one directory

- **WHEN** two `claude` entries share the working directory `/Users/me/proj`
- **THEN** the first tab runs `claude --continue`, and the second shows `claude --continue` on its input line without running it

#### Scenario: Different agents in one directory

- **WHEN** a `claude` entry and a `codex` entry share a working directory
- **THEN** both tabs run their commands

### Requirement: Recorded argv requires a trust check

The daemon SHALL NOT type an entry's `argv` into a restored tab unless an explicit trust check for recorded resume commands accepts that `argv`. An agent entry whose `argv` is absent, or is not accepted by such a check, SHALL be restored as described in "Restoring agent entries" with its agent's resolved resume command.

#### Scenario: Untrusted argv falls back

- **WHEN** a `version: 2` snapshot has a `claude` entry with `argv: ["claude", "--resume", "0f1c"]` and no trust check accepts it
- **THEN** the restored tab runs `claude --continue` and the recorded `argv` is not typed into it

### Requirement: Entries of an unrestorable kind are skipped

The daemon SHALL skip, logging the entry's kind as the reason, every entry whose `kind` names a kind of tab that this capability does not define how to restore, and SHALL restore the other entries as usual.

#### Scenario: Unknown kind

- **WHEN** the snapshot has an entry with `kind: "pane"` followed by a restorable `claude` entry
- **THEN** the `pane` entry is skipped with a log naming its kind, and the `claude` tab is restored

### Requirement: Recording shell tabs

The daemon SHALL record, as an entry of kind `shell`, each live tab with a non-empty working directory that is not recorded as an `agent` entry (see "Recording agent tabs"): a tab with no detected agent, and a tab whose detected agent's resume command does not resolve. Kind `shell` describes a tab that is reopened as a plain shell. A `shell` entry SHALL carry the tab's order, working directory, and memo, the time of the recording as `seen_at`, and an empty `agent`, and SHALL NOT carry `argv` or `resume_source`. Agent and shell entries SHALL be written in one list in tab order. A tab with an empty working directory SHALL NOT be recorded.

#### Scenario: Mixed tabs recorded in tab order

- **WHEN** a plain shell tab at `/a` with memo `ビルド`, a `claude` tab at `/b`, and a tab running `vim` at `/c` are open in that order and the daemon records
- **THEN** the snapshot has a `shell` entry for `/a` with memo `ビルド`, an `agent` entry for `/b` with agent `claude`, and a `shell` entry for `/c`, with orders 0, 1, and 2

#### Scenario: Agent without a resume command recorded as a shell

- **WHEN** a tab's detected agent is `generic`, which has no resume command, and its working directory is `/w`
- **THEN** the snapshot has a `shell` entry for `/w` with an empty `agent` and no `agent` entry for that tab

#### Scenario: Shell tab without a working directory

- **WHEN** a tab with no detected agent has an empty working directory
- **THEN** the snapshot has no entry for that tab

### Requirement: Exited tabs are not recorded

The daemon SHALL NOT record a tab whose state is `exited`, whatever its detected agent and working directory.

#### Scenario: Exited shell tab

- **WHEN** a tab at `/a` has exited and is still shown in the sidebar
- **THEN** the snapshot has no entry for that tab

#### Scenario: Tab exits between recordings

- **WHEN** a recorded tab exits and the daemon makes its next comparison
- **THEN** the snapshot is rewritten without that tab's entry

### Requirement: Recording notification mute

Every recorded entry, of either kind, SHALL carry the tab's notification mute as `notifications_muted`. A change of a tab's mute SHALL count as a change of the recorded entries, so the snapshot is rewritten at the next comparison.

#### Scenario: Muted shell tab

- **WHEN** a shell tab at `/a` has its notifications muted and the daemon records
- **THEN** the tab's `shell` entry has `notifications_muted: true`

#### Scenario: Unmuting rewrites the snapshot

- **WHEN** the user turns notifications back on for a recorded `claude` tab whose entry has `notifications_muted: true`
- **THEN** at the next comparison the snapshot is rewritten and the entry has no `notifications_muted` key

### Requirement: Restoring shell entries

Entries of kind `shell` SHALL be restored and SHALL NOT be skipped as an unrestorable kind. In the restore pass defined by "Restore on daemon start", the daemon SHALL consider `shell` entries together with `agent` entries in one ascending `order`, so restored tabs keep the recorded order across both kinds. For each `shell` entry, the daemon SHALL create a tab at the entry's working directory with the entry's memo and SHALL type nothing into it. The daemon SHALL skip a `shell` entry, logging the reason, when its working directory is empty or no longer exists (the tab SHALL NOT be opened in any other directory, such as the home directory), or when `restore.max_age_hours` is greater than zero and the entry's `seen_at` is older than that many hours. When any session already exists at startup, no `shell` entry SHALL be restored.

#### Scenario: Mixed entries keep the recorded order

- **WHEN** the snapshot has a `shell` entry for `/a` (order 0) with memo `ビルド`, a `claude` entry for `/b` (order 1), and a `shell` entry for `/c` (order 2), all restorable
- **THEN** tabs are created in the order `/a`, `/b`, `/c`, the `/a` tab carries memo `ビルド`, the `/b` tab runs `claude --continue`, and nothing is typed into the `/a` and `/c` tabs

#### Scenario: Shell directory gone

- **WHEN** a `shell` entry's working directory `/gone` no longer exists
- **THEN** no tab is created for it, no tab is opened in the home directory in its place, and the log names `/gone`

#### Scenario: Shell entry too old

- **WHEN** `restore.max_age_hours` is 72 and a `shell` entry's `seen_at` is 80 hours ago
- **THEN** the entry is skipped with a log saying it is older than the limit

#### Scenario: Snapshot without shell entries

- **WHEN** `restore.json` is a `version: 1` snapshot written by an earlier daemon with only a `claude` entry and a `codex` entry
- **THEN** both agent tabs are restored in recorded order, neither is muted, and no other tab is created

#### Scenario: Sessions already exist

- **WHEN** the daemon starts while a session already exists and the snapshot has restorable `shell` entries
- **THEN** no tab is created from the snapshot

### Requirement: Restore limits per kind

The daemon SHALL limit each restore pass separately per kind: at most `restore.max_sessions` (default 8) `agent` entries and at most `restore.max_shell_tabs` (default 32) `shell` entries. Each limit SHALL count only restored entries of its own kind; skipped entries and entries of the other kind SHALL NOT count toward it. When a limit is reached, every later entry of that kind by `order` SHALL be skipped with a log saying the limit was reached, while entries of the other kind continue to be restored. A missing `restore.max_shell_tabs` SHALL mean the default, and a configuration update that sets it outside 1 to 64 SHALL be rejected.

#### Scenario: Separate limits

- **WHEN** `restore.max_sessions` is 1, `restore.max_shell_tabs` is 2, and the snapshot alternates three restorable `shell` entries with three restorable `claude` entries in different directories, starting with a `shell` entry
- **THEN** the first two `shell` entries and the first `claude` entry are restored in recorded order, and the other three entries are skipped with logs saying the respective limit was reached

#### Scenario: Skipped shells do not use the shell limit

- **WHEN** `restore.max_shell_tabs` is 1 and the first `shell` entry by `order` points at a directory that no longer exists
- **THEN** the next restorable `shell` entry is restored

#### Scenario: Default shell limit

- **WHEN** `config.json` has no `restore.max_shell_tabs` and the snapshot has 40 restorable `shell` entries
- **THEN** the first 32 by `order` are restored and the remaining 8 are skipped

#### Scenario: Out-of-range limit rejected

- **WHEN** a configuration update sets `restore.max_shell_tabs` to 0 or to 65
- **THEN** the update is rejected and the previous value stays in effect

### Requirement: Shell tab restore can be turned off

The `restore.shell_tabs` setting SHALL default to `true`. When it is `false`, the daemon SHALL skip every `shell` entry, logging that shell tab restore is turned off, and SHALL restore `agent` entries as usual. The setting SHALL NOT change what is recorded, so turning it back on restores the shell tabs recorded in the meantime. When `restore.enabled` is `false`, no `shell` entry SHALL be restored, whatever `restore.shell_tabs` is.

#### Scenario: Shell tabs turned off

- **WHEN** `restore.shell_tabs` is `false` and the snapshot has a restorable `shell` entry and a restorable `claude` entry
- **THEN** only the `claude` tab is created, and the log says the `shell` entry was skipped because shell tab restore is turned off

#### Scenario: Setting missing from the configuration

- **WHEN** `config.json` has no `restore.shell_tabs` key
- **THEN** `shell` entries are restored

#### Scenario: Recording continues while turned off

- **WHEN** `restore.shell_tabs` is `false` and a plain shell tab is open while the daemon records
- **THEN** the snapshot still has a `shell` entry for that tab

### Requirement: Restored tabs keep their notification mute

The daemon SHALL create each restored tab, of either kind, with its notifications muted exactly when the entry has `notifications_muted: true`. For an `agent` entry, the mute SHALL be in place before the resume command is typed into the tab. The mute SHALL be restored even when the entry's memo is rejected.

#### Scenario: Muted tabs restored muted

- **WHEN** the snapshot has a `shell` entry and a `claude` entry, both with `notifications_muted: true`, and a second `shell` entry without `notifications_muted`
- **THEN** the first two restored tabs report `notifications_muted: true` in the session list and the third reports `notifications_muted: false`

#### Scenario: Muted before the agent resumes

- **WHEN** a muted `claude` entry is restored and `claude --continue` immediately asks for input
- **THEN** no notification banner is shown for that tab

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

### Requirement: Recording kept resume flags

When an agent entry carries `argv` from a hook record whose source is `hook:claude` (see "Recording resume commands") and that record has kept flags (see `agent-resume` "Kept resume flags"), the entry SHALL also carry them, in order, as `resume_flags`, a list of strings. An entry SHALL carry `resume_flags` only together with `argv` and `resume_source: "hook:claude"`, and an entry whose record has no kept flags SHALL have no `resume_flags` key. Writing a snapshot and reading it back SHALL return `resume_flags` unchanged. A change in a recorded tab's kept flags SHALL count as a difference for "Snapshot follows live tabs". Each entry of a `version: 1` snapshot SHALL be read with no `resume_flags`, whatever the file contains for that key.

#### Scenario: Flags written to the snapshot

- **WHEN** a `claude` tab holds the hook record `claude --resume 0f1c2d3e-0000-4000-8000-000000000001` with the kept flags `--model opus` and the daemon records
- **THEN** its entry has `argv: ["claude", "--resume", "0f1c2d3e-0000-4000-8000-000000000001"]`, `resume_source: "hook:claude"`, and `resume_flags: ["--model", "opus"]`

#### Scenario: No kept flags

- **WHEN** a `claude` tab holds a hook record with no kept flags
- **THEN** its entry has `argv` and `resume_source` and no `resume_flags` key, exactly as without this requirement

#### Scenario: Version 1 file

- **WHEN** a `version: 1` snapshot's entry contains a `resume_flags` key
- **THEN** the entry is read with no `resume_flags`, and those values are never typed into a tab

### Requirement: Restoring with kept resume flags

When an entry is restored from its `argv` (see "Restoring entries from recorded argv") and has `resume_source: "hook:claude"` and `resume_flags`, the daemon SHALL examine `resume_flags` with the rules of `agent-resume` "Kept resume flags" and "Dangerous permission flags need explicit opt-in", using the `restore.keep_flags` in effect at the time of the restore, and SHALL type the recorded `argv` followed by the flags that remain as one list of elements, quoted as described in "Typing a recorded argv". Elements that do not remain SHALL be dropped, and the daemon SHALL log that flags were dropped, naming at most allow-listed flag names and no value. When the typed line with the remaining flags would be longer than 512 characters, the daemon SHALL type the recorded `argv` alone.

`resume_flags` SHALL NOT take part in the trust check of `argv`. An entry whose `argv` does not pass the trust check SHALL be restored with its agent's resolved resume command, and no flag SHALL ever be added to a resolved resume command. An entry without `resume_source: "hook:claude"` SHALL be restored without any flag. "Entries with the same recorded argv run once" SHALL compare `argv` alone, so entries with an identical `argv` are duplicates whatever their `resume_flags`. The restore log SHALL NOT contain any element of `resume_flags` other than allow-listed flag names.

#### Scenario: Flags typed after the argv

- **WHEN** an entry has a trusted `argv` `claude --resume 0f1c2d3e-0000-4000-8000-000000000001`, `resume_source: "hook:claude"`, and `resume_flags: ["--model", "opus", "--permission-mode", "plan"]`, and the entry runs
- **THEN** the tab receives `'claude' '--resume' '0f1c2d3e-0000-4000-8000-000000000001' '--model' 'opus' '--permission-mode' 'plan'` followed by a newline

#### Scenario: Round trip with flag values

- **WHEN** an entry's `resume_flags` is `["--add-dir", "/Users/me/my proj", "--add-dir", "/Users/me/it's", "--add-dir", "/Users/me/日本語"]`, and the typed line is passed to `sh -c 'printf "%s\n" "$@"' _`
- **THEN** the output is the three `argv` elements followed by the six flag elements, one per line, unchanged

#### Scenario: Opt-in withdrawn before the restore

- **WHEN** an entry's `resume_flags` is `["--dangerously-skip-permissions", "--model", "opus"]`, recorded while `restore.keep_flags` listed `--dangerously-skip-permissions`, and the user removed it from `restore.keep_flags` before the restore
- **THEN** the tab receives `'claude' '--resume' '0f1c2d3e-0000-4000-8000-000000000001' '--model' 'opus'`, and the log says flags were dropped

#### Scenario: Edited flags are checked again

- **WHEN** an entry's `resume_flags` is `["--model", "opus", "--resume", "9e8d7c6b-0000-4000-8000-000000000003", "/tmp/run.sh"]`
- **THEN** the tab receives `'claude' '--resume' '0f1c2d3e-0000-4000-8000-000000000001' '--model' 'opus'`

#### Scenario: Untrusted argv gets no flags

- **WHEN** an entry has `resume_flags: ["--model", "opus"]` and its `argv` does not pass the trust check because `claude` is in `restore.trust_disabled`
- **THEN** the restored tab runs `claude --continue` without `--model`

#### Scenario: Not a Claude Code hook entry

- **WHEN** an entry restored from `argv` has `resume_source: "osc7577"` and a `resume_flags` key
- **THEN** the tab receives the recorded `argv` alone

#### Scenario: Line too long

- **WHEN** the recorded `argv` followed by the remaining flags would make a typed line of 513 characters
- **THEN** the tab receives the recorded `argv` alone

#### Scenario: Same argv with different flags

- **WHEN** two entries have the identical `argv` `claude --resume 0f1c2d3e-0000-4000-8000-000000000001`, the first with `resume_flags: ["--model", "opus"]` and the second with `resume_flags: ["--model", "sonnet"]`
- **THEN** the first tab runs its line, and the second shows its line on its input line without running it

### Requirement: Scrollback restore is off by default

The `restore.scrollback` setting SHALL default to `false`, and a configuration without the key SHALL mean `false`, because saved screens hold terminal contents in plain text on disk. The daemon SHALL save tab screens at shutdown (see "Saving tab screens at shutdown") only when both `restore.enabled` and `restore.scrollback` are `true`, and SHALL feed saved screens into restored tabs (see "Restoring a saved screen") only when both are `true` at startup. A configuration update that sets `restore.scrollback` to a value other than a boolean SHALL be rejected.

#### Scenario: Default configuration saves nothing

- **WHEN** `config.json` has no `restore.scrollback` key and the daemon is stopped gracefully with three recorded tabs
- **THEN** no file is created in `~/Library/Application Support/Tabghostty/restore-screens/`, and the next start restores the three tabs without any saved screen

#### Scenario: Turned off before the next start

- **WHEN** the daemon saved screens at shutdown with `restore.scrollback: true`, and `restore.scrollback` is `false` when it starts again
- **THEN** the restored tabs show only their new shells, and the saved screen files are removed

#### Scenario: Restore turned off

- **WHEN** `restore.scrollback` is `true` and `restore.enabled` is `false` while the daemon is stopped gracefully
- **THEN** no screen file is saved

#### Scenario: Invalid value rejected

- **WHEN** a configuration update sets `restore.scrollback` to `"yes"`
- **THEN** the update is rejected and the previous value stays in effect

### Requirement: Saving tab screens at shutdown

When the daemon shuts down gracefully and screen saving is turned on, it SHALL, at the same moment it makes the final snapshot comparison and while the sessions are still alive, save the screen and scrollback of each tab recorded in that final snapshot to `restore-screens/<order>.vt` in its support directory, where `<order>` is the entry's `order`. The daemon SHALL save screens only when the final snapshot on disk lists exactly the entries the screens are saved for (the final comparison wrote it, or found it unchanged); when writing the final snapshot fails, it SHALL save no screen. It SHALL NOT save the screen of a `shell` entry while `restore.shell_tabs` is `false`. When the daemon exits without a graceful shutdown (a crash or `SIGKILL`), no screen SHALL be saved, and the next start SHALL restore the recorded tabs without saved screens.

The saved content SHALL be VT text that reproduces, from oldest to newest, the lines of the tab's scrollback and screen with their characters, colors, and styles, with lines that were wrapped by the terminal joined back into one line. Writing the content to a terminal SHALL NOT change any other terminal state, such as modes, the cursor's shape, the palette, the title, or the working directory. When the tab is on the alternate screen at shutdown, the daemon SHALL save the primary screen and its scrollback (what the tab showed before the full-screen program started); when the primary screen cannot be read, it SHALL save no file for that tab.

Saving screens SHALL take at most 3 seconds in total. Tabs not saved within that time SHALL be logged and SHALL NOT be saved, and the shutdown SHALL continue.

#### Scenario: Screens saved at shutdown

- **WHEN** `restore.enabled` and `restore.scrollback` are `true`, a shell tab (order 0) printed `make test` output and a `claude` tab (order 1) showed a conversation, and the daemon receives `SIGTERM`
- **THEN** `restore-screens/0.vt` holds the shell tab's scrollback and screen, `restore-screens/1.vt` holds the `claude` tab's, and both were written before the sessions were closed

#### Scenario: Colors kept, terminal state not carried

- **WHEN** a saved tab showed `FAIL` in red and had bracketed paste and mouse reporting turned on, and its saved file is written to a new terminal
- **THEN** that terminal shows `FAIL` in red, and bracketed paste and mouse reporting stay off

#### Scenario: Full-screen program at shutdown

- **WHEN** a tab ran `ls` and then opened `vim`, and the daemon stops while `vim` is on the alternate screen
- **THEN** the tab's saved file holds the `ls` output and the prompt that started `vim`, and none of `vim`'s screen

#### Scenario: Final snapshot write fails

- **WHEN** writing `restore.json` fails during the final comparison at shutdown
- **THEN** no file is saved in `restore-screens`

#### Scenario: Shell tabs not restored

- **WHEN** `restore.shell_tabs` is `false` and the daemon stops with a shell tab (order 0) and a `claude` tab (order 1)
- **THEN** only `restore-screens/1.vt` is saved

#### Scenario: Daemon killed

- **WHEN** screen saving is turned on and the daemon is killed with `SIGKILL`
- **THEN** no screen file is saved, and the next start restores the tabs recorded by the last periodic comparison, each without a saved screen and without a separator line

#### Scenario: Time limit reached

- **WHEN** the 3-second limit is reached after the screens of two of five recorded tabs are saved
- **THEN** only those two files exist, the log names the three tabs that were not saved, the daemon finishes shutting down, and the next start restores all five tabs, the last three without a saved screen

### Requirement: Saved screen files are private

The daemon SHALL create the `restore-screens` directory readable, writable, and searchable by its owner only (mode `0700`), and SHALL make every screen file readable and writable by its owner only (mode `0600`). Each file SHALL be written atomically: a start that reads it SHALL see either no file or the complete file, never a partial one.

#### Scenario: Owner-only permissions

- **WHEN** the daemon saves screens at shutdown
- **THEN** `restore-screens` has mode `0700` and each `<order>.vt` file has mode `0600`

#### Scenario: Interrupted write

- **WHEN** the daemon is killed while it is writing a screen file
- **THEN** the next start finds either no file for that tab or the complete file, and restores the tab either way

### Requirement: Saved screen size limit

A saved screen file SHALL be at most 2 MiB (2,097,152 bytes). When a tab's content is larger, the daemon SHALL drop the oldest content and keep the newest, so that the file starts at the beginning of a line. When no line boundary lets the newest content fit, the daemon SHALL cut inside the oldest kept line at a point that is neither inside an escape sequence nor inside a UTF-8 character. The kept content SHALL start with the default style, not with a color or style carried over from the dropped content.

#### Scenario: Oldest lines dropped

- **WHEN** a tab's scrollback holds 3 MiB of numbered lines and the daemon saves its screen
- **THEN** the file is at most 2 MiB, starts with a complete line, ends with the last line the tab showed, and holds consecutive line numbers up to it

#### Scenario: Small screen kept whole

- **WHEN** a tab's content is 200 KiB
- **THEN** the file holds all of it

#### Scenario: Very long line

- **WHEN** a tab's newest line alone is longer than 2 MiB
- **THEN** the file is at most 2 MiB, holds the end of that line, and starts neither inside an escape sequence nor inside a UTF-8 character

### Requirement: Restoring a saved screen

When screen restore is turned on at startup and the restore pass creates a tab for an entry, of either kind, for which `restore-screens/<order>.vt` exists, the daemon SHALL feed into the new session, before any output of its new shell, the file's content followed by a separator line. The separator line SHALL read `── MM/DD HH:MM のセッションから復元 ──`, with the local time at which the screen was saved, SHALL be drawn in a dim (faint) style, and SHALL be followed by a line break, so the new shell's first prompt starts on its own line below it. The fed content SHALL be part of the session's output as seen by clients: a client attaching the restored tab, with a terminal snapshot or with a replay, SHALL see the saved lines, then the separator line, then the new shell's output. The fed content SHALL NOT be treated as output of the new shell: it SHALL NOT change the session's working directory, state, command, or detected agent, and SHALL NOT cause a notification. An entry without a saved file SHALL be restored as before, without a separator line. For an `agent` entry, the resume command SHALL be typed after the separator line, at the new shell's prompt.

#### Scenario: Previous scrollback above the separator

- **WHEN** a shell tab at `/a` whose last command printed `BUILD OK` was saved at 12/08 10:00, and the daemon starts with screen restore turned on
- **THEN** the restored tab shows the saved lines ending with `BUILD OK`, then a dim `── 12/08 10:00 のセッションから復元 ──`, then the new shell's prompt on the next line in `/a`

#### Scenario: Agent tab restored with its screen

- **WHEN** a `claude` entry at `/b` has a saved screen
- **THEN** the restored tab shows the saved conversation above the separator line, and `claude --continue` runs at the new prompt below it

#### Scenario: Visible through a replay

- **WHEN** a client attaches a restored tab without requesting a terminal snapshot
- **THEN** the replay starts with the saved lines and the separator line, followed by the new shell's output

#### Scenario: Saved content does not change the session

- **WHEN** a saved file for an entry at `/a` contains an OSC 7 sequence reporting `/tmp/other` and text that agent detection would read as a blocked prompt
- **THEN** the restored session's working directory is `/a`, its state comes only from its new shell, it reports no agent until one runs in it, and no notification is shown

#### Scenario: Entry without a saved screen

- **WHEN** one restored entry has a saved file and another does not
- **THEN** the first tab shows the saved lines and the separator line, and the second shows only its new shell

### Requirement: Saved screens are removed after use

After the restore pass at startup, whether tabs were restored, restore was turned off, restore was skipped, or screen restore was turned off, the daemon SHALL remove the `restore-screens` directory and everything in it, including files that were not used because their entries were skipped or had no entry. At shutdown, before saving screens, the daemon SHALL remove files left in the directory. From the end of the restore pass until the next graceful shutdown, the directory SHALL NOT exist.

#### Scenario: Files removed after restore

- **WHEN** the daemon restores two tabs from saved screens
- **THEN** after the restore pass `restore-screens` no longer exists, and stopping and starting the daemon again with screen restore turned off shows no saved lines

#### Scenario: Unused files removed

- **WHEN** a saved file exists for an entry whose working directory no longer exists, and a file `7.vt` exists with no matching entry
- **THEN** neither is fed into any tab, and both are removed after the restore pass

#### Scenario: Restore off removes leftovers

- **WHEN** `restore.enabled` is `false` at startup and `restore-screens` holds files
- **THEN** no tab is created from the snapshot and the files are removed

### Requirement: Builds without the libghostty terminal save no screens

A daemon built without libghostty-vt (the pure-Go build) SHALL NOT save screen files at shutdown, whatever `restore.scrollback` is, so the tabs it records are restored without saved screens. Reading saved screens at startup SHALL NOT depend on the build: like any daemon, it SHALL remove the `restore-screens` directory after its restore pass.

#### Scenario: Pure-Go daemon stops

- **WHEN** a daemon built without the `ghostty` tag runs with `restore.enabled` and `restore.scrollback` `true` and is stopped gracefully
- **THEN** `restore-screens` does not exist, and the next start restores the tabs without saved lines or a separator line

### Requirement: Recording tab size

Each entry SHALL carry `cols` and `rows`, the recorded tab's terminal size in columns and rows: the size last set by a client's `resize` for that tab, or the size the tab was created with when no client has resized it. An entry SHALL omit both keys when the size is not known. Writing a snapshot and reading it back SHALL return `cols` and `rows` unchanged. A change in a recorded tab's size SHALL count as a difference for "Snapshot follows live tabs". Each entry of a `version: 1` snapshot SHALL be read with no size, whatever the file contains for those keys. Adding these keys SHALL NOT change the snapshot's `version`.

#### Scenario: Size written to the snapshot

- **WHEN** a `claude` tab was resized by the app to 176 columns and 63 rows and the daemon records
- **THEN** its entry has `cols: 176` and `rows: 63`

#### Scenario: Tab never resized

- **WHEN** a tab was created at 120 columns and 40 rows, no client has resized it, and the daemon records
- **THEN** its entry has `cols: 120` and `rows: 40`

#### Scenario: A resize alone rewrites the snapshot

- **WHEN** the only change between two comparisons is that a recorded tab was resized from 176×63 to 150×50
- **THEN** the snapshot is rewritten and that tab's entry has `cols: 150` and `rows: 50`

#### Scenario: Version 1 file

- **WHEN** a `version: 1` snapshot's entry contains `cols: 176` and `rows: 63`
- **THEN** the entry is read with no size, and the tab restored from it is created at 120 columns and 40 rows

### Requirement: Restoring at the recorded size

When the daemon restores an entry, of any kind, whose `cols` and `rows` are both integers from 1 to 10000, it SHALL create the tab's terminal at that size before the tab's shell starts, so the shell and any command run or typed into the tab (see "Restoring agent entries" and "Restoring shell entries") see that size from the start. When either key is missing or outside that range, the daemon SHALL create the tab at the default size of a new session, 120 columns and 40 rows, for both dimensions. The recorded size SHALL NOT change which entries are restored, the order of the tabs, or which entries count as duplicates. A client's `resize` after the restore SHALL resize the tab as for any other tab; a `resize` to the size the tab already has SHALL leave the tab's size unchanged and SHALL NOT notify the program running in it of a size change.

#### Scenario: Resume command starts at the recorded size

- **WHEN** an entry for `claude` with `cols: 176` and `rows: 63` is restored and its resume command runs before any client attaches
- **THEN** the tab's terminal is 176 columns and 63 rows from the moment its shell starts, and `stty size` run in the tab before any `resize` reports `63 176`

#### Scenario: The app's first resize changes nothing

- **WHEN** a tab restored at 176×63 is attached by the app and the app sends `resize` with 176 columns and 63 rows
- **THEN** the tab's size stays 176×63 and the program in the tab receives no window size change signal

#### Scenario: Window size changed between runs

- **WHEN** a tab restored at 176×63 is attached by the app and the app sends `resize` with 150 columns and 50 rows
- **THEN** the tab is resized to 150×50, as any tab is

#### Scenario: Shell tab

- **WHEN** a `kind: "shell"` entry with `cols: 150` and `rows: 50` is restored
- **THEN** the new shell tab's terminal is 150 columns and 50 rows

#### Scenario: Entry without a size

- **WHEN** an entry has no `cols` and no `rows`
- **THEN** the tab is created at 120 columns and 40 rows, as before this requirement

#### Scenario: Unusable size

- **WHEN** an entry has `cols: 0` and `rows: 63`, or `cols: 20000` and `rows: 63`, or `cols: 176` and no `rows`
- **THEN** the tab is created at 120 columns and 40 rows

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
