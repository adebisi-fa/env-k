# core-process-browser-access Specification

## Purpose

Defines the local core-process access model a browser-hosted UI needs: a configurable authentication mode, loopback-only listeners, authenticated shutdown, and the local support routes that replace desktop-shell IPC.

## Requirements

### Requirement: Configurable auth mode
The core process SHALL select its request-authentication mode from startup configuration, supporting `ua` (User-Agent token, default) and `token` (bearer token on HTTP requests and WebSocket handshakes).

#### Scenario: Default is UA parity
- **WHEN** the core process starts without an auth-mode setting
- **THEN** it accepts the 2.5.0 `EnvKey-Client|envk|<token>` User-Agent contract and rejects requests without a valid token, matching the parity fixtures

#### Scenario: Token mode rejects missing credentials
- **WHEN** the core process starts in token mode and a request arrives without a valid bearer token
- **THEN** it responds 401 and executes no action

#### Scenario: Token mode accepts bearer credentials
- **WHEN** the core process starts in token mode and a request carries the valid bearer token
- **THEN** it serves the request exactly as the equivalent UA-authenticated request

### Requirement: Loopback-only listeners
The core process SHALL bind its HTTP and WebSocket listeners to loopback addresses only.

#### Scenario: Off-host connection refused
- **WHEN** a host on the LAN attempts to connect to a core-process port
- **THEN** the connection is refused because no listener is bound to a non-loopback address

### Requirement: Authenticated shutdown in token mode
In token mode the core process SHALL require a valid token for every route except the liveness route `/alive`.

#### Scenario: Unauthenticated stop refused
- **WHEN** `GET /stop` is called in token mode without a valid token
- **THEN** the core process responds 401 and keeps running

### Requirement: Local UI support routes
The core process SHALL expose local routes for UI log forwarding and error reporting, replacing the desktop shell's IPC bridge for a browser-hosted UI.

#### Scenario: Log batch accepted
- **WHEN** an authenticated client posts a batch of log entries
- **THEN** the entries are appended to the desktop log file

#### Scenario: Error report triggered
- **WHEN** an authenticated client requests an error report with a message
- **THEN** the core process runs the installed CLI's error-report command with that message

#### Scenario: Unauthenticated support request refused
- **WHEN** a token-mode client posts to `/log` or `/report-error` without a valid token
- **THEN** the core process responds 401, writes no log entry, and starts no error-report process
