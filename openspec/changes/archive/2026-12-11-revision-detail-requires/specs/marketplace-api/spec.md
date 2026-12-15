# marketplace-api Specification Delta

## MODIFIED Requirements

### Requirement: Resource detail exposes prerequisites

The latest resource detail response and the revision-by-digest response SHALL include `requires` exactly when the requested revision is indexed: an empty array when it declares none, and omitted when it is unindexed. Each entry SHALL carry the declared kind and name and the stored, credential-redacted `registry` and `path` hints. An entry SHALL include `resolved` with the target's registry slug, kind, and name only when all of the following hold. The target registry is the requiring registry when there is no registry hint, or otherwise the registry of the same Marketplace whose slug, or failing that whose ID, equals the hint. The target has a current-head occurrence. When a `path` hint is present, the target's source root equals the normalized hint. The target's own resource detail request would succeed for the same caller. The source root is the single root of the target's registry occurrence that contains the target's source path. When no single root qualifies, the source path is unknown, or the hint is absolute, escaping, or otherwise unsafe, the path hint is unmatched. A hidden target MUST be indistinguishable from a missing one. Revision-by-digest responses MUST NOT include `required_by`, and search and revision-list responses MUST NOT include `requires` or `required_by`.

#### Scenario: Indexed revision lists its prerequisites

- **WHEN** a caller requests the latest detail of an indexed resource that declares prerequisites
- **THEN** the response MUST list them in declaration order with their declared kinds, names, and redacted hints

#### Scenario: Indexed revision without prerequisites returns an empty list

- **WHEN** a caller requests the latest detail of an indexed resource that declares no prerequisites
- **THEN** `requires` MUST be an empty array

#### Scenario: Unindexed revision omits prerequisites

- **WHEN** a caller requests the latest detail of an unindexed revision
- **THEN** the response MUST omit `requires`

#### Scenario: Unhinted prerequisite resolves in the same registry

- **WHEN** a prerequisite has no registry hint and a visible resource with its kind and name is in the requiring registry's current head
- **THEN** its entry MUST include `resolved` naming that resource

#### Scenario: Registry hint resolves by slug within the same Marketplace

- **WHEN** a prerequisite's registry hint equals the slug or ID of another registry of the same Marketplace whose current head has a visible matching resource
- **THEN** its entry MUST include `resolved` naming that registry's resource

#### Scenario: Hidden or missing target is unresolved

- **WHEN** the matching target is absent, outside the current head, or would not be returned by its own detail request for the caller
- **THEN** the entry MUST omit `resolved` identically in each case

#### Scenario: Path hint must equal the derived source root

- **WHEN** a prerequisite's path hint equals the single occurrence root containing the target's source path
- **THEN** the entry MUST include `resolved`

#### Scenario: File prefix or ambiguous root does not satisfy a path hint

- **WHEN** a path hint names a directory prefix of the target's source path that is not its source root, or nested roots make the source root ambiguous, or the source path is unknown
- **THEN** the entry MUST omit `resolved`

#### Scenario: Revision detail lists its indexed prerequisites

- **WHEN** a caller requests a revision by digest whose revision is indexed, including a non-latest revision
- **THEN** the response MUST include `requires` for that revision in declaration order resolved under the resource-detail resolution rules
- **AND** MUST omit `required_by`
- **AND** MUST omit `requires` when the requested revision is unindexed

#### Scenario: Search and revision responses are unchanged

- **WHEN** a caller searches resources or lists revisions
- **THEN** those responses MUST NOT include `requires` or `required_by`
- **AND** a revision-by-digest response MUST NOT include `required_by`
