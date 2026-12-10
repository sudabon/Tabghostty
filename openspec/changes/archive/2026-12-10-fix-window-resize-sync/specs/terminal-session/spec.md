# Spec Delta

## MODIFIED Requirements

### Requirement: All sessions share the window's grid size

Every session's terminal SHALL use the grid size of the window's terminal area, so that background output is laid out at the size it will be shown. When a session becomes live, and whenever the grid size changes, the client SHALL resize each live session's terminal and send a `resize` frame for each live session. When multiple grid-size updates occur back-to-back or while a session is busy processing heavy output, the client SHALL serialize propagation so that every session's terminal and its last sent `resize` frame converge to the latest grid size rather than being overwritten by an earlier size. When resizing a live session also produces terminal write-back effects (such as a mode 2048 in-band size report), the client SHALL enqueue the `resize` frame before those `input` frames so the daemon updates the PTY size before the in-band report reaches the program. When a session becomes active, the client SHALL send its current grid size again, because another client may have resized the PTY in the meantime.

#### Scenario: Window resized with background tabs

- **WHEN** three sessions are live and the user resizes the window
- **THEN** each of the three sessions receives one `resize` frame with the new grid size, and `stty size` in a background tab reports it

#### Scenario: Re-assert size on activation

- **WHEN** the browser client resized a session's PTY and the user then selects that tab in Tabghostty
- **THEN** Tabghostty sends a `resize` frame with its own grid size for that session

#### Scenario: Rapid grid changes converge to the latest size

- **WHEN** a live session is processing heavy output and the window's grid size changes from 120×40 to 60×20 and then back to 120×40
- **THEN** after propagation settles, the session's terminal grid is 120×40 and the last `resize` frame sent for that session is 120×40

#### Scenario: Resize frame precedes mode 2048 report

- **WHEN** a live session has enabled in-band resize reporting (`ESC[?2048h`) and the view's grid size changes from 60×20 to 120×40
- **THEN** the `resize` frame for 120×40 is sent before the `input` frame carrying the mode 2048 size report (`ESC[48;40;120;...t`)
