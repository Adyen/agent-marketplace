# resource-removal Specification

## Purpose
Defines removal of explicit selections whose resources are missing or malformed,
including source, kind, scope, and required-resource boundaries.

## Requirements

### Requirement: Explicit undiscoverable selections remain removable

Named removal MUST accept an explicit selection from a validated v4 Git or
directory source when the selected resource is absent from the discovered
catalog or failed catalog validation. Removal MUST use the configured resource
kind, source identity, and layer, including when `--from` is supplied without
`--kind`. The subsequent sync MUST stop reporting that selection as missing or
malformed and MUST preserve unrelated selections.

#### Scenario: Remove a selection after its resource disappears

- **GIVEN** an explicitly selected resource was successfully synchronized
- **WHEN** its resource disappears from the source and the user removes its name
- **THEN** removal MUST succeed and subsequent sync MUST no longer report the stale selection
- **AND** unrelated selections and configuration layers MUST remain unchanged

#### Scenario: Remove a malformed explicit selection

- **GIVEN** an explicitly selected resource fails catalog validation
- **WHEN** the user removes its name, with or without a matching `--from`
- **THEN** removal MUST use its configured kind and clear the selection without editing source files

### Requirement: Undiscoverable removal preserves selection boundaries

Undiscoverable candidates MUST participate in existing kind, source, and scope
disambiguation before collection or Marketplace early removal can edit
configuration. An explicit `--scope` MUST NOT silently edit another layer.
Required selections MUST remain protected, included files MUST remain unchanged,
and automatically selected resources and collection members MUST retain their
existing removal behavior. Ambiguity admission for a single collection selection
MUST NOT require successful catalog discovery.

#### Scenario: Ambiguous undiscoverable selections require disambiguation

- **WHEN** a name matches an undiscoverable explicit selection and another selection of a different kind or source
- **THEN** removal MUST refuse without configuration changes and request the applicable `--kind`, `--scope`, or `--from` disambiguation
- **AND** a disambiguated removal MUST preserve the other selection

#### Scenario: Undiscoverable removal respects scope and required policy

- **WHEN** an undiscoverable selection is removed with an explicit scope or is required
- **THEN** removal MUST preserve existing scope-boundary and required-resource refusals
- **AND** successful removal MUST modify only the applicable writable layer, preserving included files

#### Scenario: Disambiguate collections before removal

- **GIVEN** an explicit collection and an undiscoverable explicit resource share a name
- **WHEN** removal targets that name with or without a matching `--from`
- **THEN** unqualified removal MUST refuse before editing configuration or pruning active collection output
- **AND** an explicit `--kind` MUST remove only the matching selection and preserve unrelated output

#### Scenario: Disambiguate Marketplace pins before removal

- **GIVEN** an explicit Marketplace pin and an undiscoverable explicit registry resource share a name
- **WHEN** removal targets that name without enough kind, source, or scope disambiguation
- **THEN** removal MUST refuse before editing configuration or acquisition locks
- **AND** a disambiguated removal MUST preserve the other selection

### Requirement: Marketplace selections are removable by endpoint

Named removal with `--from` MUST accept the URL of a configured Marketplace
endpoint and remove only that endpoint's matching direct pin or collection,
updating configuration and the acquisition lock together. Without `--scope`,
it MUST target repository scope like other `--from` removals; an explicit scope
MUST edit only that layer. The ambiguity remediation for a Marketplace
selection MUST name its endpoint with `--from` and MUST NOT include `--ref` or
`--path`. Git and directory `--from` removal MUST remain unchanged. Refusals
for an unsupported qualifier, no matching direct selection, or a URL that also
identifies a Git or directory source MUST carry the stable diagnostic codes
named below.

#### Scenario: Remove a Marketplace pin by its endpoint

- **GIVEN** a direct Marketplace pin and another explicit selection share a kind and name in one scope
- **WHEN** removal refuses for source ambiguity and the user runs the remediation suggested for the pin
- **THEN** only that pin MUST be removed from configuration and the acquisition lock
- **AND** the other selection MUST remain, whether or not its resource is discoverable
- **AND** endpoint removal without `--scope` MUST NOT edit another layer

