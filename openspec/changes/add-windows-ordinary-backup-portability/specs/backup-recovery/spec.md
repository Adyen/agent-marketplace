## ADDED Requirements

### Requirement: Ordinary Windows backups retain captured identity

Native Windows ordinary backup creation, listing and rotation SHALL compare identities captured through filesystem handles, not infer object identity from path metadata. Ordinary archives MUST use slash-separated member names and derive member metadata from the same observation as the identity used to authorize the payload. Operations MUST refuse a directory replacement detected by an identity check before descent, listing or retention. These checks do not exclude concurrent writers or guarantee detection of changes between checks.

#### Scenario: Windows ordinary backups archive nested files and rotate

- **WHEN** an ordinary Windows backup archives a managed directory containing a nested regular file
- **THEN** the archive contains that file's exact bytes and captured metadata under its slash-separated name and appears in the backup listing
- **AND** when two valid archives exceed the per-day retention cap, rotation removes the older archive and preserves the newer archive and its contents

#### Scenario: Windows ordinary backups refuse replaced directories

- **WHEN** a nested source directory or an ordinary listing or retention target is replaced after admission and before its identity is checked for descent, listing or retention on Windows
- **THEN** the operation returns a generation conflict without importing replacement bytes, listing replacement archives, or pruning the replacement
- **AND** the preserved original and replacement entries remain unchanged and a refused creation leaves no archive behind

#### Scenario: Windows failed archive cleanup preserves another hard link

- **WHEN** a Windows ordinary backup refuses a replaced source directory and its attempt-owned archive has a second hard link
- **THEN** cleanup removes the failed archive from the backup directory so it is not listed
- **AND** the other hard-link name still identifies the original archive object
