# Spec Delta

## ADDED Requirements

### Requirement: Reading the foreground Claude Code arguments

When a report through the resume report API (see "Resume report API") has `agent` `claude` and its `argv` passes the trust rules, the daemon SHALL, before accepting it, read once the argument list of the session's foreground process: the process whose ID is the foreground process group ID of the session's terminal. The daemon SHALL read the arguments from the operating system's record of the process (`sysctl` with `KERN_PROCARGS2` on macOS), never from the report or the screen. It SHALL take only the argument list from that record and SHALL NOT keep, log, or send any part of the process's environment.

The arguments read SHALL count as Claude Code arguments only when the last path component of their first element is `claude`, or the last path component of their first element is `node` and that of their second element is `claude`. The Claude Code arguments are the elements after that `claude` element. The daemon SHALL treat a report as having no Claude Code arguments when the foreground process is the session's shell, when no process has that ID, when the arguments cannot be read or parsed, when they do not count as Claude Code arguments, or when the platform has no `KERN_PROCARGS2`. Such a report SHALL be handled exactly as "Resume report API" describes, and its hook record SHALL carry no kept flags. The daemon SHALL NOT read process arguments for reports with any other `agent`, for OSC 7577 reports, or at any other time.

#### Scenario: Arguments read when the hook reports

- **WHEN** Claude Code was started in a tab as `claude --model opus` and its SessionStart hook reports conversation `0f1c2d3e-0000-4000-8000-000000000001`
- **THEN** the session's hook record has the `argv` `claude --resume 0f1c2d3e-0000-4000-8000-000000000001` and the kept flags `--model opus`

#### Scenario: Started through node

- **WHEN** the foreground process's arguments are `node /opt/homebrew/bin/claude --model opus`
- **THEN** the hook record's kept flags are `--model opus`

#### Scenario: Foreground is not Claude Code

- **WHEN** the foreground process is the session's shell, or a wrapper such as `npx` whose first argument is not `claude`
- **THEN** the report is accepted with `204` and the hook record carries no kept flags

#### Scenario: Process already gone

- **WHEN** the foreground process exits before its arguments can be read
- **THEN** the report is accepted with `204` and the hook record carries no kept flags

#### Scenario: Environment is never kept

- **WHEN** the foreground `claude` process's environment holds `ANTHROPIC_API_KEY=sk-test-123`
- **THEN** neither the session's records, the snapshot, nor the daemon's log contain `sk-test-123`

### Requirement: Kept resume flags

The daemon SHALL compute the kept flags from the Claude Code arguments with the flag allow list (see "Resume flag configuration") and SHALL store them in the hook record, in order, as a list of strings held apart from the record's `argv`:

- The first element that is exactly `--` and every element after it SHALL be ignored.
- The remaining elements SHALL be examined from first to last. An element `--name=value`, where the allow list holds `--name <value>`, yields `--name` and `value`. An element `--name`, where the allow list holds `--name <value>`, takes the next element as its value whatever that element is, yields `--name` and that value, and that next element SHALL NOT be examined as a flag; when there is no next element, it yields nothing. An element `--name`, where the allow list holds `--name` without a value, yields `--name`.
- A flag that takes a value SHALL be kept only when the value passes the value check: 1 to 256 bytes of valid UTF-8, no control character (U+0000–U+001F, U+007F, or U+0080–U+009F), and not starting with `-`. When the value fails, neither the flag nor its value is kept.
- No other element SHALL be kept. `--continue`, `--resume` and its value, short options such as `-c` and `-r`, `--name=value` for a flag the allow list holds without a value, flags not in the allow list, and positional arguments such as an initial prompt are never kept.
- When the line typed for the record's `argv` followed by the kept flags (see `session-restore` "Typing a recorded argv") would be longer than 512 characters, the record SHALL carry no kept flags.

Hook records of other agents and OSC 7577 records SHALL carry no kept flags. Kept flags SHALL NOT be matched against the trust rules and SHALL NOT change whether a report passes them; a report's `argv` with any argument not in its rule is still rejected as "Resume trust rules" describes.

#### Scenario: Default allow list

