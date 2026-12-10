# Spec Delta

## ADDED Requirements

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
