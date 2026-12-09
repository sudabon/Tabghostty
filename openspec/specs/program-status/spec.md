# program-status Specification

## Purpose
Defines how the daemon receives Program Status reports (OSC 7501) that a program running in a session sends about itself, answers the protocol's support query, keeps and ages each session's status records, reduces them to one status for the tab, and announces completion and failure, so that a program's own report can drive the session's agent state.

## Requirements

### Requirement: Program status report recognition

The daemon SHALL treat an OSC sequence in a session's output whose payload starts with `7501;` as a program status report, whether it ends with `BEL` or `ESC \`, except that a payload of exactly `7501;?` is a support query. The daemon SHALL only read the sequence: the session's output SHALL still reach the ring buffer and the clients unchanged.

The text after `7501;` is a list of pairs separated by `:`. Each pair is `key=value`, split at the first `=`. The daemon SHALL remove spaces and tabs at the start and end of each key and each value; a space or tab anywhere else stays, and so makes the pair malformed. The daemon SHALL drop only that pair, and still use the rest of the report, when the pair:

- has no `=`,
- has an empty key or a key containing anything other than `a`–`z`, or
- has a value containing a character other than `A`–`Z`, `a`–`z`, `0`–`9`, `_`, `.`, `,`, `+`, `/`, `=`, and `-`.

A pair whose key is not `state`, `kind`, `progress`, `app`, `title`, `msg`, or `id` SHALL be ignored. When more than one remaining pair has the same key, the daemon SHALL use the last one.

#### Scenario: Either terminator

- **WHEN** a session prints `ESC ] 7501 ; state=working BEL`, and another session prints `ESC ] 7501 ; state=working ESC \`
- **THEN** each session has a root record with state `working`

#### Scenario: Malformed pairs are dropped one by one

- **WHEN** a session prints `ESC ] 7501 ; state=working:progress:Kind=auth:app=ca$h ESC \`
- **THEN** the session has a root record with state `working`, no progress, no kind, and no app

#### Scenario: Unknown key

- **WHEN** a session prints `ESC ] 7501 ; state=done:color=red ESC \`
- **THEN** the session has a root record with state `done`

#### Scenario: Repeated key

- **WHEN** a session prints `ESC ] 7501 ; state=working:state=blocked ESC \`
- **THEN** the root record's state is `blocked`

#### Scenario: Whitespace inside the pairs

- **WHEN** a session prints `ESC ] 7501 ; state = working : progress = 40 ESC \`
- **THEN** the root record's state is `working` and its progress is 40

#### Scenario: Whitespace inside a value

- **WHEN** a session prints `ESC ] 7501 ; state=work ing ESC \`
- **THEN** no record is created or changed, because the space makes the `state` pair malformed and dropping it leaves no `state`

#### Scenario: Output is not altered

- **WHEN** a session prints a program status report
- **THEN** the same bytes, including the report, are stored in the ring buffer and sent to attached clients

### Requirement: Program status report validation

After reading the pairs, the daemon SHALL ignore the whole report, leaving every record as it was, when any of the following holds:

- No `state` pair remains, or its value is not `idle`, `working`, `done`, `blocked`, `error`, or `clear`.
- An `id` pair is present and its value is not one or more segments joined by `/`, where each segment is 1–32 characters from `A`–`Z`, `a`–`z`, `0`–`9`, `_`, `.`, `+`, and `-`. Such a report SHALL NOT be applied to the root record instead.
- A `title` or `msg` value is not valid standard base64 (the alphabet `A`–`Z`, `a`–`z`, `0`–`9`, `+`, `/`; the trailing `=` padding is optional), does not decode to valid UTF-8, or decodes to text containing a control character (U+0000–U+001F, U+007F, or U+0080–U+009F).

The daemon SHALL keep the rest of the report and treat only that key as absent when:

- the `kind` value is not `permission`, `question`, or `auth`,
- the `progress` value is not written with decimal digits only, or is not from 0 to 100 (so `+50`, `-5`, and `50.5` are absent), or
- the `app` value is empty or contains a character other than `A`–`Z`, `a`–`z`, `0`–`9`, `_`, `.`, `+`, and `-`.

`kind` SHALL take effect only when the state is `blocked`, and `progress` only when the state is `working` or `blocked`. An absent `id` SHALL mean the root record.

#### Scenario: Missing state

- **WHEN** a session that has a root record `working` prints `ESC ] 7501 ; progress=50 ESC \`
- **THEN** the root record is still `working` without progress

#### Scenario: Unknown state

- **WHEN** a session prints `ESC ] 7501 ; state=paused ESC \`
- **THEN** no record is created or changed

#### Scenario: Malformed state pair

- **WHEN** a session prints `ESC ] 7501 ; state=work!ng ESC \`
- **THEN** no record is created or changed, because dropping the pair leaves no `state`

#### Scenario: Unknown kind

- **WHEN** a session prints `ESC ] 7501 ; state=blocked:kind=payment ESC \`
- **THEN** the root record is `blocked` with no kind

#### Scenario: Progress out of range

- **WHEN** a session prints `ESC ] 7501 ; state=working:progress=150 ESC \`
- **THEN** the root record is `working` with no progress

#### Scenario: Progress on a state that does not use it

- **WHEN** a session prints `ESC ] 7501 ; state=done:progress=100 ESC \`
- **THEN** the root record is `done` and the session's status carries no progress

#### Scenario: Invalid id is not moved to the root

- **WHEN** a session that has a root record `working` prints `ESC ] 7501 ; state=error:id=a//b ESC \`
- **THEN** the root record is still `working` and no record `a//b` exists