- **WHEN** Claude Code was started as `claude --model opus --permission-mode plan --add-dir /Users/me/lib` and `restore.keep_flags` is absent
- **THEN** the kept flags are `--model opus --permission-mode plan --add-dir /Users/me/lib`

#### Scenario: Attached value

- **WHEN** Claude Code was started as `claude --model=opus`
- **THEN** the kept flags are `--model opus`

#### Scenario: Continue and resume are dropped

- **WHEN** Claude Code was started as `claude --continue --model opus`, or as `claude --resume 9e8d7c6b-0000-4000-8000-000000000003 --model opus`, and its hook reports conversation `0f1c2d3e-0000-4000-8000-000000000001`
- **THEN** the record's `argv` is `claude --resume 0f1c2d3e-0000-4000-8000-000000000001` and the kept flags are `--model opus`

#### Scenario: Prompt is not carried

- **WHEN** Claude Code was started as `claude --model opus "fix the login bug"`
- **THEN** the kept flags are `--model opus`

#### Scenario: Elements after the separator

- **WHEN** Claude Code was started as `claude -- --model opus`
- **THEN** the record carries no kept flags

#### Scenario: Flag outside the allow list

- **WHEN** Claude Code was started as `claude --verbose --model opus`
- **THEN** the kept flags are `--model opus`

#### Scenario: Value fails the check

- **WHEN** Claude Code was started as `claude --model --verbose`, or with a `--model` value that holds a line feed or is 257 bytes long
- **THEN** the record carries no kept flags

#### Scenario: Flags inside a reported argv are still rejected

- **WHEN** a report's `argv` is `["claude", "--resume", "0f1c2d3e-0000-4000-8000-000000000001", "--model", "opus"]`
- **THEN** the daemon answers `422` and the session's records are unchanged

#### Scenario: Line too long

- **WHEN** the kept flags would make the typed line 513 characters long
- **THEN** the report is accepted and the record carries no kept flags

### Requirement: Dangerous permission flags need explicit opt-in

The default flag allow list SHALL NOT hold `--dangerously-skip-permissions`, and the daemon SHALL keep that flag only when `restore.keep_flags` lists it. A `--permission-mode` whose value is `bypassPermissions`, compared without regard to letter case, SHALL be kept only when `restore.keep_flags` also lists `--dangerously-skip-permissions`; otherwise neither `--permission-mode` nor that value is kept. These rules SHALL apply both when a hook record is accepted and when kept flags are restored (see `session-restore` "Restoring with kept resume flags").

#### Scenario: Not kept by default

- **WHEN** Claude Code was started as `claude --dangerously-skip-permissions --model opus` and `restore.keep_flags` is absent
- **THEN** the kept flags are `--model opus`

#### Scenario: Listed by the user

- **WHEN** `restore.keep_flags` is `["--model <value>", "--dangerously-skip-permissions"]` and Claude Code was started as `claude --dangerously-skip-permissions --model opus`
- **THEN** the kept flags are `--dangerously-skip-permissions --model opus`

#### Scenario: Bypass mode through the permission mode

- **WHEN** `restore.keep_flags` is absent and Claude Code was started as `claude --permission-mode bypassPermissions` or `claude --permission-mode BYPASSPERMISSIONS`
- **THEN** the record carries no kept flags

#### Scenario: Bypass mode listed by the user

- **WHEN** `restore.keep_flags` is `["--permission-mode <value>", "--dangerously-skip-permissions"]` and Claude Code was started as `claude --permission-mode bypassPermissions`
- **THEN** the kept flags are `--permission-mode bypassPermissions`

### Requirement: Print runs are not resumed

When the Claude Code arguments read for a report mark a print run, the daemon SHALL handle the report as one that does not pass the trust rules in "Resume report API": it SHALL answer `422` and SHALL leave the session's records unchanged. The arguments mark a print run when, before the first element that is exactly `--`, an element is `--print`, starts with `--print=`, or is `-` followed by one or more ASCII letters among which is `p` (such as `-p` or `-dp`). This SHALL apply whatever `restore.keep_flags` holds, and SHALL NOT apply when no Claude Code arguments could be read. The daemon SHALL log that the report came from a print run, naming the session, without any element of the arguments.

