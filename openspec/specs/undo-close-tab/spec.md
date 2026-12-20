# undo-close-tab Specification

## Purpose
Lets a user bring back a tab they closed by mistake: the bundled daemon keeps a closed session alive but hidden for a short grace period and then remembers a few recently closed tabs in memory, and the app reopens the most recent one from the File menu.

## Requirements

### Requirement: Undo close grace period setting

The daemon SHALL read the grace period from the `undo_close.grace_seconds` setting, an integer number of seconds. When the key is missing, the value SHALL be `10`. A value of `0` SHALL mean that closed sessions are not kept alive (no grace period). A configuration change through `PATCH /api/config` whose value is below `0` or above `300` SHALL be rejected like other invalid settings. A value below `0` or above `300` read from the configuration file SHALL be used as `0` or `300` respectively. A change to the value SHALL apply to sessions closed after the change; a session already hidden SHALL keep the deadline it got when it was closed.

#### Scenario: Default

- **WHEN** the configuration file has no `undo_close` key
- **THEN** `GET /api/config` reports `undo_close.grace_seconds` as `10`

#### Scenario: Explicit zero survives

- **WHEN** the configuration file sets `undo_close.grace_seconds` to `0` and the daemon restarts
- **THEN** the value is still `0`

#### Scenario: Out of range

- **WHEN** a client sends `PATCH /api/config` with `{"undo_close": {"grace_seconds": 301}}`
- **THEN** the daemon responds `400` as for other invalid settings and the value does not change

### Requirement: Closing a session hides it during the grace period

When a client closes a session with `DELETE /api/sessions/{id}`, the session's shell has not exited, and `undo_close.grace_seconds` is greater than `0`, the daemon SHALL respond as it does today (`204`) but SHALL NOT end the session: it SHALL hide the session until the grace period that started at the request has passed, leaving the PTY open and every process in it running. Hiding a session SHALL remove it from the session list and SHALL broadcast the updated `sessions` frame. Hiding SHALL end every client's attachment to the session; a client that wants the session's output after it is reopened SHALL attach again.

#### Scenario: Running agent is hidden, not ended

- **WHEN** a session is running `claude` and a client sends `DELETE /api/sessions/{id}` with the default grace period
- **THEN** the response is `204`, the session disappears from `GET /api/sessions` and the broadcast `sessions` frame, and the `claude` process is still running

#### Scenario: Closing the last visible session

- **WHEN** the only visible session is closed
- **THEN** `GET /api/sessions` returns an empty list while the closed session stays hidden for the grace period

### Requirement: Hidden sessions are invisible to clients

While a session is hidden, the daemon SHALL treat it as absent for every client-facing operation except those defined by this capability: it SHALL NOT appear in `GET /api/sessions` or in `sessions` frames, it SHALL NOT be accepted in the ids of `PUT /api/sessions/order`, and the per-session REST routes and the WebSocket `attach`, `input`, and `resize` messages SHALL respond or behave as they do for an unknown session id. The daemon SHALL NOT send `output`, `replay`, `state`, `agent_state`, or `notify` frames for a hidden session. No notification of any kind (a terminal notification sequence, a report to `POST /api/sessions/{id}/notify`, or an agent state transition) SHALL be sent for a hidden session, neither while it is hidden nor later because of something that happened while it was hidden.

#### Scenario: No notification while hidden

- **WHEN** a hidden session's agent changes from `working` to `blocked`, its program prints an OSC 9 notification, and its Stop hook posts to `POST /api/sessions/{id}/notify`
- **THEN** no `notify` frame is sent for the session, and the hook report is answered as for a session that no longer exists

#### Scenario: No late notification after reopening

- **WHEN** a hidden session's agent becomes `blocked` while hidden, and the session is reopened within the grace period while still `blocked`
- **THEN** no `notify` frame is sent for that `blocked` state, and the reopened session's `agent_state` in the `sessions` frame is `blocked`

#### Scenario: Input to a hidden session

- **WHEN** a client sends an `input` message with the id of a hidden session
- **THEN** nothing is written to the session's PTY

#### Scenario: Deleting a hidden session again

- **WHEN** a client sends `DELETE /api/sessions/{id}` for a session that is already hidden
- **THEN** the daemon responds as it does for an unknown session id and the session stays hidden until its deadline

