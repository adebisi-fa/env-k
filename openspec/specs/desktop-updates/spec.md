# desktop-updates Specification

## Purpose

Defines how the desktop app keeps itself up to date: checking a signed update feed, informing the user, downloading and verifying updates, and restarting into the new version.

## Requirements

### Requirement: Periodic update check
The app SHALL check the configured update feed periodically after startup and, when a newer version is available, notify the UI with the available version and its release notes.

#### Scenario: Newer version published
- **WHEN** the feed advertises a version newer than the running one
- **THEN** the UI receives an update-available event with the version and notes

#### Scenario: Up to date
- **WHEN** the feed advertises no newer version
- **THEN** the app continues running unchanged and a manual check reports "up to date"

### Requirement: Update download with progress
After the user chooses to install an update, the app SHALL download the update bundle and report progress to the UI until complete, and SHALL report failures as an update-error event without corrupting the running app.

#### Scenario: Download in progress
- **WHEN** an update download is running
- **THEN** the UI receives progress events with transferred and total sizes

#### Scenario: Download fails
- **WHEN** the download fails (network or server error)
- **THEN** the UI receives an update-error event and the current app remains usable

### Requirement: Signed update verification
An update bundle SHALL be verified against the update public key compiled into the app before installation; a bundle that fails verification MUST NOT be installed.

#### Scenario: Forged update
- **WHEN** the feed points to a bundle whose signature does not verify
- **THEN** installation is refused and the app reports an update error

### Requirement: Restart into updated version
After a successful install, the app SHALL restart into the new version when the user requests it, and the running version afterwards SHALL be the installed one.

#### Scenario: Apply update
- **WHEN** the user confirms applying a downloaded update
- **THEN** the app quits and the updated version starts
