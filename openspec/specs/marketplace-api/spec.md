# marketplace-api Specification

## Purpose
Defines the public Marketplace protocol surface shared by the server, CLI, and generated clients: the OpenAPI contract, the capabilities and well-known discovery documents, the wire vocabulary of selectable resource kinds, the analyzer finding-code catalog, and the artifact and collection-manifest wire formats.

## Requirements

### Requirement: OpenAPI contract

The repository SHALL contain a canonical OpenAPI 3.0.3 document describing the
public Marketplace API.

#### Scenario: OpenAPI document declares the Marketplace paths and schemas

- **WHEN** the canonical OpenAPI document at `api/openapi.yaml` is parsed as
  YAML
- **THEN** it MUST contain at least the discovery, catalog, search, registry,
  resource, revision, manifest, assessment, inspection, content, artifact,
  browser, and health paths:
  - `/.well-known/agent-marketplace.json`
  - `/api/v1/capabilities`, `/api/v1/catalog`, `/api/v1/instance`, `/api/v1/search`
  - `/api/v1/registries`, `/api/v1/registries/{registry}`,
    `/api/v1/registries/{registry}/history`,
    `/api/v1/registries/{registry}/occurrences/{commit}`
  - `/api/v1/resources/{registry}/{kind}/{name}`, its `/revisions` and
    `/revisions/{revision}` children, and the revision's `/inspection`,
    `/inspection/content`, and `/inspection/content/{digest}` children
  - `/api/v1/manifests/{registry-revision}`
  - `/api/v1/assessments/sha256/{digest}`, `/api/v1/inspection/sha256/{digest}`,
    `/api/v1/content/sha256/{digest}`, `/api/v1/artifacts/sha256/{digest}`
  - `/r/{registry}/{kind}/{name}` and `/r/{registry}/{kind}/{name}/revisions/{revision}`
  - `/healthz`
- **AND** it MUST contain the schemas `Capabilities`, `WellKnown`, `Marketplace`,
  `Registry`, `RegistryOccurrence`, `ExactRegistryOccurrence`, `SearchResult`,
  `ResourceListItem`, `ResourceRevision`, `ResourceAssessment`,
  `AssessmentFinding`, `ResourceOccurrence`, `Revocation`, `ResourceCoordinate`,
  `InspectionManifest`, `InspectionFile`, and the `Catalog*` projection schemas

#### Scenario: Inspection content routes serve the public media types

- **WHEN** the canonical OpenAPI document declares the success responses of
  the inspection content routes (`/api/v1/content/sha256/{digest}`, a
  revision's `/inspection/content`, and its `/inspection/content/{digest}`
  child)
- **THEN** their media types MUST be exactly the fixed public media-type set
  of the inspection projection

### Requirement: Capabilities document and wire vocabulary

A Marketplace SHALL serve a capabilities document declaring its API major
versions, artifact schema versions, selectable resource kinds, acquisition
modes, and optional server features. The server, CLI, and generated clients
SHALL share one wire vocabulary of selectable resource kinds.

The `target-profile-place-v1` feature SHALL extend that vocabulary with the
virtual `target-profile` kind and scoped package kinds whose target and local
kind are declared in the exact assessed profile. Requests opt in with
`X-Agent-Marketplace-Features: target-profile-place-v1`. The base
`resource_kinds` enum SHALL remain unchanged. Without the opt-in, legacy
discovery, search and selection MUST retain the base vocabulary: filter
place-only records before pagination and refuse selection of those records
instead of returning a manifest with unsupported member kinds. Cacheable
responses that vary by opt-in MUST distinguish the two representations.

#### Scenario: Capabilities document matches the OpenAPI contract

- **WHEN** the capabilities document of a Marketplace instance is produced for a plugin-aware client
- **THEN** it MUST declare the API major versions `["v1"]`
- **AND** the artifact schema versions `["v1"]`
- **AND** its resource kinds MUST match the `resource_kinds` enum declared in
  the canonical OpenAPI document

#### Scenario: Released v5 clients retain hosted access

- **WHEN** a released v5 client without plugin support queries a Marketplace with a mixed catalog
- **THEN** discovery and capabilities MUST expose the six previously supported kinds and search MUST exclude plugins before pagination
- **AND** the client MUST still be able to find and install existing resources

#### Scenario: Capabilities document declares acquisition modes and server features

- **WHEN** the capabilities document of a Marketplace instance is produced
- **THEN** it MUST declare the index-only and mirror acquisition modes
- **AND** it MUST advertise the catalog projection contract
  (`catalog-projection-v1alpha1`) as a server feature

#### Scenario: Selectable resource kinds

- **WHEN** the base selectable resource kind vocabulary is inspected
- **THEN** it MUST contain `skill`, `command`, `subagent`, `hook`, `mcpserver`,
  `collection`, `plugin` in that order
- **AND** exactly those values MUST be selectable without the place feature;
  non-selectable kinds such as `rule` MUST be rejected

#### Scenario: Bidirectional kind conversion

- **WHEN** Marketplace wire kind values are converted to and from the
  harness-neutral resource representation
- **THEN** the `skill`, `command`, `subagent`, `hook`, and `mcpserver` kinds
  MUST map in both directions
- **AND** conversion into the harness-neutral representation MUST reject
  virtual kinds, scoped place kinds and unknown values

#### Scenario: Place discovery does not change legacy discovery

- **WHEN** an instance advertises `target-profile-place-v1` and serves both
  legacy and place resources
- **THEN** a legacy request MUST see only the base kinds and compatible
  selections, with totals and pages computed from that set
- **AND** an opted-in request MUST also be able to discover and select the
  virtual profile and packages assessed against it

### Requirement: Well-known discovery document

A Marketplace SHALL serve a well-known discovery document that maps its
browser routes back to the API base and instance ID, exposing browser route
templates only when a browser base is configured.

#### Scenario: Well-known document exposes browser templates only when configured

- **WHEN** the well-known discovery document is produced without a browser
  base
- **THEN** it MUST omit the browser base and browser route templates
- **AND WHEN** it is produced with a browser base
- **THEN** it MUST expose the browser base plus the latest and exact browser
  route templates
- **AND** the canonical OpenAPI document MUST keep the browser fields of the
  well-known schema optional so existing clients remain conformant

### Requirement: Analyzer finding codes

The Marketplace security-analyzer finding-code catalog SHALL define stable
finding codes, and a Markdown catalog shipped beside the analyzer SHALL
document each code.

#### Scenario: Code catalog parity

- **WHEN** the finding-code catalog is listed
- **THEN** every finding code MUST appear in the Markdown catalog
- **AND** every code MUST use the `marketplace.find.` prefix
- **AND** the code set MUST contain no duplicates

### Requirement: Canonical artifact format

A resource artifact SHALL be a deterministic `tar.gz` archive under artifact
schema v1 containing:

- `manifest.json` with schema, kind, name, revision, digests, provenance, and
  optional capabilities/findings
- `resource/<kind>.json` canonical payload
- optional `assets/<relative-path>` files
- optional `licenses/<relative-path>` files
- optional `support/<url-escaped-relative-path>` files carrying the declared
  support bytes and executable modes of a mirrored skill or hook; declared paths
  may be flat or nested and are url-escaped into member names

