# agent-resume Specification

## Purpose
Lets the daemon learn, for each session, the exact command that resumes the conversation or program running in it — reported by a Claude Code SessionStart hook or by the program itself over OSC 7577 — and decide whether that command is trusted enough to be run automatically when the session is restored.

## Requirements

### Requirement: Session resume record

The daemon SHALL keep, for each session, the resume records it has accepted: at most one record reported through a hook, and at most one record for each process ID reported over OSC 7577. A record SHALL hold the resume command as an argument list (`argv`), the working directory it resumes in, its source (`hook:<agent>` for a hook, `osc7577` for OSC 7577), the reporting process ID for an OSC 7577 record, and the time it was accepted. A newly accepted hook record SHALL replace the session's earlier hook record, and a newly accepted OSC 7577 record SHALL replace the earlier record of the same process ID.

The session's resume record SHALL be the most recently accepted record the session still holds. When that record is removed, the most recently accepted of the remaining records SHALL become the session's resume record. Records SHALL be held in memory only and SHALL be discarded with their session; a session created by restarting an exited tab SHALL start with no records.

#### Scenario: Latest accepted record wins

- **WHEN** a session accepts a hook record `claude --resume 0f1c2d3e-0000-4000-8000-000000000001` and then an OSC 7577 record from process 4242 with `pi --session 6a7b8c9d-0000-4000-8000-000000000002`
- **THEN** the session's resume record is `pi --session 6a7b8c9d-0000-4000-8000-000000000002`

#### Scenario: Earlier record takes over

- **WHEN** the record of process 4242 in the previous scenario is removed
- **THEN** the session's resume record is `claude --resume 0f1c2d3e-0000-4000-8000-000000000001` again

#### Scenario: Same source replaces

- **WHEN** a session accepts a hook record with conversation ID `A` and then a hook record with conversation ID `B`
- **THEN** the session holds one hook record, and its `argv` carries `B`

#### Scenario: Restarted tab starts empty

- **WHEN** a session holding a resume record exits and the user restarts the tab
- **THEN** the new session holds no resume record

### Requirement: Resume record contents stay private

Each session in the session listings (`GET /api/sessions` and the WebSocket `sessions` frame) SHALL carry `resumable`, which SHALL be true while the session holds a resume record and false otherwise. No listing, frame, or API response SHALL contain a record's `argv`, a record's working directory, a session's OSC 7577 token, or a report's MAC. When the daemon logs the handling of a resume report (accepted, rejected, or ignored), the log SHALL name the session, the source, the process ID where there is one, and the reason, and SHALL NOT contain the token, the MAC, the report body, or any element of `argv`.

#### Scenario: Only the flag is listed

- **WHEN** a session holds the hook record `claude --resume 0f1c2d3e-0000-4000-8000-000000000001` and a client lists the sessions
- **THEN** the session's entry has `resumable: true`, and the listing does not contain `0f1c2d3e-0000-4000-8000-000000000001` or `--resume`

#### Scenario: No record

- **WHEN** a session holds no resume record
- **THEN** its entry in the listing has `resumable: false`

#### Scenario: Token is never exposed

- **WHEN** a session is created and later accepts and rejects OSC 7577 reports
- **THEN** neither the session listings nor the daemon's log contain the session's `OSC7577_TOKEN` value or any report's `mac` value

#### Scenario: Rejected report is not logged verbatim

- **WHEN** an OSC 7577 report from process 4242 is rejected by the trust rules
- **THEN** the log names the session, process 4242, and the reason, and does not contain the report's `argv` value or its decoded elements

### Requirement: Hook resume record lifetime

The daemon SHALL remove a session's hook record 1.5 seconds after both of the following first hold: no agent is detected in the session, and the session's shell has reported a prompt (OSC 133 `A`) since the hook record was accepted. A hook record accepted during those 1.5 seconds SHALL also be removed when they end. If an agent is detected in the session again before the 1.5 seconds end, the daemon SHALL keep the hook record. This rule SHALL NOT remove OSC 7577 records.

