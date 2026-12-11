## ADDED Requirements

### Requirement: Managed build failures surface a sanitized cause

When a managed refresh fails during registry revision build or stored archive reuse, the worker SHALL retain the stable `artifact_verification/<op>` failure code and record a concise, sanitized cause identifying the build or verification failure in both the worker warning log and the persisted attempt record exposed on `/api/v1/admin/attempts`. The sanitized cause MUST NOT expose credentials, tokens, raw temporary filesystem paths, or raw command output.

#### Scenario: Managed revision build failure records a sanitized cause without leaking secrets

- **WHEN** a managed refresh fails during `BuildRegistryRevisionWithAdvisory` or `ReuseStoredArchives` with an error containing a secret token or temporary filesystem path
- **THEN** the persisted attempt record and worker warning log MUST retain the `artifact_verification/<op>` failure code and include a sanitized cause describing the build or archive-reuse failure
- **AND** neither the persisted cause nor the worker warning log MUST contain the secret token, raw temporary path, or raw multiline command output