#### Scenario: Refuse ambiguous or unsupported Marketplace endpoint removal

- **WHEN** `--from` names a configured Marketplace endpoint together with `--ref` or `--path`, names no matching direct selection of the requested kind, or also matches a configured Git or directory source
- **THEN** removal MUST refuse without changing configuration or acquisition locks
- **AND** the refusal MUST report `marketplace.remove-unsupported-qualifier`, `marketplace.remove-not-selected`, or `marketplace.remove-ambiguous-source` respectively

### Requirement: Optional organization Marketplace resources support user opt-out

Named removal of an optional organization Marketplace resource MUST write an
exact registry-slug/kind/canonical-name exclusion bound to the same Marketplace
endpoint in the user configuration, whether selected directly or through a
collection. Omitted scope MUST infer user scope; explicit user scope and a
matching `--from` endpoint MUST support the same opt-out. A missing user root
MUST be created as v4. The edit MUST reuse an unambiguous existing source for
the endpoint regardless of its Marketplace alias, preserve unrelated selections,
and synchronize removal of only the excluded resource. Organization configuration
and acquisition locks MUST remain unchanged, including an absent organization
acquisition lock remaining absent. Required content MUST remain immune.

#### Scenario: Remove an optional organization Marketplace collection member

- **GIVEN** an optional organization Marketplace collection with multiple members and no deployed organization acquisition lock
- **WHEN** a member is removed with omitted scope, explicit user scope, or explicit user scope and the matching endpoint
- **THEN** removal MUST exit 0, record an exact user exclusion, and remove that member's materialized output
- **AND** sibling members MUST remain installed and subsequent synchronization MUST retain the exclusion

#### Scenario: Remove an optional direct organization Marketplace resource

- **WHEN** a directly selected optional organization Marketplace resource is removed at user scope
- **THEN** removal MUST write its exact user exclusion and remove its output without changing organization configuration

#### Scenario: Organization Marketplace opt-out preserves required and scope boundaries

- **WHEN** removal targets a required organization Marketplace resource or targets an organization resource with explicit repo or local scope
- **THEN** removal MUST refuse without changing configuration, acquisition locks, or installed output
- **AND** a scope-boundary refusal MUST direct the user to `--scope user`

#### Scenario: Organization collection removal explains per-member opt-out

- **WHEN** removal targets an optional organization Marketplace collection itself
- **THEN** removal MUST refuse without changing configuration or installed output
- **AND** the refusal MUST explain that optional members can be excluded individually at user scope
- **AND** whole-collection Marketplace exclusions MUST remain unsupported

#### Scenario: Organization member opt-out disambiguates kind and scope

- **GIVEN** an optional organization Marketplace collection member shares its name with another resource kind or a repository selection
- **WHEN** removal lacks the kind or scope needed to distinguish the selections
- **THEN** removal MUST refuse without changing configuration or installed output and request the applicable disambiguation
- **AND** a disambiguated removal MUST exclude only the intended organization member

### Requirement: Organization Marketplace opt-out checks catalog-selected collisions

Unqualified named removal of an organization Marketplace resource MUST include
all resolved matching selections in kind, source, and scope disambiguation before
editing configuration. This includes repository resources selected by `all`,
tags, or collection membership, not only explicit resource includes. Inferring
user scope MUST NOT bypass ambiguity. Existing endpoint-qualified removal and
early removal of undiscoverable authored selections MUST remain supported.

#### Scenario: Catalog-selected repository resources require scope disambiguation

- **GIVEN** an optional organization Marketplace resource shares a name with a repository resource selected by `all`, tags, or a collection
- **WHEN** removal omits the scope needed to distinguish them
- **THEN** removal MUST refuse and preserve configuration, acquisition locks, and installed output
- **AND** an explicit user-scope opt-out MUST write the exact organization-resource exclusion, remove its output, and preserve organization siblings and repository configuration/output

### Requirement: Optional organization collection refusal has a stable identity