`support/` members remain within artifact schema v1 but change the archive
digest. The archive digest is encoding evidence, not revision identity: a
revision whose content digest is unchanged MAY carry a repaired archive
digest produced by a newer artifact encoding, and the Marketplace repairs
such a revision in place while retaining the previously published artifact
(see the `marketplace-publication` capability). Clients predating `support/`
members fail canonical digest validation on such archives rather than
silently installing them. A client whose locked Marketplace record pins an
archive digest that the current revision metadata for the same content digest
no longer carries MUST refresh the lock's archive evidence and re-acquire
the resource artifact, reporting the refresh, rather than failing closed; a
last-good installation is preserved when re-acquisition fails.

#### Scenario: Canonical artifact round-trip

- **WHEN** a resource artifact is built from any materialized resource kind
  (`skill`, `command`, `subagent`, `hook`, or `mcpserver`)
- **THEN** encoding MUST produce a deterministic `tar.gz` archive and an
  archive digest
- **AND** decoding MUST restore the manifest, payload, assets, licenses, and
  support files
- **AND** content-digest, archive-digest, and archive validation MUST pass for
  the decoded artifact

#### Scenario: Payload contains resource name

- **WHEN** a resource artifact is built from a resource
- **THEN** the canonical `resource/<kind>.json` payload MUST contain the
  resource name

#### Scenario: Security rejection during decode

- **WHEN** a `tar.gz` containing absolute paths, `..` path components,
  symlinks, hard links, or device/special files is decoded
- **THEN** decoding MUST fail before the unsafe entry is accepted

#### Scenario: Oversized resource rejection

- **WHEN** archive validation runs with a payload or asset exceeding the
  configured archive limits
- **THEN** it MUST fail with an error identifying the oversized resource

#### Scenario: Archive digest verification catches archive tampering

- **WHEN** archive digest verification runs on a resource artifact whose
  manifest `archive_digest` does not match its canonical archive
- **THEN** it MUST fail with an archive digest mismatch
- **AND** when raw archive bytes that differ from the canonical archive are
  supplied without a verified placeholder-form archive, it MUST fail even if
  the manifest digest is correct
- **AND** an untampered encoded artifact MUST verify

#### Scenario: Same-content revision carries a repaired archive digest

- **WHEN** a published resource revision's artifact encoding changes so that
  the same content digest yields a new archive digest
- **THEN** the revision MUST remain identified by its content digest
- **AND** the Marketplace MUST serve the repaired archive digest as the
  revision's archive digest
- **AND** the previously published artifact MUST remain content-addressed and
  downloadable

#### Scenario: Locked archive evidence refreshes on identical content

- **WHEN** a locked Marketplace record pins an archive digest and the fetched
  revision metadata for the identical content digest carries a different
  archive digest
- **THEN** the client MUST refresh the lock's archive evidence to the fetched
  archive digest and re-acquire the resource artifact
- **AND** the client MUST report the refresh rather than fail resolution
- **AND** the lock's content digest for the resource MUST remain unchanged

#### Scenario: TUI sync and update report the refresh non-fatally

- **WHEN** the interactive TUI runs a sync or update and a locked
  Marketplace record pins an archive digest that the fetched revision
  metadata for the identical content digest no longer carries
- **THEN** the TUI MUST persist the refreshed archive evidence to the
  writable lock and report the refresh as a non-fatal
  `marketplace.archive-evidence-refreshed` warning visible in the
  diagnostics view
- **AND** a healthy sync or update without drift MUST complete without a
  refresh warning or lock write
- **AND** a failed re-acquisition or a lock managed by a read-only scope
  MUST fail closed, preserving the last-good installation and the
  unchanged lock

### Requirement: Collection manifest format

A collection manifest SHALL be a standalone, deterministic JSON manifest for
virtual collection revisions. Collection manifests are not tar archives.

#### Scenario: Collection manifest round-trip

- **WHEN** a collection manifest is built from a collection
- **THEN** encoding MUST produce a compact JSON payload and a content digest
- **AND** decoding followed by verification MUST reproduce and verify the
  digest

#### Scenario: Deterministic ordering

- **WHEN** members and includes are encoded
- **THEN** `members` MUST be sorted by `kind` then `name`
- **AND** `includes` MUST be sorted lexicographically
- **AND** repeated encoding MUST produce identical bytes and digests

#### Scenario: Content digest excludes the digest field

- **WHEN** a collection manifest payload is verified
- **THEN** verification MUST recompute the digest with `content_digest`
  cleared
- **AND** a tampered `content_digest` value MUST fail verification

### Requirement: Mirrored hooks carry integrity-bound support files

Mirror acquisition MUST package flat adjacent support files selected by the
source-layout hook policy, excluding native aggregate definitions, at their
plugin-relative `hooks/` paths. Their relative paths, bytes, and executable modes
MUST be bound into the canonical hook content revision. Consumers MUST verify
declaration membership and integrity before installation and on the captured
bytes used for materialization. Support changes MUST produce new content
revisions, without rewriting existing content. Nested source directories and
other plugin directories remain unsupported and MUST have an achievable remedy.

#### Scenario: Mirrored hook support installation

- **GIVEN** a mirrored hook references an adjacent plugin-root script
- **WHEN** a consumer resolves and materializes it at repository or machine scope
- **THEN** its support bytes and executable mode MUST be installed in the target's per-source, per-hook support directory using the configured native installation mode
- **AND** the command MUST refer to the installed script, and verified cached resolution MUST work offline

#### Scenario: Mirrored hook support integrity

- **GIVEN** a mirrored hook declares support files
- **WHEN** a declared file is missing, bytes or executable mode differ, an undeclared file is present, or a declaration names a native definition
- **THEN** resolution MUST refuse before staging or materializing the hook

#### Scenario: Canonical null extra is not a native extension

- **GIVEN** a canonical hook contains the serializer's null `Extra` field
- **WHEN** it is decoded for target compilation
- **THEN** that reserved null field MUST NOT cause an otherwise supported hook to be refused
- **AND** targets already accepting the canonical hook MUST retain their existing native projection bytes
- **AND** actual unknown fields MUST retain their existing preservation and target-refusal rules

#### Scenario: Mirrored hook support safe publication

- **GIVEN** adjacent hook support files in a registry repository
- **WHEN** publication reads those files
- **THEN** reads MUST remain bounded within the acquisition root and refuse symlinks, multiply linked files, special files, and oversized files without altering external bytes

#### Scenario: Mirrored hook support revision changes

- **GIVEN** a published hook with support files
- **WHEN** support bytes or executable mode change
- **THEN** publication MUST produce a new content revision without changing the old artifact

#### Scenario: Legacy mirrored script hook refusal

- **GIVEN** a legacy mirrored hook references an adjacent plugin-root script without packaged support
- **WHEN** a consumer resolves the hook
- **THEN** resolution MUST fail with `marketplace.hook.support-missing`
- **AND** support-free hooks without plugin-root asset references MUST remain usable

#### Scenario: Mirrored hook support materialization refusal

- **GIVEN** declared hook support is unavailable, tampered, names a native definition, or comes from index-only acquisition
- **WHEN** materialization consumes the resolved resource
- **THEN** it MUST refuse with `materialize.compile.error` and `materialize.hook.support-refused` before emitting the hook or support output, preserving the previous installation

#### Scenario: Mirrored hook support shell safety

