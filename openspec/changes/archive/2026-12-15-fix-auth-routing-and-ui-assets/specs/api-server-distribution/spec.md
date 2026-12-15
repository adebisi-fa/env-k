# Spec Delta

## ADDED Requirements

### Requirement: Web UI asset serving and cache

The Go server SHALL serve the hosted `/ui/` web UI without returning `index.html` for missing asset paths. It SHALL set revalidation caching for the unhashed `index.js` entrypoint so browsers fetch updated bundles after deployment, while content-hashed assets may cache long term.

#### Scenario: Missing source map returns 404

- **WHEN** a client requests `/ui/index.js.map` and no such file exists in the UI bundle
- **THEN** the server responds 404 and does not return `index.html`

#### Scenario: Missing script asset returns 404

- **WHEN** a client requests a missing `/ui/*.js` file
- **THEN** the server responds 404 instead of the SPA fallback

#### Scenario: Unhashed index.js revalidates

- **WHEN** the server returns `/ui/index.js`
- **THEN** its `Cache-Control` header requires revalidation rather than a one-week fresh cache

#### Scenario: Application route still loads

- **WHEN** a client requests the UI root or an extensionless application path under `/ui/`
- **THEN** the server serves `index.html` with no-cache semantics as before