Removal of an optional organization Marketplace collection MUST refuse with
`marketplace.remove-organization-collection` while retaining per-member user
opt-out guidance. Required-content refusals MUST remain unchanged.

#### Scenario: Optional organization collection refusal is identifiable

- **WHEN** removal targets an optional organization Marketplace collection
- **THEN** its refusal MUST carry `marketplace.remove-organization-collection`
- **AND** required collection refusal MUST NOT be classified as that optional-content refusal

### Requirement: Web URL removal matches the HTTPS fallback

`remove --from` with a GitHub or GitLab web URL SHALL target a configured source recorded in the web URL's SSH form or in its HTTPS form `https://<host>/<project>.git`, so the URL used to install a source removes it. Only entries matching the requested `--path` and `--ref` SHALL count, and entries in the target scope, including entries from files it includes, SHALL decide before entries in other layers. When both forms match at the same level, the SSH form MUST be targeted.

#### Scenario: Web URL removes a source stored in HTTPS form

- **WHEN** only the HTTPS form of a web URL is configured and the user runs `remove --from` with that web URL
- **THEN** removal MUST target the HTTPS source

#### Scenario: Web URL prefers a source stored in SSH form

- **WHEN** the SSH form of a web URL is configured, alone or together with its HTTPS form
- **THEN** removal MUST target the SSH source

#### Scenario: Web URL removal follows the entry matching the request

- **WHEN** the target scope, directly or through an included file, or the requested `--path` or `--ref` matches only the HTTPS form, while an SSH form exists in another scope or with other qualifiers
- **THEN** removal MUST target the matching HTTPS source

### Requirement: Marketplace selections are removable without a lock record

Named removal SHALL accept a Marketplace selection from a writable user,
repository, or personal-local layer when that layer has no acquisition lock or
its lock has no record for the selection. Removal SHALL edit only the
configuration, SHALL make no Marketplace request for the removed selection, and
SHALL then synchronize as usual. Unsupported or invalid configuration roots and
required selections SHALL keep their existing refusals.

An unrelated active native hook MUST NOT block removal of an unrecorded optional direct skill, command, subagent, or MCP server selection without an explicit revision. A hook or collection whose removal may affect active native hooks still requires evidence of the prior selection.

#### Scenario: Remove a Marketplace selection when the layer has no lock

- **GIVEN** a repository configuration selects two Marketplace resources, no repository acquisition lock exists, and one resource's latest-revision lookup returns 404
- **WHEN** the user runs `agent-marketplace remove <name> --scope repo` for that resource
- **THEN** removal MUST succeed and remove only that selection from the configuration
- **AND** the following `sync` MUST exit 0, write a lock recording the remaining resource, and install it

#### Scenario: Remove a Marketplace selection missing from an existing lock

- **GIVEN** a repository acquisition lock records the endpoint but not a selected resource
- **WHEN** the user removes that resource by name
- **THEN** removal MUST succeed and leave the lock's other records unchanged

#### Scenario: Remove an unrecorded non-hook selection with an unrelated active hook

- **WHEN** the user removes an optional direct Marketplace skill, command, subagent, or MCP server without an explicit revision or lock record while an unrelated handwritten native hook is active
- **THEN** removal MUST succeed without requesting the removed resource or changing the handwritten hook

#### Scenario: Missing hook evidence prevents removal with active native hooks

- **GIVEN** an installed Marketplace hook or collection containing a hook, an active native hook, and no acquisition lock or local ownership proof
- **WHEN** the user removes that selection by name
- **THEN** removal MUST refuse without changing the configuration or native hook file, creating the absent lock, or creating ownership state

### Requirement: Removing a still-required optional resource is non-cascading

When expansion is enabled, `remove` of an optional resource that remains required by a selected resource SHALL succeed when the existing scope and required-policy rules authorize the mutation. It SHALL remove the direct selection when one exists and write an effective explicit exclusion through the existing serialized configuration mutation. Every requiring resource MUST remain selected, and each resulting unmet prerequisite MUST be reported. Removal MUST NOT cascade to requiring resources or add a new flag. When expansion is disabled, removal MUST NOT add a requirement-specific exclusion.

