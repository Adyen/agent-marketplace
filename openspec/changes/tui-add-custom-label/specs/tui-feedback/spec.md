## ADDED Requirements

### Requirement: Clear custom-source naming and command palette entry

The TUI SHALL label the `i` custom-source action as `add custom` in the resource list footer and keyboard help, title its modal `Add custom source`, and expose `Add custom source` with shortcut `i` in the command palette through the shared guarded dispatcher. When consumer configuration is invalid or unsupported, or another mutation operation is active, invoking it from the palette SHALL apply the exact same refusal guard as pressing `i`.

#### Scenario: Footer, help, and palette advertise add custom

- **WHEN** the user views the resource list footer, opens `?` help, or opens the `:` command palette
- **THEN** the `i` action MUST be labeled `add custom` in footer/help and `Add custom source` in the palette
- **AND** selecting it from the palette MUST open the `Add custom source` modal in an eligible workspace

#### Scenario: Palette add-custom honors mutation guards

- **WHEN** consumer configuration is invalid or an operation is active and the user opens the palette
- **THEN** `Add custom source` MUST be unavailable or refused with the same guard as pressing `i` without writing configuration, acquisition locks, or harness output