#### Scenario: Agent exits

- **WHEN** a session holds a hook record for `claude`, Claude Code exits, the shell prints its prompt, and no agent is detected any more
- **THEN** the hook record is still held immediately afterwards, and 1.5 seconds later it is removed and the session's `resumable` becomes false

#### Scenario: Report arriving during the grace period

- **WHEN** a hook report for the same session is accepted 0.5 seconds after the prompt returned with no agent detected
- **THEN** that hook record is removed when the 1.5 seconds end

#### Scenario: Agent detected again

- **WHEN** the agent is detected in the session again 1 second after the prompt returned
- **THEN** the hook record is kept

#### Scenario: OSC 7577 records are not affected

- **WHEN** a session holds a hook record and an OSC 7577 record of a running process, and the prompt returns with no agent detected
- **THEN** after 1.5 seconds the hook record is removed and the OSC 7577 record is kept

### Requirement: Resume report API

The daemon SHALL accept `PUT /api/sessions/{id}/resume`, authenticated like every other `/api` route, with a JSON body of `agent` (string), `argv` (list of strings), `cwd` (string, may be empty or absent), and `source` (string). The daemon SHALL answer as follows:

- A body that is not valid JSON of that shape SHALL get `400`, and nothing changes.
- When no session has the ID, or the session has exited, the daemon SHALL answer `204` and record nothing.
- An empty or absent `cwd` SHALL be replaced with the session's current working directory.
- When `agent` is non-empty, `source` is exactly `hook:` followed by `agent`, `argv` is non-empty, `cwd` is an absolute path, and `argv` passes the trust rules (see "Resume trust rules") with `cwd` as the directory it resumes in, the daemon SHALL replace the session's hook record with this one and answer `204`.
- Otherwise the daemon SHALL answer `422` and SHALL leave the session's records unchanged.

#### Scenario: Accepted report

- **WHEN** a client sends `{"agent": "claude", "argv": ["claude", "--resume", "0f1c2d3e-0000-4000-8000-000000000001"], "cwd": "/Users/me/proj", "source": "hook:claude"}` to an existing session
- **THEN** the daemon answers `204`, the session's resume record is that `argv`, and the session's `resumable` is true

#### Scenario: Untrusted argv

- **WHEN** the `argv` is `["claude", "--resume", "0f1c2d3e-0000-4000-8000-000000000001", "--dangerously-skip-permissions"]`
- **THEN** the daemon answers `422` and the session's records are unchanged

#### Scenario: Unknown session

- **WHEN** a client sends a valid report for a session ID that does not exist
- **THEN** the daemon answers `204` and no record is created

#### Scenario: Empty cwd

- **WHEN** a report has `"cwd": ""` and the session's working directory is `/Users/me/proj`
- **THEN** the record's working directory is `/Users/me/proj`, and a trust rule with `dir` is checked against `/Users/me/proj`

#### Scenario: Source not matching the agent

- **WHEN** a report has `"agent": "claude"` and `"source": "osc7577"`
- **THEN** the daemon answers `422`

#### Scenario: Malformed body

- **WHEN** the body is not valid JSON
- **THEN** the daemon answers `400` and the session's records are unchanged

### Requirement: Claude Code resume report command

`tabghostty-daemon resume-report --agent claude` SHALL read a Claude Code SessionStart hook input (a JSON object) from standard input and use its `session_id` and `cwd`. It SHALL pick the target session the same way as `tabghostty-daemon notify`: from `TABGHOSTTY_SESSION_ID`, and no session when `WEBTABINAL_SESSION_ID` is set. When `session_id` has the form of a UUID (8-4-4-4-12 hexadecimal digits) and there is a target session, the command SHALL send `PUT /api/sessions/{id}/resume` to the running daemon with the body `{"agent": "claude", "argv": ["claude", "--resume", "<session_id>"], "cwd": "<cwd>", "source": "hook:claude"}`; otherwise it SHALL send nothing. The input's `source` (`startup`, `resume`, `clear`, `compact`, `fork`, or any other value) SHALL NOT change what is sent.