- **GIVEN** an installed support path contains spaces or shell metacharacters
- **WHEN** its plugin-root reference is translated, including before, after, or inside nested command substitutions
- **THEN** the installed command MUST execute that literal script without executing path text as shell substitution

#### Scenario: Mirrored hook support unowned destination refusal

- **GIVEN** an installed hook support destination lacks both manifest ownership and durable native support proof
- **WHEN** the mirrored hook is materialized again
- **THEN** materialization MUST refuse with `materialize.hook.support-conflict` before updating its aggregate, even when support bytes are identical

#### Scenario: Mirrored hook support acquisition containment

- **GIVEN** a resource directory has a symlinked ancestor below the acquisition root
- **WHEN** publication reads declared support
- **THEN** it MUST refuse with `marketplace.ingest.hook-support-unsafe` and leave external bytes unchanged

#### Scenario: Mirrored hook support publication diagnostic

- **GIVEN** a hook references assets outside the flat adjacent-file policy
- **WHEN** the Marketplace publishes its revision
- **THEN** publication MUST report `marketplace.ingest.hook-support-unavailable`, while support-free hooks remain publishable without that diagnostic

#### Scenario: Mirrored hook support unsupported reference refusal

- **GIVEN** a mirrored command references a nested source directory, another plugin directory, or a dynamic plugin-root expression
- **WHEN** a consumer resolves the hook
- **THEN** it MUST refuse with `marketplace.hook.support-unsupported` and recommend retaining the Git source

#### Scenario: Mirrored hook support catalog aliases

- **GIVEN** a command uses any plugin-root spelling declared by the shipped harness catalogs, braced or bare
- **WHEN** its mirrored support is validated
- **THEN** missing and unsupported support references MUST receive the same refusal as the canonical spelling
- **AND** variables not declared by those catalogs MUST NOT be mistaken for plugin roots

#### Scenario: Mirrored hook support stable offline refusal

- **GIVEN** verified cached evidence produced a deterministic missing or unsupported support refusal online
- **WHEN** the consumer resolves it offline
- **THEN** it MUST retain the same refusal code without downloading the artifact again

#### Scenario: Mirrored hook support cache independent installation

- **GIVEN** a mirrored hook is installed with support files
- **WHEN** the Marketplace acquisition cache is deleted
- **THEN** its command MUST still execute from installed support on every target and scope
- **AND** deselection MUST remove its owned support files

#### Scenario: Mirrored hook support independent sources

- **GIVEN** two mirrored sources supply same-named hooks with different same-named scripts
- **WHEN** both hooks are materialized
- **THEN** each command MUST execute its own installed script without a collision

#### Scenario: Unsafe hook support does not block valid resources

- **GIVEN** a registry contains a valid skill and a hook with an unsafe adjacent file, even one not directly referenced by its command
- **WHEN** the Marketplace publishes the registry
- **THEN** it MUST skip the affected hook with `marketplace.ingest.hook-support-unavailable` and publish the valid skill without reading external bytes
- **AND** collections requiring the skipped hook MUST be withheld without blocking unrelated resources

#### Scenario: Mirrored hook support drift

- **GIVEN** an installed mirrored hook loses its owned support script
- **WHEN** `sync --check` runs
- **THEN** it MUST report drift with a nonzero exit without recreating the script
- **AND** a subsequent sync MUST restore the script and successful execution

### Requirement: Current reported installation counts

The Marketplace SHALL derive adoption from distinct reporting Installation IDs whose latest complete inventory observation is no older than 30 days. A resource SHALL count at most once per Installation ID and resource coordinate, including observations of the same coordinate through both Git and Marketplace acquisition. Legacy Git observations SHALL contribute only through unambiguous matches between telemetry registry identities and Marketplace registry origins. Explicit hosted observations SHALL contribute only when their Marketplace instance ID matches the serving Marketplace and their registry ID is known to that Marketplace. Counts describe enabled configuration, not verified materialization or unique users. Legitimate rule observations SHALL NOT contribute to adoption or invalidate counts for Marketplace-selectable resources. Superseded inventories SHALL NOT consume the metrics response budget when the latest-inventory projection fits within that budget. The metrics backend SHALL evaluate these rules and return aggregate counts per counted resource coordinate together with the fresh-installation count and the oldest fresh observation, so the metrics response grows with counted coordinates rather than with reporting installations. Well-formed metrics responses SHALL NOT contain Installation IDs or configuration fingerprints.

#### Scenario: Latest inventory excludes removed and stale resources

- **WHEN** installation metrics include repeated reports, older inventories containing removed resources, and inventory observations older than 30 days
- **THEN** only resources present in each fresh latest inventory SHALL contribute once per reporting Installation ID
- **AND** fresh scrape timestamps SHALL NOT make an old inventory observation fresh

#### Scenario: Registry identity matching does not conflate resources

- **WHEN** installation metrics contain the same resource name in different registries, multiple origins belonging to one registry, or an origin matching multiple registry identities
- **THEN** counts SHALL remain separate for different resource coordinates and duplicate observations from one installation across one registry's origins SHALL count once
- **AND** ambiguous origins SHALL NOT contribute or produce fabricated zero counts

#### Scenario: Rule observations preserve selectable resource adoption

- **WHEN** a fresh latest inventory contains valid rule observations alongside Marketplace-selectable resources
- **THEN** installation-ordered search SHALL return counts for those selectable resources without counting rules
- **AND** malformed observations SHALL still trigger the existing metrics fallback

#### Scenario: Superseded inventory history does not exhaust the response budget

- **WHEN** superseded inventory history exceeds the metrics response budget but the latest-inventory projection fits within that budget
- **THEN** installation-ordered search SHALL return counts derived from the latest inventories
- **AND** equally recent conflicting inventory fingerprints SHALL remain ambiguous and SHALL NOT contribute
- **AND** responses exceeding the budget even after projection SHALL retain the existing discovery fallback

#### Scenario: Hosted adoption is isolated and deduplicated

- **WHEN** a fresh complete inventory reports hosted resource coordinates from the serving Marketplace, another Marketplace with the same registry and resource names, and a Git observation matching an already reported hosted coordinate
- **THEN** installation-ordered search SHALL count only the serving Marketplace's coordinates and count the shared Git and hosted coordinate once per Installation ID
- **AND** different registry IDs SHALL remain distinct even when resource names match
- **AND** a newer complete generation without the resource SHALL remove its contribution

#### Scenario: Adoption growth does not exhaust the response budget

- **WHEN** many fresh installations report the same resource coordinates, alongside local and unknown registry observations, so that per-installation latest inventories would exceed the metrics response budget
- **THEN** the metrics response SHALL contain one count per counted resource coordinate, one fresh-installation count and one oldest fresh observation, and installation-ordered search SHALL return those counts
- **AND** the response SHALL contain no Installation ID, configuration fingerprint, local registry or unknown registry observation
- **AND** no fresh installation SHALL leave counts unavailable rather than fabricate zero values

#### Scenario: Malformed observations retain the fallback under aggregation

- **WHEN** latest inventories contain an unknown source kind, an incoherent hosted identity pair, an invalid hosted identity, an unknown resource kind, an empty registry or resource name, a non-positive, non-integer or oversized snapshot value, or a value other than one on an observation that would contribute to counts
- **THEN** installation-ordered search SHALL use the existing unavailable-count fallback
- **AND** well-formed hosted identities that merely resemble violations SHALL NOT cause the fallback