### Requirement: Hidden sessions keep running

While a session is hidden, the daemon SHALL keep reading its PTY and SHALL keep writing the output to the session's ring buffer and screen model, so that a client attaching after a reopen receives the output produced while the session was hidden, within the ring buffer's size. The daemon SHALL keep tracking the session's state, working directory, and agent state, and, when it keeps resume records (agent-resume), SHALL keep updating and clearing the session's resume record as for a visible session.

#### Scenario: Output while hidden is visible after reopening

- **WHEN** a session prints `before`, is closed, prints `during` while hidden, and is reopened within the grace period
- **THEN** a client that attaches to the reopened session receives a replay containing both `before` and `during`

#### Scenario: Agent finishes while hidden

- **WHEN** a hidden session's agent goes from `working` to `idle` and the session is reopened within the grace period
- **THEN** the reopened session's `agent_state` is `idle` and no notification is sent for the transition

### Requirement: Hidden sessions are not recorded for restore

The daemon SHALL NOT record a hidden session in the restore snapshot (session-restore), and a session that becomes hidden SHALL drop out of the snapshot at the next comparison, as a closed tab does. When the daemon stops while sessions are hidden, it SHALL end them together with the visible sessions, SHALL NOT include them in the snapshot written at shutdown, and SHALL NOT bring them back on its next start.

#### Scenario: Hidden agent tab leaves the snapshot

- **WHEN** a recorded `claude` tab is closed and stays hidden past the next snapshot comparison
- **THEN** the snapshot written at that comparison has no entry for it

#### Scenario: Daemon stops during the grace period

- **WHEN** a `claude` tab is closed and the daemon is stopped gracefully two seconds later
- **THEN** the `claude` process ends, the snapshot written at shutdown has no entry for the tab, and no tab is created for it on the next start

### Requirement: End of the grace period

When a hidden session's grace period passes, the daemon SHALL end it as an immediate close does (its shell receives `SIGHUP` and the PTY is closed) and SHALL move it to the recently closed list. When a hidden session's shell exits before the grace period passes, the daemon SHALL move it to the recently closed list at once. In both cases the session SHALL stay absent from the session list.

#### Scenario: Grace period passes

- **WHEN** a session running a shell is closed with `undo_close.grace_seconds` set to `2` and three seconds pass
- **THEN** the shell has received `SIGHUP` and exited, and `GET /api/sessions/closed` lists the session as not hidden

#### Scenario: Shell exits while hidden

- **WHEN** a hidden session's shell exits one second after the session was closed
- **THEN** `GET /api/sessions/closed` lists the session as not hidden immediately, without waiting for the rest of the grace period

### Requirement: Which closes are remembered

Only sessions closed with `DELETE /api/sessions/{id}` SHALL be hidden or remembered. A session whose tab closes on its own because of `close_tab_on_clean_exit` SHALL be removed as today and SHALL NOT enter the hidden state or the recently closed list; neither SHALL a session replaced by `POST /api/sessions/{id}/restart`. When the session being closed has already exited, or when `undo_close.grace_seconds` is `0`, the daemon SHALL end the session at once, as before this capability existed, and SHALL add it to the recently closed list without hiding it.

#### Scenario: Grace period disabled

- **WHEN** `undo_close.grace_seconds` is `0` and a client closes a session running `npm run dev`
- **THEN** the process receives `SIGHUP` immediately as before, the session leaves the list, and `GET /api/sessions/closed` lists it as not hidden

#### Scenario: Exited tab goes straight to the list

- **WHEN** a client closes a session whose shell has exited
- **THEN** the session is ended at once and is listed by `GET /api/sessions/closed` as not hidden

#### Scenario: Auto-closed tab is not remembered

- **WHEN** a shell exits cleanly with `close_tab_on_clean_exit` true and its tab closes on its own
- **THEN** `GET /api/sessions/closed` does not list it and `POST /api/sessions/reopen-closed` does not reopen it

### Requirement: Recently closed list

For each session that leaves the hidden state or is closed without hiding, the daemon SHALL keep an entry holding the former session id, working directory, memo, notification mute, the position the tab had when it was closed, the agent ID detected for it at that moment (empty when none), the resume record it held at that moment (agent-resume, when the daemon keeps resume records), and the time of the close request. The daemon SHALL keep at most 10 such entries; when an eleventh is added, the entry with the oldest close time SHALL be dropped. Hidden sessions SHALL NOT count toward this limit. The list SHALL exist in the daemon's memory only: it SHALL NOT be written to disk and SHALL be empty after the daemon restarts.