#### Scenario: Enabled removal excludes an optional prerequisite

- **WHEN** expansion is enabled and `remove` targets an optional prerequisite that remains required by a selected resource
- **THEN** removal MUST remove its direct selection if present and write an effective explicit exclusion
- **AND** each requiring resource MUST remain selected and report its unmet prerequisite
- **AND** removal MUST NOT cascade to the requiring resource

#### Scenario: Advisory removal does not add a requirement exclusion

- **WHEN** expansion is disabled and `remove` targets a directly selected optional prerequisite of a selected resource
- **THEN** removal MUST remove the direct selection
- **AND** it MUST NOT write an exclusion solely because of the prerequisite

#### Scenario: Requirement removal preserves required policy and scope authorization

- **WHEN** existing required-selection policy or scope authorization would prevent a remove mutation or make the selected resource belong to another scope
- **THEN** requirement handling MUST NOT bypass that policy or authorization
- **AND** it MUST NOT write an exclusion in one scope that changes the other scope's selection

### Requirement: Removing a still-required Marketplace prerequisite

`remove` of a Marketplace resource that a selected resource still requires SHALL succeed when the existing scope and required-policy rules authorize the mutation, including when only acquisition-lock requires edges hold it. It SHALL remove any direct selection, and remove the resource's lock record held by requires edges along with those edges. When expansion is enabled, it SHALL write the exact Marketplace exclusion `registry/kind/name` through the existing serialized configuration mutation, in a configuration layer where Marketplace exclusions take effect. Each requiring resource MUST remain selected, and its unmet prerequisite MUST be reported. Removal MUST NOT cascade, MUST NOT report the resource as held by a collection, and MUST NOT write a requires edge. When expansion is disabled, removal MUST NOT write an exclusion solely because of the prerequisite.

#### Scenario: Enabled removal of a requires-held Marketplace prerequisite

- **WHEN** expansion is enabled and `remove` targets a Marketplace resource held only by requires edges of a selected resource
- **THEN** removal MUST succeed, remove its lock record and requires edges, and write the exact Marketplace exclusion
- **AND** the requiring resource MUST remain selected and report its unmet prerequisite

#### Scenario: Advisory removal of a requires-held Marketplace prerequisite

- **WHEN** expansion is disabled and `remove` targets a Marketplace resource held only by requires edges
- **THEN** removal MUST succeed and remove its lock record and requires edges
- **AND** it MUST NOT write an exclusion

#### Scenario: Requires-held removal is not reported as a collection member

- **WHEN** `remove` targets a Marketplace resource held only by requires edges
- **THEN** removal MUST NOT refuse it as selected only through a collection

### Requirement: Removing a target-profile package selectively retires owned aggregate entries

When a target-profile package is deselected or removed, Agent Marketplace SHALL prune only aggregate entries proven owned by that package whose current on-disk value matches its recorded digest, preserve edited and unmanaged entries byte-for-byte, and clear any ceded tombstones recorded for that package.

#### Scenario: Package removal prunes unchanged entries and clears ceded tombstones
- **WHEN** a user removes a target-profile package that owns one unchanged aggregate entry and has one previously ceded aggregate entry
- **THEN** `sync` MUST prune the unchanged owned entry, leave the user's edited entry untouched, and clear the package's ceded tombstone so a later reinstall evaluates disk state fresh

### Requirement: Register-mode deselection and retirement preserve unowned host registrations

Deselecting a register-mode package or retiring a recorded installation SHALL invoke `unregister` only when live host inventory confirms the exact recorded owned generation path, and SHALL commit removal only after live inventory confirms exact absence. Target disable or profile removal MUST NOT implicitly unregister existing installations.

#### Scenario: Register-mode deselection refuses when live inventory path no longer matches owned generation
- **WHEN** a register-mode package is deselected after an external tool replaced its host registration with a different path
- **THEN** `sync` MUST refuse to invoke `unregister` and MUST preserve the external host registration untouched