### Requirement: Optional popularity search order

The Marketplace search API SHALL accept `sort=installations` to order the complete filtered result by descending reported installation count before pagination. For text searches, existing relevance SHALL precede installation count. Equal ranks SHALL retain deterministic registry identity, resource kind, and name ordering. Requests omitting `sort` SHALL retain existing ordering and SHALL NOT require a metrics backend. Unsupported sort values SHALL return HTTP 400.

#### Scenario: Popularity applies before pagination with relevant search matches

- **WHEN** a client requests installation ordering with pagination, text, kind, or registry filters
- **THEN** installation rank SHALL apply to the full filtered result before selecting a page, after text relevance when present
- **AND** ties SHALL be deterministic and existing filter semantics SHALL remain unchanged

#### Scenario: Existing clients and invalid sorting remain predictable

- **WHEN** a client omits `sort` or supplies an unsupported sort value
- **THEN** an omitted value SHALL preserve existing search ordering without contacting metrics
- **AND** an unsupported value SHALL return HTTP 400

### Requirement: Optional bounded installation metrics connection

Marketplace operator configuration SHALL optionally select a Prometheus-compatible metrics endpoint, deployment label selectors, and an environment-sourced bearer credential. The endpoint and credentials SHALL remain server-side. Metrics requests SHALL have bounded execution and an eight-MiB response-size limit and SHALL NOT forward credentials through redirects. Each API process SHALL refresh aggregate counts asynchronously at startup and proactively without requiring search traffic. One refresh MAY evaluate the aggregate as several concurrent backend requests that share one evaluation time; all of them SHALL succeed, and the eight-MiB limit SHALL apply to their combined responses. Search SHALL use a complete, identity-compatible aggregate until its evaluation time plus the configured maximum staleness, and SHALL NOT fetch telemetry or wait for refresh. An aggregate past its expiry but within maximum staleness SHALL still supply counts while search issues a non-blocking refresh hint. Aggregate expiry, the earlier of its evaluation time plus the configured maximum age and its inventory validity horizon, SHALL continue to govern refresh scheduling. A failed refresh SHALL NOT discard the last-good aggregate. Disabled, empty, unavailable, malformed, identity-incompatible counts, or counts beyond maximum staleness SHALL preserve existing search ordering and omit installation counts. Public responses and logs SHALL NOT disclose Installation IDs or metrics credentials.

#### Scenario: Metrics unavailable does not break resource discovery

- **WHEN** metrics are disabled, no usable aggregate exists yet, or an empty, failed, malformed, or over-stale metrics result leaves no usable aggregate
- **THEN** resource search SHALL remain available in its existing order without waiting for telemetry
- **AND** public resource items SHALL omit installation counts rather than fabricate zero values or reuse counts beyond maximum staleness

#### Scenario: Metrics configuration and requests preserve the server boundary

- **WHEN** an operator configures metrics or the Marketplace queries its metrics endpoint
- **THEN** invalid endpoint or selector configuration SHALL be rejected, requests and responses SHALL be bounded, and redirects SHALL NOT receive credentials
- **AND** searches SHALL reuse a usable aggregate without themselves issuing telemetry requests
- **AND** public responses and logs SHALL omit Installation IDs and credentials

#### Scenario: Searches remain responsive during refresh

- **WHEN** a telemetry refresh is blocked while concurrent clients request installation-ordered search
- **THEN** those searches SHALL finish without waiting for the blocked refresh, using a compatible aggregate within maximum staleness or existing ordering with counts omitted
- **AND** cancelling a search SHALL NOT cancel or suppress the background refresh

#### Scenario: Fresh last-good counts survive a failed proactive refresh

- **WHEN** refreshes keep failing after a compatible aggregate expires, including past its inventory validity horizon
- **THEN** searches SHALL keep returning that aggregate's counts and SHALL hint a non-blocking refresh until its evaluation time plus maximum staleness
- **AND** after maximum staleness searches SHALL use existing ordering and omit counts without waiting for a retry

#### Scenario: Registry identity and inventory expiry prevent unsafe counts

- **WHEN** registry identities or origins change, an inventory reaches its validity horizon, or a candidate expires before publication
- **THEN** searches SHALL NOT use identity-incompatible counts, including when registry metadata changes during a telemetry fetch
- **AND** background refresh SHALL recover using current registry metadata without a busy retry loop

#### Scenario: Aggregate is evaluated with concurrent backend requests

- **WHEN** a refresh evaluates the aggregate
- **THEN** its backend requests SHALL run concurrently with one shared evaluation time
- **AND** a failed, malformed, or over-budget operand SHALL fail the whole refresh, with malformed responses taking precedence over unavailable ones

### Requirement: Installation metrics timing is independently configurable

Marketplace operator configuration SHALL accept optional `installation_metrics.refresh.interval`, `installation_metrics.refresh.retry_interval`, `installation_metrics.refresh.jitter`, `installation_metrics.max_age`, `installation_metrics.max_stale`, and `installation_metrics.timeout` with defaults of four minutes, thirty seconds, fifteen seconds, five minutes, twenty-four hours or the configured `installation_metrics.max_age` when that is longer, and three seconds respectively. An explicitly configured `installation_metrics.max_stale` SHALL be positive and SHALL NOT be shorter than `installation_metrics.max_age`. Successful refresh scheduling SHALL use the evaluation time plus interval and additional jitter between zero and its configured bound, or just after an earlier inventory validity horizon. A refresh loop SHALL have at most one active attempt. Unavailable-count or identity-change search hints SHALL be non-blocking and coalesced, SHALL NOT repeat work for a still-fresh compatible aggregate, and SHALL NOT bypass the minimum failure retry delay measured from attempt completion. Construction and handler access SHALL NOT start refresh work; API shutdown SHALL cancel outstanding refresh work and await its termination. Metrics without a configured URL SHALL remain disabled and SHALL NOT affect readiness. Registry reindex timing SHALL remain independent.

#### Scenario: Existing configuration uses defaults independently of reindexing

- **WHEN** an operator leaves the new installation metrics timing settings absent or changes only registry reindex timing
- **THEN** installation refresh SHALL use its own four-minute interval, thirty-second retry, fifteen-second jitter, five-minute maximum age, twenty-four-hour maximum staleness, and three-second timeout
- **AND** leaving the metrics URL absent SHALL start no telemetry worker

#### Scenario: Timing overrides and explicit zero jitter are honored

- **WHEN** an operator supplies valid installation metrics duration overrides, including maximum staleness and explicit zero jitter
- **THEN** refresh scheduling, failure retry, snapshot expiry, maximum staleness, and backend timeout SHALL use those overrides
- **AND** explicit zero jitter SHALL disable additional scheduling delay

#### Scenario: Omitted max_stale follows a longer max_age

- **WHEN** an operator sets `installation_metrics.max_age` above twenty-four hours and omits `installation_metrics.max_stale`
- **THEN** configuration SHALL be accepted and maximum staleness SHALL equal the configured maximum age

#### Scenario: Invalid timing configuration is rejected

- **WHEN** an operator supplies non-positive interval, retry interval, maximum age, maximum staleness or timeout, negative jitter, a maximum staleness shorter than maximum age, unknown timing keys, or interval plus jitter plus timeout greater than or equal to maximum age
- **THEN** configuration loading SHALL reject the settings instead of starting an unsafe refresh schedule