#### Scenario: App outside its character set

- **WHEN** a session prints `ESC ] 7501 ; state=working:app=a/b ESC \`
- **THEN** the root record is `working` with no app

#### Scenario: Unpadded base64

- **WHEN** a session prints `ESC ] 7501 ; state=done:msg=QnVpbHQ ESC \` (`Built` without its `=` padding)
- **THEN** the root record is `done` with message `Built`

#### Scenario: Broken base64

- **WHEN** a session prints `ESC ] 7501 ; state=done:msg=A ESC \`, whose single base64 character cannot be decoded with or without padding
- **THEN** no record is created or changed

#### Scenario: Characters outside the value set are not a base64 failure

- **WHEN** a session prints `ESC ] 7501 ; state=done:msg=@@@ ESC \`
- **THEN** only the `msg` pair is dropped, and the root record is `done` with no message

#### Scenario: Control character in decoded text

- **WHEN** a session prints a report whose `title` decodes to text containing U+0007 or U+009B
- **THEN** no record is created or changed

### Requirement: Program status report limits

The daemon SHALL ignore the whole report, leaving every record as it was, when any of these limits is exceeded:

| Item | Limit |
|---|---|
| The whole sequence, from `ESC ]` through the terminator | 4096 bytes |
| Any key | 16 bytes |
| `msg` | 2732 bytes encoded, 2048 bytes decoded |
| `title` | 256 bytes encoded, 192 bytes decoded |
| `app` | 32 bytes |
| `id` | 128 bytes in total, 32 bytes per segment, 8 segments |

#### Scenario: Sequence too long

- **WHEN** a session prints a report of 4097 bytes from `ESC ]` through `ESC \`
- **THEN** no record is created or changed

#### Scenario: Decoded message too long

- **WHEN** a session prints a report whose `msg` decodes to 2049 bytes
- **THEN** no record is created or changed

#### Scenario: Long unknown key

- **WHEN** a session prints `ESC ] 7501 ; state=working:abcdefghijklmnopq=1 ESC \`, whose unknown key is 17 bytes
- **THEN** no record is created or changed

#### Scenario: Id too deep

- **WHEN** a session prints a report with `id=a/b/c/d/e/f/g/h/i`
- **THEN** no record is created or changed

#### Scenario: At the limit

- **WHEN** a session prints a report whose `title` decodes to exactly 192 bytes and whose `app` is exactly 32 bytes
- **THEN** the record is created with that title and app

### Requirement: Program status support query

When a session prints the support query `ESC ] 7501 ; ? ST` (with `BEL` or `ESC \` as the terminator) and program status is enabled, the daemon SHALL write exactly `ESC ] 7501 ; ?:states=idle,working,done,blocked,error:kinds=permission,question,auth ESC \` to that session's PTY, once per query. The daemon SHALL write the reply before it forwards the output that contained the query to any client, so the reply reaches the program before any reply the client's terminal engine makes to later bytes of the same output (for example `CSI c`). The daemon SHALL answer even when no client is attached. The daemon SHALL NOT write anything else about program status to a session's PTY, so a program cannot read records back through its terminal.

#### Scenario: Query answered

- **WHEN** a program in a session writes `ESC ] 7501 ; ? BEL`
- **THEN** the program reads `ESC ] 7501 ; ?:states=idle,working,done,blocked,error:kinds=permission,question,auth ESC \` from its terminal

#### Scenario: Reply comes before the device attributes

- **WHEN** a program writes `ESC ] 7501 ; ? ESC \` followed by `CSI c` while the app is attached and live
- **THEN** the program reads the program status reply before the app's device attributes reply

#### Scenario: No client attached

- **WHEN** a program queries while no client is attached to the session
- **THEN** the daemon still writes the reply

#### Scenario: Disabled

- **WHEN** `state.program_status` is `false` and a program queries
- **THEN** nothing is written to the session's PTY in reply

### Requirement: Program status records

The daemon SHALL keep, for each session, at most one record per `id`; a report without `id` is about the root record. A valid report whose state is not `clear` SHALL replace its record entirely, so a key the report leaves out is absent from the record afterwards. A `clear` report SHALL remove the record with its `id` and every record whose `id` starts with that `id` followed by `/`; a `clear` report without `id` SHALL remove every record of the session. The daemon SHALL NOT remove records when the program switches between the primary and alternate screens, on a soft reset (DECSTR, `CSI ! p`), or because a program has not repeated its report for any length of time.

#### Scenario: Replacement drops omitted keys

- **WHEN** a session reports `state=working:progress=40:msg=<base64 of "Building">` and then `state=working`
- **THEN** the root record is `working` with no progress and no message

#### Scenario: Clear removes descendants only

- **WHEN** a session has records `a`, `a/b`, `a/b/c`, and `a/bc`, and prints `ESC ] 7501 ; state=clear:id=a/b ESC \`
- **THEN** records `a/b` and `a/b/c` are removed, and records `a` and `a/bc` remain

#### Scenario: Clear everything

- **WHEN** a session with several records prints `ESC ] 7501 ; state=clear ESC \`
- **THEN** the session has no records

#### Scenario: Alternate screen

- **WHEN** a program reports `state=working`, enters the alternate screen, and leaves it again
- **THEN** the root record is still `working`

#### Scenario: Soft reset

- **WHEN** a session with a `working` record prints `CSI ! p`
- **THEN** the record remains

#### Scenario: No heartbeat

- **WHEN** a program reports `state=working` and prints nothing for 10 minutes
- **THEN** the root record is still `working`

### Requirement: Program status record lifetimes

When the shell in a session starts a new prompt (OSC 133 `A`), finishes a command (OSC 133 `D`), or exits, the daemon SHALL remove that session's `working`, `blocked`, and `idle` records and SHALL keep its `done` and `error` records. A full reset (RIS, `ESC c` outside any OSC sequence) SHALL remove every record of the session. Otherwise a `done` or `error` record SHALL remain until it is replaced or cleared.

When the shell starts a new command (OSC 133 `C` or Tabghostty's command report), the daemon SHALL mark that session's `done` and `error` records as seen, because the user has returned to the terminal. A seen record SHALL NOT be used for the session's status (「Session program status aggregate」), but SHALL stay a record: it still counts toward the record limit, still passes its `app` to its descendants, and is removed only as any other `done` or `error` record is. A report that replaces a seen record SHALL make a record that is not seen.

#### Scenario: Prompt removes working

- **WHEN** a program reports `state=working` and then exits, and the shell prints its prompt with OSC 133 `A`
- **THEN** the session has no records

#### Scenario: Done survives the prompt

- **WHEN** `cargo` reports `state=done`, exits, and the shell finishes the command with OSC 133 `D` and prints its prompt with OSC 133 `A`
- **THEN** the `done` record remains, and the session's status is `done`

#### Scenario: Next command hides done

- **WHEN** a session has a `done` record and the user runs `ls`, so the shell sends OSC 133 `C`
- **THEN** the `done` record remains as a seen record, and the session has no program status

#### Scenario: Seen record replaced

- **WHEN** a session has a seen `done` root record and the program reports `state=done` again
- **THEN** the session's status is `done`

#### Scenario: Full reset

- **WHEN** a session with `done`, `working`, and `error` records prints `ESC c`
- **THEN** the session has no records

### Requirement: Program status record limit

The daemon SHALL keep at most 256 records per session. When a report would add a record beyond that limit, the daemon SHALL first remove the record that was updated longest ago.

#### Scenario: Overflow

- **WHEN** a session has 256 records and a report creates a record with a new `id`
- **THEN** the record updated longest ago is removed, the new record exists, and the session has 256 records

### Requirement: Session program status aggregate

The daemon SHALL reduce a session's records to one status for the tab:

Only records that are not seen (「Program status record lifetimes」) take part:

1. If the root record exists and is not seen, use it.
2. Otherwise use the record whose state has the highest priority, in the order `blocked`, `error`, `working`, `done`, `idle`; among records with the same state, use the one updated most recently.
3. If the session has no records that are not seen, the session has no program status.

The status SHALL carry the chosen record's state, its `kind` when the state is `blocked`, its progress when the state is `working` or `blocked`, its decoded `msg` as the message, and its `app`. When the chosen record has no `app`, the status SHALL use the `app` of its nearest ancestor record that has one, seen or not, where the root record is an ancestor of every record.

#### Scenario: Root record wins

- **WHEN** a session has a root record `idle` and a record `a` that is `blocked`
- **THEN** the session's status is `idle`

#### Scenario: Priority without a root record

- **WHEN** a session has records `a` (`working`) and `b` (`error`) and no root record
- **THEN** the session's status is `error`

#### Scenario: Most recent among equals

- **WHEN** a session has records `a` and then `b`, both `working`, with messages `A` and `B`, and no root record
- **THEN** the session's status is `working` with message `B`

#### Scenario: App from an ancestor

- **WHEN** a session has a record `deploy` with `app=terraform` (`working`) and a record `deploy/us-east` without `app` (`blocked`), and no root record
- **THEN** the session's status is `blocked` with app `terraform`

### Requirement: Program status display text

Before a program's `msg` or `title` leaves the daemon (in `agent_state` frames, in the `sessions` list, or in `notify` frames), the daemon SHALL remove the invisible formatting characters U+061C, U+200B–U+200F, U+202A–U+202E, U+2060–U+2064, U+2066–U+2069, and U+FEFF. The daemon SHALL pass the text on as plain text and SHALL NOT interpret it as markup.

#### Scenario: Direction override removed

- **WHEN** a program reports a `msg` that decodes to `invoice` U+202E `fdp.exe`
- **THEN** the session's message is `invoicefdp.exe`

### Requirement: Program status settings

The daemon SHALL read `state.program_status` (default `true`) and `state.notify_on_done` (default `true`) from its configuration; a configuration without these keys SHALL use the defaults. While `state.program_status` is `false` or `state.enabled` is `false`, the daemon SHALL NOT answer support queries and SHALL ignore reports. When either setting changes to `false`, the daemon SHALL remove every record of every session. Changes made through `PATCH /api/config` SHALL take effect without restarting the daemon.

#### Scenario: Missing keys

- **WHEN** the daemon starts with a configuration file that has no `state.program_status` or `state.notify_on_done`
- **THEN** both are `true`, queries are answered, and reports are used

#### Scenario: Turned off while records exist

- **WHEN** a session has a `working` record and `state.program_status` is changed to `false`
- **THEN** the session has no records, its agent state comes from screen inference again, and later reports and queries are ignored

#### Scenario: State detection off

- **WHEN** `state.enabled` is `false` and a program queries and reports
- **THEN** no reply is written and no record is created

### Requirement: Program status attention notifications

When a session's agent state becomes `done` from a state other than `done` or `none`, the daemon SHALL send a `notify` frame with `kind` `agent_done`, `source` `program`, the agent's display name as `title`, and the status message as `body`, or `Done` when there is no message. When it becomes `error` from a state other than `error` or `none`, the daemon SHALL send a `notify` frame with `kind` `agent_error` and `body` set to the message, or `Error` when there is no message. These frames SHALL be sent only while `state.enabled`, `state.program_status`, and `state.notify_on_done` are all `true`, and SHALL pass through the same per-session first-wins deduplication (4 s) as the agent's stop hook and OSC 9/99/777 notifications. An `idle` state that comes from program status SHALL NOT send a `Ready for input` (`agent_idle`) frame, whatever `state.notify_on_idle` is. A `blocked` state that comes from program status SHALL follow `state.notify_on_blocked` as a screen-detected `blocked` does.

#### Scenario: Done with a message

- **WHEN** a Claude Code session reported `working` and then reports `state=done:msg=<base64 of "Refactor finished">`
- **THEN** one `notify` frame is sent with `kind` `agent_done`, `title` `Claude Code`, and `body` `Refactor finished`

#### Scenario: Done without a message

- **WHEN** a session goes from `working` to `done` by a report without `msg`
- **THEN** the `notify` frame's `body` is `Done`

#### Scenario: Error

- **WHEN** a session goes from `working` to `error` by a report without `msg`
- **THEN** one `notify` frame is sent with `kind` `agent_error` and `body` `Error`

#### Scenario: Old result on a new session

- **WHEN** a session's agent state goes from `none` directly to `done`
- **THEN** no `notify` frame is sent

#### Scenario: Stop hook and report together

- **WHEN** Claude Code's stop hook runs `tabghostty-daemon notify` and the same session reports `state=done` within 4 s
- **THEN** exactly one `notify` frame is sent for that session

#### Scenario: Turned off

- **WHEN** `state.notify_on_done` is `false` and a session goes from `working` to `done`
- **THEN** no `notify` frame is sent, and the `agent_state` frame still says `done`

#### Scenario: Reported idle

- **WHEN** `state.notify_on_idle` is `true` and a session goes from `working` to `idle` by a report
- **THEN** no `Ready for input` `notify` frame is sent

### Requirement: Program status capability announcement

The capability value `program_status` (defined for bundled-daemon「Capabilities announcement」) SHALL mean that the daemon answers program status support queries and uses reports for the session's agent state as this capability describes. The daemon SHALL list `program_status` in the `hello` frame and in `GET /api/capabilities` while `state.enabled` and `state.program_status` are both `true`, and SHALL omit it otherwise. When a configuration change adds `program_status` to the list or removes it, the daemon SHALL send a new `hello` frame with the current list to every connected client.

#### Scenario: Connect with the defaults

- **WHEN** the app opens a WebSocket connection to a daemon whose `state.enabled` and `state.program_status` are `true`
- **THEN** the `hello` frame's `caps` contains `program_status`, and `GET /api/capabilities` lists it too

#### Scenario: Turned off in the configuration

- **WHEN** `state.program_status` is `false`, or `state.enabled` is `false`
- **THEN** neither the `hello` frame nor `GET /api/capabilities` lists `program_status`

#### Scenario: Changed while connected

- **WHEN** a client is connected and `state.enabled` is changed from `true` to `false` through `PATCH /api/config`
- **THEN** the client receives a new `hello` frame whose `caps` does not contain `program_status`
