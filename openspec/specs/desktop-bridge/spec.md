# desktop-bridge Specification

## Purpose

Defines the narrow native API the desktop UI may use (the `window.electron` bridge): file dialogs, quit, log forwarding, error reporting, and event delivery — and the isolation of the UI from anything beyond it.

## Requirements

### Requirement: Native file and directory selection
The UI SHALL be able to request a native save-file dialog, open-file dialog, and open-directory dialog, and receive the chosen path (or nothing if cancelled).

#### Scenario: Choose export file
- **WHEN** the UI requests a save-file dialog with a title and default path and the user picks a file
- **THEN** the UI receives the chosen absolute path

#### Scenario: Cancel dialog
- **WHEN** the user cancels any of the three dialogs
- **THEN** the UI receives no path and continues without error

### Requirement: Application quit request
The UI SHALL be able to request that the app quit.

#### Scenario: Quit from UI
- **WHEN** the UI invokes quit
- **THEN** the app terminates its process and stops the core process

### Requirement: UI log forwarding
The UI SHALL be able to send batches of log entries to the desktop shell, which appends them to the desktop log file.

#### Scenario: Log batch delivered
- **WHEN** the UI forwards a batch of log entries
- **THEN** the entries appear in the desktop log file

### Requirement: Error reporting via CLI
The UI SHALL be able to trigger an error report, which runs the installed CLI's core error-report command with the message, and SHALL be able to show a native error dialog with a message.

#### Scenario: Report error
- **WHEN** the UI reports an error with a message
- **THEN** the CLI error-report command runs with that message

#### Scenario: CLI missing
- **WHEN** an error report is requested but no CLI binary can be found
- **THEN** the failure is logged and the UI is not crashed

### Requirement: Event delivery to the UI
The shell SHALL deliver asynchronous events to the UI for: update available, update progress, update complete, update error, core process alive, and core process lost. The UI SHALL be able to register and replace handlers for each.

#### Scenario: Handler receives event
- **WHEN** the shell emits an event that the UI registered a handler for
- **THEN** the handler runs with the event payload

### Requirement: Renderer isolation
The UI process SHALL have no native access (filesystem, process execution, shell) beyond the bridge API; the bridge MUST expose only the operations defined in this capability.

#### Scenario: No direct native access
- **WHEN** UI code attempts to use Node/Electron-style native APIs directly
- **THEN** no such API is available in the UI context