#### Scenario: Background scheduling coalesces hints and respects backoff

- **WHEN** search hints arrive concurrently during startup, an active refresh, or a failed attempt's retry delay
- **THEN** at most one refresh attempt SHALL be active and hints SHALL NOT bypass the retry delay or repeat work for a compatible fresh aggregate
- **AND** refreshes and retries SHALL proceed without further search traffic

#### Scenario: API lifecycle owns refresh work

- **WHEN** an API process starts with metrics configured and later shuts down during backend I/O
- **THEN** initial refresh SHALL run asynchronously without gating readiness or search
- **AND** shutdown SHALL cancel backend I/O and await the worker without search cancellation owning that lifecycle
- **AND** constructing an API handler without starting the process SHALL issue no telemetry request

### Requirement: Complete hosted inventory reporting

Detailed primary telemetry SHALL represent resolved Marketplace resources using explicit source.kind=`marketplace`, marketplace.id, registry.id, resource.kind and canonical resource.name attributes. Legacy Git and directory observations SHALL remain readable without the new attributes. Root and pathful Marketplace endpoints, mirror acquisition, index-only acquisition and installed aliases SHALL NOT cause valid complete inventories to be omitted. Inventory registry and resource points SHALL retain hosted identity without exporting endpoint credentials or private source paths. Attribute values SHALL obey the existing 512-byte UTF-8 bound and total inventories SHALL obey the existing 1000-registry and 10000-resource bounds. Unknown source kinds, incoherent hosted identity pairs, malformed identifiers and exceeded bounds SHALL retain whole-generation omission or metrics-unavailable fallback rather than silently publishing incomplete data. Basic and disabled telemetry SHALL NOT emit resource inventories.

#### Scenario: Mixed hosted and Git inventory remains complete

- **WHEN** detailed telemetry observes a successful configuration containing Git resources and valid Marketplace resources acquired through root or pathful endpoints using mirror or index-only acquisition
- **THEN** the complete inventory SHALL include both types of resource with separate identity attributes
- **AND** hosted resources SHALL use their canonical coordinate names rather than installed aliases
- **AND** the original acquisition and ownership identities SHALL remain unchanged

#### Scenario: Hosted wire identity survives detailed export

- **WHEN** a valid complete inventory with hosted resources is exported to the primary OTLP endpoint
- **THEN** registry and resource observations SHALL retain source.kind and marketplace.id and the snapshot SHALL share their configuration fingerprint
- **AND** legacy-only observations SHALL omit the new identity attributes
- **AND** basic or disabled telemetry SHALL emit no inventory

#### Scenario: Invalid hosted identity preserves safe omission

- **WHEN** a hosted identity is missing required coordinates, contains malformed or oversized values, or exceeds the inventory cardinality bounds
- **THEN** no partial complete inventory SHALL be emitted and a bounded omission reason SHALL be recorded when detailed telemetry is active
- **AND** a metrics response with an unknown source kind or incoherent hosted identity attributes SHALL retain the existing unavailable-count fallback

### Requirement: Installation refresh health is observable

The operations metrics endpoint SHALL expose refresh attempt outcomes with bounded labels, refresh duration and the last successful evaluation timestamp. Background attempt failures SHALL be logged once per attempt rather than once per affected search. Metrics and logs SHALL NOT disclose Installation IDs, registry signatures, endpoint credentials or backend response payloads.

#### Scenario: Refresh health distinguishes attempts from search fallback

- **WHEN** background refreshes succeed or fail while searches reuse counts or fall back
- **THEN** operations metrics SHALL reflect attempt outcomes, duration and the last successful evaluation timestamp without search fallback creating additional attempt observations
- **AND** failures SHALL produce per-attempt bounded logs without sensitive identifiers or credentials

### Requirement: Filesystem blob containment

A Marketplace filesystem blob store MUST reject addresses that can select a parent directory, an absolute path, or path separators. Blob reads and mutations MUST remain within the configured storage root, including when an address encounters a symlink. Valid content-addressed layouts and immutable publication conflict behavior MUST remain unchanged.

#### Scenario: Blob addresses cannot escape storage

- **WHEN** a downstream consumer reads, writes, checks, or deletes a blob using an unsafe address
- **THEN** the operation MUST fail before accessing or changing external content
- **AND** an existing valid blob MUST remain readable and unchanged

### Requirement: Active support content scheme policy

An inspection projection MUST classify support text beginning with javascript, data, or vbscript URL schemes as metadata-only, ignoring surrounding whitespace and scheme case. Publication MUST reject a projection that attempts to expose such support bytes as textual content. Safe support text MUST remain available.

#### Scenario: Active URL schemes are metadata only

- **WHEN** an inspection projection contains support text beginning with an active URL scheme and ordinary safe support text
- **THEN** active support bytes MUST not be available as preview content
- **AND** their file identity MUST remain available as metadata
- **AND** ordinary safe support bytes MUST remain available

### Requirement: Decode rejections omit unsafe entry names

Decoding a resource artifact MUST reject an archive entry whose name is absolute or contains `..` path components without including that entry name in the returned error. The error MUST still state whether the entry was rejected as an absolute path or as path traversal.

#### Scenario: Unsafe entry name is not echoed

- **WHEN** a `tar.gz` whose entry name is absolute or contains `..` path components is decoded
- **THEN** decoding MUST fail with an error identifying the absolute-path or path-traversal rejection
- **AND** the error MUST NOT contain the entry name

### Requirement: Resource revision source provenance
Resource revision responses for the latest resource, revision lists, and exact revisions SHALL include an optional `source` object with the same shape and sanitization as the catalog `CatalogSource`: a safe HTTP(S) `repository_url`, the normalized repository-relative `path` of the resource in that occurrence, and the exact occurrence `commit`. The response SHALL omit `source` when the occurrence has no recorded source path or source origin, or when the origin is not a safe HTTP(S) URL.

#### Scenario: Resource revision exposes sanitized source provenance
- **WHEN** a client fetches a resource revision whose occurrence recorded a source origin and source path
- **THEN** the response `source` carries the repository URL with userinfo and credential-like query values removed, the normalized path, and the occurrence commit

#### Scenario: Resource revision omits untrustworthy source provenance
- **WHEN** a resource revision has no recorded source path or source origin, or its origin is not a safe HTTP(S) URL
- **THEN** the response omits `source`

### Requirement: Archive digests verify by received bytes

The Marketplace and its clients SHALL verify canonical archive digests by
hashing bytes they hold, without reproducing a compressor's output. A
placeholder-form archive is verified by hashing its bytes against the digest.
A final archive is verified by content equality with the hash-verified
placeholder form. The re-encoding verifier remains only as a fallback for
archives that have no placeholder form.

#### Scenario: Placeholder archive verifies regardless of the encoding toolchain

- **GIVEN** placeholder-form archives recorded by Go 1.26 and by Go 1.27 with
  different digests but identical content
- **WHEN** each is verified by its digest
- **THEN** verification MUST succeed under either toolchain
- **AND** a final archive from the same toolchain MUST verify against its
  placeholder by content equality

#### Scenario: Final archive with different bytes but identical content verifies

- **GIVEN** a verified placeholder-form archive and a final archive whose
  bytes differ from the encoder output but decode to the same content
- **WHEN** the final archive is verified against the placeholder
- **THEN** verification MUST succeed
- **AND** a final archive whose payload, asset, license, or support content
  differs MUST fail verification

