## ADDED Requirements

### Requirement: Independent resources take precedence over Factory package resources

When standalone resources share a registry, kind and name, refresh SHALL prefer a resource outside Factory packages over one discovered inside a package, regardless of root or directory order. Within each group the ordinary duplicate rules SHALL apply. The plugin SHALL retain its own member.

#### Scenario: Independent skill wins in either root order

- **WHEN** a registry contains an independent `skill/review` and a Factory plugin with a different `skill/review` in another root
- **THEN** syncing `skill/review` MUST install the independent content whether the package root is first or last
- **AND** installing the plugin MUST still deliver the packaged content
