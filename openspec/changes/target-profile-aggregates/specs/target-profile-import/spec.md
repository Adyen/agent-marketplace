## MODIFIED Requirements

### Requirement: Import manifests and package identity are strict

The manifest SHALL be one strict YAML document with exact `apiVersion: agent-marketplace.io/target-import/v1` and exactly one each of `target_id`, `kind`, and `name`. Each `mappings` item has only the required string fields `source_path` and `destination_path`. Each optional `fragments` item has only the required string fields `aggregate` and `source_path` and must be valid for an aggregate bound to the kind. `mappings` MUST be non-empty unless the kind declares aggregates and has no `into` directories and the manifest supplies non-empty valid `fragments`; only then MAY `mappings` be empty or omitted. Duplicate keys, aliases/merge keys, unknown fields, and malformed values MUST refuse.

#### Scenario: Malformed import manifests refuse before accepting a package

- **WHEN** a manifest has a duplicate key, alias or merge key, unknown field, invalid API version, or malformed mapping values
- **THEN** the command MUST refuse with a stable diagnostic naming the manifest or offending field and MUST NOT accept any mapping