#### Scenario: Placeholder archive route serves archive-digest bytes

- **GIVEN** a resource revision owned by the Marketplace with a stored or
  derivable placeholder-form archive
- **WHEN** `GET /api/v1/archives/sha256/{hex}` is requested for its archive digest
- **THEN** the response MUST carry bytes whose SHA-256 equals the requested digest
- **AND** the response MUST use the artifact media type
- **AND** an unowned digest MUST return 404, a revoked revision MUST return 410, and a blocked revision MUST return 403

#### Scenario: Missing placeholder archive is derived only when reproducible

- **GIVEN** a stored final archive with no stored placeholder-form archive
- **WHEN** the placeholder route is requested for its archive digest
- **THEN** the Marketplace MUST derive the placeholder archive from the final archive and store it when the derived bytes hash to the digest
- **AND** when the derived bytes do not hash to the digest the response MUST be 404 with a placeholder-archive-unavailable message
- **AND** when the final archive exceeds the configured artifact size limit the response MUST be 413 and no placeholder archive MUST be derived or stored

#### Scenario: Artifact route serves stored final archives without re-compression

- **GIVEN** a stored final archive recorded by a different Go toolchain whose placeholder-form archive is stored
- **WHEN** the artifact route is requested for its archive digest
- **THEN** the response MUST serve the stored final bytes
- **AND** the response MUST NOT fail with a digest mismatch caused by the server's compressor

#### Scenario: Worker backfills placeholder archives

- **GIVEN** stored resource revisions with archive digests and no placeholder-form archive
- **WHEN** the worker runs the backfill pass or `serve reindex` completes
- **THEN** each reproducible placeholder-form archive MUST be stored under its placeholder key
- **AND** unreproducible archives MUST be counted and reported without failing the pass or readiness

### Requirement: Placeholder archive route is served in the OpenAPI contract

The OpenAPI contract SHALL document `GET /api/v1/archives/sha256/{hex}`
with the artifact media type and the same availability responses as the artifact route.

#### Scenario: Placeholder archive route is documented

- **WHEN** the OpenAPI contract is loaded
- **THEN** it MUST define the placeholder-archive route with the artifact media type
- **AND** it MUST document 403, 404, 410, and 500 responses

### Requirement: Clients verify archives by received bytes

A client SHALL verify a resource archive by hashing the placeholder-form archive
it receives from `GET /api/v1/archives/sha256/{hex}`, so that locks
and caches written under any Go toolchain verify under any other. A client SHALL
fall back to the final artifact route only when the placeholder route answers
404, and it SHALL treat every other failure from the placeholder route as
terminal. The single remaining re-encoding check applies only to a final archive
without a placeholder form, and its failure SHALL be reported as an encoding
mismatch rather than as tampering, unless the decoded content itself fails
verification.

#### Scenario: Client verifies placeholder archives by hash

- **WHEN** a client resolves a mirrored resource whose archive was published by a different Go toolchain
- **THEN** the client MUST fetch the placeholder-form archive and verify it by hashing its bytes against the locked archive digest
- **AND** the client MUST NOT re-compress the archive to verify it

#### Scenario: Locks written under any toolchain stay valid

- **GIVEN** a lock whose archive digest was recorded by one Go toolchain
- **WHEN** a client built with another Go toolchain resolves, syncs, or checks that lock
- **THEN** the lock MUST verify without changing its archive digest
- **AND** the resource content MUST verify against its content digest

#### Scenario: Fallback to the artifact route only on not found

- **WHEN** the placeholder route answers 404 for an archive digest
- **THEN** the client MUST request the final artifact route for that digest
- **AND** when the placeholder route answers 410, 403, a server error, or a network failure, the client MUST fail with that error without requesting the artifact route

#### Scenario: Unreproducible legacy archive reports an encoding mismatch

- **GIVEN** a Marketplace that does not serve the placeholder form for an archive
- **WHEN** the archive it serves was compressed by an encoder that this build does not reproduce
- **THEN** the client MUST fail with an encoding-mismatch diagnostic that names the resource, the Marketplace, the expected and re-encoded digests, the agent-marketplace Go version, and the remediation to upgrade the Marketplace and run sync
- **AND** a served archive whose decoded content fails verification MUST remain an integrity failure rather than an encoding mismatch

#### Scenario: Cached unreproducible archive is refetched online

- **GIVEN** a cached final archive that this build does not reproduce
- **WHEN** a refresh resolves the resource online
- **THEN** the client MUST discard the cached copy, fetch the archive once, verify the fetched bytes, and cache them in place of the stale copy
- **AND** when the resolution is offline the client MUST fail with the cached-copy diagnostic that asks for `agent-marketplace sync` while online

#### Scenario: Index-only resolution verifies the registry revision manifest by hash

- **WHEN** an index-only resource is resolved from an exact registry occurrence
- **THEN** the client MUST verify that the registry revision manifest payload hashes to the occurrence's manifest digest before using it
- **AND** the locally rebuilt resources MUST match the manifest's kind, name, content digest, and support-file digests
- **AND** a manifest whose payload does not hash to the occurrence digest, or whose resource entries differ from the rebuilt resources, MUST fail resolution

#### Scenario: Received archive bytes verify across toolchains

- **GIVEN** placeholder-form and final archives recorded by Go 1.26 and by Go 1.27
- **WHEN** each placeholder-form archive is verified by hashing its bytes against its digest under either toolchain
- **THEN** verification MUST succeed
- **AND** a final archive recorded by the other toolchain and verified without its placeholder form, as after a 404 from the placeholder route, MUST fail with an encoding mismatch, while tampered final content MUST fail as an integrity error

### Requirement: Placeholder-form archives are cached apart from legacy artifacts

A client SHALL cache placeholder-form archives under a location separate from the
legacy artifact path, so that a client built before this change, which validates
whatever it finds at the legacy path, never reads placeholder bytes there. Final-form
archives SHALL be written to the legacy path only when the legacy artifact route was
used. The garbage collector SHALL treat both locations with the same reachability
rules, and SHALL preserve entries it does not recognize.

#### Scenario: Placeholder-form archives stay out of the legacy artifact path

- **WHEN** a client fetches a placeholder-form archive for a locked digest
- **THEN** the client MUST store the placeholder bytes only under the placeholder location
- **AND** the legacy artifact path MUST NOT receive placeholder bytes, so a client that predates this change finds nothing there to validate or refetches

#### Scenario: Cached placeholder-form archive serves offline resolution

- **GIVEN** a verified placeholder-form archive in the cache
- **WHEN** a resolution runs in cached or cached-no-fetch mode
- **THEN** the client MUST resolve the resource from the placeholder location without contacting the Marketplace

#### Scenario: Placeholder-form archive is collected with its archive

- **WHEN** garbage collection runs and a digest is unreferenced
- **THEN** it MUST remove the placeholder-form and legacy entries for that digest together
- **AND** it MUST keep both entries for a referenced digest, and MUST preserve malformed or unrecognized placeholder entries and fail closed on symlinked ones

### Requirement: Canonical hook metadata normalization is resource-scoped

Normalization of the canonical hook serializer's null `Extra` scaffolding MUST
remain hook-specific. Decoding other resource kinds MUST preserve their existing
unknown metadata and native output.

#### Scenario: Non-hook canonical metadata compatibility

