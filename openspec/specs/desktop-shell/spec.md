# desktop-shell Specification

## Purpose

Defines the observable shell behavior of the envk desktop app: its main window, application menu, single-instance rule, and per-platform lifecycle.

## Requirements

### Requirement: Main window presentation
The app SHALL open one main window sized to about 95% of the primary display work area (capped at 1400x800), never smaller than 850x650, centered, with the title "envk".

#### Scenario: First launch
- **WHEN** the app starts with no prior window state
- **THEN** the main window appears centered at the capped work-area size and shows the bundled UI

#### Scenario: Small display
- **WHEN** the app starts on a display whose work area is smaller than 850x650
- **THEN** the window opens at the minimum size 850x650

### Requirement: Bundled UI only
The main window SHALL load only UI bundled with the app or served by the app's own local core process; it MUST not navigate to or load remote (non-local) web content.

#### Scenario: Normal start
- **WHEN** the app finishes startup
- **THEN** the displayed UI originates from app-bundled files or the local core process and no remote document is loaded in the main window

### Requirement: Single instance
The app SHALL allow a single running instance; launching a second instance SHALL focus the existing window instead of opening another.

#### Scenario: Second launch attempt
- **WHEN** the user launches the app while an instance is already running
- **THEN** no second window appears and the existing window is shown and focused

### Requirement: Platform quit and reopen behavior
On Windows and Linux the app SHALL quit when the last window is closed. On macOS the app SHALL stay alive with no window and SHALL recreate the main window when the dock icon is clicked.

#### Scenario: Last window closed on Linux
- **WHEN** the user closes the only window on Linux
- **THEN** the app process exits

#### Scenario: Dock click after closing window on macOS
- **WHEN** all windows are closed on macOS and the user clicks the dock icon
- **THEN** a new main window opens showing the UI

### Requirement: Application menu entries
The application menu SHALL contain a disabled item showing the app version and a "Check for Updates" item that triggers an immediate update check.

#### Scenario: Manual update check from menu
- **WHEN** the user selects "Check for Updates"
- **THEN** the app performs an update check and reports availability or "up to date" to the user
