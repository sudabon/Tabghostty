# Spec Delta

## MODIFIED Requirements

### Requirement: Grid size follows the view

The terminal grid size SHALL be computed from the view size minus a 4-point inner padding, divided by the cell size derived from the font (advance width and line height, rounded to device pixels). While the window is undergoing a live drag resize, intermediate view-size changes SHALL be deferred without emitting intermediate grid changes or `resize` frames; as soon as the live resize ends, the terminal SHALL be resized to the final grid size immediately and, when the session is live and the final grid size differs from the previously applied grid, a single `resize` frame SHALL be sent. For view-size changes outside a live window drag (such as toggling the sidebar, changing font size, zooming/tiling, or programmatic resizing), after the view size stops changing for 50 ms, the terminal SHALL be resized and, when the session is live and the grid size changed, a `resize` frame SHALL be sent. The cell size SHALL be given to the terminal in device pixels. Moving the window between displays with different scale factors SHALL recompute the cell size.

#### Scenario: Window resize

- **WHEN** the user resizes the window and stops
- **THEN** within 100 ms a single `resize` frame with the new cols and rows is sent and `stty size` in the shell reports the same values

#### Scenario: Live window drag defers intermediate resizes until drag ends

- **WHEN** the user drags the window border through several intermediate sizes (pausing longer than 50 ms mid-drag) and then releases the mouse at a new final size
- **THEN** no `resize` frame is sent during the drag, and upon ending the live resize a single `resize` frame for the final cols and rows is sent immediately

#### Scenario: Live drag returning to the starting grid sends no resize

- **WHEN** the user starts a live window drag, shrinks the window mid-drag, and returns it to a size producing the same grid before releasing the mouse
- **THEN** no `resize` frame is sent during or after the drag

#### Scenario: Non-live resize keeps the 50 ms debounce

- **WHEN** the terminal view's size changes outside a live window drag (for example, collapsing the sidebar or changing font size)
- **THEN** the grid change is applied after the 50 ms debounce and a `resize` frame is sent if the grid changed

#### Scenario: Unchanged grid

- **WHEN** the view size changes by less than one cell
- **THEN** no `resize` frame is sent

#### Scenario: Display change

- **WHEN** the window moves from a Retina display to a non-Retina display
- **THEN** glyphs are re-rasterized for the new scale and the cell pixel size reported to the terminal changes accordingly