#### Scenario: Limit of ten

- **WHEN** eleven exited sessions are closed one after another
- **THEN** `GET /api/sessions/closed` lists the ten most recently closed and not the first

#### Scenario: Not kept across daemon restarts

- **WHEN** a session is closed, its grace period passes, and the daemon is restarted
- **THEN** `GET /api/sessions/closed` returns an empty list and no file in the support directory contains the entry

### Requirement: List closed tabs

The daemon SHALL answer an authenticated `GET /api/sessions/closed` with `200` and a JSON body `{"closed": [...]}` listing every hidden session and every entry of the recently closed list, most recently closed first. Each item SHALL carry `id` (the session id, or the former session id for an entry), `cwd`, `memo`, `agent`, `closed_at` (the time of the close request, RFC 3339), `hidden` (true for a hidden session), and `resumable` (true when a resume record is kept for it). The response SHALL NOT contain the content of any resume record. The route SHALL be authenticated like every other `/api` route.

#### Scenario: Hidden and remembered tabs

- **WHEN** an exited tab at `/a` is closed and then a running tab at `/b` is closed within the grace period
- **THEN** the response lists `/b` with `hidden: true` first and `/a` with `hidden: false` second

#### Scenario: Nothing closed

- **WHEN** no session has been closed since the daemon started
- **THEN** the response is `{"closed": []}`

### Requirement: Reopen the most recently closed tab

The daemon SHALL answer an authenticated `POST /api/sessions/reopen-closed` by reopening the hidden session or recently closed entry whose close request is the most recent, removing it from the closed tabs, broadcasting the updated `sessions` frame, and responding `200` with the reopened session's `SessionInfo`. A hidden session SHALL be reopened as the same session: the same id, the same PTY, and the same running processes. A reopened tab SHALL be placed at the position it had when it was closed, or last when the list is now shorter than that position. When there is nothing to reopen, the daemon SHALL respond `404` and SHALL change nothing.

#### Scenario: Reopen within the grace period

- **WHEN** tabs A, B, and C are open, B is closed, and `POST /api/sessions/reopen-closed` is sent within the grace period
- **THEN** the response carries B's id, the session list is A, B, C, and B's processes are the ones that were running before the close

#### Scenario: Most recent first

- **WHEN** tab B and then tab C are closed, and two reopen requests are sent
- **THEN** the first reopens C and the second reopens B

#### Scenario: Nothing to reopen

- **WHEN** `POST /api/sessions/reopen-closed` is sent and no session is hidden or remembered
- **THEN** the daemon responds `404` and the session list is unchanged

### Requirement: Reopening from the recently closed list

Reopening an entry of the recently closed list SHALL create a new session in the entry's working directory with the entry's memo and notification mute, and SHALL then give it a command as follows, once its shell is ready (as for a restored tab, session-restore):

- When the entry holds a resume record that agent-resume would accept for restoring a tab, the daemon SHALL run that record's command in the new session.
- Otherwise, when the entry's agent has a resume command (session-restore "Resume command resolution"), the daemon SHALL type that command on the input line without a newline, so it does not run until the user presses Enter.
- Otherwise the daemon SHALL type nothing.

When the entry's working directory no longer exists, the new session SHALL start in the home directory and the daemon SHALL type nothing into it. Reopening SHALL NOT depend on `restore.enabled`.

#### Scenario: Resume record runs

- **WHEN** a `claude` tab whose resume record is `claude --resume 0f1c…` is closed, its grace period passes, and the user reopens it
- **THEN** a new session starts in the tab's directory with its memo and runs that `claude --resume` command

#### Scenario: Without a resume record the command is only placed

- **WHEN** a `claude` tab without a resume record is closed, its grace period passes, and the user reopens it
- **THEN** a new session starts in the tab's directory with `claude --continue` on its input line, and nothing runs until the user presses Enter

#### Scenario: Plain shell tab

- **WHEN** a tab with no detected agent is closed, its grace period passes, and the user reopens it
- **THEN** a new session starts in the tab's directory and nothing is typed into it

