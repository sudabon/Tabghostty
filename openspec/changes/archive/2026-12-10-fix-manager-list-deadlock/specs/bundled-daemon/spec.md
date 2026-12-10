# Spec Delta

## ADDED Requirements

### Requirement: Session listing never stalls the daemon

Listing the sessions — for `GET /api/sessions`, for the WebSocket `sessions` frame, and for the daemon's own snapshot recording — SHALL complete even when other session operations run at the same moment: creating, duplicating, restarting, closing, reordering, or patching a tab, and a tab whose shell exits on its own. A listing SHALL NOT keep any of those operations from completing, and none of them SHALL keep a listing from completing. Each listing SHALL still hold every listed tab exactly once, in tab order, with the same fields as before.

#### Scenario: Closing tabs one after another

- **WHEN** a client closes four tabs in quick succession, each of whose shells exits as a result, while the daemon sends the updated session list to the connected clients
- **THEN** every close request is answered, and a following `GET /api/sessions` is answered with the remaining tabs

#### Scenario: A close arrives while a listing is in progress

- **WHEN** a session listing has started and, before it finishes, another client asks to close a tab
- **THEN** both the listing and the close complete, and the listing holds each tab it lists exactly once, in tab order

#### Scenario: Listing during a reorder

- **WHEN** a client reorders the tabs while another client lists the sessions
- **THEN** both complete, and the listing shows the tabs either all in the old order or all in the new order