#### Scenario: Short form

- **WHEN** a tab runs `claude -p "summarize the diff"` and its SessionStart hook reports a conversation
- **THEN** the daemon answers `422`, no hook record is created, and the session's `resumable` stays false

#### Scenario: Long form

- **WHEN** Claude Code was started as `claude --print --model opus`
- **THEN** the daemon answers `422` and the session's records are unchanged

#### Scenario: Earlier record is kept

- **WHEN** a session holds the hook record for conversation `0f1c2d3e-0000-4000-8000-000000000001` and a report for another conversation arrives from a print run
- **THEN** the session's hook record is still the one for `0f1c2d3e-0000-4000-8000-000000000001`

#### Scenario: After the separator

- **WHEN** Claude Code was started as `claude -- -p`
- **THEN** it is not a print run, and the report is accepted with no kept flags

### Requirement: Resume flag configuration

The daemon SHALL read the flag allow list from `restore.keep_flags` in `config.json`, a list of strings. Each entry SHALL be either `--name`, a flag that takes no value, or `--name <value>`, a flag that takes one value, where `--name` is `--` followed by a lowercase ASCII letter or digit and then lowercase ASCII letters, digits, and `-`, at most 64 characters in all. When the key is absent or `null`, the allow list SHALL be `["--model <value>", "--permission-mode <value>", "--add-dir <value>"]`. When the key is an empty list, no flag SHALL be kept. No entry SHALL name `--continue`, `--resume`, `--print`, or `--session-id`. The key SHALL NOT appear in the settings window.

A configuration update through `PATCH /api/config` SHALL be rejected with `400`, leaving the configuration unchanged, when an entry has neither form, names a flag that may not be listed, or names the same flag as another entry. When `config.json` already holds such an entry as the daemon starts, the daemon SHALL log it, SHALL ignore that entry, and SHALL still apply the other entries.

#### Scenario: Key absent

- **WHEN** `config.json` has no `restore.keep_flags`
- **THEN** `--model`, `--permission-mode`, and `--add-dir` are kept with their values, and `--dangerously-skip-permissions` is not

#### Scenario: Empty list

- **WHEN** `restore.keep_flags` is `[]` and Claude Code was started as `claude --model opus`
- **THEN** the hook record carries no kept flags

#### Scenario: Invalid entries through the API

- **WHEN** a client patches `restore.keep_flags` with `["--resume <value>"]`, `["-m <value>"]`, `["--model <id>"]`, or `["--model <value>", "--model"]`
- **THEN** the daemon answers `400` and the configuration is unchanged

#### Scenario: Invalid entry in the file

- **WHEN** the daemon starts with `restore.keep_flags` `["--model <value>", "--continue"]` in `config.json`
- **THEN** the log names the invalid entry, `--continue` is never kept, and `--model` is still kept

### Requirement: Kept resume flags stay private

No session listing, frame, or API response SHALL carry a hook record's kept flags, their values, or any part of the process arguments or environment read for them; of the resume records, a listing carries only `resumable`, as "Resume record contents stay private" describes. This requirement SHALL NOT change a session's `command` in the listings, which carries the command line the shell reported when the command started, and so may show the flags the user typed. Logs about reading process arguments, about kept flags, or about restoring them SHALL contain at most the names of allow-listed flags and SHALL NOT contain any flag value or any other element of the arguments read.

#### Scenario: Listing and log

- **WHEN** a session's hook record carries the kept flags `--add-dir /Users/me/secret-project`, and the session's shell has reported no command line holding that path
- **THEN** the session listings and the daemon's log do not contain `/Users/me/secret-project`

#### Scenario: Command line typed in the shell

- **WHEN** a user typed `claude --model sonnet` in a tab whose shell reports command lines, and the session's hook record carries the kept flags `--model sonnet`
- **THEN** the session's `command` in the listings is `claude --model sonnet`, exactly as without this requirement, no other field of the listings carries `sonnet`, and the daemon's log does not contain `sonnet`