- **GIVEN** a canonical skill, command, subagent or MCP server contains `Extra: null`
- **WHEN** the resource is decoded for native compilation
- **THEN** its historical unknown metadata MUST remain preserved
- **AND** hook-specific metadata normalization MUST NOT change the native output

### Requirement: Stored payload reads enforce existing byte ceilings

Public inspection, content, manifest and archive reads using the built-in filesystem and S3 backends SHALL enforce applicable existing inspection-manifest, configured file, manifest and artifact byte ceilings during reading, before fully materializing an oversized stored object. Archive reads cover the final archive served by the artifact route, the placeholder-form archive served or derived by the archive route, and the placeholder-form archive used to verify a final archive. Checking whether an immutable blob already holds the same bytes SHALL read at most one byte more than the bytes being stored. GET and HEAD SHALL retain availability checks, identity verification and their existing success and refusal behavior. This requirement introduces no new ceiling and does not change the existing meaning of an unlimited configured file ceiling or the compatibility interface for custom blob stores.

#### Scenario: Oversized payloads stop at the existing read ceiling

- **WHEN** a public content, inspection-manifest or registry-manifest request encounters a stored object larger than its applicable existing byte ceiling
- **THEN** a built-in backend read SHALL stop after at most that ceiling plus one probe byte
- **AND** GET and HEAD SHALL retain their existing refusal status without immutable success caching

#### Scenario: Healthy payload reads retain response identity

- **WHEN** public content fits its applicable existing byte ceiling
- **THEN** its content bytes, verified digest, media type and immutable success response SHALL remain unchanged

#### Scenario: Oversized archives stop at the artifact ceiling

- **WHEN** the artifact or placeholder archive route reads a final or placeholder-form archive, with or without a stored placeholder
- **THEN** every archive blob read SHALL be bounded by the configured artifact limit, and an archive larger than it SHALL be refused with the existing `413` response without immutable success caching
- **AND** an archive within the limit SHALL still be served with its existing bytes and verification

### Requirement: Verified archive decoding stops at the archive limits

Verifying a resource archive by digest, verifying a final archive against its verified placeholder, and decoding an archive for its content SHALL enforce the archive limits while the archive is decoded, not only after decoding completes. A member whose declared size exceeds its per-member limit, a member that would raise the asset, support or total file count or the total decoded bytes beyond the limits, more archive entries than the limits' files plus the canonical manifest and directories, and a repeated manifest SHALL be refused before that member's body is read and before any later entry is decoded. The manifest and members outside the canonical layout directories SHALL count toward the total decoded bytes. Archives within the limits SHALL verify as before.

#### Scenario: Verified archive decoding stops at the archive limits

- **WHEN** an archive verified by digest or decoded for content exceeds the total decoded bytes, the asset, support or total file count, the per-member size, or the entry count, or repeats its manifest, and is followed by an entry that decoding would otherwise reject
- **THEN** verification MUST fail with the limit that was exceeded
- **AND** the later entry MUST NOT be decoded
- **AND** an encoded archive with the maximum asset count and a member at the per-member limit MUST still verify

### Requirement: Advisory reports extend resource assessments without replacing existing fields

Resource assessment responses MUST retain existing built-in findings, analyzer version, and policy fields. If present, advisory reports MUST carry a stable tool identifier, applicable version, status, and bounded findings. They MUST be bound to the assessment identity. Pre-existing assessments without advisory reports MUST retain their existing fields and digests.

#### Scenario: Both resource assessment reads carry identical advisory evidence

- **WHEN** an assessment with advisory reports is fetched through revision details and through its assessment digest
- **THEN** both responses MUST carry the same report data and assessment digest
- **AND** changing advisory evidence MUST change assessment identity, not resource revision identity

#### Scenario: Historical assessment remains readable without rewritten identity

- **WHEN** a resource assessment published before advisory reporting is read by its former digest
- **THEN** it MUST remain valid and the read MUST NOT fabricate a scan result or rewrite any identity

### Requirement: Advisory findings are safe to expose

Public advisory reports MUST NOT expose raw scanner output, snippets, credentials, environment data, or local working paths. A finding location MUST refer only to a verified inspection projection path and MUST omit any range that cannot be mapped to the corresponding bytes.

#### Scenario: Unmapped and unsafe scanner evidence is not published

- **WHEN** a scanner returns unsafe free text, private paths, or a location that cannot be mapped to the inspection projection
- **THEN** only the verified and bounded public finding fields MUST be exposed
- **AND** the result MUST NOT link to or highlight unrelated content

### Requirement: Resource detail exposes prerequisites

The latest resource detail response and the ordinary revision-by-digest response SHALL include `requires` exactly when the requested revision is indexed: an empty array when it declares none, and omitted when it is unindexed. Each entry SHALL carry the declared kind and name and the stored, credential-redacted `registry` and `path` hints. An entry SHALL include `resolved` with the target's registry slug, kind, and name only when all of the following hold. The target registry is the requiring registry when there is no registry hint, or otherwise the registry of the same Marketplace whose slug, or failing that whose ID, equals the hint. The target has a current-head occurrence. When a `path` hint is present, the target's source root equals the normalized hint. The target's own resource detail request would succeed for the same caller. The source root is the single root of the target's registry occurrence that contains the target's source path. When no single root qualifies, the source path is unknown, or the hint is absolute, escaping, or otherwise unsafe, the path hint is unmatched. A hidden target MUST be indistinguishable from a missing one. Search and revision-list responses MUST NOT include `requires` or `required_by`.

In addition, an opted-in exact revision request for an available or operator-exposed, non-revoked Place package SHALL return only that revision's stored prerequisite kind and name declarations when indexed. Exact Place declarations MUST NOT be resolved against current heads or include registry, path, `resolved`, or `required_by` fields. An absent or `null` indexed value SHALL remain omitted.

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

#### Scenario: Exact Place revision returns its stored declarations

- **WHEN** a caller opts in to Place and requests an available, non-revoked scoped package revision by its exact digest
- **THEN** `requires` MUST contain that revision's indexed kind and name declarations in declaration order, without hints, `resolved`, or `required_by`

#### Scenario: Exact historical Place revision does not use the current head

- **WHEN** an opted-in caller requests an older, available Place package revision after a newer revision with different prerequisites has become current
- **THEN** `requires` MUST contain only the older exact revision's stored declarations
- **AND** it MUST NOT contain `resolved` or `required_by`

#### Scenario: Exact Place indexed-empty and unknown prerequisites stay distinct

- **WHEN** an opted-in caller requests an available exact Place revision whose stored value is `[]`, absent, or `null`
- **THEN** `requires` MUST be `[]` only for the explicitly indexed empty array, and MUST be omitted for absent or `null`

#### Scenario: Ineligible exact Place revision does not expose prerequisites

- **WHEN** an exact Place revision is revoked or not available to the caller
- **THEN** the response MUST NOT expose its `requires`

#### Scenario: Revision detail lists its indexed prerequisites

- **WHEN** a caller requests an ordinary resource revision by digest whose revision is indexed, including a non-latest revision
- **THEN** the response MUST include `requires` for that revision in declaration order resolved under the resource-detail resolution rules
- **AND** MUST omit `requires` when the requested revision is unindexed

#### Scenario: Search and revision responses are unchanged

