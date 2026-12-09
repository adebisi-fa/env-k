# ui-browser-transport Specification

## Purpose

How a browser-hosted <envk> UI establishes and uses a session with the local
core process without a desktop shell: a one-time pairing step and a
bearer-token transport for HTTP and WebSocket.

## Requirements

### Requirement: Browser pairing step
When the UI runs in a browser (no desktop bridge), it SHALL present a pairing
step that accepts the operator's pairing token (printed by `envk core token`)
and keep it only for the browsing session.

#### Scenario: First browser load without a token
- **WHEN** the UI loads in a browser with no stored pairing token
- **THEN** it shows a pairing form instead of waiting on the UA contract, and the submitted token is stored in `sessionStorage` (never `localStorage`)

#### Scenario: Reload within the session
- **WHEN** the UI reloads while a pairing token is stored
- **THEN** it authenticates without re-prompting

#### Scenario: Wrong token
- **WHEN** the core rejects the submitted token
- **THEN** the UI shows the pairing form again with an error and clears the stored value

### Requirement: Bearer transport to the core
The browser UI SHALL authenticate core HTTP requests with `Authorization:
Bearer <token>` and the local WebSocket handshake with `?token=<token>`,
because browsers cannot set WebSocket headers.

#### Scenario: HTTP dispatch
- **WHEN** the UI dispatches an action in browser mode
- **THEN** the request to the core carries the bearer header and the response matches the UA-mode equivalent

#### Scenario: WebSocket state updates
- **WHEN** the UI opens the local state socket in browser mode
- **THEN** the handshake URL carries the token query parameter and full-state updates stream as in UA mode

### Requirement: Desktop mode unchanged
The desktop shell's UA-token contract SHALL remain the default path; pairing
UI must never appear inside the desktop window.

#### Scenario: Desktop launch
- **WHEN** the UI loads with the Tauri bridge present
- **THEN** it uses the existing UA flow with no pairing step and no behavior change