The command SHALL exit with status 0 in every case, including bad arguments, an agent other than `claude`, unreadable or invalid input, no running daemon, and an error response. It SHALL finish within about 2 seconds even when standard input is never closed or the daemon does not answer, and it SHALL write nothing to standard output, because Claude Code adds a SessionStart hook's standard output to the conversation.

#### Scenario: Startup report

- **WHEN** Claude Code starts in a Tabghostty tab and its SessionStart hook runs the command with `{"session_id": "0f1c2d3e-0000-4000-8000-000000000001", "cwd": "/Users/me/proj", "source": "startup"}`
- **THEN** the tab's resume record becomes `claude --resume 0f1c2d3e-0000-4000-8000-000000000001`, and the command exits 0 with nothing on standard output

#### Scenario: Conversation cleared

- **WHEN** the user runs `/clear` in that tab and the hook runs again with `"source": "clear"` and the new ID `9e8d7c6b-0000-4000-8000-000000000003`
- **THEN** the tab's resume record becomes `claude --resume 9e8d7c6b-0000-4000-8000-000000000003`

#### Scenario: Not a UUID

- **WHEN** the input's `session_id` is `abc; rm -rf ~`
- **THEN** no request is sent and the command exits 0

#### Scenario: Outside Tabghostty

- **WHEN** the command runs where `TABGHOSTTY_SESSION_ID` is unset, or where `WEBTABINAL_SESSION_ID` is set
- **THEN** no request is sent and the command exits 0

#### Scenario: Daemon not running

- **WHEN** the command runs in a Tabghostty tab while no daemon listens on the configured port
- **THEN** the command exits 0 within about 2 seconds

#### Scenario: Standard input left open

- **WHEN** the command is started with a standard input that is never closed
- **THEN** the command exits 0 within about 2 seconds without sending a request

### Requirement: Claude Code hook snippet reports the session

`tabghostty-daemon hooks print claude` SHALL print a fragment whose `hooks` object holds a `SessionStart` entry with matcher `""` and one command hook that runs `<absolute path of this binary> resume-report --agent claude`, in addition to the existing `Stop` entry that runs `notify`. The command string SHALL be valid JSON even when the binary's path holds a quote or a backslash. Printing the fragment SHALL NOT read or write any agent configuration file.

#### Scenario: Snippet holds both hooks

- **WHEN** the user runs `/Applications/Tabghostty.app/Contents/MacOS/tabghostty-daemon hooks print claude`
- **THEN** the printed JSON has `hooks.SessionStart[0].matcher` equal to `""` with the command `/Applications/Tabghostty.app/Contents/MacOS/tabghostty-daemon resume-report --agent claude`, and still has the `Stop` hook running `notify`

### Requirement: Program resume token

When the daemon creates a session, it SHALL generate a token from 32 bytes of a cryptographically secure random source, encoded as base64url without padding (43 characters from `A`–`Z`, `a`–`z`, `0`–`9`, `_`, and `-`), and SHALL export it to the session's shell as `OSC7577_TOKEN`. Every session SHALL get its own token; a session created by restarting a tab SHALL get a new one. The token SHALL be used only to verify that session's OSC 7577 reports. When no token can be generated, the session SHALL start without `OSC7577_TOKEN` and SHALL ignore every OSC 7577 report.

When the daemon runs as root (effective user ID 0), it SHALL NOT export `OSC7577_TOKEN` and SHALL ignore every OSC 7577 report.

#### Scenario: Token in the shell

- **WHEN** the daemon creates a session
- **THEN** the shell's environment has `OSC7577_TOKEN` set to 43 characters from `A`–`Z`, `a`–`z`, `0`–`9`, `_`, and `-`

#### Scenario: One token per session

- **WHEN** the daemon creates two sessions
- **THEN** their `OSC7577_TOKEN` values differ, and a report signed with the first session's token is discarded by the second session

#### Scenario: Daemon running as root