- **WHEN** a caller searches resources or lists revisions
- **THEN** those responses MUST NOT include `requires` or `required_by`

#### Scenario: Invalid exact Place declarations are refused

- **WHEN** an exact Place revision contains malformed declarations, registry or path hints, a foreign target, or a self-reference
- **THEN** the API MUST refuse the response instead of exposing a successful prerequisite graph

### Requirement: Resource detail exposes dependents within the same Marketplace

The latest resource detail response and the ordinary revision-by-digest response SHALL include `required_by`: the current-head skills, commands, and subagents of the same Marketplace whose indexed prerequisites include an entry that resolves to this resource under the resource-detail resolution rules, excluding the requested resource itself. Each element SHALL carry the dependent's registry slug, kind, and name, sorted by registry slug, kind, and name, without duplicates. A dependent from another registry SHALL count only when its registry is listed. A dependent SHALL count only when its own resource detail request would succeed for the same caller. The response SHALL omit `required_by` only when an unindexed revision that is visible, in scope, and could match leaves the visible dependent set unknown. Hidden revisions, unlisted revisions from other registries, and revisions of other Marketplaces MUST NOT affect whether `required_by` is present, its contents, or its completeness.

#### Scenario: Same-registry dependent is listed

- **WHEN** a visible current-head resource in the same registry declares an unhinted prerequisite on the requested resource
- **THEN** `required_by` MUST include that dependent

#### Scenario: Listed other-registry dependent is listed

- **WHEN** a visible current-head resource in a listed registry of the same Marketplace declares a prerequisite whose registry hint names the requested resource's registry
- **THEN** `required_by` MUST include that dependent

#### Scenario: Hidden and unlisted dependents are not listed

- **WHEN** a matching dependent would not be returned by its own detail request, or belongs to an unlisted other registry
- **THEN** `required_by` MUST NOT include it

#### Scenario: Visible unindexed candidate makes dependents unknown

- **WHEN** an in-scope, visible current-head revision is unindexed
- **THEN** the response MUST omit `required_by`

#### Scenario: Hidden or unlisted unindexed revisions do not affect completeness

- **WHEN** the only unindexed revisions are hidden from the caller or belong to unlisted other registries
- **THEN** the response MUST include `required_by` computed from the visible in-scope dependents

#### Scenario: Resource without dependents returns an empty list

- **WHEN** every in-scope visible revision is indexed and none requires the requested resource
- **THEN** `required_by` MUST be an empty array

#### Scenario: Revision detail lists its current-head dependents

- **WHEN** a caller requests an ordinary resource revision by digest, including a non-latest revision, of a resource with visible in-scope current-head dependents
- **THEN** the response MUST include `required_by` computed under the resource-detail dependent rules
- **AND** MUST omit `required_by` when a visible in-scope unindexed revision leaves dependents unknown

### Requirement: Bounded retry and backoff for Marketplace HTTP GET requests

The Marketplace HTTP client SHALL retry transient transport errors and HTTP `429`, `502`, `503`, or `504` responses on read-only `GET` requests up to 3 total attempts with jittered exponential backoff (250 ms base, 2 s cap), using a 10-second default per-attempt timeout with 5-second dial and TLS handshake timeouts while honoring caller `WithTimeout`, `WithHTTPClient`, and context cancellation.

#### Scenario: Transient transport timeout recovers on retry
- **WHEN** a Marketplace `GET` request (such as `/.well-known/agent-marketplace.json` or an artifact download) fails on the first attempt with a per-attempt timeout or connection reset while the caller context is still active
- **THEN** the client waits a bounded jittered backoff delay and retries the request on a fresh attempt
- **AND** returns the `200 OK` response when a subsequent attempt within the 3-attempt bound succeeds

#### Scenario: Transient gateway and rate-limit statuses retry and cap Retry-After
- **WHEN** a Marketplace `GET` request receives HTTP `429`, `502`, `503`, or `504`
- **THEN** the client drains and closes the failed response body, waits a bounded backoff delay (honoring a valid `Retry-After` header up to the 2-second cap), and retries up to 3 total attempts
- **AND** returns the final `APIError` if all 3 attempts fail

#### Scenario: Caller context cancellation or deadline stops retries immediately
- **WHEN** the caller context is canceled or its deadline expires during a failed attempt or while waiting in backoff
- **THEN** the client stops immediately without sleeping or starting another attempt
- **AND** returns the wrapped context error

#### Scenario: Non-retryable HTTP status and policy errors do not retry
- **WHEN** a Marketplace `GET` request receives HTTP `400`, `401`, `403`, `404`, `410`, `422`, or `500`, or fails same-origin redirect validation or response decode/size validation
- **THEN** the client returns the error after the single attempt without retrying

### Requirement: Place package wire identity

Scoped resource kind values SHALL use `<adapter-id>/<local-kind>` in structured
data, and adapter definitions SHALL use the virtual kind `adapter`. Adapter-aware
requests SHALL opt in with `X-Agent-Marketplace-Features: adapter-place-v1`. In
a Marketplace API or browser route the kind-internal slash SHALL be the single
literal escape `%2F`; split the escaped route before decoding and decode that
token once. Other tokens and existing kind routes retain their existing syntax.
An invalid, noncanonical, extra or ambiguous escape in the scoped kind MUST
refuse before lookup.

#### Scenario: Scoped package routes use a single kind escape

- **WHEN** an adapter-aware client requests a declared scoped kind using its
  canonical escaped route with `adapter-place-v1`
- **THEN** the API MUST resolve the exact structured kind
- **AND** lowercase, double-escaped and raw slash alternatives MUST refuse,
  without changing matching for existing routes

### Requirement: Place artifact binding

The schema-v1 place artifact SHALL carry the exact payload and file map.
The manifest and assessment SHALL agree on `host_package_identity`: the
payload digest, mapping digest, full profile digest and exact profile
identity. The canonical assessment digest MUST cover the binding; the
place content digest is the payload tree digest. Compiled kinds retain
their existing digest and encoding.

#### Scenario: Place manifests and assessments agree on the exact binding

- **WHEN** a scoped place package is exposed through the Marketplace
- **THEN** its manifest and assessment MUST agree on the profile, payload
  and mapping identities and verify against their canonical digests
- **AND** an absent or mismatched binding MUST fail verification rather
  than fall back to ordinary artifact acceptance

### Requirement: Scoped metadata survives an oversized evidence archive
The opted-in Place search, latest resource, and exact revision responses SHALL retain metadata and evidence available without the archive when the evidence archive exceeds the existing artifact byte ceiling. Archive-backed manual setup MUST be omitted in that case. Archive download limits and refusals remain unchanged.

#### Scenario: Oversized evidence archive does not block scoped metadata
- **WHEN** an opted-in metadata request encounters a Place archive above the current configured artifact byte ceiling
- **THEN** the response retains the resource and available published evidence but omits the archive-backed setup notes

### Requirement: Hosted plugin identity

Hosted search and detail SHALL identify a plugin by registry, kind `plugin` and package name. Detail SHALL associate description, declared version, member kinds and names with the selected revision, not a separately fetched moving catalog.

#### Scenario: Same name across kinds

- **WHEN** an authorized viewer searches for a name shared by a skill and a plugin
- **THEN** unfiltered search MUST distinguish both results and filtering by `plugin` MUST return only the package
- **AND** plugin detail MUST return the member inventory for that revision even if another revision has different members
