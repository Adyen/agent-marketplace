# marketplace-publication Specification

## Purpose
Defines expected-head validation and verified no-op retry behavior for legacy registry publication, preserving current resource assessments and transactional metadata integrity.

## Requirements

### Requirement: Legacy publication validates its expected head

A legacy registry publication MUST validate its expected effective registry head within the metadata transaction before changing current resource assessments or other publication metadata. A stale expectation, including an empty expectation after initialization, MUST return a conflict unless every requested metadata item is already current and the request is a verified no-op. Refusals MUST preserve all visible metadata. Publication-identity retries SHALL retain their existing contract. A legacy same-commit retry with a matching head expectation SHALL remain valid.

#### Scenario: Stale same-commit assessment is refused

- **GIVEN** a resource revision at the current registry commit has a reject assessment
- **WHEN** a legacy publication for that same commit supplies an allow assessment and an outdated or empty expected head
- **THEN** publication MUST return `store.ErrConflict`
- **AND** the current assessment, registry head and assessment history MUST remain unchanged

#### Scenario: Valid same-commit retry preserves the assessment

- **GIVEN** a legacy publication has initialized the registry head
- **WHEN** the same publication is retried with the matching current expected head
- **THEN** publication SHALL succeed and retain its current assessment

### Requirement: Publication repairs archive-digest drift on identical content

A registry publication that stages a resource revision whose content digest
matches an existing published revision of the same resource but whose archive
digest differs, and whose stored archive cannot be reused under "Republishing
identical content reuses the stored archive", SHALL publish successfully. The
publication MUST upload the newly built resource artifact, update the stored
archive digest for that revision within the publication transaction, and
retain the previously published artifact. License and description SHALL remain
immutable for an unchanged content digest. The publication MUST NOT return a
publication conflict for this case, and the repaired revision MUST serve the
new archive digest to consumers.

#### Scenario: Drifted archive digest republishes without conflict

- **GIVEN** a published resource revision with content digest C and archive
  digest A1
- **AND** the stored archive cannot be reused because the stored revision has
  no stored placeholder-form archive or the newly built artifact differs from
  it ignoring the archive digest
- **WHEN** a publication stages the same resource with content digest C and
  archive digest A2
- **THEN** publication MUST succeed
- **AND** the revision's stored archive digest MUST be A2
- **AND** the artifact content-addressed by A1 MUST remain downloadable
- **AND** the revision's license and description MUST remain unchanged

#### Scenario: Drifted license or description still conflicts

- **GIVEN** a published resource revision with content digest C
- **WHEN** a publication stages the same resource with content digest C and
  a different license or description
- **THEN** publication MUST return a conflict
- **AND** the stored revision MUST remain unchanged

### Requirement: Failed refresh attempts record their cause

A failed managed refresh attempt SHALL persist a stable failure code and a
sanitized cause message, and the scheduled worker SHALL log the cause for the
failed attempt. The failure code and cause MUST be exposed on the admin
attempts surface for that registry. The sanitized cause MUST NOT contain raw
command output or credentials.

#### Scenario: Failed publication records the conflict cause

- **WHEN** a managed refresh attempt fails because publication returns a
  conflict
- **THEN** the attempt record MUST carry a stable failure code and a
  sanitized cause identifying the conflict
- **AND** the worker log line for that attempt MUST include the cause
- **AND** the admin attempts surface MUST expose the failure code and cause

#### Scenario: Acquisition failure records a sanitized cause

- **WHEN** a managed refresh attempt fails during acquisition
- **THEN** the attempt record MUST carry a stable failure code and a
  sanitized cause that excludes raw command output

### Requirement: Publication stores the placeholder archive with the final archive

A registry publication that stages a mirror resource artifact SHALL store its
placeholder-form archive under the placeholder key derived from the archive
digest, alongside the final archive. A placeholder archive whose bytes do not
hash to the digest it is keyed by MUST be refused without changing metadata.

#### Scenario: Publication stores placeholder with final archive

- **WHEN** a mirror registry publication stages a resource artifact
- **THEN** the publication MUST store the final archive under its archive digest
- **AND** the placeholder-form archive under its placeholder key
- **AND** a publication whose placeholder bytes do not hash to the archive digest MUST be refused

### Requirement: Republishing identical content reuses the stored archive

A registry publication that stages a resource whose content digest already has
a stored revision SHALL reuse that revision's archive digest and final archive
when the newly built artifact is equal to the stored one ignoring its archive
digest. The reused archive MUST NOT be re-encoded, and the registry revision
manifest digest, occurrence, and resource occurrences MUST be rebuilt to carry
the reused archive digest.
A stored revision without a stored placeholder-form archive SHALL NOT be reused,
because its final archive cannot be verified without re-encoding; the newly built
archive and its placeholder are published instead.

