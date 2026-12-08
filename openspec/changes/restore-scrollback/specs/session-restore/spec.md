# Spec Delta

## ADDED Requirements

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
