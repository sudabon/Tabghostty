# Spec Delta

## ADDED Requirements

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