#### Scenario: Identical content republished under another toolchain keeps its archive digest

- **GIVEN** a stored resource revision built by one Go toolchain with its placeholder-form archive stored
- **WHEN** a publication from another Go toolchain stages the same content
- **THEN** publication MUST succeed
- **AND** the stored archive digest MUST be reused
- **AND** the registry revision manifest digest MUST be the one derived from the reused archive digest

#### Scenario: Stored archive without a placeholder is not reused

- **GIVEN** a stored resource revision with no stored placeholder-form archive whose archive digest differs from the newly built archive
- **WHEN** a publication stages the same content
- **THEN** publication MUST succeed
- **AND** the revision MUST carry the newly built archive digest and its placeholder-form archive

#### Scenario: Drifted content still publishes a new archive

- **GIVEN** a stored resource revision whose manifest differs from the newly built artifact ignoring its archive digest
- **WHEN** a publication stages that resource
- **THEN** the newly built archive digest MUST be used
- **AND** the existing archive-digest repair scenario MUST apply

### Requirement: Publication indexes resource prerequisites

Publication SHALL record, for every skill, command, and subagent revision, the prerequisites declared in its `metadata.requires` in declaration order, using the same prerequisite syntax and malformed-declaration handling as catalog discovery. A malformed declaration MUST NOT fail publication. Hook, MCP server, and collection revisions SHALL record no prerequisites. A revision published before prerequisite indexing SHALL remain unindexed until a later publication of the same content records its prerequisites, and an unindexed revision MUST NOT be reported as having no prerequisites. A later publication that records different prerequisites for an already indexed revision MUST be rejected as conflicting immutable metadata. Recorded `registry` and `path` hints MUST be credential-redacted before storage.

#### Scenario: Declared prerequisites are indexed in declaration order

- **WHEN** a published skill declares several valid prerequisites
- **THEN** its revision MUST record them in declaration order with their kinds, names, and hints

#### Scenario: Malformed prerequisite declaration does not fail publication

- **WHEN** a published resource declares a malformed prerequisite
- **THEN** publication MUST succeed
- **AND** the revision MUST record only the prerequisites that catalog discovery accepts

#### Scenario: Revision published before indexing stays unindexed

- **WHEN** a revision was stored before prerequisite indexing existed
- **THEN** the revision MUST be treated as unindexed rather than as declaring no prerequisites
- **AND** a later publication of the same content MUST record its prerequisites

#### Scenario: Conflicting prerequisites for an indexed revision are rejected

- **WHEN** a publication records prerequisites that differ from those already indexed for the same revision
- **THEN** publication MUST reject the conflicting metadata

#### Scenario: Credential-bearing hints are stored redacted

- **WHEN** a published prerequisite has a credential-bearing registry or path hint
- **THEN** the stored hint MUST be credential-redacted

### Requirement: Place publication uses an explicit assessed profile

A scoped package SHALL select an exact profile identity explicitly.
Ingestion MUST recompute the payload and mapping digests and profile
binding from admitted input, not trust sidecar digest claims or accept
Marketplace assessment authority from Git or directory sources.
Publication MUST verify agreement between the revision, assessment and
artifact manifest before changing visible metadata.

#### Scenario: Unbound or inconsistent place publication preserves the prior publication

- **WHEN** a scoped package publication lacks an explicit profile selection,
  the exact selected profile is unavailable, or the assessment, revision
  and verified artifact disagree
- **THEN** the server MUST refuse publication and leave the prior visible
  publication unchanged

### Requirement: Profile inspection addresses are immutable for one profile digest

At an existing resource coordinate and profile byte-digest inspection address, a SourceID-only change that would produce a different inspection manifest MUST refuse atomically. A fresh client using the old lock MUST continue to retrieve the original manifest. Reassessment with the same manifest and publication at a new profile byte digest remain permitted.

#### Scenario: SourceID-only change preserves the original inspection manifest

- **GIVEN** a profile has been published at a resource coordinate and profile byte-digest inspection address, and a client has locked its original manifest
- **WHEN** a publication changes only the SourceID at that same address and would produce a different inspection manifest
- **THEN** publication MUST refuse atomically without changing the visible registry head, assessment, or inspection manifest
- **AND** a fresh client using the old lock MUST retrieve the original manifest and profile bytes
- **AND** reassessment with the same manifest and publication at a new profile byte digest MUST remain permitted