- **WHEN** the daemon runs with effective user ID 0 and creates a session
- **THEN** the shell has no `OSC7577_TOKEN`, and an OSC 7577 report printed in it creates no record

### Requirement: Program resume report syntax

The daemon SHALL treat an OSC sequence in a session's output whose payload starts with `7577;`, ended by `BEL` or `ESC \`, as a program resume report, and SHALL only read it: the output SHALL still reach the ring buffer and the clients unchanged. The text after `7577;` is the report body. The daemon SHALL discard the report, leaving every record unchanged, unless all of the following hold:

- The body is at most 2048 bytes. (The protocol's minimum of 2048 bytes covers the whole sequence, from `ESC ]` through the terminator, so every report within that minimum passes.)
- The body is a list of pairs separated by `:`. Each pair is `key=value`, split at the first `=`, with a key of one or more characters from `a`–`z` and a value of zero or more characters from `A`–`Z`, `a`–`z`, `0`–`9`, `_`, `.`, `,`, `+`, `/`, `=`, and `-`.
- `pid` appears exactly once and is a positive decimal integer no greater than 2147483647, and `time` appears exactly once and is a non-negative decimal integer (Unix time in seconds).
- `mac` is the last pair, appears only there, and is 64 lowercase hexadecimal digits.

The rest of the report's structure (other repeated keys, `argv` and `clear`, the number of `argv` elements, and `need`) is checked as part of the content check (see "Program resume report content"), after the MAC and the freshness checks. Pairs with a key the daemon does not use SHALL be ignored, but they remain part of the text the MAC covers.

#### Scenario: Either terminator

- **WHEN** a valid report is printed once ending with `BEL` and once ending with `ESC \`
- **THEN** both are read as program resume reports

#### Scenario: Output is not altered

- **WHEN** a session prints a program resume report
- **THEN** the same bytes, including the report, are stored in the ring buffer and sent to attached clients

#### Scenario: MAC not last

- **WHEN** a report body is `pid=4242:mac=<64 hex digits>:time=1795543200:clear=1`
- **THEN** the report is discarded and no record changes

#### Scenario: Repeated pid

- **WHEN** a report body carries `pid` twice
- **THEN** the report is discarded and no record changes

#### Scenario: Body too long

- **WHEN** a report body is 2049 bytes long
- **THEN** the report is discarded and no record changes

#### Scenario: Unknown key

- **WHEN** an otherwise valid report also carries `color=red` before `mac`, and its MAC is computed over the body including `color=red`
- **THEN** the report is processed as if `color` were absent

### Requirement: Program resume report authentication

The daemon SHALL compute the expected MAC as the SHA-256 digest, written as 64 lowercase hexadecimal digits, of the report body's bytes before `:mac=` followed by `:` and the session's token (a plain hash with the token at the end, not an HMAC). The daemon SHALL compare it with the report's `mac` in constant time, and SHALL discard a report whose `mac` differs, leaving every record unchanged.

#### Scenario: Reference computation

- **WHEN** the session's token is `T`, and a report from a descendant process 74877 of the session's shell has the body `pid=74877:time=<now>:clear=1:mac=<m>`, where `<m>` is what `printf '%s' 'pid=74877:time=<now>:clear=1:T' | shasum -a 256` prints
- **THEN** the report passes the MAC check

#### Scenario: Wrong token

- **WHEN** a session holds a record for process 4242 and a report from process 4242 has a MAC computed with a different token
- **THEN** the report is discarded and process 4242's record is kept

### Requirement: Program resume report freshness

The daemon SHALL discard a report whose `time` differs by more than 60 seconds from the daemon's clock at the moment the report was read from the session's output. For each process ID, the daemon SHALL also discard a report whose `time` is earlier than the `time` of the last report it accepted from that process ID; a report with the same `time` SHALL pass this check. Only accepted reports SHALL update the last accepted `time`. A discarded report SHALL leave every record unchanged.

#### Scenario: Too old

- **WHEN** a correctly signed report's `time` is 61 seconds before the daemon's clock
- **THEN** the report is discarded and no record changes

#### Scenario: Within the window

- **WHEN** a correctly signed report's `time` is 59 seconds before, or 59 seconds after, the daemon's clock
- **THEN** the report passes the freshness check

#### Scenario: Older than the last accepted report

- **WHEN** a report with `time` 1795543200 from process 4242 was accepted, and a correctly signed report with `time` 1795543190 from process 4242 arrives
- **THEN** the second report is discarded and process 4242's record stays as the first report set it

#### Scenario: Another process is independent

- **WHEN** a report with `time` 1795543200 from process 4242 was accepted, and a correctly signed report with `time` 1795543190 from process 5151 arrives within the window
- **THEN** the second report passes the freshness check

### Requirement: Program resume report acceptance order

The daemon SHALL check each report in this order and stop at the first check it fails: (1) syntax, (2) MAC, (3) freshness, (4) ownership, (5) content, including `need` (see "Program resume reports with need"), (6) the trust rules, for a report carrying `argv`. A report that passes all checks SHALL then be applied: `clear=1` removes the process ID's record, and `argv` replaces the process ID's record. A report that fails one of checks 1–3 SHALL leave every record unchanged. A report that passes checks 1–3 and fails one of checks 4–6 SHALL remove every record of its process ID, and SHALL leave the records of other process IDs and the hook record unchanged. The daemon SHALL apply a session's reports in the order they appear in its output, and checking a report SHALL NOT delay the session's output reaching the ring buffer and the clients.

#### Scenario: Rejection after the first three checks clears the process's record

- **WHEN** process 4242 holds the record `pi --session 6a7b8c9d-0000-4000-8000-000000000002`, and a correctly signed, fresh report from process 4242 carries `argv` `pi --session 6a7b8c9d-0000-4000-8000-000000000002 --yolo`
- **THEN** the report is rejected by the trust rules and process 4242's record is removed

#### Scenario: Rejection in the first three checks keeps the record

- **WHEN** process 4242 holds a record and a report from process 4242 fails the MAC check
- **THEN** process 4242's record is kept

#### Scenario: Other records are kept

- **WHEN** the session also holds a hook record and a record of process 5151, and a report from process 4242 is rejected by the trust rules
- **THEN** the hook record and process 5151's record are kept

#### Scenario: Earliest failure decides

- **WHEN** a report fails both the MAC check and the ownership check
- **THEN** it is treated as failing the MAC check, and every record is kept

### Requirement: Program resume report ownership

The daemon SHALL accept a report only when its `pid` names a running process that descends from the session's shell process (a child, a grandchild, and so on), found by following parent process IDs from `pid` for at most 64 steps. The shell process itself SHALL NOT count as a descendant. When the process cannot be found, or the chain ends without reaching the shell, the report SHALL fail the ownership check.

#### Scenario: Script in the session

- **WHEN** a shell script started in the session prints a correctly signed report with its own process ID as `pid`
- **THEN** the report passes the ownership check

#### Scenario: Process outside the session

- **WHEN** a correctly signed report names the process ID of a process that is not a descendant of the session's shell (for example, a process in another tab)
- **THEN** the report fails the ownership check

#### Scenario: The shell itself

- **WHEN** a correctly signed report names the process ID of the session's shell
- **THEN** the report fails the ownership check

### Requirement: Program resume report content

A report SHALL pass the content check only when all of the following hold:

- No key other than `pid`, `time`, and `mac` appears more than once.
- Exactly one of `argv` and `clear` is present, and `clear`, when present, is `1`.
- `argv`, when present, is 1 to 64 elements separated by `,`.
- Each `argv` element and `cwd` is standard base64 (padding optional) that decodes to valid UTF-8 containing no control character (U+0000–U+001F, U+007F, or U+0080–U+009F), and a decoded `cwd` is an absolute path. `cwd` is not checked when the report carries `clear`.
- `need`, when present, passes the check in "Program resume reports with need".

When `cwd` is absent, the record's working directory SHALL be the session's working directory at the time the report is accepted.

#### Scenario: Both argv and clear

- **WHEN** process 4242 holds a record, and a correctly signed, fresh report from process 4242 carries both `argv` and `clear=1`, or carries neither
- **THEN** the report fails the content check and process 4242's record is removed

#### Scenario: Too many argv elements

- **WHEN** a correctly signed, fresh report from a descendant process carries 65 `argv` elements
- **THEN** the report fails the content check

#### Scenario: Control character in argv

- **WHEN** a correctly signed report from a descendant process carries an `argv` element that decodes to `abc` followed by a line feed
- **THEN** the report fails the content check

#### Scenario: Relative cwd

- **WHEN** a report's `cwd` decodes to `proj`
- **THEN** the report fails the content check

#### Scenario: Absent cwd

- **WHEN** an accepted report has no `cwd` and the session's working directory is `/Users/me/proj`
- **THEN** the record's working directory is `/Users/me/proj`

### Requirement: Program resume record clearing

An accepted report carrying `clear=1` SHALL remove the record of its process ID and SHALL leave the other records unchanged. The daemon SHALL check, about once per second, whether each process ID that holds a record still exists, and SHALL remove that process ID's record 1.5 seconds after it finds the process gone.

#### Scenario: Clear

- **WHEN** processes 4242 and 5151 hold records and an accepted report from process 4242 carries `clear=1`
- **THEN** process 4242's record is removed and process 5151's record is kept

#### Scenario: Owner exits

- **WHEN** process 4242 holds a record and exits
- **THEN** the record is removed within about 3 seconds of the exit, and the records of other processes are kept

### Requirement: Program resume reports with need

A report MAY carry `need`, a list of key names joined by `,`, naming the keys a terminal has to implement for the report to be accepted (Rex Program Resume Protocol). The daemon implements `pid`, `time`, `mac`, `argv`, `cwd`, `clear`, and `need`. When every name in `need` is one of these, the daemon SHALL handle the report as if `need` were absent. When `need` names any other key, or is not one or more key names (`a`–`z`) joined by `,`, the report SHALL fail the content check, so its process ID's records are removed as described in "Program resume report acceptance order", and the daemon SHALL log that the report was rejected because of `need`, with the session, the process ID, and the names it does not implement.

#### Scenario: Report needing an unimplemented key

- **WHEN** process 4242 holds the record `pi --session 6a7b8c9d-0000-4000-8000-000000000002`, and an otherwise valid report from process 4242 carries `need=later` and a different trusted `argv`
- **THEN** no record is created for that report, process 4242's record is removed, and the log says a report from process 4242 was rejected because `need` names `later`

#### Scenario: Report needing implemented keys

- **WHEN** an otherwise valid report from a descendant process carries `need=argv,cwd` and a trusted `argv`
- **THEN** the report is accepted as if it carried no `need`

### Requirement: Resume trust rules

The daemon SHALL accept a resume command only when its `argv` matches a trust rule that is enabled. The same rules SHALL be applied to reports through the resume report API, to OSC 7577 reports, and when a recorded command is restored (see `session-restore`). A trust rule has a name, a list of command words, and optionally a directory (`dir`). The built-in rules are:

| Name | Command words |
|---|---|
| `claude` | `claude --resume <uuid>` |
| `codex` | `codex resume <uuid>` |
| `pi` | `pi --session <uuid>` |

An `argv` SHALL match a rule only when all of the following hold:

- It has exactly as many elements as the rule has words; extra or missing arguments never match.
- Its first element is the rule's first word, or an absolute path whose last component is the rule's first word.
- Every other element equals the rule's word at the same position, or satisfies the placeholder there: `<uuid>` is 8-4-4-4-12 hexadecimal digits; `<path>` is the absolute path of an existing file that is not a directory; `<id>` is 1 to 128 characters from `A`–`Z`, `a`–`z`, `0`–`9`, `_`, `.`, and `-`.
- When the rule has `dir`, the directory the command resumes in is `dir` or lies under it, compared by path components, with a leading `~` standing for the user's home directory.
- No element contains a control character, and the line typed for it (see `session-restore` "Typing a recorded argv") is at most 512 characters long.

#### Scenario: Built-in rules

- **WHEN** the `argv` is `claude --resume 0f1c2d3e-0000-4000-8000-000000000001`, `codex resume 0f1c2d3e-0000-4000-8000-000000000001`, or `pi --session 0f1c2d3e-0000-4000-8000-000000000001`
- **THEN** each matches its built-in rule

#### Scenario: Extra argument

- **WHEN** the `argv` is `claude --resume 0f1c2d3e-0000-4000-8000-000000000001 --model opus`
- **THEN** it matches no rule

#### Scenario: Not a UUID

- **WHEN** the `argv` is `claude --resume latest` or `claude --continue`
- **THEN** it matches no rule

#### Scenario: Absolute command path

- **WHEN** the `argv` is `/opt/homebrew/bin/claude --resume 0f1c2d3e-0000-4000-8000-000000000001`
- **THEN** it matches the `claude` rule

#### Scenario: Relative or look-alike command

- **WHEN** the `argv` starts with `bin/claude` or with `claude-dev`
- **THEN** it matches no rule

### Requirement: User resume trust configuration

The daemon SHALL read user trust rules from `restore.trust` in `config.json`, an object that maps a rule name to `{"command": [<words>], "dir": <directory>}` (`dir` optional), and SHALL read `restore.trust_disabled`, a list of rule names. A user rule with the same name as a built-in rule SHALL replace the built-in rule. A rule whose name is in `restore.trust_disabled`, built-in or not, SHALL match nothing. When the keys are absent, only the built-in rules apply. These keys SHALL NOT appear in the settings window.

A configuration update through `PATCH /api/config` SHALL be rejected with `400` when a rule name is blank, a `command` is empty, its first word is blank, is a placeholder, or contains `/`, any word of the form `<…>` is not `<uuid>`, `<path>`, or `<id>`, any word contains a control character, a `dir` is neither an absolute path nor starts with `~/`, or a `restore.trust_disabled` entry is blank. When `config.json` already holds such a rule as the daemon starts, the daemon SHALL log it and SHALL treat that rule as matching nothing, and the other rules SHALL still apply.

#### Scenario: User rule within its directory

- **WHEN** `restore.trust` has `"nvim": {"command": ["nvim", "-S", "<path>"], "dir": "~/src"}`, `~/src/app/Session.vim` exists, and the `argv` `nvim -S /Users/me/src/app/Session.vim` resumes in `/Users/me/src/app`
- **THEN** it matches the `nvim` rule

#### Scenario: Outside the directory

- **WHEN** the same `argv` resumes in `/Users/me/srcold`
- **THEN** it matches no rule

#### Scenario: Missing file

- **WHEN** the `argv` is `nvim -S /Users/me/src/app/Missing.vim` and that file does not exist
- **THEN** it matches no rule

#### Scenario: Disabled built-in rule

- **WHEN** `restore.trust_disabled` is `["codex"]`
- **THEN** `codex resume 0f1c2d3e-0000-4000-8000-000000000001` matches no rule, and `claude --resume 0f1c2d3e-0000-4000-8000-000000000001` still matches

#### Scenario: User rule replaces a built-in rule

- **WHEN** `restore.trust` has `"claude": {"command": ["claude", "--resume", "<uuid>"], "dir": "~/work"}`
- **THEN** `claude --resume 0f1c2d3e-0000-4000-8000-000000000001` matches only when it resumes in `~/work` or under it

#### Scenario: Invalid rule through the API

- **WHEN** a client patches `restore.trust` with `"x": {"command": ["<path>", "-S"]}`
- **THEN** the daemon answers `400` and the configuration is unchanged

#### Scenario: Invalid rule in the file

- **WHEN** the daemon starts with a `config.json` whose `restore.trust` has a rule using `<name>` next to a valid rule
- **THEN** the log names the invalid rule, it matches nothing, and the valid rule still matches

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
