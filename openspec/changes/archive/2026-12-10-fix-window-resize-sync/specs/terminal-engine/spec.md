# Spec Delta

## MODIFIED Requirements

### Requirement: Resize with cell pixel size

The terminal engine SHALL support resizing to a new column and row count together with the cell size in physical (device) pixels, and SHALL report that pixel size in response to size queries such as `CSI 14 t` and `CSI 16 t` as well as in mode 2048 in-band size reports emitted during resize. While a resize is executing, the size reported by the terminal engine SHALL already reflect the requested dimensions; if the resize fails, the previously reported dimensions and cell pixel size SHALL be preserved unchanged.

#### Scenario: Retina cell size report

- **WHEN** the terminal is resized to 80×24 with a cell size of 16×34 device pixels and `ESC[16t` is written
- **THEN** the write-back reply reports a cell height of 34 and width of 16

#### Scenario: Mode 2048 in-band size report on resize

- **WHEN** `ESC[?2048h` has been written to a 60×20 terminal and the terminal is resized to 120×40 with a cell size of 16×34 device pixels
- **THEN** the write-back effect produced by the resize contains `ESC[48;40;120;1360;1920t`

#### Scenario: Failed resize preserves previous reported size

- **WHEN** an 80×24 terminal with a cell size of 16×34 device pixels receives an invalid resize (such as 0 columns or 70000 columns)
- **THEN** the resize throws an error, and a subsequent `ESC[18t` and `ESC[16t` still report 24×80 cells and 34×16 device pixels
