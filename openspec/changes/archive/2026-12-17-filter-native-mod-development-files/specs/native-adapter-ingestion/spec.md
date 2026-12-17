# Spec Delta

## ADDED Requirements

### Requirement: Native package filters distinguish development files

Native rules MAY specify `exclude_names` to skip files and directories by case-sensitive basename at any depth. Each entry MUST be a literal basename or a nonempty literal with one leading or trailing `*`. The existing `exclude` field remains relative to the package root. The Herdr App adapter SHALL skip `test_*`, `*.d.ts`, `jsconfig.json`, `__pycache__`, `node_modules` and `.DS_Store` before payload validation and classify `RECIPE.md` and `preview.png` as display files alongside `README.md`.

#### Scenario: Herdr excludes development files before package validation

- **WHEN** direct or hosted native discovery encounters nested tests referencing absent helpers beside runtime code and display files
- **THEN** only runtime files and declared fragments are delivered, retained helper references are still validated, and the source remains unchanged

#### Scenario: Name filters cannot hide required files

- **WHEN** a basename pattern contains a separator or repeated wildcard or conflicts with a marker, required path, mapped source, metadata, display file or fragment
- **THEN** loading the adapter fails with a diagnostic identifying the conflicting field

### Requirement: Owner companions are visible without implicit installation

For owner-grouped native packages whose owner metadata matches their name, discovery SHALL distinguish separate setup from declared dependencies.

#### Scenario: Owner support directories remain manual

- **WHEN** the matching owner has a separate directory named after the resource
- **THEN** setup notes identify that directory without delivering its contents or widening destination permissions

#### Scenario: Undeclared companions remain optional

- **WHEN** a matching owner declares no dependencies and sibling packages of the same kind are discovered in the same group
- **THEN** setup notes identify those siblings without selecting them, making them required, or listing unrelated groups