#### Scenario: Directory removed

- **WHEN** a `claude` tab's directory is deleted after its grace period passed and the user reopens it
- **THEN** a new session starts in the home directory and nothing is typed into it

### Requirement: Undo close capability value

The daemon SHALL include the capability value `undo_close` (bundled-daemon "Capabilities announcement") whenever it provides `POST /api/sessions/reopen-closed` and `GET /api/sessions/closed`, including when `undo_close.grace_seconds` is `0`. A client SHALL use these routes only on a connection whose capabilities contain `undo_close`; without it, the client SHALL behave as before this capability existed.

#### Scenario: Announced with the default settings

- **WHEN** a client connects to a daemon with this capability and the default settings
- **THEN** the `hello` frame's `caps` and the `GET /api/capabilities` response both contain `undo_close`

#### Scenario: Announced without a grace period

- **WHEN** `undo_close.grace_seconds` is `0`
- **THEN** `caps` still contains `undo_close`

### Requirement: Reopen a closed tab from the app

When the user chooses 閉じたタブを開く (keyboard-shortcuts "Reopen closed tab shortcut"), the app SHALL send `POST /api/sessions/reopen-closed` and SHALL make the returned session active with keyboard focus once the daemon's `sessions` frame lists it, as for a duplicated tab. When the daemon responds `404`, the app SHALL show a short message that there is no closed tab to reopen and SHALL NOT change the active tab. When the request fails otherwise, the app SHALL show the error. When the current connection's capabilities do not contain `undo_close`, the app SHALL NOT send the request.

#### Scenario: Reopen and select

- **WHEN** the user closes the active tab by mistake and presses Command-Shift-T within the grace period
- **THEN** the tab returns to the sidebar at its former position, becomes active, and shows the output it produced before and after the close

#### Scenario: Nothing to reopen

- **WHEN** the user presses Command-Shift-T and the daemon responds `404`
- **THEN** a short message says there is no closed tab to reopen and the active tab does not change

### Requirement: Reopened tabs keep their size

Reopening an entry of the recently closed list (see "Reopening from the recently closed list") SHALL create the new session's terminal at the size the closed tab had when it was closed, before the new session's shell starts, so a command run or typed into it sees that size from the start. When that size is not known, or either dimension is outside 1 to 10000, the new session SHALL be created at the default size of a new session, 120 columns and 40 rows. Reopening a hidden session during its grace period SHALL keep that session and its size as they are.

#### Scenario: Resume record runs at the closed tab's size

- **WHEN** a `claude` tab of 176 columns and 63 rows whose resume record is `claude --resume 0f1c…` is closed, its grace period passes, and the user reopens it
- **THEN** the new session's terminal is 176 columns and 63 rows from the moment its shell starts, and the `claude --resume` command runs at that size

#### Scenario: Plain shell tab

- **WHEN** a tab with no detected agent and a size of 150 columns and 50 rows is closed, its grace period passes, and the user reopens it
- **THEN** the new session's terminal is 150 columns and 50 rows

#### Scenario: Reopened during the grace period

- **WHEN** a tab of 176 columns and 63 rows is closed and reopened before its grace period passes
- **THEN** the same session comes back at 176 columns and 63 rows

### Requirement: Reopened tabs retain group membership

The daemon SHALL remember a closed tab's group ID alongside its former position during the grace period and in the in-memory recently closed list. Reopening SHALL use the existing position rule and rejoin that group if it still exists. If the group has been dissolved, or the tab was ungrouped, the tab SHALL reopen ungrouped. Recreating a group with the same name SHALL NOT reassign the tab. A hidden or recently closed tab SHALL NOT appear in the live group membership or the restore file.

#### Scenario: Reopen in the grace period

- **WHEN** the user closes the only tab of a group, renames the empty group and reopens the tab within the grace period
- **THEN** the same session and running processes return in the renamed group

#### Scenario: Reopen after the grace period

- **WHEN** a grouped tab is reopened from the recently closed list after its grace period
- **THEN** the new session rejoins the original group if it still exists and follows the existing recently closed command rules

#### Scenario: Group no longer exists

- **WHEN** a user closes a tab, dissolves its group, creates a group with the same name and reopens the tab
- **THEN** the tab reopens under 「未分類」
