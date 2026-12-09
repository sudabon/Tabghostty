# Spec Delta

## ADDED Requirements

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
