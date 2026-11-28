# app-shell Specification

## Purpose
Defines the native application frame around the terminal: window, menus, startup and error presentation, and how quitting relates to the daemon.

## Requirements

### Requirement: Main window

On launch the app SHALL open one main window that shows the active session's terminal. The window title SHALL be `<directory> — Tabghostty`, where `<directory>` is the last path component of the active session's working directory (`~` for the home directory or an empty value, `/` for the root), or `Tabghostty` when there is no active session.

The window's frame (position and size) SHALL be remembered across launches:

- The app SHALL save the frame whenever the user moves or resizes the window, so the frame is kept however the app quits (closing the window, Command-Q, or closing the last tab).
- On the next launch, the window SHALL open with the saved frame, before the app connects to the daemon. This applies to the connecting and startup failure screens as well.
- When no frame has been saved, the window SHALL open at 1100×720 points, centered on the main screen.
- When the saved frame lies on a display that is no longer connected, the window SHALL open on a connected display with the saved size, limited to that display.

#### Scenario: Title follows directory

- **WHEN** the active session's working directory is `/Users/me/projects/app`
- **THEN** the window title is `app — Tabghostty`

#### Scenario: Frame restored

- **WHEN** the user moves and resizes the window, quits, and relaunches
- **THEN** the window reopens at the same position and size

#### Scenario: Frame restored after closing the window

- **WHEN** the user resizes the window to 900×600, closes it with the close button (which quits the app), and relaunches
- **THEN** the window reopens at 900×600 at the same position

#### Scenario: First launch

- **WHEN** the app is launched with no saved frame
- **THEN** the window opens at 1100×720 points, centered on the main screen

#### Scenario: Saved on a disconnected display

- **WHEN** the window was last placed on an external display that is disconnected before the next launch
- **THEN** the window opens on a connected display with its saved size and is fully visible

### Requirement: Quitting keeps the daemon running

Closing the last window SHALL quit the app. Quitting the app SHALL NOT stop the daemon or any session.

#### Scenario: Close and reopen

- **WHEN** the user closes the window while a long-running command is running and later relaunches the app
- **THEN** the command is still running and its output is shown after replay

### Requirement: Application menu

The app SHALL provide an application menu with About, Hide, Hide Others, Show All, and Quit items with their standard key equivalents.

#### Scenario: Quit shortcut

- **WHEN** the user presses Command-Q
- **THEN** the app quits and the daemon keeps running

### Requirement: Startup failure screen

If the app cannot read the configuration, detect or start the daemon, or load the daemon's configuration, the window SHALL show a startup failure screen with the error message (never containing the auth token) and a retry action that repeats startup.

#### Scenario: Retry after starting the daemon manually

- **WHEN** startup failed because the daemon could not be reached, the user starts it, and chooses retry
- **THEN** the app connects and shows the terminal

### Requirement: Transient error messages

Error frames from the daemon and failed user-initiated requests SHALL be shown as a transient, non-modal message in the window that disappears after 5 seconds or when dismissed.

#### Scenario: Attach overflow notice

- **WHEN** an `attach_overflow` error frame arrives
- **THEN** its message is shown transiently while the session re-attaches

### Requirement: Application icon

The app bundle SHALL include an application icon generated from the repository's icon source, shown in the Dock, Finder, and the app switcher.

#### Scenario: Dock icon

- **WHEN** Tabghostty.app is launched from `/Applications`
- **THEN** the Dock shows the Tabghostty icon rather than the generic application icon

### Requirement: Version information in About

The About panel SHALL show the Tabghostty version and the revision of the bundled daemon in the app.

#### Scenario: Check bundled daemon

- **WHEN** the user opens About Tabghostty
- **THEN** the panel shows the app version and the bundled daemon revision recorded at build time
