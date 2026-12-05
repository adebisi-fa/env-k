# core-process-management Specification

## Purpose

Defines how the desktop shell starts and supervises the local CLI core process that serves the UI over localhost HTTP, including health checks, crash recovery, and version upgrades.

## Requirements

### Requirement: Core process start on launch
The app SHALL start the bundled CLI core process during launch and SHALL NOT consider the app ready until the core process answers its health check on the local port (default 19047) within 60 seconds.

#### Scenario: Clean start
- **WHEN** the app launches with no core process running
- **THEN** the core process is started, passes its health check, and the UI becomes interactive

#### Scenario: Already-running core process
- **WHEN** the app launches while a compatible core process is already running
- **THEN** the app adopts it without starting a duplicate and notifies the UI that the core process is alive

### Requirement: Startup failure is visible
If the core process cannot be started or fails its health check, the app SHALL show a native error dialog containing the failure details instead of exiting silently.

#### Scenario: Core fails to start
- **WHEN** the core process cannot be started within the timeout
- **THEN** an error dialog is shown and the app does not proceed to the normal UI

### Requirement: Core process health monitoring
While running, the app SHALL poll the core process health check at a fixed interval and, when the process dies, SHALL notify the UI (core process lost), attempt a restart, and notify the UI when a core process is alive again.

#### Scenario: Core process killed
- **WHEN** the core process terminates unexpectedly
- **THEN** the UI receives a core-process-lost event and the app restarts the core process, after which the UI receives a core-process-alive event

### Requirement: Core process version upgrade
If a running core process reports a version older than the CLI bundled with the app, the app SHALL stop the old process (forcefully releasing its ports if a graceful stop fails) and start the bundled version.

#### Scenario: Stale core process
- **WHEN** the running core process version is older than the bundled CLI version
- **THEN** the old process is stopped and a core process of the bundled version answers the health check

### Requirement: Core process authentication
The app SHALL obtain the core process auth token from the OS keyring and SHALL make it available to the UI's requests to the core process via the window's User-Agent header.

#### Scenario: Authenticated UI session
- **WHEN** the UI issues requests to the core process after startup
- **THEN** the requests carry the auth token and the core process accepts them