### Requirement: Invalid resource imports do not block publication

Marketplace registry ingest SHALL report and omit resources with isolated authoring errors it recognizes rather than aborting the registry revision. Mirror collections with malformed manifests, invalid member declarations, unresolved or unsupported references, or cyclic dependencies SHALL be omitted along with collections that depend on them. Each omitted collection SHALL produce a structured warning and a non-fatal catalog diagnostic identifying the collection by name or source path and a safe reason. Independent valid resources and collections SHALL still publish. If no resources remain after these omissions, ingest MUST refuse the revision and preserve the prior publication. Registry-level discovery and source-boundary failures, cancellation, and internal integrity failures remain fatal.

#### Scenario: Reindex publishes valid content beside invalid resources

- **WHEN** a mirror registry reindex contains invalid resource imports beside independent valid resources and collections
- **THEN** ingest SHALL publish the independent valid resources and collections but omit each invalid resource import and every collection that depends on one
- **AND** each omitted collection SHALL be named in a structured warning and non-fatal catalog diagnostic with a safe reason
- **AND** malformed individual resources SHALL be reported without preventing independent valid content from publishing

#### Scenario: No valid resources preserves publication

- **WHEN** mirror ingest omits every resource because of recognized authoring errors
- **THEN** ingest MUST refuse the registry revision
- **AND** the previous publication MUST remain current

#### Scenario: Ingest cancellation remains fatal

- **WHEN** ingest is canceled while invalid resource imports are being isolated
- **THEN** ingest MUST return the cancellation error rather than report a partial revision

### Requirement: Managed build failures surface a sanitized cause

When a managed refresh fails during registry revision build or stored archive reuse, the worker SHALL retain the stable `artifact_verification/<op>` failure code and record a concise, sanitized cause identifying the build or verification failure in both the worker warning log and the persisted attempt record exposed on `/api/v1/admin/attempts`. The sanitized cause MUST NOT expose credentials, tokens, raw temporary filesystem paths, or raw command output.

#### Scenario: Managed revision build failure records a sanitized cause without leaking secrets

- **WHEN** a managed refresh fails during `BuildRegistryRevisionWithAdvisory` or `ReuseStoredArchives` with an error containing a secret token or temporary filesystem path
- **THEN** the persisted attempt record and worker warning log MUST retain the `artifact_verification/<op>` failure code and include a sanitized cause describing the build or archive-reuse failure
- **AND** neither the persisted cause nor the worker warning log MUST contain the secret token, raw temporary path, or raw multiline command output

### Requirement: Factory catalog publication

Hosted refresh SHALL discover `.factory-plugin/marketplace.json` throughout configured roots, resolving local entries relative to the catalog under existing containment policies. Each valid package SHALL remain one scanned, integrity-bound plugin revision. Refresh SHALL also publish discoverable Factory resources and eligible collections at its root under ordinary standalone naming, duplicate, analysis and acquisition rules.

#### Scenario: Nested Factory catalog

- **WHEN** `teams/.factory-plugin/marketplace.json` lists `./development/plugins/golden-path` with a Factory manifest and bundled resources
- **THEN** refresh MUST make `plugin/golden-path` and its standalone skills searchable without relocating the catalog
- **AND** a change to a bundled file MUST change the package revision and subject the changed content to existing Marketplace analysis

#### Scenario: Standalone selection from a Factory package

- **WHEN** a mirrored Factory package provides a skill, an MCP server and a collection referencing standalone resources
- **THEN** users MUST be able to select the individual resources or collection without installing the plugin
- **AND** selecting the plugin MUST NOT implicitly select standalone coordinates

#### Scenario: Invalid catalog sibling

- **WHEN** a malformed package or out-of-scope catalog entry appears alongside a valid package and independent resources
- **THEN** refresh MUST omit the invalid entry, expose a safe operator diagnostic and retain the valid results without reading outside allowed scope
- **AND** cancellation and internal publication errors MUST NOT be downgraded to isolated authoring warnings

### Requirement: Independent resources take precedence over Factory package resources

When standalone resources share a registry, kind and name, refresh SHALL prefer a resource outside Factory packages over one discovered inside a package, regardless of root or directory order. Within each group the ordinary duplicate rules SHALL apply. The plugin SHALL retain its own member.

#### Scenario: Independent skill wins in either root order

- **WHEN** a registry contains an independent `skill/review` and a Factory plugin with a different `skill/review` in another root
- **THEN** syncing `skill/review` MUST install the independent content whether the package root is first or last
- **AND** installing the plugin MUST still deliver the packaged content
